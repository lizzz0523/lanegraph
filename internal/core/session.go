package core

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// MARK: session

// CommitUserFilter 是提交列表按用户过滤的条件。
// User 用于匹配作者身份；Mine 为 true 表示当前仓库用户（M），
// 否则表示弹窗输入的自定义虚拟用户（U[name]，只填 Name）。
type CommitUserFilter struct {
	User User
	Mine bool
}

// RefSelectMode 表示分支在会话中的提交过滤方式；RefSelection 里没有的 key 视为不过滤。
type RefSelectMode int

const (
	RefSelectNone RefSelectMode = iota
	RefSelectInclude
	RefSelectExclude
)

// Session 是 TUI 与后续 GUI 共用的会话状态：展示偏好和调试信息。
// 它不依赖任何终端或 UI 框架，前端按需持有同一个 Session。
type Session struct {
	// FilterByUser 是提交列表当前按用户过滤的条件；nil 表示不过滤。
	FilterByUser *CommitUserFilter
	// RefSelection 记录各分支参与提交过滤的方式，key 为分支名；未出现表示不过滤。
	RefSelection map[string]RefSelectMode
	// IgnoreWhitespace 表示 diff 是否忽略纯空白改动。
	IgnoreWhitespace bool
	// SideBySide 表示 diff 是否使用左右对照布局。
	SideBySide bool
	// ContextSize 是 diff 的 hunk 上下文行数。
	ContextSize int

	// Debug 表示是否开启了调试模式；DebugLog / Repaint 是控制台的数据源。
	Debug    bool
	DebugLog *DebugLog
	Repaint  *RepaintStats
}

// NewSession 返回带默认展示偏好的会话状态；debug 为 true 时初始化调试数据源。
func NewSession(debug bool) Session {
	s := Session{
		IgnoreWhitespace: true,
		ContextSize:      DefaultDiffContextSize,
		Debug:            debug,
	}
	if debug {
		s.DebugLog = &DebugLog{}
		s.Repaint = &RepaintStats{}
	}
	return s
}

// SelectHead 把当前检出的本地分支设为仅包含过滤，等同于在当前分支上按 y；
// detached HEAD 时没有对应的本地分支，不修改过滤条件。
func (s *Session) SelectHead(refs Refs) {
	if refs.HeadBranch == "" {
		return
	}
	for _, branch := range refs.Branches {
		if !branch.Remote && branch.Name == refs.HeadBranch {
			s.RefSelection = map[string]RefSelectMode{branch.Name: RefSelectInclude}
			return
		}
	}
}

// OpenFile 使用系统默认应用打开仓库内的文件（仅支持 macOS）。
// 文件不存在或不是普通文件时直接返回错误，避免把目录交给 open。
func (s *Session) OpenFile(repo, path string) error {
	abs, err := filepath.Abs(filepath.Join(repo, path))
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", path)
	}

	cmd := exec.Command("open", abs)
	if err := cmd.Start(); err != nil {
		return err
	}
	// open 会立即交给 LaunchServices；单独回收进程，避免阻塞事件循环或留下僵尸进程。
	go cmd.Wait()
	return nil
}

// AppendDebugLog 记录一条调试信息；仅在 Debug 为 true 时保留最近 debugLogLimit 条。
func (s *Session) AppendDebugLog(message string) {
	if !s.Debug {
		return
	}
	if s.DebugLog == nil {
		s.DebugLog = &DebugLog{}
	}
	s.DebugLog.Append(message)
}

// RecordRepaintRequest 记录一次绘制请求；仅在 Debug 为 true 时生效。
func (s *Session) RecordRepaintRequest(at time.Time, skipped bool) {
	if !s.Debug {
		return
	}
	s.repaintStats().Request(at, skipped)
}

// RecordRepaintFrame 记录一帧实际绘制；仅在 Debug 为 true 时生效。
func (s *Session) RecordRepaintFrame(start, drawn, flushed time.Time) {
	if !s.Debug {
		return
	}
	s.repaintStats().Frame(start, drawn, flushed)
}

// repaintStats 返回重绘统计，未初始化时补上。
func (s *Session) repaintStats() *RepaintStats {
	if s.Repaint == nil {
		s.Repaint = &RepaintStats{}
	}
	return s.Repaint
}

// MARK: debug

// DebugLogEntry 是带时间的一条调试信息。
type DebugLogEntry struct {
	Time    time.Time
	Message string
}

// debugLogLimit 是 Debug 模式保留的调试信息条数。
const debugLogLimit = 100

// DebugLog 记录最近的调试信息，超过 debugLogLimit 条时丢弃最旧的。
type DebugLog struct {
	entries []DebugLogEntry
}

