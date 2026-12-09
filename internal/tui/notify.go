package tui

import (
	"context"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// notifyRefsInterval 是轮询 refs 指纹的间隔。
const notifyRefsInterval = 2 * time.Second

// notifyLocalInterval 是本地变更兜底轮询的间隔。
const notifyLocalInterval = 10 * time.Second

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
	state         *core.State // 启动时固定的仓库上下文
	refsInterval  time.Duration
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

	// 启动时把 state 固定给每个 goroutine，避免它运行期间读取会被 setState 替换的仓库上下文。
	state := n.state
	go n.pollRefs(ctx, state)
	go n.pollLocal(ctx)
	go n.watchLocal(ctx, state.Repo)
}

// stop 停止轮询和文件监听，可重复调用。
func (n *notify) stop() {
	if n.cancel != nil {
		n.cancel()
		n.cancel = nil
	}
}

// setState 切换监听的仓库上下文：停止旧的轮询和文件监听，再按新 State 重启。
func (n *notify) setState(state *core.State) {
	n.stop()
	n.state = state
	n.start()
}

// pollRefs 轮询 refs 指纹；每轮都投递结果、不在这里去重，onEvent 跳过的变化下一轮还能收到。
func (n *notify) pollRefs(ctx context.Context, state *core.State) {
	ticker := time.NewTicker(n.refsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snapshot, err := state.RefsSnapshot(ctx)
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
// repo 路径在启动时传入，watcher 不会跟随之后切换的 worktree。
func (n *notify) watchLocal(ctx context.Context, repo string) {
	watcher, err := core.NewFSWatcher(ctx, repo)
	if err != nil {
		return
	}
	defer watcher.Close()

	for {
		select {
		case <-ctx.Done():
			return
		case _, ok := <-watcher.Events():
			if !ok {
				return
			}
			n.post(notifyEvent{kind: notifyLocal})
		}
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
