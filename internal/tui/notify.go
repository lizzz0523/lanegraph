package tui

import (
	"context"
	"time"

	"github.com/rivo/tview"
)

// notifyInterval 是轮询 refs 指纹的间隔。
const notifyInterval = 2 * time.Second

// notifyForceInterval 是强制刷新当前 tab 的间隔，兜底轮询可能漏掉的变化。
const notifyForceInterval = 10 * time.Second

// notifyKind 是外部变化事件的来源。
type notifyKind uint8

const (
	notifyFocus notifyKind = iota // 终端重新获得焦点
	notifyRefs                    // 轮询得到最新 refs 指纹
	notifyForce                   // 定时强制刷新，不比较指纹
)

type notifyEvent struct {
	kind     notifyKind
	snapshot string // 仅 notifyRefs 使用
}

// notify 统一收集仓库可能被外部修改的事件，在 UI 线程交给 onEvent；
// 是否刷新由 onEvent 决定。stop 可重复调用；一律以指针方式使用。
type notify struct {
	app           *tview.Application
	snapshot      func(context.Context) (string, error) // 后台 goroutine 调用
	interval      time.Duration
	forceInterval time.Duration
	onEvent       func(notifyEvent) // UI 线程

	focused bool // 只在 tview 的事件 goroutine 里读写，初始为 true
	cancel  context.CancelFunc
}

// start 启动 refs 指纹轮询；已在运行时直接返回。
// 每轮都投递结果、不在这里去重，onEvent 跳过的变化下一轮还能收到。
func (n *notify) start() {
	if n.cancel != nil {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	n.cancel = cancel

	go func() {
		ticker := time.NewTicker(n.interval)
		defer ticker.Stop()
		forceTicker := time.NewTicker(n.forceInterval)
		defer forceTicker.Stop()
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
			case <-forceTicker.C:
				n.post(notifyEvent{kind: notifyForce})
			}
		}
	}()
}

// stop 停止轮询并取消进行中的 git 命令，可重复调用。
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
