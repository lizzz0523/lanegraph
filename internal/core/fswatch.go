package core

import (
	"context"
	"path/filepath"
	"sync"
	"time"
)

// 文件事件防抖：静默 watchDebounce 后发出脉冲；持续有事件时最长等 watchMaxWait。
const (
	watchDebounce       = 200 * time.Millisecond
	watchMaxWait        = 2 * time.Second
	watchSyncInterval   = time.Second      // 重建 watch 集合的最短间隔
	watchResyncInterval = 30 * time.Second // 定期补上 checkout 期间新建的目录
)

// watchEvent 是底层监听器上报的文件事件；公共层只关心路径。
type watchEvent struct {
	path string
}

// watchBackend 屏蔽各平台文件监听实现的差异。
// Sync 由后端自行决定要监听的范围：fsnotify 按 tracked 目录增删 watch，
// FSEvents 是递归流，只需要刷新过滤集合。
type watchBackend interface {
	Events() <-chan watchEvent
	Errors() <-chan error
	Sync(ctx context.Context) error
	Close() error
}

// FSWatcher 是工作区和 index 的文件事件源。
// 检测到变化时只向 Events 发脉冲，不关心消费者是谁。
type FSWatcher struct {
	gitDir  string
	backend watchBackend
	eventCh chan struct{}
	stopCh  chan struct{}

	timer    *time.Timer
	first    time.Time // 本轮第一个事件的时间，用于限制最长等待
	lastSync time.Time // 上次重建 watch 集合的时间

	closeOnce sync.Once
}

// NewFSWatcher 创建并启动监听器；任何一步失败都返回错误，由调用方决定是否退回轮询。
func NewFSWatcher(ctx context.Context, rootDir string) (*FSWatcher, error) {
	// FSEvents 回报的是真实路径；先解析软链接，避免事件路径和 repo 前缀对不上。
	rootDir = resolveSymlinks(rootDir)

	gitDir, err := GitDir(ctx, rootDir)
	if err != nil {
		return nil, err
	}
	gitDir = resolveSymlinks(gitDir)

	backend, err := newWatchBackend(ctx, rootDir, gitDir)
	if err != nil {
		return nil, err
	}

	w := &FSWatcher{
		gitDir:  gitDir,
		backend: backend,
		eventCh: make(chan struct{}, 1),
		stopCh:  make(chan struct{}),
	}
	if err := w.syncWatches(ctx); err != nil {
		_ = backend.Close()
		return nil, err
	}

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
		_ = w.backend.Close()
		close(w.eventCh)
	}()

	resync := time.NewTicker(watchResyncInterval)
	defer resync.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-w.stopCh:
			return
		case ev, ok := <-w.backend.Events():
			if !ok {
				return
			}
			w.handleEvent(ctx, ev)
		case _, ok := <-w.backend.Errors():
			if !ok {
				return
			}
			// 常见于事件队列溢出或 FSEvents 报告 RootChanged；事件已经不可信，
			// 发一次脉冲让消费方刷新。fsnotify 后端顺带重建 watch 集合；
			// FSEvents 的递归流跟随 inode 不需要重建，Sync 只刷新过滤集合。
			w.schedule()
			_ = w.syncWatches(ctx)
		case <-resync.C:
			_ = w.syncWatches(ctx)
		case <-w.timerChannel():
			w.emitEvent()
		}
	}
}

func (w *FSWatcher) handleEvent(ctx context.Context, ev watchEvent) {
	path := filepath.Clean(ev.path)
	if isWithinDir(w.gitDir, path) {
		switch filepath.Base(path) {
		case "index":
			w.schedule()
			w.maybeSyncWatches(ctx)
		default:
			// index.lock、objects、refs 等 .git 内事件同样按本地变更处理，
			// 防抖会把一次 git 操作成批产生的事件合并成一个脉冲；
			// 也保证后端缓冲满丢事件时，已入队的事件一定能触发 schedule。
			w.schedule()
		}
		return
	}

	w.schedule()
}

// schedule 重置防抖定时器；持续有事件时也不会超过 first+watchMaxWait。
func (w *FSWatcher) schedule() {
	now := time.Now()
	if w.first.IsZero() {
		w.first = now
	}

	deadline := now.Add(watchDebounce)
	if max := w.first.Add(watchMaxWait); max.Before(deadline) {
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

// syncWatches 让后端同步监听范围；后端返回错误时保留现有监听。
func (w *FSWatcher) syncWatches(ctx context.Context) error {
	if err := w.backend.Sync(ctx); err != nil {
		return err
	}
	w.lastSync = time.Now()
	return nil
}

func (w *FSWatcher) maybeSyncWatches(ctx context.Context) {
	if time.Since(w.lastSync) < watchSyncInterval {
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

// isWithinDir 判断 path 是否在 dir 内（含 dir 本身）。
func isWithinDir(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

// resolveSymlinks 尽量返回真实路径；解析失败时保留原路径，由底层监听继续报错。
func resolveSymlinks(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}
