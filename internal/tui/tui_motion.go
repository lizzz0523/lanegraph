package tui

import (
	"path/filepath"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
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
	if t.hoverMarquee != nil && t.hoverMarquee.node == node {
		t.stopMarquee()
	}
	node.SetText(branchLabel(branch, t.RefSelection[branch.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame()))
}

// MARK: hover

// trackHover 按鼠标位置更新树列表的跑马灯：同一行内移动不重启，换行或离开树时停止；
// 新行要停留 hoverDelay 后才开始滚动，避免鼠标扫过时每行都触发。
func (t *TUI) trackHover(x, y int) {
	tree, node, _ := t.marqueeTreeAt(x, y)

	if m := t.hoverMarquee; m != nil {
		if m.x == x && m.y == y {
			return
		}
		if m.tree == tree && m.node == node {
			m.x, m.y = x, y
			return
		}
	}

	// 同一行内移动时保留倒计时，从进入这一行开始计算停留时间。
	if h := t.hover; h != nil && node != nil && h.tree == tree && h.node == node {
		h.x, h.y = x, y
		return
	}
	t.cancelHover()

	// 鼠标移动不会让 tview 自动重绘，停止后要主动刷一次才能恢复未滚动的文本。
	stopped := t.hoverMarquee != nil
	t.stopMarquee()
	if stopped {
		t.app.ForceDraw()
	}

	if node == nil || t.popupVisible() {
		return
	}
	t.scheduleHover(tree, node, x, y)
}

// scheduleHover 在鼠标停留 hoverDelay 后启动跑马灯；期间换行或离开会取消。
func (t *TUI) scheduleHover(tree *treeView, node *tview.TreeNode, x, y int) {
	h := &hover{tree: tree, node: node, x: x, y: y}
	t.hover = h
	h.timer = time.AfterFunc(hoverDelay, func() {
		t.app.QueueUpdateDraw(func() {
			if t.hover != h {
				return
			}
			t.hover = nil
			// 滚轮可以让指针下的行变化但不产生 MouseMove，位置要重新解析一次。
			current, level := marqueeNodeAt(tree, h.x, h.y)
			if current != h.node || t.popupVisible() {
				return
			}
			t.startMarquee(tree, current, h.x, h.y, level)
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

// marqueeTrees 返回启用悬停跑马灯与右边缘渐隐的树列表。
func (t *TUI) marqueeTrees() []*treeView {
	return []*treeView{t.refList, t.worktreeList}
}

// marqueeTreeAt 返回指针所在的树列表及对应节点和层级；不在任何树列表内时返回 nil。
func (t *TUI) marqueeTreeAt(x, y int) (*treeView, *tview.TreeNode, int) {
	for _, tree := range t.marqueeTrees() {
		if tree == nil || !tree.InRect(x, y) {
			continue
		}
		node, level := marqueeNodeAt(tree, x, y)
		return tree, node, level
	}
	return nil, nil, 0
}

// marqueeLabel 返回节点固定不动的图标 markup 和需要滚动的纯文本名字；
// 按节点的 reference 类型取对应的显示文本，分组标题和目录没有可滚动的名字。
func (t *TUI) marqueeLabel(node *tview.TreeNode) (string, string, bool, bool) {
	switch ref := node.GetReference().(type) {
	case core.Worktree:
		return worktreePrefix(ref), filepath.Base(ref.Path), ref.Current, true
	case core.Branch:
		prefix := branchPrefix(ref, t.RefSelection[ref.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame())
		isHead := isBranchHead(ref, t.HeadBranch)
		return prefix, refLabel(ref.LocalName()), isHead, true
	case core.Tag:
		return "", refLabel(ref.Name), false, true
	case core.Stash:
		return "", ref.Subject, false, true
	}
	return "", "", false, false
}

// startMarquee 在节点上启动跑马灯；内容在宽度内放得下时不启动。
func (t *TUI) startMarquee(tree *treeView, node *tview.TreeNode, x, y, level int) {
	prefix, name, bold, ok := t.marqueeLabel(node)
	if !ok {
		return
	}
	m := &hoverMarquee{tree: tree, node: node, x: x, y: y}
	if !m.begin(t, prefix, name, bold, level) {
		return
	}
	t.hoverMarquee = m
}

// stopMarquee 停止跑马灯并把节点文本恢复成未滚动的样子；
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

// drawMarqueeFade 给启用跑马灯的树列表中超出宽度的行（含正在滚动的行）右边缘叠加渐隐压暗。
func (t *TUI) drawMarqueeFade(screen tcell.Screen) {
	var active *tview.TreeNode
	if m := t.hoverMarquee; m != nil && m.playing() {
		active = m.node
	}
	for _, tree := range t.marqueeTrees() {
		if tree == nil {
			continue
		}
		root := tree.GetRoot()
		if root == nil {
			continue
		}
		x, y, width, height := tree.GetInnerRect()
		if width <= 0 || height <= 0 {
			continue
		}

		offset := tree.GetScrollOffset()
		row := 0
		var walk func(node *tview.TreeNode, depth int) bool
		walk = func(node *tview.TreeNode, depth int) bool {
			if row >= offset+height {
				return false
			}
			if row >= offset {
				textWidth := (depth-1)*2 + tview.TaggedStringWidth(node.GetText())
				if textWidth > width || node == active {
					fading(screen, x, y+row-offset, width, tree.GetBackgroundColor())
				}
			}
			row++
			if !node.IsExpanded() {
				return true
			}
			for _, child := range node.GetChildren() {
				if !walk(child, depth+1) {
					return false
				}
			}
			return true
		}

		for _, node := range root.GetChildren() {
			if !walk(node, 1) {
				break
			}
		}
	}
}
