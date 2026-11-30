package tui

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/lizzz0523/lanegraph/internal/core"
	"github.com/rivo/tview"
)

// notifyInterval 是轮询 refs 指纹的间隔。
const notifyInterval = 2 * time.Second

// notifyLocalInterval 是本地变更兜底轮询的间隔。
const notifyLocalInterval = 10 * time.Second

// 文件事件防抖：静默 localWatchDebounce 后刷新；持续有事件时最长等 localWatchMaxWait。
const (
	localWatchDebounce       = 200 * time.Millisecond
	localWatchMaxWait        = 2 * time.Second
	localWatchSyncInterval   = time.Second      // 重建 watch 集合的最短间隔
	localWatchResyncInterval = 30 * time.Second // 定期补上 checkout 期间新建的目录
)

// notifyKind 是外部变化事件的来源。
type notifyKind uint8

const (
	notifyFocus notifyKind = iota // 终端重新获得焦点
	notifyRefs                    // 轮询得到最新 refs 指纹
	notifyLocal                   // 文件事件或兜底轮询得到本地变更
)

type notifyEvent struct {
	kind     notifyKind
	snapshot string // 仅 notifyRefs 使用
}

// notify 统一收集仓库可能被外部修改的事件，在 UI 线程交给 onEvent；
// 是否刷新由 onEvent 决定。stop 可重复调用；一律以指针方式使用。
type notify struct {
	app           *tview.Application
	repo          string                                // 工作区根目录
	snapshot      func(context.Context) (string, error) // 后台 goroutine 调用
	interval      time.Duration
	localInterval time.Duration
	onEvent       func(notifyEvent) // UI 线程

	focused bool // 只在 tview 的事件 goroutine 里读写，初始为 true
	cancel  context.CancelFunc
}

// start 启动 refs 指纹轮询、本地变更兜底轮询和文件监听；已在运行时直接返回。
// 三个 goroutine 相互独立：文件监听只是降低延迟，失败时兜底轮询仍然生效。
func (n *notify) start() {
	if n.cancel != nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel

	go n.pollRefs(ctx)
	go n.pollLocal(ctx)
	go n.watchLocal(ctx)
}

// stop 停止轮询和文件监听，可重复调用。
func (n *notify) stop() {
	if n.cancel != nil {
		n.cancel()
		n.cancel = nil
	}
}

// focus 接收终端的焦点上报。终端开启上报时和窗口激活时可能重复报告同一状态，
// 只有从失焦变为聚焦才投递事件。
func (n *notify) focus(focused bool) {
	if focused == n.focused {
		return
	}
	n.focused = focused
	if focused {
		n.post(notifyEvent{kind: notifyFocus})
	}
}

// post 把事件交给 UI 线程；不触发重绘，刷新结果由各自的任务回写时重绘。
func (n *notify) post(ev notifyEvent) {
	n.app.QueueUpdate(func() { n.onEvent(ev) })
}

// pollRefs 轮询 refs 指纹；每轮都投递结果、不在这里去重，onEvent 跳过的变化下一轮还能收到。
func (n *notify) pollRefs(ctx context.Context) {
	ticker := time.NewTicker(n.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snapshot, err := n.snapshot(ctx)
			if err != nil {
				continue
			}
			n.post(notifyEvent{kind: notifyRefs, snapshot: snapshot})
		}
	}
}

// pollLocal 始终运行，保证文件事件丢失时本地变更也能被刷新。
func (n *notify) pollLocal(ctx context.Context) {
	ticker := time.NewTicker(n.localInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.post(notifyEvent{kind: notifyLocal})
		}
	}
}

// watchLocal 把文件监听的脉冲转成 notifyLocal；监听器结束或失败后由 pollLocal 兜底。
func (n *notify) watchLocal(ctx context.Context) {
	watch, err := newLocalWatch(ctx, n.repo)
	if err != nil {
		return
	}
	defer watch.close()

	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-watch.events():
			if !ok {
				return
			}
			n.post(notifyEvent{kind: notifyLocal})
		}
	}
}

// localWatch 是工作区文件事件和 .git/index 变化的事件源；
// 检测到变化时只向 eventCh 发一个空事件脉冲，不关心消费者是谁。
type localWatch struct {
	repo    string
	gitDir  string
	watcher *fsnotify.Watcher
	watched map[string]struct{}
	eventCh chan struct{}
	stopCh  chan struct{}

	timer    *time.Timer
	first    time.Time // 本轮第一个事件的时间，用于限制最长等待
	lastSync time.Time // 上次重建 watch 集合的时间

	closeOnce sync.Once
}

