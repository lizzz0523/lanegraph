package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// newTestTree 构造带自定义前景色的树节点列表，便于验证选中行背景填充和透明底色设置。
func newTestTree(labels ...string) (*tview.TreeNode, []*tview.TreeNode) {
	root := tview.NewTreeNode("root")
	nodes := make([]*tview.TreeNode, 0, len(labels))
	for i, label := range labels {
		fg := colorText.cell
		if i%2 == 1 {
			fg = colorAccent.cell
		}
		node := tview.NewTreeNode(label).
			SetColor(fg).
			SetSelectedTextStyle(tcell.StyleDefault.Foreground(fg)).
			SetSelectable(true)
		root.AddChild(node)
		nodes = append(nodes, node)
	}
	return root, nodes
}

func TestListViewScrollDecoupledFromSelection(t *testing.T) {
	screen := newTestScreen(t, 30, 6)
	var focus focusTracker

	selectedStyle := tcell.StyleDefault.Background(colorSelection.cell)
	list := newListView(selectedStyle, tcell.StyleDefault)

	lines := make([]string, 15)
	for i := range lines {
		lines[i] = fmt.Sprintf("commit %02d", i)
	}
	list.SetLines(lines)

	// 布局前（height == 0）调用 SetCurrentItem 应记为 pendingVisible，首次有尺寸 Draw 时补齐滚动。
	list.SetRect(0, 0, 0, 0)
	list.SetCurrentItem(10)
	list.SetRect(0, 0, 24, 5)
	list.Draw(screen)

	if list.CurrentItem() != 10 {
		t.Fatalf("CurrentItem = %d, want 10", list.CurrentItem())
	}
	if got := strings.TrimSpace(screenRow(screen, 0, 4, 24)); got != "commit 10" {
		t.Errorf("last visible row after pendingVisible = %q, want commit 10", got)
	}

	// 先鼠标悬停再连续向上滚动视口：视口应离开选中项，hover 清除，选中项保持 10 不变。
	sendMouse(list, tview.MouseMove, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
	if list.hover < 0 {
		t.Fatal("expected hover to be set before wheel scroll")
	}
	for i := 0; i < 4; i++ {
		consumed, _ := sendMouse(list, tview.MouseScrollUp, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
		if !consumed {
			t.Fatalf("wheel up %d was not consumed", i)
		}
	}
	if !list.HasFocus() {
		t.Error("wheel scroll did not focus listView")
	}
	if list.hover != -1 {
		t.Errorf("hover after wheel scroll = %d, want -1", list.hover)
	}
	if list.CurrentItem() != 10 {
		t.Errorf("CurrentItem changed on wheel scroll = %d, want 10", list.CurrentItem())
	}

	// 再次 Draw 不得像 tview.List 那样把视口拉回选中项。
	offsetAfterWheel := list.offset
	screen.Clear()
	list.Draw(screen)
	if list.offset != offsetAfterWheel {
		t.Errorf("offset snapped back after Draw: got %d, want %d", list.offset, offsetAfterWheel)
	}
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 24)); got != fmt.Sprintf("commit %02d", offsetAfterWheel) {
		t.Errorf("top visible row = %q, want commit %02d", got, offsetAfterWheel)
	}
}

