package core

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// 文件事件防抖：静默 fswatchDebounce 后发出脉冲；持续有事件时最长等 fswatchMaxWait。
const (
	fswatchDebounce       = 200 * time.Millisecond
	fswatchMaxWait        = 2 * time.Second
	fswatchSyncInterval   = time.Second      // 重建 watch 集合的最短间隔
	fswatchResyncInterval = 30 * time.Second // 定期补上 checkout 期间新建的目录
)

// FSWatcher 是工作区和 index 的文件事件源。
// 检测到变化时只向 Events 发脉冲，不关心消费者是谁。
type FSWatcher struct {
	gitDir  string
	rootDir string // 工作区根目录，GitTrackedDirs 返回的相对路径以它为基准
	watcher *fsnotify.Watcher
	watched map[string]struct{}
	eventCh chan struct{}
	stopCh  chan struct{}

	timer    *time.Timer
	first    time.Time // 本轮第一个事件的时间，用于限制最长等待
	lastSync time.Time // 上次重建 watch 集合的时间

	closeOnce sync.Once
}

// NewFSWatcher 创建并启动监听器；任何一步失败都返回错误，由调用方决定是否退回轮询。
func NewFSWatcher(ctx context.Context, rootDir string) (*FSWatcher, error) {
	gitDir, err := GitDir(ctx, rootDir)
	if err != nil {
		return nil, err
	}

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	w := &FSWatcher{
		gitDir:  gitDir,
		rootDir: rootDir,
		watcher: watcher,
		watched: make(map[string]struct{}),
		eventCh: make(chan struct{}, 1),
		stopCh:  make(chan struct{}),
	}
	if err := w.syncWatches(ctx); err != nil {
		_ = watcher.Close()
		return nil, err
	}

	// git dir 只监听第一层；index 写入失败也不致命，调用方仍有轮询兜底。
	_ = watcher.Add(gitDir)

	go w.run(ctx)
	return w, nil
}

// Events 在检测到本地变化时收到脉冲；监听器结束时会关闭。
func (w *FSWatcher) Events() <-chan struct{} {
	return w.eventCh
}

// Close 请求监听器退出；资源和 timer 由 run 自己清理。
func (w *FSWatcher) Close() {
	w.closeOnce.Do(func() { close(w.stopCh) })
}

func (w *FSWatcher) run(ctx context.Context) {
	defer func() {
		if w.timer != nil {
			w.timer.Stop()
			w.timer = nil
		}
		_ = w.watcher.Close()
		close(w.eventCh)
	}()

	resync := time.NewTicker(fswatchResyncInterval)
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

func (w *FSWatcher) handleEvent(ctx context.Context, ev fsnotify.Event) {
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
			// 有的平台只报告 lock 文件；同样按本地变更处理，让防抖合并后续 index 事件。
			w.schedule()
		}
		return
	}

	w.schedule()
}

func (w *FSWatcher) isWithinGitDir(path string) bool {
	rel, err := filepath.Rel(w.gitDir, path)
	return err == nil && filepath.IsLocal(rel)
}

// schedule 重置防抖定时器；持续有事件时也不会超过 first+fswatchMaxWait。
func (w *FSWatcher) schedule() {
	now := time.Now()
	if w.first.IsZero() {
		w.first = now
	}

	deadline := now.Add(fswatchDebounce)
	if max := w.first.Add(fswatchMaxWait); max.Before(deadline) {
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
func (w *FSWatcher) syncWatches(ctx context.Context) error {
	dirs, err := GitTrackedDirs(ctx, w.rootDir)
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

func (w *FSWatcher) maybeSyncWatches(ctx context.Context) {
	if time.Since(w.lastSync) < fswatchSyncInterval {
		return
	}
	_ = w.syncWatches(ctx)
}

func (w *FSWatcher) timerChannel() <-chan time.Time {
	if w.timer == nil {
		return nil
	}
	return w.timer.C
}

// emitEvent 在防抖窗口结束时发出一个空事件脉冲。
func (w *FSWatcher) emitEvent() {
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