// newLocalWatch 创建并启动监听器；任何一步失败都交给调用方退回兜底轮询。
func newLocalWatch(ctx context.Context, repo string) (*localWatch, error) {
	gitDir, err := core.GitDir(ctx, repo)
	if err != nil {
		return nil, err
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	w := &localWatch{
		repo:    repo,
		gitDir:  gitDir,
		watcher: watcher,
		watched: make(map[string]struct{}),
		eventCh: make(chan struct{}, 1),
		stopCh:  make(chan struct{}),
	}
	if err := w.syncWatches(ctx); err != nil {
		_ = watcher.Close()
		return nil, err
	}

	// git dir 只监听第一层；index 写入失败也不致命，兜底轮询仍会刷新。
	_ = watcher.Add(gitDir)

	go w.run(ctx)
	return w, nil
}

// events 在检测到本地变化时收到脉冲；监听器结束时会关闭。
func (w *localWatch) events() <-chan struct{} {
	return w.eventCh
}

// close 请求监听器退出；资源和 timer 由 run 自己清理。
func (w *localWatch) close() {
	w.closeOnce.Do(func() { close(w.stopCh) })
}

func (w *localWatch) run(ctx context.Context) {
	defer func() {
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
		_ = w.watcher.Close()
		close(w.eventCh)
	}()

	resync := time.NewTicker(localWatchResyncInterval)
	defer resync.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopCh:
			return
		case ev, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(ctx, ev)
		case _, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			// 常见于事件队列溢出；事件已经不可信，刷新一次后重建 watch。
			w.schedule()
			_ = w.syncWatches(ctx)
		case <-resync.C:
			_ = w.syncWatches(ctx)
		case <-w.timerChannel():
			w.emitEvent()
		}
	}
}

func (w *localWatch) handleEvent(ctx context.Context, ev fsnotify.Event) {
	// macOS Spotlight 等会产生大量 Chmod，忽略纯属性变化。
	if ev.Op&fsnotify.Chmod != 0 && ev.Op&^fsnotify.Chmod == 0 {
		return
	}

	path := filepath.Clean(ev.Name)
	if w.isWithinGitDir(path) {
		switch filepath.Base(path) {
		case "index":
			w.schedule()
			w.maybeSyncWatches(ctx)
		case "index.lock":
			// 有的平台只报告 lock 文件；同样按本地变更处理，让 debounce 合并后续 index 事件。
			w.schedule()
		}
		return
	}

	w.schedule()
}

func (w *localWatch) isWithinGitDir(path string) bool {
	rel, err := filepath.Rel(w.gitDir, path)
	return err == nil && filepath.IsLocal(rel)
}

// schedule 重置防抖定时器；持续有事件时也不会超过 first+localWatchMaxWait。
func (w *localWatch) schedule() {
	now := time.Now()
	if w.first.IsZero() {
		w.first = now
	}

	deadline := now.Add(localWatchDebounce)
	if max := w.first.Add(localWatchMaxWait); max.Before(deadline) {
		deadline = max
	}
	wait := time.Until(deadline)
	if wait < 0 {
		wait = 0
	}

	if w.timer == nil {
		w.timer = time.NewTimer(wait)
		return
	}
	if !w.timer.Stop() {
		select {
		case <-w.timer.C:
		default:
		}
	}
	w.timer.Reset(wait)
}

// syncWatches 按当前 tracked 目录增删 watch；已经加上的目录失败时保留部分监听。
func (w *localWatch) syncWatches(ctx context.Context) error {
	dirs, err := core.GitTrackedDirs(ctx, w.repo)
	if err != nil {
		return err
	}

	next := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		next[dir] = struct{}{}
	}

	for dir := range w.watched {
		if _, ok := next[dir]; ok {
			continue
		}
		_ = w.watcher.Remove(dir)
		delete(w.watched, dir)
	}

	for dir := range next {
		if _, ok := w.watched[dir]; ok {
			continue
		}
		if err := w.watcher.Add(dir); err != nil {
			continue
		}
		w.watched[dir] = struct{}{}
	}

	w.lastSync = time.Now()
	return nil
}

func (w *localWatch) maybeSyncWatches(ctx context.Context) {
	if time.Since(w.lastSync) < localWatchSyncInterval {
		return
	}
	_ = w.syncWatches(ctx)
}

func (w *localWatch) timerChannel() <-chan time.Time {
	if w.timer == nil {
		return nil
	}
	return w.timer.C
}

// emitEvent 在防抖窗口结束时发出一个空事件脉冲。
func (w *localWatch) emitEvent() {
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.first = time.Time{}
	select {
	case w.eventCh <- struct{}{}:
	default: // 已有待处理事件，合并
	}
}
