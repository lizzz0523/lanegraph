//go:build darwin && cgo

package core

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsevents"
)

const fseventsLatency = 100 * time.Millisecond

var errFSEventsRescan = errors.New("fsevents: changes dropped or root changed")

// ignoreSet 是被 gitignore 规则完整忽略的目录集合，用于过滤 FSEvents 递归流里的事件。
type ignoreSet map[string]struct{}

// matches 判断 path 是否位于某个被忽略目录内部。
// 忽略目录本身不算，保留目录新建/删除时的一次脉冲。
func (s ignoreSet) matches(path string) bool {
	dir := filepath.Dir(path)
	for {
		if _, ok := s[dir]; ok {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// fseventsBackend 用 macOS FSEvents 递归监听工作区。
// FSEvents 是按路径的递归流，不需要像 fsnotify 那样逐个目录增删 watch；
// 代价是能看到 .gitignore 忽略目录里的变化，需要自己过滤。
type fseventsBackend struct {
	rootDir string
	stream  *fsevents.EventStream
	eventCh chan watchEvent
	errorCh chan error
	stopCh  chan struct{}
	doneCh  chan struct{}

	ignored    atomic.Pointer[ignoreSet]
	lastIgnore time.Time

	closeOnce sync.Once
}

func newWatchBackend(ctx context.Context, rootDir, gitDir string) (watchBackend, error) {
	paths := []string{rootDir}
	// linked worktree/submodule 的 gitDir 可能在仓库外，需要单独加一条监听路径。
	if !isWithinDir(rootDir, gitDir) {
		paths = append(paths, gitDir)
	}

	b := &fseventsBackend{
		rootDir: rootDir,
		eventCh: make(chan watchEvent, 1),
		errorCh: make(chan error, 1),
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	// 启动前先装好过滤集合，避免启动窗口内把 ignored 目录的事件报上去。
	b.loadIgnored(ctx)

	stream := &fsevents.EventStream{
		Paths:   paths,
		Latency: fseventsLatency,
		Flags:   fsevents.FileEvents | fsevents.NoDefer,
		// 回调是阻塞发送，必须留缓冲；关闭时也要继续 drain。
		Events: make(chan []fsevents.Event, 16),
	}
	if err := stream.Start(); err != nil {
		return nil, err
	}
	b.stream = stream

	go b.run()
	return b, nil
}

func (b *fseventsBackend) Events() <-chan watchEvent { return b.eventCh }

func (b *fseventsBackend) Errors() <-chan error { return b.errorCh }

// Sync 只定期刷新 ignored 目录集合；递归流本身不需要调整监听范围。
func (b *fseventsBackend) Sync(ctx context.Context) error {
	// index 变化也会走到这里，节流避免频繁执行 git ls-files。
	if time.Since(b.lastIgnore) < watchResyncInterval/2 {
		return nil
	}
	b.loadIgnored(ctx)
	return nil
}

func (b *fseventsBackend) Close() error {
	b.closeOnce.Do(func() { close(b.stopCh) })
	<-b.doneCh
	return nil
}

func (b *fseventsBackend) run() {
	defer close(b.doneCh)
	for {
		select {
		case batch, ok := <-b.stream.Events:
			if !ok {
				b.stream.Stop()
				close(b.eventCh)
				close(b.errorCh)
				return
			}
			b.handleBatch(batch)
		case <-b.stopCh:
			b.stop()
			close(b.eventCh)
			close(b.errorCh)
			return
		}
	}
}

// stop 在后台调用 Stop，同时继续 drain 回调；回调是阻塞发送，
// 先停止读取会让 Stop 等不到回调返回。
func (b *fseventsBackend) stop() {
	stoppedCh := make(chan struct{})
	go func() {
		b.stream.Stop()
		close(stoppedCh)
	}()
	for {
		select {
		case <-b.stream.Events:
			// 关闭前的残留事件直接丢弃
		case <-stoppedCh:
			return
		}
	}
}

func (b *fseventsBackend) loadIgnored(ctx context.Context) {
	b.lastIgnore = time.Now()
	dirs, err := GitIgnoredDirs(ctx, b.rootDir)
	if err != nil {
		return // 保留旧集合，过滤失败不影响监听
	}

	set := make(ignoreSet, len(dirs))
	for _, dir := range dirs {
		set[dir] = struct{}{}
	}
	b.ignored.Store(&set)
}

func (b *fseventsBackend) handleBatch(batch []fsevents.Event) {
	ignored := b.ignored.Load()
	for _, ev := range batch {
		// 事件被合并或丢弃后，这一批 path 已经不可信，交给公共层刷新。
		if ev.Flags&(fsevents.MustScanSubDirs|fsevents.UserDropped|fsevents.KernelDropped|fsevents.RootChanged) != 0 {
			select {
			case b.errorCh <- errFSEventsRescan:
			default:
			}
			continue
		}

		// 纯属性变化不触发刷新，和 fsnotify 后端忽略 Chmod 一致。
		const meaningful = fsevents.ItemCreated | fsevents.ItemRemoved | fsevents.ItemRenamed | fsevents.ItemModified
		if ev.Flags&meaningful == 0 {
			continue
		}

		path := ev.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join("/", path)
		}
		path = filepath.Clean(path)
		if ignored != nil && ignored.matches(path) {
			continue
		}

		select {
		case b.eventCh <- watchEvent{path: path}:
		default:
		}
	}
}
