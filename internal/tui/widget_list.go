package tui

import (
	"sort"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: list view

// listView 把视口偏移和选中项分开，使滚轮只滚动内容。
// tview.List 的 Draw 会强制让选中项保持可见，无法做到这一点。
// 每个 item 可以包含多行，选中、对比高亮和悬停按 item 生效。
type listView struct {
	*tview.Box

	items  [][]string
	total  int   // 所有 item 和间距的总行数
	starts []int // 每个 item 第一行的绝对行号
	gap    int   // 相邻 item 之间的空行数

	hover          int
	hoverEnabled   bool
	offset         int
	marked         int
	current        int
	pendingVisible bool

	selected       func()
	selectedStyle  tcell.Style
	highlight      func(index int)
	highlightStyle tcell.Style
	activated      func()
	marquee        func(item, line int) (marqueeLabel, bool)

	cache cellCache[listCacheKey] // 按行缓存，SetItems 时清空
}

// listCacheKey 标识一次行绘制；style 是绘制前这一行的底色，Print 会沿用已有背景。
type listCacheKey struct {
	item, line, width int
	style             tcell.Style
}

func newListView(selectedStyle, highlightStyle tcell.Style) *listView {
	return &listView{
		Box:            tview.NewBox(),
		hover:          -1,
		hoverEnabled:   true,
		marked:         -1,
		selectedStyle:  selectedStyle,
		highlightStyle: highlightStyle,
	}
}

func (v *listView) Draw(screen tcell.Screen) {
	v.Box.DrawForSubclass(screen, v)

	x, y, width, height := v.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}
	// 布局前调用 SetCurrentItem 时无法滚动，等首次绘制有了尺寸再补上。
	if v.pendingVisible {
		v.ensureVisible()
	} else {
		v.clampOffset()
	}

	first := sort.Search(len(v.items), func(i int) bool {
		return v.starts[i]+len(v.items[i]) > v.offset
	})
	v.cache.next()
	for i := first; i < len(v.items); i++ {
		for j, line := range v.items[i] {
			row := v.starts[i] + j - v.offset
			if row < 0 {
				continue
			}
			if row >= height {
				return
			}

			style := v.selectedStyle
			if i == v.marked && i != v.current {
				style = v.highlightStyle
			}
			if i == v.current || i == v.marked || i == v.hover {
				for bx := 0; bx < width; bx++ {
					screen.SetContent(x+bx, y+row, ' ', nil, style)
				}
			}

			_, _, rowStyle, _ := screen.GetContent(x, y+row)
			key := listCacheKey{item: i, line: j, width: width, style: rowStyle}
			v.cache.draw(screen, key, x, y+row, width, 1, func() listCacheKey {
				tview.Print(screen, line, x, y+row, width, tview.AlignLeft, colorText.cell)
				return key
			})
		}
	}
}

func (v *listView) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return v.Box.WrapInputHandler(func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if len(v.items) == 0 {
			return
		}
		switch event.Key() {
		case tcell.KeyUp:
			v.move(-1)
		case tcell.KeyDown:
			v.move(1)
		case tcell.KeyPgUp:
			v.move(-v.pageItems())
		case tcell.KeyPgDn:
			v.move(v.pageItems())
		case tcell.KeyHome:
			v.SetCurrentItem(0)
		case tcell.KeyEnd:
			v.SetCurrentItem(len(v.items) - 1)
		case tcell.KeyEnter:
			if v.activated != nil {
				v.activated()
			}
		case tcell.KeyRune:
			// 与 tview.TreeView 保持一致：j/k 移动，g/G 跳到首尾。
			switch keyFromEvent(event) {
			case keymap.listDown:
				v.move(1)
			case keymap.listUp:
				v.move(-1)
			case keymap.listFirst:
				v.SetCurrentItem(0)
			case keymap.listLast:
				v.SetCurrentItem(len(v.items) - 1)
			}
		}
	})
}