func TestListViewMultiLineAndGapLayout(t *testing.T) {
	screen := newTestScreen(t, 28, 6)
	var focus focusTracker

	selectedStyle := tcell.StyleDefault.Background(colorSelection.cell)
	list := newListView(selectedStyle, tcell.StyleDefault)
	list.SetGap(1)

	items := [][]string{
		{"Alice 10:00", " first commit"},
		{"Bob   11:00", " second commit"},
		{"Carol 12:00", " third commit"},
		{"Dave  13:00", " fourth commit"},
	}
	list.SetItems(items)
	list.SetRect(0, 0, 28, 5)
	list.Draw(screen)

	// 视口高 5 行，item 占 2 行 + 1 空行：第 0 项占 0-1 行，2 为空行，第 1 项占 3-4 行。
	if got := strings.TrimSpace(screenRow(screen, 0, 2, 28)); got != "" {
		t.Errorf("gap row 2 = %q, want empty", got)
	}
	if got := strings.TrimSpace(screenRow(screen, 0, 3, 28)); got != "Bob   11:00" {
		t.Errorf("row 3 = %q, want Bob   11:00", got)
	}

	// 鼠标悬停或点击在空行（gap）上不应命中任何 item。
	sendMouse(list, tview.MouseMove, 3, 2, tcell.ButtonNone, tcell.ModNone, focus.set)
	if list.hover != -1 {
		t.Errorf("hover on gap line = %d, want -1", list.hover)
	}
	sendMouse(list, tview.MouseLeftClick, 3, 2, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 {
		t.Errorf("click on gap line changed current to %d, want 0", list.CurrentItem())
	}

	// 向下滚动 1 行，使第 0 项只有第 2 行留在视口顶部，确认局部裁剪渲染正确。
	sendMouse(list, tview.MouseScrollDown, 3, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
	screen.Clear()
	list.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 28)); got != "first commit" {
		t.Errorf("partially scrolled top row = %q, want 'first commit'", got)
	}

	// PgDn 应按 pageItems 向下翻页并保证新选中多行 item 完整可见；PgUp 回到前面。
	sendKey(list, tcell.KeyPgDn, 0, tcell.ModNone, focus.set)
	if list.CurrentItem() == 0 {
		t.Fatal("PgDn did not move current item")
	}
	screen.Clear()
	list.Draw(screen)
	cur := list.CurrentItem()
	startRow := list.starts[cur] - list.offset
	if startRow < 0 || startRow+len(items[cur])-1 >= 5 {
		t.Errorf("multi-line item %d not fully visible after PgDn (startRow=%d, offset=%d)", cur, startRow, list.offset)
	}

	sendKey(list, tcell.KeyPgUp, 0, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 {
		t.Errorf("PgUp from %d landed on %d, want 0", cur, list.CurrentItem())
	}

	// 在已有列表项上动态修改 gap 为 0：重绘后第 1 项紧接在第 0 项之后（占第 2 行）。
	list.SetGap(0)
	screen.Clear()
	list.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 2, 28)); got != "Bob   11:00" {
		t.Errorf("row 2 after SetGap(0) = %q, want Bob   11:00", got)
	}
}

func TestListViewLineAtAndSetItemLine(t *testing.T) {
	screen := newTestScreen(t, 28, 6)
	list := newListView(tcell.StyleDefault.Background(colorSelection.cell), tcell.StyleDefault)
	list.SetGap(1)
	list.SetItems([][]string{
		{"Alice 10:00", " first commit"},
		{"Bob   11:00", " second commit"},
	})
	list.SetRect(1, 1, 24, 4)
	list.Draw(screen)

	// 坐标命中第 0 项第 0/1 行、gap 行和第 1 项第 0 行。
	if item, line := list.lineAt(2, 1); item != 0 || line != 0 {
		t.Errorf("lineAt(header 0) = (%d, %d), want (0, 0)", item, line)
	}
	if item, line := list.lineAt(2, 2); item != 0 || line != 1 {
		t.Errorf("lineAt(subject 0) = (%d, %d), want (0, 1)", item, line)
	}
	if item, line := list.lineAt(2, 3); item != -1 || line != -1 {
		t.Errorf("lineAt(gap) = (%d, %d), want (-1, -1)", item, line)
	}
	if item, line := list.lineAt(2, 4); item != 1 || line != 0 {
		t.Errorf("lineAt(header 1) = (%d, %d), want (1, 0)", item, line)
	}
	// 矩形外返回 (-1, -1)。
	if item, line := list.lineAt(0, 1); item != -1 || line != -1 {
		t.Errorf("lineAt(outside) = (%d, %d), want (-1, -1)", item, line)
	}

	// 滚动 offset=1 后，第 0 行显示第 0 项的第 1 行。
	list.offset = 1
	if item, line := list.lineAt(2, 1); item != 0 || line != 1 {
		t.Errorf("lineAt(scrolled top) = (%d, %d), want (0, 1)", item, line)
	}
	list.offset = 0

	// SetItemLine 必须让 cellCache 失效，重绘能看到新文本；越界或相同文本调用应安全无副作用。
	list.SetItemLine(0, 1, " updated commit")
	list.SetItemLine(0, 1, " updated commit")
	list.SetItemLine(-1, 0, "ignored")
	list.SetItemLine(0, 5, "ignored")
	screen.Clear()
	list.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 1, 2, 24)); got != "updated commit" {
		t.Errorf("row after SetItemLine = %q, want 'updated commit'", got)
	}
}

