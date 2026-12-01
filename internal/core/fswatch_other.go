//go:build !darwin || !cgo

package core

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/fsnotify/fsnotify"
)

// fsnotifyBackend 用 fsnotify 监听 GitTrackedDirs 返回的目录。
// 非 darwin 平台，以及 darwin 上未启用 cgo 时使用。
type fsnotifyBackend struct {
	rootDir   string
	watcher   *fsnotify.Watcher
	watched   map[string]struct{}
	watchedMu sync.Mutex // 保护 watched；forward 在目录被删/改名时清理失效条目
	eventCh   chan watchEvent
	errorCh   chan error
	doneCh    chan struct{}
	closeOnce sync.Once
}

func newWatchBackend(_ context.Context, rootDir, gitDir string) (watchBackend, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	b := &fsnotifyBackend{
		rootDir: rootDir,
		watcher: watcher,
		watched: make(map[string]struct{}),
		eventCh: make(chan watchEvent, 1),
		errorCh: make(chan error, 1),
		doneCh:  make(chan struct{}),
	}
	// git dir 只监听第一层；index 写入失败也不致命，调用方仍有轮询兜底。
	_ = watcher.Add(gitDir)

	go b.forward()
	return b, nil
}

func (b *fsnotifyBackend) Events() <-chan watchEvent { return b.eventCh }

func (b *fsnotifyBackend) Errors() <-chan error { return b.errorCh }

// Sync 按当前 tracked 目录增删 watch；已经加上的目录失败时保留部分监听。
func (b *fsnotifyBackend) Sync(ctx context.Context) error {
	dirs, err := GitTrackedDirs(ctx, b.rootDir)
	if err != nil {
		return err
	}

	next := make(map[string]struct{}, len(dirs))
	for _, dir := range dirs {
		next[dir] = struct{}{}
	}

	// 锁只包住 watched，Add/Remove 放到锁外：Windows 后端的 Add 要等读事件的
	// goroutine 回复，forward 卡在锁上不再读 Events 时会互相等待。
	b.watchedMu.Lock()
	var removed, added []string
	for dir := range b.watched {
		if _, ok := next[dir]; ok {
			continue
		}
		delete(b.watched, dir)
		removed = append(removed, dir)
	}
	for dir := range next {
		if _, ok := b.watched[dir]; ok {
			continue
		}
		// 先记上再 Add：Add 后目录马上被删时，forward 的清理一定落在记录之后。
		b.watched[dir] = struct{}{}
		added = append(added, dir)
	}
	b.watchedMu.Unlock()

	for _, dir := range removed {
		_ = b.watcher.Remove(dir)
	}
	for _, dir := range added {
		if err := b.watcher.Add(dir); err != nil {
			b.watchedMu.Lock()
			delete(b.watched, dir)
			b.watchedMu.Unlock()
		}
	}

	return nil
}

func (b *fsnotifyBackend) Close() error {
	b.closeOnce.Do(func() { _ = b.watcher.Close() })
	<-b.doneCh
	return nil
}

// forward 把 fsnotify 的事件转成平台无关的事件；使用非阻塞发送，
// 消费端停止后不会把 forward 卡在发送上。
func (b *fsnotifyBackend) forward() {
	defer close(b.doneCh)
	defer close(b.eventCh)
	defer close(b.errorCh)

	for {
		select {
		case ev, ok := <-b.watcher.Events:
			if !ok {
				return
			}
			// 目录被删除或改名后内核会自动移除对它的 watch，这里同步清掉
			// watched 中的条目；否则目录重建后 Sync 仍认为在监听，不会重新 Add。
			if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
				b.watchedMu.Lock()
				delete(b.watched, filepath.Clean(ev.Name))
				b.watchedMu.Unlock()
			}
			// macOS Spotlight 等会产生大量 Chmod，忽略纯属性变化。
			if ev.Op&fsnotify.Chmod != 0 && ev.Op&^fsnotify.Chmod == 0 {
				continue
			}
			select {
			case b.eventCh <- watchEvent{path: ev.Name}:
			default:
			}
		case err, ok := <-b.watcher.Errors:
			if !ok {
				return
			}
			select {
			case b.errorCh <- err:
			default:
			}
		}
	}
}