func (v *listView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return v.Box.WrapMouseHandler(func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		if v.hoverEnabled && action == tview.MouseMove && v.hoverAt(event.Position()) {
			return true, nil
		}
		if !v.InRect(event.Position()) {
			return false, nil
		}
		switch action {
		case tview.MouseLeftDown:
			if !v.HasFocus() {
				setFocus(v)
			}
			consumed = true
		case tview.MouseLeftClick:
			if !v.HasFocus() {
				setFocus(v)
			}
			x, y, width, height := v.GetInnerRect()
			mx, my := event.Position()
			if mx >= x && mx < x+width && my >= y && my < y+height {
				if index := v.itemAtLine(v.offset + my - y); index >= 0 {
					// Ctrl+点击只设置对比基准，不移动当前选中项。
					if event.Modifiers()&tcell.ModCtrl != 0 {
						if v.highlight != nil {
							v.highlight(index)
						}
					} else {
						v.SetCurrentItem(index)
					}
				}
			}
			consumed = true
		case tview.MouseScrollUp:
			if !v.HasFocus() {
				setFocus(v)
			}
			v.hover = -1
			v.offset--
			v.clampOffset()
			consumed = true
		case tview.MouseScrollDown:
			if !v.HasFocus() {
				setFocus(v)
			}
			v.hover = -1
			v.offset++
			v.clampOffset()
			consumed = true
		}
		return
	})
}

// SetItems 替换全部 item，并重新计算每个 item 的起始行号。
func (v *listView) SetItems(items [][]string) {
	v.items = items
	v.cache.reset()
	v.starts = make([]int, len(items))
	v.total = 0
	for i, item := range items {
		v.starts[i] = v.total
		v.total += len(item)
		if i < len(items)-1 {
			v.total += v.gap
		}
	}

	v.current = min(max(v.current, 0), max(0, len(items)-1))
	if v.marked >= len(items) {
		v.marked = -1
	}
	v.hover = -1
	v.clampOffset()
}

// SetLines 是单行 item 的快捷方式，供 commit 列表使用。
func (v *listView) SetLines(lines []string) {
	items := make([][]string, len(lines))
	for i, line := range lines {
		items[i] = []string{line}
	}
	v.SetItems(items)
}

// SetItemLine 更新单个 item 的指定行文本并重置行缓存。
func (v *listView) SetItemLine(item, line int, text string) {
	if item < 0 || item >= len(v.items) || line < 0 || line >= len(v.items[item]) {
		return
	}
	if v.items[item][line] == text {
		return
	}
	v.items[item][line] = text
	v.cache.reset()
}

// SetGap 设置相邻 item 之间的空行数；已有 item 会按新间距重新布局。
func (v *listView) SetGap(gap int) {
	if v.gap == gap {
		return
	}
	v.gap = gap
	v.SetItems(v.items)
}

// SetHoverEnabled 控制鼠标悬停是否高亮 item。
func (v *listView) SetHoverEnabled(enabled bool) {
	v.hoverEnabled = enabled
	if !enabled {
		v.hover = -1
	}
}

// SetMarkedItem 标记对比基准所在 item；index 越界时清除标记。
func (v *listView) SetMarkedItem(index int) {
	if index < 0 || index >= len(v.items) {
		v.marked = -1
		return
	}
	v.marked = index
}

func (v *listView) SetCurrentItem(index int) {
	if len(v.items) == 0 {
		return
	}
	v.current = min(max(index, 0), len(v.items)-1)
	v.ensureVisible()
	if v.selected != nil {
		v.selected()
	}
}

func (v *listView) SetSelectedFunc(handler func()) {
	v.selected = handler
}

func (v *listView) SetHighlightFunc(handler func(index int)) {
	v.highlight = handler
}

func (v *listView) SetActivatedFunc(handler func()) {
	v.activated = handler
}

// SetMarqueeFunc 设置某一行对应的跑马灯文本；未设置或返回 ok=false 的行不触发跑马灯。
func (v *listView) SetMarqueeFunc(handler func(item, line int) (marqueeLabel, bool)) {
	v.marquee = handler
}

func (v *listView) CurrentItem() int {
	return v.current
}

func (v *listView) ensureVisible() {
	_, _, _, height := v.GetInnerRect()
	if height <= 0 {
		v.pendingVisible = true
		return
	}
	v.pendingVisible = false
	if v.current < 0 || v.current >= len(v.items) {
		return
	}
	start := v.starts[v.current]
	end := start + len(v.items[v.current]) - 1
	if start < v.offset {
		v.offset = start
	} else if end >= v.offset+height {
		v.offset = end - height + 1
	}
	v.clampOffset()
}

func (v *listView) clampOffset() {
	_, _, _, height := v.GetInnerRect()
	if height <= 0 {
		return
	}
	v.offset = min(max(v.offset, 0), max(0, v.total-height))
}

