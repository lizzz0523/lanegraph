package tui

import (
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
)

// MARK: sync spinner

// startSyncSpinner 启动 ref 前面的点阵动画；已有动画时不重复启动。
func (t *TUI) startSyncSpinner(ref string) {
	t.syncRef = ref
	t.syncSpinner.start()
}

// stopSyncSpinner 停止动画并把正在同步的分支标记恢复成静止状态。
func (t *TUI) stopSyncSpinner() {
	// restore 仍需要 syncRef 定位节点，先停止再清空。
	t.syncSpinner.stop()
	t.syncRef = ""
}

// renderSyncIndicator 按当前动画帧更新正在同步的分支节点标记。
func (t *TUI) renderSyncIndicator() {
	if t.syncRef == "" {
		return
	}
	node := t.refNode(t.syncRef)
	if node == nil {
		return
	}
	branch, ok := node.GetReference().(core.Branch)
	if !ok {
		return
	}
	if t.hoverMarquee != nil && t.hoverMarquee.target == (treeTarget{tree: t.refList, node: node}) {
		t.stopMarquee()
	}
	node.SetText(branchLabel(branch, t.RefSelection[branch.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame()))
}

// MARK: hover

// trackHover 按鼠标位置更新列表的跑马灯：同一行内移动不重启，换行或离开列表时停止；
// 新行要停留 hoverDelay 后才开始滚动，避免鼠标扫过时每行都触发。
func (t *TUI) trackHover(x, y int) {
	target, _ := t.marqueeTargetAt(x, y)

	if m := t.hoverMarquee; m != nil && target != nil && m.target == target {
		m.x, m.y = x, y
		return
	}

	// 同一行内移动时保留倒计时，从进入这一行开始计算停留时间。
	if h := t.hover; h != nil && target != nil && h.target == target {
		h.x, h.y = x, y
		return
	}
	t.cancelHover()

	// 鼠标移动不会让 tview 自动重绘，停止后要主动刷一次才能恢复未滚动的文本。
	stopped := t.hoverMarquee != nil
	t.stopMarquee()
	if stopped && t.app != nil {
		t.app.ForceDraw()
	}

	if target == nil {
		return
	}
	t.scheduleHover(target, x, y)
}

// scheduleHover 在鼠标停留 hoverDelay 后启动跑马灯；期间换行或离开会取消。
func (t *TUI) scheduleHover(target marqueeTarget, x, y int) {
	h := &hover{target: target, x: x, y: y}
	t.hover = h
	h.timer = time.AfterFunc(hoverDelay, func() {
		t.app.QueueUpdateDraw(func() {
			if t.hover != h {
				return
			}
			t.hover = nil
			// 滚轮可以让指针下的行变化但不产生 MouseMove，位置要重新解析一次。
			current, width := t.marqueeTargetAt(h.x, h.y)
			if current != h.target {
				return
			}
			t.startMarquee(current, h.x, h.y, width)
		})
	})
}

// cancelHover 取消还没到时间的跑马灯启动。
func (t *TUI) cancelHover() {
	if t.hover == nil {
		return
	}
	t.hover.timer.Stop()
	t.hover = nil
}

// marqueeViews 返回当前可见层启用悬停跑马灯与行尾渐隐的列表控件。
func (t *TUI) marqueeViews() []marqueeView {
	if t.popupVisible() {
		return t.popupMarquee
	}
	var views []marqueeView
	if t.refList != nil {
		views = append(views, t.refList)
	}
	if t.worktreeList != nil {
		views = append(views, t.worktreeList)
	}
	return views
}

// marqueeTargetAt 返回指针所在的可跑马灯目标和可用列宽；不在有效行内时返回 nil。
func (t *TUI) marqueeTargetAt(x, y int) (marqueeTarget, int) {
	for _, view := range t.marqueeViews() {
		if !view.InRect(x, y) {
			continue
		}
		return view.marqueeTargetAt(x, y)
	}
	return nil, 0
}

// inMarqueeArea 返回坐标是否落在当前可见跑马灯控件的矩形内。
func (t *TUI) inMarqueeArea(x, y int) bool {
	for _, view := range t.marqueeViews() {
		if view.InRect(x, y) {
			return true
		}
	}
	return false
}

// startMarquee 在目标行上启动跑马灯；目标不可滚动或内容在宽度内放得下时不启动。
func (t *TUI) startMarquee(target marqueeTarget, x, y, width int) {
	m := &hoverMarquee{target: target, x: x, y: y}
	if !m.begin(t, width) {
		return
	}
	t.hoverMarquee = m
}

// stopMarquee 停止跑马灯并把目标文本恢复成未滚动的样子；
// 尚未启动的待定项也一并取消。
func (t *TUI) stopMarquee() {
	t.cancelHover()
	m := t.hoverMarquee
	if m == nil {
		return
	}
	t.hoverMarquee = nil
	m.stop()
}

// MARK: fading

// drawMarqueeFading 给当前可见列表中超出宽度的行（含正在滚动的行）右边缘叠加渐隐压暗。
func (t *TUI) drawMarqueeFading(screen tcell.Screen) {
	var active marqueeTarget
	if m := t.hoverMarquee; m != nil && m.playing() {
		active = m.target
	}
	for _, view := range t.marqueeViews() {
		view.drawFading(screen, active)
	}
}
