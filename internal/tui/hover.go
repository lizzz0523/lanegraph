package tui

import (
	"time"

	"github.com/rivo/tview"
)

// hoverDelay 是鼠标停在树节点上多久后才开始跑马灯；移动经过的行不会触发。
const hoverDelay = 300 * time.Millisecond

// hover 是鼠标停在树节点上、等待触发跑马灯的待定状态。
type hover struct {
	tree  *treeView
	node  *tview.TreeNode
	x, y  int
	timer *time.Timer
}

// hoverMarquee 是某个树列表当前的跑马灯状态。
type hoverMarquee struct {
	marquee
	anim

	tree  *treeView
	node  *tview.TreeNode
	x, y  int
	width int
}

// begin 绑定节点并开始滚动；内容在 level 层对应的宽度内放得下时返回 false。
func (m *hoverMarquee) begin(t *TUI, prefix, text string, bold bool, level int) bool {
	m.reset(prefix, text, bold)
	width := marqueeWidth(m.tree, level)
	if !m.fits(width) {
		return false
	}
	m.width = width
	m.anim = anim{
		app:      t.app,
		interval: marqueeInterval,
		next:     func() bool { return m.step(t) },
		render:   func() { m.node.SetText(m.frame(m.width)) },
		restore:  func() { m.node.SetText(m.base()) },
	}
	m.start()
	return true
}

// step 重新确认鼠标仍在同一节点后前进一帧；目标失效或一轮播完时结束。
func (m *hoverMarquee) step(t *TUI) bool {
	node, level := marqueeNodeAt(m.tree, m.x, m.y)
	if node != m.node || t.popupVisible() {
		return m.drop(t)
	}
	width := marqueeWidth(m.tree, level)
	if !m.fits(width) {
		return m.drop(t)
	}
	m.width = width
	// 一轮播完只停在原文，不解除会话：t.hoverMarquee 留作“这一行已经播过”的标记，
	// 这样指针在同一行内移动不会重播，离开该行时再由 stopMarquee 清除。
	return m.advance()
}

// drop 在目标失效时解除会话；anim 随后会把原文画回旧节点。
func (m *hoverMarquee) drop(t *TUI) bool {
	if t.hoverMarquee == m {
		t.hoverMarquee = nil
	}
	return false
}

// marqueeWidth 返回树列表里层级为 level 的节点可用的文本宽度。
// 树关闭了 graphics，节点按 tview 默认缩进，每深一层少 2 列。
func marqueeWidth(tree *treeView, level int) int {
	if tree == nil {
		return 0
	}
	_, _, width, _ := tree.GetInnerRect()
	return width - (level-1)*2
}

// marqueeNodeAt 返回树列表内坐标对应的节点和层级；不在列表内或行越界时返回 nil。
func marqueeNodeAt(tree *treeView, x, y int) (*tview.TreeNode, int) {
	if tree == nil {
		return nil, 0
	}
	innerX, innerY, width, height := tree.GetInnerRect()
	if x < innerX || x >= innerX+width || y < innerY || y >= innerY+height {
		return nil, 0
	}
	root := tree.GetRoot()
	if root == nil {
		return nil, 0
	}
	row := tree.GetScrollOffset() + y - innerY
	if row < 0 {
		return nil, 0
	}
	return visibleNode(root, row)
}

// visibleNode 返回树中第 row 个可见节点及其层级。
// root 本身不显示（SetTopLevel(1)），所以从它的子节点开始按层级 1 计数；
// 行越界时返回 nil。
func visibleNode(root *tview.TreeNode, row int) (*tview.TreeNode, int) {
	var found *tview.TreeNode
	var level int

	var walk func(node *tview.TreeNode, depth int) bool
	walk = func(node *tview.TreeNode, depth int) bool {
		if row == 0 {
			found, level = node, depth
			return false
		}
		row--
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
	return found, level
}