// pageItems 返回当前视口大致能容纳的 item 数量，用于 PgUp/PgDn。
func (v *listView) pageItems() int {
	_, _, _, height := v.GetInnerRect()
	if height <= 0 {
		return 1
	}
	lines, count := 0, 0
	for i := v.current; i < len(v.items); i++ {
		lines += len(v.items[i])
		if lines > height {
			break
		}
		count++
		if i < len(v.items)-1 {
			lines += v.gap
		}
	}
	return max(1, count)
}

// itemAtLine 返回绝对行号 line 所属的 item；落在空白处时返回 -1。
func (v *listView) itemAtLine(line int) int {
	if line < 0 || line >= v.total {
		return -1
	}
	index := sort.Search(len(v.starts), func(i int) bool {
		return v.starts[i] > line
	}) - 1
	if index >= 0 && line < v.starts[index]+len(v.items[index]) {
		return index
	}
	return -1
}

// lineAt 返回屏幕坐标对应的 item 索引和 item 内行号；不在内容区或落在空白行上时返回 (-1, -1)。
func (v *listView) lineAt(posX, posY int) (int, int) {
	if !v.InInnerRect(posX, posY) {
		return -1, -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	absLine := v.offset + posY - innerY
	item := v.itemAtLine(absLine)
	if item < 0 {
		return -1, -1
	}
	return item, absLine - v.starts[item]
}

// hoverAt 按鼠标位置更新悬停 item；返回是否发生变化。
func (v *listView) hoverAt(posX, posY int) bool {
	index := -1
	if v.InInnerRect(posX, posY) {
		_, innerY, _, _ := v.GetInnerRect()
		index = v.itemAtLine(v.offset + posY - innerY)
	}
	if index == v.hover {
		return false
	}
	v.hover = index
	return true
}

func (v *listView) move(delta int) {
	index := v.current + delta
	if delta == 1 && index >= len(v.items) {
		index = 0
	} else if delta == -1 && index < 0 {
		index = len(v.items) - 1
	}
	v.SetCurrentItem(index)
}

// MARK: tree view

// treeView 在 tview.TreeView 选中行上补整行底色。
// tview 只把 selectedTextStyle 应用到节点文字本身，行尾仍是普通背景；
// 这里在绘制之后逐格重写整行，只替换背景色，保留每段文字自己的前景色。
//
// 它同时接管纵向滚轮，并让滚轮滚动后的视口不被重绘拉回选中项。
// tview.TreeView 每次 Draw 都会把选中节点移进视口，跑马灯等重绘会把滚轮滚动的位置抹掉；
// 选中项在视口外时跳过这一步，滚动位置才能留住。
// 依赖 tview v0.42 的内部行为：SetCurrentNode 不触发 process，
// 且没有选中项时 process 不改 offsetY、Move 只滚动视口；升级 tview 时需要复查这几点。
type treeView struct {
	*tview.TreeView

	scrolled bool            // 滚轮滚动过，选中项可以留在视口外
	pending  int             // 滚轮累计、尚未在绘制中生效的滚动行数
	changed  *tview.TreeNode // 上次通知 changed 回调的节点
	previous *tview.TreeNode // 本次按键或点击开始前的当前节点
	marquee  func(node *tview.TreeNode) (marqueeLabel, bool)
}

func newTreeView() *treeView {
	return &treeView{TreeView: tview.NewTreeView().
		SetTopLevel(1).
		SetGraphics(false)}
}

// SetRoot 在设置根节点前把每个节点的文字背景改为透明，避免 tview.NewTreeNode 默认的
// PrimitiveBackgroundColor 在面板聚焦切换底色时压住面板背景。
func (v *treeView) SetRoot(root *tview.TreeNode) *treeView {
	if root != nil {
		root.Walk(func(node, _ *tview.TreeNode) bool {
			node.SetTextStyle(node.GetTextStyle().Background(colorTransparent.cell))
			return true
		})
	}
	v.TreeView.SetRoot(root)
	return v
}

// SetCurrentNode 让显式选中的节点在下一次绘制时进入视口。
func (v *treeView) SetCurrentNode(node *tview.TreeNode) *treeView {
	v.scrolled = false
	v.pending = 0
	v.TreeView.SetCurrentNode(node)
	return v
}

// SetChangedFunc 过滤掉同一节点的重复回调：Draw 临时拿掉选中项时，
// TreeView 会把上次选中项记成 nil，放回后对同一个节点再触发一次 changed。
func (v *treeView) SetChangedFunc(handler func(node *tview.TreeNode)) *treeView {
	v.TreeView.SetChangedFunc(func(node *tview.TreeNode) {
		if node == v.changed {
			return
		}
		v.changed = node
		handler(node)
	})
	return v
}

// SetMarqueeFunc 设置节点对应的跑马灯文本；未设置或返回 ok=false 的节点不触发跑马灯。
func (v *treeView) SetMarqueeFunc(handler func(node *tview.TreeNode) (marqueeLabel, bool)) *treeView {
	v.marquee = handler
	return v
}

// PreviousNode 返回本次按键或点击开始前的当前节点，
// 供 selected 回调区分“移动到节点”和“再次选中当前节点”。
func (v *treeView) PreviousNode() *tview.TreeNode {
	return v.previous
}

func (v *treeView) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	inner := v.TreeView.InputHandler()
	return func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
		v.previous = v.TreeView.GetCurrentNode()
		// 按键移动选中项后照常把它拉进视口。
		v.scrolled = false
		v.pending = 0
		inner(event, setFocus)
	}
}

