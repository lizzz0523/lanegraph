package tui

import (
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

// drawInterval 是两次整屏绘制之间的最短间隔，约一帧。
const drawInterval = 16 * time.Millisecond

// tuiScreen 限制整屏绘制的频率。tview 每处理一个鼠标事件都会同步整屏重绘，
// 快速滚轮时事件产生得比绘制快，在队列里积压，反向滚动要等旧事件处理完才有反应。
// 合并成每帧最多绘制一次后，积压的事件只改滚动位置，队列很快就能排空。
type tuiScreen struct {
	tcell.Screen

	app     *tview.Application
	pending bool      // 已安排补画，期间不再重复排队
	skipped bool      // 本次绘制被跳过，紧接着的 Show 也要跳过
	last    time.Time // 上次整屏绘制的时间，同时作为本帧耗时起点

	// 重绘统计回调；tuiScreen 只上报原始时间，不做聚合，非 Debug 模式下由 Session 直接返回。
	onRequest func(at time.Time, skipped bool)
	onFrame   func(start, drawn, flushed time.Time)
	// onFocus 接收终端窗口的焦点变化，在 tview 的事件 goroutine 调用。
	onFocus func(focused bool)

	bgMu     sync.Mutex
	bgSynced atomic.Bool // 是否已向终端同步画布背景色，避免重复恢复或向已关闭的 tty 写入

	images *imageStore // KGP 图片预览显存与协议序列缓冲；nil 表示禁用
}

// Init 在初始化后开启焦点上报并同步终端背景色：tview 对预设的 screen 只会补开鼠标和粘贴。
func (s *tuiScreen) Init() error {
	if err := s.Screen.Init(); err != nil {
		return err
	}
	s.Screen.EnableFocus()
	s.syncBackground()
	s.initImages()
	return nil
}

// Suspend 在挂起释放 tty 前恢复终端原始背景色并清理 KGP 显存。
func (s *tuiScreen) Suspend() error {
	s.resetImages()
	s.resetBackground()
	return s.Screen.Suspend()
}

// Resume 在恢复占用 tty 后重新同步终端背景色并刷新单元格像素比例。
func (s *tuiScreen) Resume() error {
	if err := s.Screen.Resume(); err != nil {
		return err
	}
	s.syncBackground()
	if s.images != nil && s.images.Enabled() {
		s.images.RefreshCellSize()
	}
	return nil
}

// Fini 在关闭 tty 前恢复终端原始背景色并清理 KGP 显存。
func (s *tuiScreen) Fini() {
	s.resetImages()
	s.resetBackground()
	s.Screen.Fini()
}

// setImages 在 screen 初始化后挂载 imageStore 并立即检测启用状态。
func (s *tuiScreen) setImages(images *imageStore) {
	s.images = images
	s.initImages()
}

// initImages 按当前 screen 色彩能力与环境变量初始化 KGP 图片预览开关。
func (s *tuiScreen) initImages() {
	if s.images == nil {
		return
	}
	enabled := supportsImagePreview(s.Screen.Colors())
	s.images.SetEnabled(enabled)
	if enabled {
		s.images.RefreshCellSize()
		// U+10EEEE 在 go-runewidth 中属于 ambiguous；中文 locale 下会被算成 2 列宽，
		// 导致 tcell 跳过奇数列占位符。与现代终端实际单宽行为对齐。
		runewidth.DefaultCondition.EastAsianWidth = false
		runewidth.EastAsianWidth = false
	}
}

// flushImages 在整屏刷新前把待发送的 KGP 控制序列写入 tty，
// 保证终端收到 U+10EEEE 占位符时对应的 imageID 和虚拟放置已就绪。
func (s *tuiScreen) flushImages() {
	if s.images == nil || !s.images.Enabled() {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	tty, ok := s.Screen.Tty()
	if !ok || tty == nil {
		return
	}
	s.images.Flush(tty)
}

// resetImages 在释放 tty 前清理终端已上传的 KGP 图片；未上传过图片时不输出任何序列。
func (s *tuiScreen) resetImages() {
	if s.images == nil {
		return
	}
	s.bgMu.Lock()
	defer s.bgMu.Unlock()
	tty, ok := s.Screen.Tty()
	if !ok || tty == nil {
		s.images.Reset(nil)
		return
	}
	s.images.Reset(tty)
}

// syncBackground 通过 OSC 11 把终端默认背景色同步为画布色，
// 让 Ghostty / Rex 等终端的 titlebar 与界面底色连成一体。
func (s *tuiScreen) syncBackground() {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()

	if s.Screen.Colors() <= 256 {
		return
	}
	r, g, b := colorCanvas.cell.RGB()
	if r < 0 || g < 0 || b < 0 {
		return
	}
	tty, ok := s.Screen.Tty()
	if !ok || tty == nil {
		return
	}
	if _, err := fmt.Fprintf(tty, "\x1b]11;rgb:%02x/%02x/%02x\x1b\\", r, g, b); err == nil {
		s.bgSynced.Store(true)
	}
}

// resetBackground 通过 OSC 111 恢复终端原始背景色。
// 必须在底层 Suspend/Fini 关闭 tty 之前调用；未同步过或已恢复时直接跳过。
func (s *tuiScreen) resetBackground() {
	s.bgMu.Lock()
	defer s.bgMu.Unlock()

	if !s.bgSynced.Swap(false) {
		return
	}
	tty, ok := s.Screen.Tty()
	if !ok || tty == nil {
		return
	}
	_, _ = io.WriteString(tty, "\x1b]111\x1b\\")
}

// SetContent 在终端默认背景已同步为画布色时，把画布底色改写为终端默认背景，
// 让顶行和缝隙走 OSC 11 设定的底色，避免 Ghostty / Rex 把面板色延展到 titlebar。
func (s *tuiScreen) SetContent(x, y int, primary rune, combining []rune, style tcell.Style) {
	if s.bgSynced.Load() && style.Background(colorCanvas.cell) == style {
		style = style.Background(tcell.ColorDefault)
	}
	s.Screen.SetContent(x, y, primary, combining, style)
}

// GetContent 把 SetContent 改写出的终端默认背景还原为画布色，让读回的样式与写入时一致，
// 调用方按样式比较时无需知道上面的改写。
func (s *tuiScreen) GetContent(x, y int) (rune, []rune, tcell.Style, int) {
	primary, combining, style, width := s.Screen.GetContent(x, y)
	if s.bgSynced.Load() && style.Background(tcell.ColorDefault) == style {
		style = style.Background(colorCanvas.cell)
	}
	return primary, combining, style, width
}

// PollEvent 把焦点事件转给 onFocus；窗口缩放时刷新单元格像素比例。事件照常返回。
func (s *tuiScreen) PollEvent() tcell.Event {
	event := s.Screen.PollEvent()
	switch ev := event.(type) {
	case *tcell.EventFocus:
		if s.onFocus != nil {
			s.onFocus(ev.Focused)
		}
	case *tcell.EventResize:
		if s.images != nil && s.images.Enabled() {
			s.images.RefreshCellSize()
		}
	}
	return event
}

// beforeDraw 作为 BeforeDrawFunc：距上次绘制不足一帧时跳过本次绘制，并安排到期后补画。
// 它和 Show 都只在主循环里调用，字段无需加锁。
func (s *tuiScreen) beforeDraw(tcell.Screen) bool {
	if wait := drawInterval - time.Since(s.last); wait > 0 {
		s.skipped = true
		if s.onRequest != nil {
			s.onRequest(time.Now(), true)
		}
		if !s.pending {
			s.pending = true
			time.AfterFunc(wait, func() {
				s.app.QueueUpdateDraw(func() { s.pending = false })
			})
		}
		return true
	}
	s.last = time.Now()
	if s.onRequest != nil {
		s.onRequest(s.last, false)
	}
	return false
}

// Show 在跳过绘制时不刷新：tview 绘制前已清空缓冲，此时刷新会闪出空白。
func (s *tuiScreen) Show() {
	if s.skipped {
		s.skipped = false
		return
	}
	s.flushImages()
	if s.onFrame == nil {
		s.Screen.Show()
		return
	}
	drawn := time.Now()
	s.Screen.Show()
	s.onFrame(s.last, drawn, time.Now())
}