func TestListViewKeyboardAndMouseInteraction(t *testing.T) {
	var focus focusTracker
	list := newListView(tcell.StyleDefault, tcell.StyleDefault)
	list.SetRect(0, 0, 20, 4)

	// 空列表按键和点击均应安全返回。
	sendKey(list, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	sendKey(list, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	sendMouse(list, tview.MouseLeftClick, 1, 1, tcell.ButtonPrimary, tcell.ModNone, focus.set)

	list.SetLines([]string{"a", "b", "c"})
	selectCalls := 0
	activateCalls := 0
	highlighted := -1
	list.SetSelectedFunc(func() { selectCalls++ })
	list.SetActivatedFunc(func() { activateCalls++ })
	list.SetHighlightFunc(func(index int) { highlighted = index })

	// 向上移动从首项环绕到末项，向下移动从末项环绕回首项。
	sendKey(list, tcell.KeyUp, 0, tcell.ModNone, focus.set)
	if list.CurrentItem() != 2 {
		t.Errorf("Up from 0 = %d, want 2", list.CurrentItem())
	}
	sendKey(list, tcell.KeyRune, keymap.listDown.ch, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 {
		t.Errorf("j from 2 = %d, want 0", list.CurrentItem())
	}
	sendKey(list, tcell.KeyRune, keymap.listUp.ch, tcell.ModNone, focus.set)
	if list.CurrentItem() != 2 {
		t.Errorf("k from 0 = %d, want 2", list.CurrentItem())
	}
	sendKey(list, tcell.KeyRune, keymap.listFirst.ch, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 {
		t.Errorf("g = %d, want 0", list.CurrentItem())
	}
	sendKey(list, tcell.KeyRune, keymap.listLast.ch, tcell.ModNone, focus.set)
	if list.CurrentItem() != 2 {
		t.Errorf("G = %d, want 2", list.CurrentItem())
	}
	sendKey(list, tcell.KeyHome, 0, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 {
		t.Errorf("Home = %d, want 0", list.CurrentItem())
	}
	sendKey(list, tcell.KeyEnd, 0, tcell.ModNone, focus.set)
	if list.CurrentItem() != 2 {
		t.Errorf("End = %d, want 2", list.CurrentItem())
	}
	sendKey(list, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if activateCalls != 1 {
		t.Errorf("activateCalls = %d, want 1", activateCalls)
	}

	// Ctrl+Click 只触发对比基准回调，不改变当前选中项；普通点击才改变选中项。
	prevSelectCalls := selectCalls
	sendMouse(list, tview.MouseLeftClick, 2, 1, tcell.ButtonPrimary, tcell.ModCtrl, focus.set)
	if highlighted != 1 || list.CurrentItem() != 2 || selectCalls != prevSelectCalls {
		t.Errorf("Ctrl+Click: highlighted=%d current=%d selectCalls=%d/%d", highlighted, list.CurrentItem(), selectCalls, prevSelectCalls)
	}
	sendMouse(list, tview.MouseLeftClick, 2, 0, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if list.CurrentItem() != 0 || selectCalls != prevSelectCalls+1 {
		t.Errorf("Click: current=%d selectCalls=%d", list.CurrentItem(), selectCalls)
	}

	// 鼠标悬停：变化时消费，同一行重复移动不消费，禁用悬停时立刻清除。
	if consumed, _ := sendMouse(list, tview.MouseMove, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set); !consumed || list.hover != 1 {
		t.Errorf("first hover move = (%v, %d), want (true, 1)", consumed, list.hover)
	}
	if consumed, _ := sendMouse(list, tview.MouseMove, 4, 1, tcell.ButtonNone, tcell.ModNone, focus.set); consumed {
		t.Error("same-item hover move should not consume")
	}
	list.SetHoverEnabled(false)
	if list.hover != -1 {
		t.Errorf("hover after SetHoverEnabled(false) = %d, want -1", list.hover)
	}
}

func TestListViewStylePriorityAndShrink(t *testing.T) {
	screen := newTestScreen(t, 20, 6)
	var focus focusTracker

	selectedStyle := tcell.StyleDefault.Background(colorSelection.cell)
	highlightStyle := tcell.StyleDefault.Background(colorHighlight.cell)
	list := newListView(selectedStyle, highlightStyle)
	list.SetLines([]string{"zero", "one", "two", "three"})
	list.SetRect(0, 0, 20, 4)

	list.SetCurrentItem(0)
	list.SetMarkedItem(2)
	sendMouse(list, tview.MouseMove, 2, 3, tcell.ButtonNone, tcell.ModNone, focus.set)
	list.Draw(screen)

	if bg := cellBG(screen, 10, 0); bg != colorSelection.cell {
		t.Errorf("current row bg = %v, want colorSelection", bg)
	}
	if bg := cellBG(screen, 10, 2); bg != colorHighlight.cell {
		t.Errorf("marked row bg = %v, want colorHighlight", bg)
	}
	if bg := cellBG(screen, 10, 3); bg != colorSelection.cell {
		t.Errorf("hover row bg = %v, want colorSelection", bg)
	}

	// 选中项和对比基准落在同一行时，selectedStyle 优先于 highlightStyle。
	list.SetCurrentItem(2)
	list.Draw(screen)
	if bg := cellBG(screen, 10, 2); bg != colorSelection.cell {
		t.Errorf("current+marked row bg = %v, want colorSelection", bg)
	}

	// 列表缩容后：越界 marked 清除，current 钳制到末项，旧内容不残留。
	list.SetLines([]string{"only"})
	if list.CurrentItem() != 0 {
		t.Errorf("clamped current = %d, want 0", list.CurrentItem())
	}
	if list.marked != -1 {
		t.Errorf("out-of-range marked = %d, want -1", list.marked)
	}
	screen.Clear()
	list.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 20)); got != "only" {
		t.Errorf("shrunk row 0 = %q, want only", got)
	}
	if got := strings.TrimSpace(screenRow(screen, 0, 1, 20)); got != "" {
		t.Errorf("stale row 1 = %q, want empty", got)
	}
}

func TestTreeViewRootAndSelectionHighlight(t *testing.T) {
	screen := newTestScreen(t, 24, 6)

	root, nodes := newTestTree("main.go", "widget.go", "theme.go")
	nested := tview.NewTreeNode("nested.go").SetColor(colorSuccess.cell)
	nodes[0].AddChild(nested)

	tv := newTreeView()
	tv.SetRoot(root)
	tv.SetCurrentNode(nodes[1])
	tv.SetRect(0, 0, 24, 5)

	// SetRoot 必须把所有节点（含深层子节点）文字背景改为透明，但保留各节点前景色。
	for _, n := range []*tview.TreeNode{nodes[0], nodes[1], nested} {
		_, bg, _ := n.GetTextStyle().Decompose()
		if bg != colorTransparent.cell {
			t.Errorf("node %q bg = %v, want transparent", n.GetText(), bg)
		}
	}

	// Draw 应把选中行整行背景设为 colorSelection，同时保留文字前景色。
	tv.Draw(screen)
	row := tv.row(nodes[1])
	if row < 0 {
		t.Fatalf("row(nodes[1]) = %d, want >= 0", row)
	}
	if bg := cellBG(screen, 20, row); bg != colorSelection.cell {
		t.Errorf("selected row trailing bg = %v, want colorSelection", bg)
	}
	if fg := cellFG(screen, 0, row); fg != colorAccent.cell {
		t.Errorf("selected row text fg = %v, want preserved colorAccent", fg)
	}
}

func TestTreeViewWheelOffscreenAndNoDuplicateChanged(t *testing.T) {
	screen := newTestScreen(t, 24, 6)
	var focus focusTracker

	labels := make([]string, 15)
	for i := range labels {
		labels[i] = fmt.Sprintf("file-%02d.go", i)
	}
	root, nodes := newTestTree(labels...)

	tv := newTreeView()
	changedCalls := 0
	var changedNodes []*tview.TreeNode
	tv.SetChangedFunc(func(node *tview.TreeNode) {
		changedCalls++
		changedNodes = append(changedNodes, node)
	})
	tv.SetRoot(root)
	tv.SetCurrentNode(nodes[0])
	tv.SetRect(0, 0, 24, 4)

	// 首次绘制：SetCurrentNode 触发 1 次 changed。
	tv.Draw(screen)
	if changedCalls != 1 {
		t.Fatalf("initial changedCalls = %d, want 1", changedCalls)
	}

	// 同一帧内连续 6 次向下滚轮：pending 累加，把选中节点滚出视口外。
	for i := 0; i < 6; i++ {
		consumed, _ := sendMouse(tv, tview.MouseScrollDown, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
		if !consumed {
			t.Fatalf("wheel down %d not consumed", i)
		}
	}
	if !tv.HasFocus() {
		t.Error("wheel scroll did not focus treeView")
	}

	// 连续重绘两次（模拟跑马灯/定时刷新）：视口应停留在滚轮位置、不拉回节点 0，且不能重复触发 changed。
	tv.Draw(screen)
	offset1 := tv.GetScrollOffset()
	tv.Draw(screen)
	offset2 := tv.GetScrollOffset()

	if offset1 < 5 || offset2 != offset1 {
		t.Errorf("scroll offsets after wheel = (%d, %d), want >= 5 and stable", offset1, offset2)
	}
	if tv.GetCurrentNode() != nodes[0] {
		t.Errorf("current node changed during offscreen scroll")
	}
	if !tv.offscreen(nodes[0]) {
		t.Error("nodes[0] should be reported offscreen")
	}
	if changedCalls != 1 || len(changedNodes) != 1 || changedNodes[0] != nodes[0] {
		t.Errorf("changed fired spuriously during offscreen Draw: calls=%d nodes=%v", changedCalls, changedNodes)
	}

	// 当选中项仍在视口内时，滚动后的重绘仍需保留整行选中底色。
	tv.SetCurrentNode(nodes[8])
	tv.Draw(screen)
	sendMouse(tv, tview.MouseScrollUp, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
	tv.Draw(screen)
	if tv.offscreen(nodes[8]) {
		t.Fatal("nodes[8] expected to stay visible after 1 scroll up")
	}
	row8 := tv.row(nodes[8]) - tv.GetScrollOffset()
	if bg := cellBG(screen, 20, row8); bg != colorSelection.cell {
		t.Errorf("visible selected row bg after wheel = %v, want colorSelection", bg)
	}
}

func TestTreeViewClickAndPreviousNode(t *testing.T) {
	screen := newTestScreen(t, 24, 6)
	var focus focusTracker

	labels := make([]string, 10)
	for i := range labels {
		labels[i] = fmt.Sprintf("node-%02d", i)
	}
	root, nodes := newTestTree(labels...)
	// 给 nodes[1] 添加一个折叠子节点，验证 row()/offscreen() 跳过折叠子树。
	hiddenChild := tview.NewTreeNode("hidden-child")
	nodes[1].SetExpanded(false).AddChild(hiddenChild)

	tv := newTreeView()
	tv.SetRoot(root)
	tv.SetCurrentNode(nodes[0])
	tv.SetRect(0, 0, 24, 4)
	tv.Draw(screen)

	if tv.row(hiddenChild) != -1 || tv.offscreen(hiddenChild) {
		t.Errorf("collapsed child row=%d offscreen=%v, want -1, false", tv.row(hiddenChild), tv.offscreen(hiddenChild))
	}

	// 向下滚轮 4 行，使 nodes[0] 离开视口、nodes[4] 落在屏幕第 0 行。
	for i := 0; i < 4; i++ {
		sendMouse(tv, tview.MouseScrollDown, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set)
	}
	tv.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 24)); got != "node-04" {
		t.Fatalf("top visible row before click = %q, want node-04", got)
	}

	// MouseLeftDown 必须把焦点交给 *treeView 本身（而非内嵌的 *tview.TreeView），且不提前重置 scrolled。
	focus.set(nil)
	sendMouse(tv, tview.MouseLeftDown, 2, 0, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if focus.current != tv {
		t.Errorf("MouseLeftDown focused %T, want *treeView", focus.current)
	}
	tv.Draw(screen)
	if tv.GetScrollOffset() == 0 {
		t.Fatal("MouseLeftDown snapped viewport back before MouseLeftClick")
	}

	// MouseLeftClick 命中屏幕上看到的第 0 行（node-04），并记录 PreviousNode 为 node-00。
	sendMouse(tv, tview.MouseLeftClick, 2, 0, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if tv.GetCurrentNode() != nodes[4] {
		t.Errorf("clicked node = %q, want node-04", tv.GetCurrentNode().GetText())
	}
	if tv.PreviousNode() != nodes[0] {
		t.Errorf("PreviousNode after click = %v, want nodes[0]", tv.PreviousNode())
	}

	// 再次点击当前节点时，PreviousNode 应等于当前节点，供上层区分“重复点击”。
	sendMouse(tv, tview.MouseLeftClick, 2, 0, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if tv.PreviousNode() != nodes[4] {
		t.Errorf("PreviousNode on re-click = %v, want nodes[4]", tv.PreviousNode())
	}

	// 键盘移动向下时重置 scrolled 并更新 PreviousNode。
	sendKey(tv, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	if tv.PreviousNode() != nodes[4] || tv.GetCurrentNode() != nodes[5] {
		t.Errorf("KeyDown: prev=%v cur=%v, want nodes[4] -> nodes[5]", tv.PreviousNode(), tv.GetCurrentNode())
	}
}