// MouseHandler 纵向滚轮自己累计滚动行数：整屏绘制被节流到一帧一次（见 tuiScreen），
// 快速滚动时同一帧会连续处理多个滚轮事件，而 TreeView 只记下最后一次的方向、
// 到 Draw 才滚动一行，多出的滚轮事件都被丢掉。
// MouseLeftDown 也不交给 TreeView：它会把焦点交给内嵌的 *tview.TreeView 而不是 treeView 自己。
// 滚动状态留到 MouseLeftClick 才清除，按下后的重绘不会把视口外的选中项拉回来，
// 点击才能按屏幕上看到的行命中。
func (v *treeView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
	inner := v.TreeView.MouseHandler()
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
		if v.InRect(event.Position()) {
			switch action {
			case tview.MouseScrollUp, tview.MouseScrollDown:
				if !v.HasFocus() {
					setFocus(v)
				}
				v.scrolled = true
				if action == tview.MouseScrollUp {
					v.pending--
				} else {
					v.pending++
				}
				return true, nil
			case tview.MouseLeftDown:
				if !v.HasFocus() {
					setFocus(v)
				}
				return true, nil
			case tview.MouseLeftClick:
				v.scrolled = false
				v.pending = 0
				v.previous = v.TreeView.GetCurrentNode()
			}
		}
		return inner(action, event, setFocus)
	}
}

func (v *treeView) Draw(screen tcell.Screen) {
	node := v.TreeView.GetCurrentNode()
	if v.pending != 0 || (v.scrolled && v.offscreen(node)) {
		// 绘制期间拿掉选中项，TreeView 就不会去改 offsetY，Move 也只滚动视口。
		v.TreeView.SetCurrentNode(nil)
		v.TreeView.Move(v.pending)
		v.pending = 0
		v.TreeView.Draw(screen)
		v.TreeView.SetCurrentNode(node)
		if node == nil || v.offscreen(node) {
			return
		}
		// 滚动后选中项仍在视口内，带上它再画一遍，选中样式才完整。
	}
	v.TreeView.Draw(screen)

	node = v.TreeView.GetCurrentNode()
	if node == nil {
		return
	}
	row := v.row(node) - v.TreeView.GetScrollOffset()
	x, y, width, height := v.TreeView.GetInnerRect()
	if row < 0 || row >= height {
		return
	}
	for column := x; column < x+width; column++ {
		mainc, combc, style, _ := screen.GetContent(column, y+row)
		screen.SetContent(column, y+row, mainc, combc, style.Background(colorSelection.cell))
	}
}

// row 返回节点的可见行号；root 本身不显示，从它的子节点按层级 1 开始计数，找不到返回 -1。
func (v *treeView) row(node *tview.TreeNode) int {
	root := v.TreeView.GetRoot()
	if root == nil || node == nil {
		return -1
	}
	row := -1
	var walk func(n *tview.TreeNode) bool
	walk = func(n *tview.TreeNode) bool {
		row++
		if n == node {
			return false
		}
		if !n.IsExpanded() {
			return true
		}
		for _, child := range n.GetChildren() {
			if !walk(child) {
				return false
			}
		}
		return true
	}
	for _, n := range root.GetChildren() {
		if !walk(n) {
			return row
		}
	}
	return -1
}

// offscreen 返回节点在树里但不在视口内。
// 节点被折叠隐藏时返回 false，让 TreeView 按原有行为回退到第一个可见项。
func (v *treeView) offscreen(node *tview.TreeNode) bool {
	row := v.row(node)
	if row < 0 {
		return false
	}
	_, _, _, height := v.GetInnerRect()
	offset := v.GetScrollOffset()
	return row < offset || row >= offset+height
}