// Append 记录一条调试信息；空消息直接忽略。
func (l *DebugLog) Append(message string) {
	if message == "" {
		return
	}
	l.entries = append(l.entries, DebugLogEntry{Time: time.Now(), Message: message})
	if len(l.entries) > debugLogLimit {
		l.entries = l.entries[len(l.entries)-debugLogLimit:]
	}
}

// Entries 返回当前的调试信息，按时间从旧到新排列；nil 时返回 nil。
func (l *DebugLog) Entries() []DebugLogEntry {
	if l == nil {
		return nil
	}
	return l.entries
}

// MARK: repaint

// repaintWindow 是重绘统计保留的秒数。
const repaintWindow = 60

// RepaintBucket 是一秒内的重绘统计。
// Second 是距统计起点的秒数，用来识别过期的桶；过期桶按 0 读取。
type RepaintBucket struct {
	Second   int64
	Requests int           // 绘制请求数，包含被节流跳过的请求
	Skipped  int           // 被节流跳过的请求数
	Frames   int           // 实际绘制并刷新的帧数
	Draw     time.Duration // 实际绘制的累计耗时
	Flush    time.Duration // 绘制完成后呈现（终端刷新）的累计耗时
	Peak     time.Duration // 单帧最长耗时，含绘制和刷新
}

// RepaintColumn 是柱状图的一列，由同一窗口内的一个或多个秒桶合并而来。
type RepaintColumn struct {
	Seconds  int // 这一列覆盖的秒数，用来把累计值换算成每秒速率
	Requests int
	Skipped  int
	Frames   int
	Draw     time.Duration
	Flush    time.Duration
	Peak     time.Duration
}

// RepaintStats 记录最近 repaintWindow 秒的重绘情况。
// 只在主循环里读写，不需要加锁。
type RepaintStats struct {
	start   time.Time
	buckets [repaintWindow]RepaintBucket
}

// Request 记录一次绘制请求；skipped 表示这次请求被节流跳过。
func (s *RepaintStats) Request(at time.Time, skipped bool) {
	b := s.bucketAt(at)
	b.Requests++
	if skipped {
		b.Skipped++
	}
}

// Frame 记录一帧实际绘制。start 是绘制开始的时间，
// drawn 是画完的时间，flushed 是呈现完成（终端刷新）的时间。
func (s *RepaintStats) Frame(start, drawn, flushed time.Time) {
	if s.start.IsZero() {
		s.start = start
	}
	// 按绘制开始时间归桶，和同一次绘制的 Request 落在同一秒。
	b := s.bucketAt(start)
	b.Frames++
	b.Draw += drawn.Sub(start)
	b.Flush += flushed.Sub(drawn)
	if peak := flushed.Sub(start); peak > b.Peak {
		b.Peak = peak
	}
}

// bucketAt 返回 at 所在秒的桶，并重置窗口外留下的旧桶。
func (s *RepaintStats) bucketAt(at time.Time) *RepaintBucket {
	if s.start.IsZero() {
		s.start = at
	}
	if at.Before(s.start) {
		at = s.start
	}
	second := int64(at.Sub(s.start) / time.Second)
	b := &s.buckets[second%repaintWindow]
	if b.Second != second {
		*b = RepaintBucket{Second: second}
	}
	return b
}

// Columns 把最近 repaintWindow 秒聚合成 count 列；count 超过秒数时按秒返回。
func (s *RepaintStats) Columns(now time.Time, count int) []RepaintColumn {
	if count <= 0 {
		return nil
	}
	columns := min(count, repaintWindow)
	out := make([]RepaintColumn, columns)
	if s.start.IsZero() {
		return out
	}

	nowSecond := int64(now.Sub(s.start) / time.Second)
	if nowSecond < 0 {
		nowSecond = 0
	}

	// 整段窗口均分给各列，余数摊到后面的列，保证最后一列刚好到 now。
	first := nowSecond - int64(repaintWindow) + 1
	for i := range out {
		from := first + int64(i*repaintWindow/columns)
		to := first + int64((i+1)*repaintWindow/columns) - 1
		from = max(from, 0)
		to = min(to, nowSecond)
		if to < from {
			continue
		}

		out[i].Seconds = int(to - from + 1)
		for sec := from; sec <= to; sec++ {
			b := &s.buckets[sec%repaintWindow]
			if b.Second != sec {
				continue
			}
			out[i].Requests += b.Requests
			out[i].Skipped += b.Skipped
			out[i].Frames += b.Frames
			out[i].Draw += b.Draw
			out[i].Flush += b.Flush
			if b.Peak > out[i].Peak {
				out[i].Peak = b.Peak
			}
		}
	}
	return out
}
