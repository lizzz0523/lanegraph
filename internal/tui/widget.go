package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: cell cache

// screenCell 是从屏幕上读回的一个格子，用来原样画回去。
type screenCell struct {
	mainc rune
	combc []rune
	style tcell.Style
}

// cellCache 记住一块区域画出来的格子，key 相同时直接画回，省掉 tview 每帧重新解析颜色标签。
// key 必须覆盖影响绘制结果的全部因素，包括绘制前区域里已有的底色：tview.Print 会沿用已有背景。
// 每帧绘制前调用 next，上一帧没用到的条目随之丢弃；内容变化时调用 reset。
type cellCache[K comparable] struct {
	prev, curr map[K][]screenCell
}

func (c *cellCache[K]) next() {
	c.prev, c.curr = c.curr, make(map[K][]screenCell, len(c.curr))
}

func (c *cellCache[K]) reset() {
	c.prev, c.curr = nil, nil
}

// draw 在给定区域内绘制：命中时画回缓存的格子，否则调用 render 绘制并读回结果。
// render 返回实际存放的 key：绘制过程可能修正状态（例如越界的滚动位置），按修正后的状态存放。
func (c *cellCache[K]) draw(screen tcell.Screen, key K, x, y, width, height int, render func() K) {
	cells, ok := c.curr[key]
	if !ok {
		cells, ok = c.prev[key]
	}
	if ok {
		for i, cell := range cells {
			screen.SetContent(x+i%width, y+i/width, cell.mainc, cell.combc, cell.style)
		}
	} else {
		key = render()
		cells = make([]screenCell, 0, width*height)
		for cy := y; cy < y+height; cy++ {
			for cx := x; cx < x+width; cx++ {
				mainc, combc, style, _ := screen.GetContent(cx, cy)
				cells = append(cells, screenCell{mainc: mainc, combc: combc, style: style})
			}
		}
	}
	if c.curr == nil {
		c.curr = make(map[K][]screenCell)
	}
	c.curr[key] = cells
}

// MARK: panel view

// panelContent 是内嵌 *tview.Box、支持切换背景色的面板内容控件。
type panelContent interface {
	tview.Primitive
	SetBackgroundColor(tcell.Color) *tview.Box
}

// panelView 给任意内容控件包一层统一的内边距、标题、焦点高亮、聚焦底色和右侧 badge。
// 标题、badge 颜色和底色在绘制时按 content 的焦点状态决定，不需要维护焦点回调或初始状态。
type panelView struct {
	*tview.Box

	content              panelContent
	title                *tview.TextView
	titleColor           tcell.Color
	focusColor           tcell.Color
	backgroundColor      tcell.Color
	focusBackgroundColor tcell.Color
	focusable            bool
	badge                func() string
}

func newPanelView() *panelView {
	box := tview.NewBox().
		SetBackgroundColor(colorPanel.cell).
		SetBorderPadding(1, 1, 1, 1)
	title := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetScrollable(false)
	title.SetBackgroundColor(colorPanel.cell)
	return &panelView{
		Box:                  box,
		title:                title,
		titleColor:           colorMuted.cell,
		focusColor:           colorAccent.cell,
		backgroundColor:      colorPanel.cell,
		focusBackgroundColor: colorPanelFocus.cell,
		focusable:            true,
	}
}

// SetContent 设置面板内部展示的内容控件。
func (p *panelView) SetContent(content panelContent) *panelView {
	p.content = content
	if content != nil {
		content.SetBackgroundColor(p.GetBackgroundColor())
	}
	p.layout()
	return p
}

// SetTitle 设置面板首行标题；非空时标题占第一行，并与内容之间留一行空行。
func (p *panelView) SetTitle(title string) *panelView {
	p.title.SetText(title)
	p.layout()
	return p
}

// GetTitle 返回当前标题。
func (p *panelView) GetTitle() string {
	return p.title.GetText(false)
}

// SetBackgroundColor 设置面板常态底色，并同步到内边距、标题和内容控件。
func (p *panelView) SetBackgroundColor(color tcell.Color) *panelView {
	p.backgroundColor = color
	p.focusBackgroundColor = color
	p.applyBackground(color)
	return p
}

// SetFocusBackgroundColor 设置内容控件获得焦点时的面板底色。
func (p *panelView) SetFocusBackgroundColor(color tcell.Color) *panelView {
	p.focusBackgroundColor = color
	return p
}

// SetPadding 设置下、左、右内边距；顶部内边距固定为 1（用于放置 badge）。
func (p *panelView) SetPadding(bottom, left, right int) *panelView {
	p.Box.SetBorderPadding(1, bottom, left, right)
	p.layout()
	return p
}

// SetFocusable 控制标题和 badge 是否跟随内容控件的焦点状态高亮，以及点击内边距是否聚焦内容。
func (p *panelView) SetFocusable(focusable bool) *panelView {
	p.focusable = focusable
	return p
}

// SetBadgeFunc 设置面板右侧的加粗 badge；有标题时画在标题行右侧，无标题时画在顶部内边距右侧，返回空串时不绘制。
func (p *panelView) SetBadgeFunc(handler func() string) *panelView {
	p.badge = handler
	return p
}

func (p *panelView) SetRect(x, y, width, height int) {
	p.Box.SetRect(x, y, width, height)
	p.layout()
}

func (p *panelView) Draw(screen tcell.Screen) {
	x, y, width, height := p.GetRect()
	if width <= 0 || height <= 0 {
		return
	}

	focused := p.focusable && p.content != nil && p.content.HasFocus()
	color := p.titleColor
	bgColor := p.backgroundColor
	if focused {
		color = p.focusColor
		bgColor = p.focusBackgroundColor
	}
	if p.GetBackgroundColor() != bgColor {
		p.applyBackground(bgColor)
	}
	p.Box.DrawForSubclass(screen, p)

	badge := ""
	if p.badge != nil {
		badge = p.badge()
	}

	p.layout()
	if p.GetTitle() != "" {
		if tx, ty, tw, th := p.title.GetRect(); tw > 0 && th > 0 {
			if badge != "" {
				tw -= p.drawBadge(screen, tx, ty, tw, badge, color)
			}
			if tw > 0 {
				p.title.SetRect(tx, ty, tw, th)
				p.title.SetTextStyle(tcell.StyleDefault.
					Foreground(color).
					Background(bgColor).
					Bold(true))
				p.title.Draw(screen)
			}
		}
	} else if badge != "" {
		p.drawBadge(screen, x+1, y, width-2, badge, color)
	}
	if p.content != nil {
		if _, _, cw, ch := p.content.GetRect(); cw > 0 && ch > 0 {
			p.content.Draw(screen)
		}
	}
}

func (p *panelView) Focus(delegate func(p tview.Primitive)) {
	if p.content != nil {
		delegate(p.content)
		return
	}
	p.Box.Focus(delegate)
}

func (p *panelView) HasFocus() bool {
	if p.content != nil && p.content.HasFocus() {
		return true
	}
	return p.Box.HasFocus()
}

func (p *panelView) Blur() {
	if p.content != nil {
		p.content.Blur()
	}
	p.Box.Blur()
}

func (p *panelView) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	if p.content != nil {
		return p.content.InputHandler()
	}
	return p.Box.InputHandler()
}

func (p *panelView) PasteHandler() func(pastedText string, setFocus func(p tview.Primitive)) {
	if p.content != nil {
		return p.content.PasteHandler()
	}
	return p.Box.PasteHandler()
}

func (p *panelView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		// 不提前用 InRect 拦截，确保鼠标移出内容区时子控件仍能收到 MouseMove 以清除悬停。
		if p.content != nil {
			if handler := p.content.MouseHandler(); handler != nil {
				consumed, capture = handler(action, event, setFocus)
				if consumed || capture != nil {
					return consumed, capture
				}
			}
		}
		if p.focusable && p.content != nil && action == tview.MouseLeftDown && p.InRect(event.Position()) {
			setFocus(p.content)
			return true, nil
		}
		return false, nil
	}
}

// drawBadge 在指定区域的右侧画加粗的 badge，返回占用的列宽（含左侧 1 格间距）；空间不足时不画并返回 0。
func (p *panelView) drawBadge(screen tcell.Screen, x, y, width int, badge string, color tcell.Color) int {
	runes := []rune(badge)
	if width < len(runes) {
		return 0
	}

	style := tcell.StyleDefault.
		Foreground(color).
		Background(p.GetBackgroundColor()).
		Bold(true)
	start := x + width - len(runes)
	for i, r := range runes {
		screen.SetContent(start+i, y, r, nil, style)
	}
	return len(runes) + 1
}

func (p *panelView) applyBackground(color tcell.Color) {
	p.Box.SetBackgroundColor(color)
	p.title.SetBackgroundColor(color)
	if p.content != nil {
		p.content.SetBackgroundColor(color)
	}
}

func (p *panelView) layout() {
	ix, iy, iw, ih := p.GetInnerRect()
	w := max(iw, 0)
	if p.GetTitle() != "" {
		th := min(max(ih, 0), 1)
		p.title.SetRect(ix, iy, w, th)
		iy += 2
		ih -= 2
	} else {
		p.title.SetRect(ix, iy, 0, 0)
	}
	if p.content != nil {
		p.content.SetRect(ix, iy, w, max(ih, 0))
	}
}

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
			switch event.Rune() {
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

// MARK: text view

// textView 修正 tview.TextView 的纵向滚轮处理。
type textView struct {
	*tview.TextView
}

func newTextView() *textView {
	return &textView{TextView: tview.NewTextView()}
}

// MouseHandler 纵向滚轮自己移动位置：整屏绘制被节流到一帧一次（见 tuiScreen），
// 快速滚动时同一帧会连续处理多个滚轮事件，而 TextView 的行索引要到 Draw 才解析，
// 它的滚轮处理会把索引落后误判成已到末尾并打开 trackEnd，下一帧直接跳到文件末尾。
func (v *textView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	next := v.TextView.MouseHandler()
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		switch action {
		case tview.MouseScrollUp, tview.MouseScrollDown:
			if v.InRect(event.Position()) {
				// 滚轮在这里被提前消费，Box 的 mouseCapture 不会执行，焦点只能自己补。
				if !v.HasFocus() {
					setFocus(v)
				}
				row, column := v.GetScrollOffset()
				if action == tview.MouseScrollUp {
					row--
				} else {
					row++
				}
				v.ScrollTo(row, column)
				return true, nil
			}
		}
		return next(action, event, setFocus)
	}
}

// MARK: text area

// textArea 重写 SetBackgroundColor，切换底色时同步文本和占位符背景。
type textArea struct {
	*tview.TextArea
}

func newTextArea() *textArea {
	return &textArea{TextArea: tview.NewTextArea()}
}

func (a *textArea) SetBackgroundColor(color tcell.Color) *tview.Box {
	a.TextArea.SetBackgroundColor(color)
	a.SetTextStyle(a.GetTextStyle().Background(color))
	a.SetPlaceholderStyle(a.GetPlaceholderStyle().Background(color))
	return a.Box
}

// MARK: diff view

// diffView 在 TextView 之上增加鼠标悬停和拖拽选择时的整行高亮。
// hover 是逻辑行号，-1 表示当前没有高亮；anchor 为 -1 表示没有选择。
type diffView struct {
	*textView

	hover        int
	hoverEnabled bool

	anchor   int  // 选择起点
	cursor   int  // 选择终点
	dragging bool // 是否正在按住左键拖拽

	diff   core.Diff
	hunkAt []int // 行号 -> diff.Blocks 下标，-1 表示不属于任何 hunk

	reference any // 调用方挂载的任意数据，控件本身不解释含义

	cache cellCache[diffCacheKey] // 内容区缓存，SetText 时清空
}

// diffCacheKey 标识一次内容区绘制；背景随面板聚焦切换，因此也纳入 key。
type diffCacheKey struct {
	top, left           int
	x, y, width, height int
	backgroundColor     tcell.Color
}

// hunkJumpPadding 是跳转后第一个改动行距离视口顶部的行数。
// 默认 3 行上下文时，改动行上方正好是 3 行 hunk 标题（上下分隔线和 @@ 行）
// 加 3 行上下文，hunk 标题的上分隔线因此停在视口第一行。
const hunkJumpPadding = 6

func newDiffView() *diffView {
	text := newTextView()
	text.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false)
	return &diffView{
		textView:     text,
		hover:        -1,
		hoverEnabled: true,
		anchor:       -1,
		cursor:       -1,
	}
}

// Draw 在 TextView 画完文本后叠加悬停和选中行的背景，保留每行原有的前景色和属性。
// 命中缓存时先走 DrawForSubclass 触发外部 DrawFunc（同步宽度），内容区直接从缓存画回。
// 高亮必须在 cache.draw 之后叠加：缓存只存 TextView 的原始输出，key 里因此不含 hover 和 selection。
func (v *diffView) Draw(screen tcell.Screen) {
	v.TextView.DrawForSubclass(screen, v.TextView)

	v.cache.next()

	top, left := v.GetScrollOffset()
	x, y, width, height := v.GetInnerRect()
	key := diffCacheKey{top: top, left: left, x: x, y: y, width: width, height: height, backgroundColor: v.GetBackgroundColor()}
	v.cache.draw(screen, key, x, y, width, height, func() diffCacheKey {
		v.TextView.Draw(screen)
		key.top, key.left = v.GetScrollOffset()
		return key
	})

	selectionStart, selectionEnd := v.selectionRange()
	if selectionStart < 0 && v.hover < 0 {
		return
	}
	for row := y; row < y+height; row++ {
		line := key.top + row - y
		selected := selectionStart >= 0 && line >= selectionStart && line <= selectionEnd && !v.isHunkHeader(line)
		if !selected && line != v.hover {
			continue
		}
		for column := x; column < x+width; column++ {
			mainc, combc, style, _ := screen.GetContent(column, row)
			screen.SetContent(column, row, mainc, combc, style.Background(colorSelection.cell))
		}
	}
}

// MouseHandler 处理悬停、按下选中、拖拽扩展和抬起结束。
// 只有行号或选择范围变化时消费事件，让 tview 重绘一次。
func (v *diffView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	next := v.textView.MouseHandler()
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		switch action {
		case tview.MouseLeftDown:
			posX, posY := event.Position()
			if v.InInnerRect(posX, posY) {
				setFocus(v)
				if v.selectAt(posX, posY) {
					return true, v
				}
				return true, nil
			}
		case tview.MouseMove:
			posX, posY := event.Position()
			if v.dragging {
				if event.Buttons()&tcell.ButtonPrimary == 0 {
					v.dragging = false
				} else {
					changed := false
					if line := v.dragLineAt(posY); line >= 0 && line != v.cursor {
						v.cursor = line
						changed = true
					}
					if v.hoverEnabled && v.hoverAt(posX, posY) {
						changed = true
					}
					// 拖拽期间持续捕获鼠标，指针移出面板后仍能扩展选择和收到抬起事件。
					return changed, v
				}
			}
			if v.hoverEnabled && v.hoverAt(posX, posY) {
				return true, nil
			}
		case tview.MouseLeftUp:
			if v.dragging {
				v.dragging = false
				_, posY := event.Position()
				if line := v.dragLineAt(posY); line >= 0 && line != v.cursor {
					v.cursor = line
					return true, nil
				}
			}
		case tview.MouseScrollUp, tview.MouseScrollDown, tview.MouseScrollLeft, tview.MouseScrollRight:
			v.hover = -1
		}
		return next(action, event, setFocus)
	}
}

// SetHoverEnabled 控制鼠标悬停是否高亮整行。
func (v *diffView) SetHoverEnabled(enabled bool) {
	v.hoverEnabled = enabled
	if !enabled {
		v.hover = -1
	}
}

// SetText 更新纯文本内容；错误提示、占位文案等非 diff 文本使用它。
// 旧的结构、高亮和选择不能沿用到新内容。
func (v *diffView) SetText(text string) *diffView {
	v.TextView.SetText(text)
	v.diff = core.Diff{}
	v.hunkAt = nil
	v.cache.reset()
	v.resetInteraction()
	return v
}

// SetDiff 更新结构化 diff；diff.Text 必须是已经转成 tview 文本的内容。
// 文本没有变化时保留滚动、悬停和选区：notify 定时刷新会重复请求同一个文件，
// 内容没变时不应把用户跳转或拖选的位置清掉。
func (v *diffView) SetDiff(diff core.Diff) *diffView {
	if v.diff.Text != "" && v.diff.Text == diff.Text {
		// 内容一致，只需刷新结构；缓存、悬停和选区都仍然有效。
		v.diff = diff
		v.buildHunks()
		return v
	}
	v.TextView.SetText(diff.Text)
	v.diff = diff
	v.cache.reset()
	v.resetInteraction()
	v.buildHunks()
	return v
}

// SetReference 挂载调用方的数据；用法与 tview.TreeNode.SetReference 一致。
func (v *diffView) SetReference(reference any) {
	v.reference = reference
}

// GetReference 返回 SetReference 挂载的数据。
func (v *diffView) GetReference() any {
	return v.reference
}

// SelectedText 返回选中行整理后的新旧两段文本；没有选择或选区里没有 diff 内容时为空串。
func (v *diffView) SelectedText() string {
	start, end := v.selectionRange()
	if start < 0 {
		return ""
	}
	return v.diff.TextForRows(start, end)
}

// SelectedLines 返回选中范围内的改动行；没有选择或只选中上下文时为空。
func (v *diffView) SelectedLines() []core.LineRef {
	start, end := v.selectionRange()
	if start < 0 {
		return nil
	}
	return v.diff.LinesForRows(start, end)
}

// resetInteraction 清除悬停和选区。
func (v *diffView) resetInteraction() {
	v.hover = -1
	v.clearSelection()
}

// buildHunks 根据 diff.Blocks 标记每一行所属的 hunk。
func (v *diffView) buildHunks() {
	v.hunkAt = make([]int, len(v.diff.Rows))
	for line := range v.hunkAt {
		v.hunkAt[line] = -1
	}
	for index, block := range v.diff.Blocks {
		start := max(block.HeaderStart, 0)
		end := min(block.ContentEnd, len(v.hunkAt))
		for line := start; line < end; line++ {
			v.hunkAt[line] = index
		}
	}
}

// selectAt 处理左键按下：内容行开始拖拽，标题块切换整块选中，其它区域清除选择。
// 返回 true 表示开始拖拽，需要捕获后续鼠标事件。
func (v *diffView) selectAt(posX, posY int) bool {
	line := v.lineAt(posX, posY)
	if line < 0 {
		v.clearSelection()
		return false
	}
	hunk := v.hunkAtLine(line)
	switch {
	case hunk == nil:
		v.clearSelection()
		return false
	case line >= hunk.HeaderStart && line < hunk.HeaderEnd:
		v.toggleHunk(hunk)
		return false
	case line >= hunk.ContentStart && line < hunk.ContentEnd:
		v.anchor = line
		v.cursor = line
		v.dragging = true
		v.hover = line
		return true
	default:
		v.clearSelection()
		return false
	}
}

// hoverAt 按鼠标位置更新悬停行；hunk 标题块和分隔线不参与悬停。返回是否发生变化。
func (v *diffView) hoverAt(posX, posY int) bool {
	line := v.lineAt(posX, posY)
	if v.isHunkHeader(line) {
		line = -1
	}
	if line == v.hover {
		return false
	}
	v.hover = line
	return true
}

// lineAt 返回鼠标位置对应的逻辑行号；不在内容区或行号越界时返回 -1。
func (v *diffView) lineAt(posX, posY int) int {
	if !v.InInnerRect(posX, posY) {
		return -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	offset, _ := v.GetScrollOffset()
	line := offset + posY - innerY
	if line < 0 || line >= len(v.hunkAt) {
		return -1
	}
	return line
}

// dragLineAt 返回拖拽时鼠标位置对应的逻辑行号，拖出内容区时截断到首行或末行。
func (v *diffView) dragLineAt(posY int) int {
	if len(v.hunkAt) == 0 {
		return -1
	}
	_, innerY, _, _ := v.GetInnerRect()
	offset, _ := v.GetScrollOffset()
	line := offset + posY - innerY
	return min(max(line, 0), len(v.hunkAt)-1)
}

// hunkIndexAtLine 返回行号所属 hunk 的下标；越界或不属于任何 hunk 时返回 -1。
func (v *diffView) hunkIndexAtLine(line int) int {
	if line < 0 || line >= len(v.hunkAt) {
		return -1
	}
	return v.hunkAt[line]
}

// hunkAtLine 返回行号所属的 hunk；不属于任何 hunk 时返回 nil。
func (v *diffView) hunkAtLine(line int) *core.Block {
	index := v.hunkIndexAtLine(line)
	if index < 0 {
		return nil
	}
	return &v.diff.Blocks[index]
}

// isHunkHeader 判断行号是否落在 hunk 标题块（上下分隔线和 @@ 标题）内。
func (v *diffView) isHunkHeader(line int) bool {
	hunk := v.hunkAtLine(line)
	return hunk != nil && line >= hunk.HeaderStart && line < hunk.HeaderEnd
}

// jumpChange 跳到相对当前行所在改动块的下（delta=1）或上（delta=-1）一个改动块，
// 选中它的首个改动行并放在视口顶部下方 hunkJumpPadding 行处；没有可跳的改动时不动。
func (v *diffView) jumpChange(delta int) {
	starts := v.changeStartLines()
	if len(starts) == 0 {
		return
	}
	line := v.currentLine()
	index := -1
	for i, start := range starts {
		if start > line {
			break
		}
		index = i
	}
	target := index + delta
	if target < 0 || target >= len(starts) {
		return
	}
	targetLine := starts[target]
	// 跳转后旧位置不再可见，清掉悬停并把目标改动块的首行设为单行选区：
	// 下一次跳转从这一行继续，空格 / d / y 也直接作用在它上面。
	v.hover = -1
	v.anchor = targetLine
	v.cursor = targetLine
	v.dragging = false
	v.ScrollTo(max(targetLine-hunkJumpPadding, 0), 0)
}

// currentLine 返回跳转定位用的当前行：优先鼠标悬停行，其次选区终点，
// 最后回退到视口顶部行。
func (v *diffView) currentLine() int {
	if v.hover >= 0 {
		return v.hover
	}
	if start, end := v.selectionRange(); start >= 0 {
		return end
	}
	line, _ := v.GetScrollOffset()
	// TextView 首次绘制前 lineOffset 是 -1，这里按顶部处理。
	return max(line, 0)
}

// changeStartLines 返回每个改动块首个改动行的行号。
// 改动块是连续的改动行，被上下文行隔开就算新的一块。
func (v *diffView) changeStartLines() []int {
	var starts []int
	previous := false
	for line, row := range v.diff.Rows {
		if row.WrapOf != -1 {
			continue
		}
		change := (row.HasOld || row.HasNew) && !(row.HasOld && row.HasNew && row.Old == row.New)
		if change && !previous {
			starts = append(starts, line)
		}
		previous = change
	}
	return starts
}

// toggleHunk 点击标题块时整块选中 hunk：已经正好选中该 hunk 时清除，否则改为选中全部内容行。
func (v *diffView) toggleHunk(hunk *core.Block) {
	if hunk.ContentStart >= hunk.ContentEnd {
		v.clearSelection()
		return
	}
	selectionStart, selectionEnd := v.selectionRange()
	if selectionStart == hunk.ContentStart && selectionEnd == hunk.ContentEnd-1 {
		v.clearSelection()
		return
	}
	v.anchor = hunk.ContentStart
	v.cursor = hunk.ContentEnd - 1
	v.dragging = false
}

// clearSelection 清除当前选择。
func (v *diffView) clearSelection() {
	v.anchor = -1
	v.cursor = -1
	v.dragging = false
}

// selectionRange 返回当前选择的逻辑行范围，两端都包含；没有选择时返回 -1, -1。
func (v *diffView) selectionRange() (int, int) {
	if v.anchor < 0 || v.cursor < 0 {
		return -1, -1
	}
	if v.anchor <= v.cursor {
		return v.anchor, v.cursor
	}
	return v.cursor, v.anchor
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

// MARK: backdrop view

// backdropView 垫在弹窗下方：把背后主界面的颜色压成统一暗灰，并吞掉非移动的鼠标事件，
// 防止点击或滚轮穿透到下面的主界面。
type backdropView struct {
	*tview.Box
}

func newBackdropView() *backdropView {
	return &backdropView{Box: tview.NewBox()}
}

func (b *backdropView) Draw(screen tcell.Screen) {
	x, y, width, height := b.GetRect()
	if width <= 0 || height <= 0 {
		return
	}

	dimStyle := tcell.StyleDefault.
		Foreground(colorSubtle.cell).
		Background(colorCanvas.cell)
	for row := y; row < y+height; row++ {
		for col := x; col < x+width; {
			mainc, combc, _, cellWidth := screen.GetContent(col, row)
			screen.SetContent(col, row, mainc, combc, dimStyle)
			col += max(cellWidth, 1)
		}
	}
}

func (b *backdropView) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
	return func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (consumed bool, capture tview.Primitive) {
		// 返回 consumed 会触发 tview 整屏重绘，鼠标移动不能在这里消费，改由主界面忽略。
		if action == tview.MouseMove {
			return false, nil
		}
		return true, nil
	}
}

// MARK: modal form

// modalForm 是居中的输入弹窗，布局和交互方式类似 tview.Modal。
// SetText 需要先于 SetLabel 调用，保证提示文字在输入框上方。
type modalForm struct {
	*tview.Form

	width    int
	text     *formText
	input    *tview.InputField
	checkbox *tview.Checkbox
	buttons  []string
	done     func(buttonIndex int, buttonLabel string)
}

func newModalForm(width int) *modalForm {
	f := &modalForm{width: width}
	f.Form = tview.NewForm().
		SetButtonsAlign(tview.AlignCenter)
	f.SetLabelColor(colorMuted.cell).
		SetFieldTextColor(colorText.cell).
		SetFieldBackgroundColor(colorElement.cell).
		SetButtonStyle(tcell.StyleDefault.
			Foreground(colorText.cell).
			Background(colorElement.cell)).
		SetButtonActivatedStyle(tcell.StyleDefault.
			Background(colorAccent.cell).
			Foreground(colorOnAccent.cell).
			Bold(true)).
		SetBackgroundColor(colorPopup.cell).
		SetBorderPadding(2, 2, 3, 3)

	// 焦点在按钮上时 Esc 也要能关闭弹窗。
	f.SetCancelFunc(func() {
		f.finish(-1, "")
	})

	return f
}

func (f *modalForm) Draw(screen tcell.Screen) {
	screenWidth, screenHeight := screen.Size()
	width := min(f.width, screenWidth)
	height := f.height()
	x := (screenWidth - width) / 2
	y := (screenHeight - height) / 2
	f.SetRect(x, y, width, height)
	f.Form.Draw(screen)
}

// SetText 设置输入框上方的提示文字；text 中的 tview 标签会被转义。
func (f *modalForm) SetText(text string) *modalForm {
	// 可用宽度 = 弹窗宽度 - 左右内边距各 3 列。
	lines := tview.WordWrap(tview.Escape(text), f.width-6)
	if f.text == nil {
		f.text = &formText{TextView: tview.NewTextView().
			SetDynamicColors(true).
			SetScrollable(false).
			SetTextAlign(tview.AlignCenter)}
		f.AddFormItem(f.text)
	}
	f.text.SetText(strings.Join(lines, "\n"))
	f.text.SetSize(len(lines), 0)
	return f
}

func (f *modalForm) SetLabel(label string) *modalForm {
	// FieldWidth 保持默认的 0，让输入框自动占满弹窗右侧剩余宽度。
	f.input = tview.NewInputField().
		SetLabel(label)
	f.input.SetBackgroundColor(colorPopup.cell)
	f.input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEnter:
			f.accept()
			return nil
		case tcell.KeyEscape:
			f.finish(-1, "")
			return nil
		}
		return event
	})
	f.AddFormItem(f.input)
	return f
}

// SetInputText 设置输入框的初始内容；需在 SetLabel 之后调用。
func (f *modalForm) SetInputText(text string) *modalForm {
	if f.input != nil {
		f.input.SetText(text)
	}
	return f
}

// GetInputText 返回输入框当前内容。
func (f *modalForm) GetInputText() string {
	if f.input == nil {
		return ""
	}
	return f.input.GetText()
}

// SetCheck 在按钮上方添加一个整行居中的可勾选项；style 与提交栏的 Amend 共用。
func (f *modalForm) SetCheck(label string, checked bool, style tcell.Style) *modalForm {
	row := newFormCheck(label, checked, style)
	f.checkbox = row.check
	f.AddFormItem(row)
	return f
}

// IsChecked 返回勾选项当前状态；没有勾选项时返回 false。
func (f *modalForm) IsChecked() bool {
	return f.checkbox != nil && f.checkbox.IsChecked()
}

// SetCheckChangedFunc 设置勾选项变化时的回调。
func (f *modalForm) SetCheckChangedFunc(handler func(checked bool)) *modalForm {
	if f.checkbox != nil {
		f.checkbox.SetChangedFunc(handler)
	}
	return f
}

func (f *modalForm) SetButtons(labels []string) *modalForm {
	f.ClearButtons()
	f.buttons = labels
	for index, label := range labels {
		f.AddButton(label, func() {
			f.finish(index, label)
		})
		// 和 tview.Modal 一样，方向键在按钮之间移动。
		button := f.GetButton(f.GetButtonCount() - 1)
		button.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
			switch event.Key() {
			case tcell.KeyDown, tcell.KeyRight:
				return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
			case tcell.KeyUp, tcell.KeyLeft:
				return tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone)
			}
			return event
		})
	}
	return f
}

func (f *modalForm) SetDoneFunc(handler func(buttonIndex int, buttonLabel string)) *modalForm {
	f.done = handler
	return f
}

// accept 触发最后一个按钮，作为输入框回车时的默认操作。
func (f *modalForm) accept() {
	if len(f.buttons) > 0 {
		f.finish(len(f.buttons)-1, f.buttons[len(f.buttons)-1])
	}
}

func (f *modalForm) finish(buttonIndex int, buttonLabel string) {
	if f.done != nil {
		f.done(buttonIndex, buttonLabel)
	}
}

// height 按 Form 的垂直布局计算弹窗高度：上下内边距、各表单项及间距、按钮行。
func (f *modalForm) height() int {
	height := 4
	items := 0
	if f.text != nil {
		height += f.text.GetFieldHeight()
		items++
	}
	if f.input != nil {
		height++
		items++
	}
	if f.checkbox != nil {
		height++
		items++
	}
	height += items
	if len(f.buttons) > 0 {
		height++
	}
	return height
}

// MARK: form items

// formText 是表单里的多行只读文本，忽略表单的 label 列，按整行宽度显示。
type formText struct {
	*tview.TextView
}

func (m *formText) SetFormAttributes(_ int, labelColor, bgColor, fieldTextColor, fieldBgColor tcell.Color) tview.FormItem {
	return m.TextView.SetFormAttributes(0, labelColor, bgColor, fieldTextColor, fieldBgColor)
}

// formCheck 是表单里的勾选项：勾选框在左、文字在右，整行居中。
// tview.Checkbox 会先画 label 再画框，因此 label 留空，文字单独放在右侧，
// 和提交栏里的 Amend 保持一致。
type formCheck struct {
	*tview.Flex

	check *tview.Checkbox
	label *tview.TextView
}

func newFormCheck(label string, checked bool, style tcell.Style) *formCheck {
	check := tview.NewCheckbox().
		SetChecked(checked).
		SetUncheckedStyle(style).
		SetCheckedStyle(style).
		SetActivatedStyle(style)
	text := tview.NewTextView().SetText(label)
	// 点击文字也能切换，和提交栏的 Amend 一致。
	text.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if !text.InRect(event.Position()) {
			return action, event
		}
		if action == tview.MouseLeftDown {
			check.SetChecked(!check.IsChecked())
			return tview.MouseMove, event
		}
		return action, event
	})
	return &formCheck{
		Flex: tview.NewFlex().
			AddItem(nil, 0, 1, false).
			AddItem(check, 1, 0, true).
			AddItem(nil, 1, 0, false).
			AddItem(text, tview.TaggedStringWidth(label), 0, false).
			AddItem(nil, 0, 1, false),
		check: check,
		label: text,
	}
}

func (c *formCheck) GetLabel() string { return "" }

func (c *formCheck) GetFieldWidth() int { return 0 }

func (c *formCheck) GetFieldHeight() int { return 1 }

// SetFormAttributes 只把表单背景色应用到勾选框和文字；勾选框的可见样式由构造时的 style 决定。
func (c *formCheck) SetFormAttributes(_ int, labelColor, bgColor, fieldTextColor, fieldBgColor tcell.Color) tview.FormItem {
	c.check.SetBackgroundColor(bgColor)
	c.label.SetFormAttributes(0, labelColor, bgColor, fieldTextColor, fieldBgColor)
	return c
}

func (c *formCheck) SetFinishedFunc(handler func(key tcell.Key)) tview.FormItem {
	c.check.SetFinishedFunc(handler)
	return c
}

func (c *formCheck) SetDisabled(disabled bool) tview.FormItem {
	c.check.SetDisabled(disabled)
	return c
}

// MARK: rebase form

// rebaseForm 是 interactive rebase 弹窗，布局为说明、动作列表、提示和按钮三段。
// 动作状态和 rebase 规则由调用方维护，这里只负责展示和交互转发。
type rebaseForm struct {
	view         *tview.Flex
	list         *listView
	lines        []string // renderRebaseGraph 生成的、不含动作列的行
	hint         *tview.TextView
	cancelButton *tview.Button
	rebaseButton *tview.Button
}

func newRebaseForm(
	message string,
	lines []string,
	actions []core.RebaseAction,
	selectedStyle tcell.Style,
	onMoveCommit func(delta int),
	onCycleAction func(delta int),
	onCancel, onConfirm func(),
) *rebaseForm {
	f := &rebaseForm{lines: lines}

	buttonStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell)
	buttonActivatedStyle := tcell.StyleDefault.
		Foreground(colorOnAccent.cell).
		Background(colorAccent.cell).
		Bold(true)

	// 顶部操作说明与现有 rebase 弹窗保持一致。
	header := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetTextAlign(tview.AlignCenter).
		SetText(message)

	headerPanel := newPanelView().
		SetFocusable(false).
		SetBackgroundColor(colorPopup.cell).
		SetContent(header)

	// 中间列表复用 commit list 的渲染和交互，只在每行最左侧加一列动作。
	list := newListView(selectedStyle, tcell.StyleDefault)
	list.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyLeft:
			onCycleAction(-1)
			return nil
		case tcell.KeyRight:
			onCycleAction(1)
			return nil
		case tcell.KeyRune:
			switch event.Rune() {
			case keymap.rebasePrev:
				onCycleAction(-1)
				return nil
			case keymap.rebaseNext:
				onCycleAction(1)
				return nil
			case keymap.rebaseMoveUp:
				onMoveCommit(-1)
				return nil
			case keymap.rebaseMoveDown:
				onMoveCommit(1)
				return nil
			}
		}
		return event
	})

	listPanel := newPanelView().
		SetContent(list)

	// 底部与 rebase 弹窗一样上下排列：提示在上，按钮在下并居中。
	hint := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter)
	hint.SetBackgroundColor(colorPopup.cell)

	cancelButton := tview.NewButton("Cancel").
		SetSelectedFunc(onCancel)
	rebaseButton := tview.NewButton("Rebase").
		SetSelectedFunc(onConfirm)
	for _, button := range []*tview.Button{cancelButton, rebaseButton} {
		button.SetStyle(buttonStyle).SetActivatedStyle(buttonActivatedStyle)
	}

	buttons := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(cancelButton, len("Cancel")+6, 0, false).
		AddItem(nil, 2, 0, false).
		AddItem(rebaseButton, len("Rebase")+6, 0, false).
		AddItem(nil, 0, 1, false)

	footer := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(hint, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(buttons, 1, 0, false)

	footerPanel := newPanelView().
		SetFocusable(false).
		SetBackgroundColor(colorPopup.cell).
		SetContent(footer)

	parts := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(headerPanel, 5, 0, false).
		AddItem(listPanel, 0, 1, true).
		AddItem(footerPanel, 5, 0, false)
	parts.Box = tview.NewBox().SetBackgroundColor(colorPopup.cell)

	inner := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(nil, 8, 0, false).
		AddItem(parts, 0, 1, true).
		AddItem(nil, 8, 0, false)

	// 弹窗铺满整个界面，左右各留 42 列、上下各留 8 行。
	view := tview.NewFlex().
		AddItem(nil, 42, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(nil, 42, 0, false)

	f.view = view
	f.list = list
	f.hint = hint
	f.cancelButton = cancelButton
	f.rebaseButton = rebaseButton

	f.ResetHint()
	f.SetActions(actions)

	return f
}

// SetCommits 同时更新图线和动作列，用于移动 commit 后重绘列表。
func (f *rebaseForm) SetCommits(lines []string, actions []core.RebaseAction) {
	f.lines = lines
	f.SetActions(actions)
}

// SetActions 按 actions 重绘动作列；线的部分保持不变。
func (f *rebaseForm) SetActions(actions []core.RebaseAction) {
	rows := make([]string, len(f.lines))
	for i, line := range f.lines {
		label := fmt.Sprintf("%-7s", string(actions[i]))
		color := colorSuccess
		switch actions[i] {
		case core.RebaseSquash:
			color = colorSecondary
		case core.RebaseFixup:
			color = colorAccent
		case core.RebaseDrop:
			color = colorDanger
		}
		rows[i] = " " + color.markup(label) + " " + line
	}
	f.list.SetLines(rows)
}

// ResetHint 恢复默认的底部提示。
func (f *rebaseForm) ResetHint() {
	f.hint.SetText(colorMuted.markup(tview.Escape("Local changes will be stashed and restored automatically.")))
}

// SetErrorHint 用危险色显示校验错误。
func (f *rebaseForm) SetErrorHint(message string) {
	f.hint.SetText(colorDanger.markup(tview.Escape(message)))
}

// focusables 返回 Tab 循环的焦点顺序。
func (f *rebaseForm) focusables() []tview.Primitive {
	return []tview.Primitive{f.list, f.cancelButton, f.rebaseButton}
}

// MARK: reword form

// rewordForm 是单条 commit reword 弹窗：说明、提交信息输入、提示和按钮。
type rewordForm struct {
	view         *tview.Flex
	subject      *textArea
	description  *textArea
	hint         *tview.TextView
	cancelButton *tview.Button
	rewordButton *tview.Button
}

func newRewordForm(
	commit core.Commit,
	selectedStyle tcell.Style,
	onCancel, onConfirm func(),
) *rewordForm {
	f := &rewordForm{}

	buttonStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell)
	buttonActivatedStyle := tcell.StyleDefault.
		Foreground(colorOnAccent.cell).
		Background(colorAccent.cell).
		Bold(true)

	message := fmt.Sprintf("Reword %s?\n\n%s",
		tview.Escape(commit.ShortHash()), tview.Escape(commit.Subject))
	header := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetTextAlign(tview.AlignCenter).
		SetText(message)

	headerPanel := newPanelView().
		SetFocusable(false).
		SetBackgroundColor(colorPopup.cell).
		SetContent(header)

	newField := func(placeholder, text string, cursorAtTheEnd bool) (*textArea, *panelView) {
		area := newTextArea()
		area.SetText(text, cursorAtTheEnd).
			SetPlaceholder(placeholder).
			SetPlaceholderStyle(tcell.StyleDefault.
				Foreground(colorMuted.cell).
				Background(colorElement.cell)).
			SetTextStyle(tcell.StyleDefault.
				Foreground(colorText.cell).
				Background(colorElement.cell)).
			SetSelectedStyle(selectedStyle)
		area.SetBackgroundColor(colorElement.cell)
		panel := newPanelView().
			SetBackgroundColor(colorElement.cell).
			SetFocusBackgroundColor(colorElementFocus.cell).
			SetContent(area)
		return area, panel
	}
	subject, subjectPanel := newField("Commit Subject", commit.Subject, true)
	// 多行 description 从开头显示；光标放在末尾会让文本框滚到最后一行，看起来像只取了一行。
	description, descriptionPanel := newField("Description", strings.Trim(commit.Body, "\r\n"), false)

	hint := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter)
	hint.SetBackgroundColor(colorPopup.cell)
	hint.SetText(colorMuted.markup(tview.Escape("Local changes will be stashed and restored automatically.")))

	cancelButton := tview.NewButton("Cancel").
		SetSelectedFunc(onCancel)
	rewordButton := tview.NewButton("Reword").
		SetSelectedFunc(onConfirm)
	for _, button := range []*tview.Button{cancelButton, rewordButton} {
		button.SetStyle(buttonStyle).SetActivatedStyle(buttonActivatedStyle)
	}

	buttons := tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(cancelButton, len("Cancel")+6, 0, false).
		AddItem(nil, 2, 0, false).
		AddItem(rewordButton, len("Reword")+6, 0, false).
		AddItem(nil, 0, 1, false)

	footer := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(hint, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(buttons, 1, 0, false)

	footerPanel := newPanelView().
		SetFocusable(false).
		SetBackgroundColor(colorPopup.cell).
		SetContent(footer)

	parts := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(headerPanel, 5, 0, false).
		AddItem(subjectPanel, 3, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(descriptionPanel, 0, 1, true).
		AddItem(footerPanel, 5, 0, false)
	parts.Box = tview.NewBox().SetBackgroundColor(colorPopup.cell)

	inner := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(nil, 15, 0, false).
		AddItem(parts, 0, 1, true).
		AddItem(nil, 15, 0, false)

	view := tview.NewFlex().
		AddItem(nil, 42, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(nil, 42, 0, false)

	f.view = view
	f.subject = subject
	f.description = description
	f.hint = hint
	f.cancelButton = cancelButton
	f.rewordButton = rewordButton

	return f
}

// ResetHint 恢复默认的底部提示。
func (f *rewordForm) ResetHint() {
	f.hint.SetText(colorMuted.markup(tview.Escape("Local changes will be stashed and restored automatically.")))
}

// SetErrorHint 用危险色显示校验错误。
func (f *rewordForm) SetErrorHint(message string) {
	f.hint.SetText(colorDanger.markup(tview.Escape(message)))
}

// focusables 返回 Tab 循环的焦点顺序。
func (f *rewordForm) focusables() []tview.Primitive {
	return []tview.Primitive{f.subject, f.description, f.cancelButton, f.rewordButton}
}

// MARK: history view

// historyView 是文件历史弹窗：左侧 commit 列表，右侧文件 diff。
type historyView struct {
	view      *tview.Flex
	listPanel *panelView
	list      *listView
	diffPanel *panelView
	diff      *diffView
}

func newHistoryView(
	path string,
	selectedStyle tcell.Style,
	diffBadge func() string,
	onSelect, onActivate func(),
	onResize func(),
	onToggleWhitespace, onToggleSideBySide func(),
	onChangeDiffContext func(int), onToggleFullContext func(),
) *historyView {
	v := &historyView{}

	list := newListView(selectedStyle, tcell.StyleDefault)
	list.SetHoverEnabled(false)
	// item 之间留一个空行，选中背景只覆盖 item 自身。
	list.SetGap(1)

	list.SetSelectedFunc(onSelect)
	list.SetActivatedFunc(onActivate)

	listPanel := newPanelView().
		SetTitle("History").
		SetContent(list)

	diff := newDiffView()
	diff.SetText(colorMuted.markup("loading…"))

	diffWidth := 0
	diff.SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
		_, _, width, _ := diff.GetInnerRect()
		if width > 0 && width != diffWidth {
			diffWidth = width
			onResize()
		}
		return diff.GetInnerRect()
	})

	diff.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
		case keymap.diffWhitespace:
			onToggleWhitespace()
			return nil
		case keymap.diffSideBySide:
			onToggleSideBySide()
			return nil
		case keymap.diffContextDown:
			onChangeDiffContext(-1)
			return nil
		case keymap.diffContextUp:
			onChangeDiffContext(1)
			return nil
		case keymap.diffFullContext:
			onToggleFullContext()
			return nil
		case keymap.diffChangeNext:
			diff.jumpChange(1)
			return nil
		case keymap.diffChangePrev:
			diff.jumpChange(-1)
			return nil
		}
		return event
	})

	diffPanel := newPanelView().
		SetTitle("File Diff: " + tview.Escape(path)).
		SetBadgeFunc(diffBadge).
		SetContent(diff)

	content := tview.NewFlex().
		AddItem(listPanel, 40, 0, true).
		AddItem(nil, 1, 0, false).
		AddItem(diffPanel, 0, 1, false)
	content.Box = tview.NewBox().SetBackgroundColor(colorPopup.cell)

	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 3, 0, false).
		AddItem(content, 0, 1, true).
		AddItem(nil, 3, 0, false)

	// 弹窗铺满 mainPage 所在区域，左右各留 18 列、上下各留 3 行，
	// 内容区正好是 mainPage 宽 - 36、高 - 6。
	view := tview.NewFlex().
		AddItem(nil, 18, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(nil, 18, 0, false)

	v.view = view
	v.listPanel = listPanel
	v.list = list
	v.diffPanel = diffPanel
	v.diff = diff

	return v
}

// SetCommits 用文件历史填充左侧列表并选中第一条；空历史在 diff 面板提示。
func (v *historyView) SetCommits(commits []core.Commit) {
	if len(commits) == 0 {
		v.listPanel.SetTitle("History (0)")
		v.list.SetItems(nil)
		v.diff.SetText(colorMuted.markup("(no history)"))
		return
	}

	v.listPanel.SetTitle(fmt.Sprintf("History (%d)", len(commits)))
	items := make([][]string, 0, len(commits))
	for _, commit := range commits {
		header := fmt.Sprintf("%s %s",
			colorAccent.markup(tview.Escape(commit.Author)),
			colorMuted.markup(commit.Date.Format("Jan _2, 2006 15:04:05")))
		subject := " " + colorText.markup(tview.Escape(commit.Subject), true)
		items = append(items, []string{header, subject})
	}
	v.list.SetItems(items)
	v.list.SetCurrentItem(0)
}

// SetError 清空历史列表并在 diff 面板显示错误。
func (v *historyView) SetError(message string) {
	v.listPanel.SetTitle("History")
	v.list.SetItems(nil)
	v.diff.SetText(colorDanger.markup("failed to load history:") + " " + tview.Escape(message))
}

// SetDiff 更新 diff 标题和正文，并回到顶部。
func (v *historyView) SetDiff(path string, diff core.Diff) {
	v.diffPanel.SetTitle("File Diff: " + tview.Escape(path))
	v.diff.SetDiff(diff)
	v.diff.ScrollToBeginning()
}

// SetText 在 diff 面板显示错误或占位文本。
func (v *historyView) SetText(path, text string) {
	v.diffPanel.SetTitle("File Diff: " + tview.Escape(path))
	v.diff.SetText(text)
	v.diff.ScrollToBeginning()
}

// focusables 返回 Tab 循环的焦点顺序。
func (v *historyView) focusables() []tview.Primitive {
	return []tview.Primitive{v.list, v.diff}
}

// MARK: console view

// consoleView 是 Debug 模式下按 F12 打开的状态信息控制台。
type consoleView struct {
	view *tview.Flex
	text *consoleLog
}

func newConsoleView(log *core.DebugLog, stats *core.RepaintStats) *consoleView {
	v := &consoleView{}

	chartPanel := newPanelView().
		SetFocusable(false).
		SetContent(newRepaintChart(stats))

	text := newConsoleLog(log)

	textPanel := newPanelView().
		SetBackgroundColor(colorPanel.cell).
		SetContent(text)

	// 顶部留一行，重绘柱状图固定在日志上方，日志占据剩余空间。
	parts := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(chartPanel, 6, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(textPanel, 0, 1, true)
	parts.Box = tview.NewBox().SetBackgroundColor(colorPopup.cell)

	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 3, 0, false).
		AddItem(parts, 0, 1, true).
		AddItem(nil, 3, 0, false)

	v.view = tview.NewFlex().
		AddItem(nil, 18, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(nil, 18, 0, false)
	v.text = text

	return v
}

// MARK: console log

// consoleLog 是控制台的日志区，绘制时直接从 DebugLog 读取，日志追加后不需要外部刷新。
type consoleLog struct {
	*textView

	log      *core.DebugLog
	last     time.Time // 上次渲染的最后一条时间
	rendered bool
}

func newConsoleLog(log *core.DebugLog) *consoleLog {
	text := newTextView()
	text.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true)

	w := &consoleLog{
		textView: text,
		log:      log,
	}

	return w
}

// Draw 在日志变化时重建文本，再交给内嵌的 TextView 绘制。
// 日志只追加不修改，比较最后一条时间即可识别变化；不重建时保留用户的滚动位置。
func (w *consoleLog) Draw(screen tcell.Screen) {
	entries := w.log.Entries()
	var last time.Time
	if len(entries) > 0 {
		last = entries[len(entries)-1].Time
	}
	if !w.rendered || !last.Equal(w.last) {
		w.rendered, w.last = true, last
		if len(entries) == 0 {
			w.SetText(colorMuted.markup("(no messages)"))
		} else {
			lines := make([]string, 0, len(entries))
			for _, entry := range entries {
				lines = append(lines, colorMuted.markup(entry.Time.Format("15:04:05"))+" "+entry.Message)
			}
			w.SetText(strings.Join(lines, "\n"))
			w.ScrollToEnd()
		}
	}
	w.TextView.Draw(screen)
}

// focusables 返回 Tab 循环的焦点顺序。
func (v *consoleView) focusables() []tview.Primitive {
	return []tview.Primitive{v.text}
}

// MARK: repaint chart

// repaintChart 是 Debug 控制台顶部的重绘柱状图。
// 实心部分是实际绘制帧，顶上浅色的一截是被节流跳过的请求。
type repaintChart struct {
	*tview.Box
	stats *core.RepaintStats
}

// repaintBlocks 把 1/8 格映射成方块字符，索引 0 为空。
var repaintBlocks = [...]rune{' ', '▁', '▂', '▃', '▄', '▅', '▆', '▇', '█'}

func newRepaintChart(stats *core.RepaintStats) *repaintChart {
	return &repaintChart{Box: tview.NewBox(), stats: stats}
}

// Draw 画一行统计信息和若干行柱状图。
func (c *repaintChart) Draw(screen tcell.Screen) {
	c.Box.DrawForSubclass(screen, c)
	x, y, width, height := c.GetInnerRect()
	if width <= 0 || height <= 0 {
		return
	}

	if c.stats == nil {
		tview.Print(screen, "repaint stats unavailable", x, y, width, tview.AlignLeft, colorMuted.cell)
		return
	}

	columns := c.stats.Columns(time.Now(), width)
	if len(columns) == 0 {
		return
	}

	// 汇总窗口数据：标题行显示平均速率、平均绘制耗时和单帧峰值。
	var seconds, requests, frames int
	var drawSum, peak time.Duration
	var maxRate float64
	for _, col := range columns {
		seconds += col.Seconds
		requests += col.Requests
		frames += col.Frames
		drawSum += col.Draw
		if col.Peak > peak {
			peak = col.Peak
		}
		if col.Seconds > 0 {
			maxRate = math.Max(maxRate, float64(col.Requests)/float64(col.Seconds))
		}
	}

	// 至少按一帧的节流上限缩放，避免空闲时的小波动被放大；
	// 超过上限时按窗口峰值放大，并在右侧标出实际刻度。
	scale := math.Max(maxRate, float64(time.Second/drawInterval))
	if scale <= 0 {
		scale = 1
	}
	avgRate, avgDraw := 0.0, 0.0
	if seconds > 0 {
		avgRate = float64(requests) / float64(seconds)
	}
	if frames > 0 {
		avgDraw = float64(drawSum) / float64(frames) / float64(time.Millisecond)
	}

	header := fmt.Sprintf("req %.0f/s · draw %.1fms · peak %.1fms", avgRate, avgDraw, float64(peak)/float64(time.Millisecond))
	headerWidth := width
	scaleLabel := fmt.Sprintf("max %.0f/s", scale)
	if width >= tview.TaggedStringWidth(scaleLabel)+12 {
		headerWidth = width - tview.TaggedStringWidth(scaleLabel) - 1
		tview.Print(screen, scaleLabel, x, y, width, tview.AlignRight, colorMuted.cell)
	}
	tview.Print(screen, header, x, y, headerWidth, tview.AlignLeft, colorMuted.cell)

	rows := height - 1
	if rows <= 0 {
		return
	}

	const levelsPerRow = 8
	maxLevels := rows * levelsPerRow
	for i, col := range columns {
		if col.Seconds <= 0 {
			continue
		}

		colX := x + i*width/len(columns)
		colEnd := x + (i+1)*width/len(columns)
		if colEnd <= colX {
			continue
		}

		total := max(col.Requests, col.Frames)
		totalLevels := int(math.Round(float64(total) / float64(col.Seconds) / scale * float64(maxLevels)))
		frameLevels := int(math.Round(float64(col.Frames) / float64(col.Seconds) / scale * float64(maxLevels)))
		if total > 0 && totalLevels == 0 {
			totalLevels = 1
		}
		if col.Frames > 0 && frameLevels == 0 {
			frameLevels = 1
		}
		totalLevels = min(totalLevels, maxLevels)
		frameLevels = min(frameLevels, totalLevels)

		// drawInterval 只是节流间隔，略超一帧只会让下一帧稍晚；超过两帧才算明显卡顿。
		frameColor := colorAccent.cell
		if col.Peak > 2*drawInterval {
			frameColor = colorDanger.cell
		}

		for row := 0; row < rows && row*levelsPerRow < totalLevels; row++ {
			yRow := y + height - 1 - row
			base := row * levelsPerRow
			frameFill := min(max(frameLevels-base, 0), levelsPerRow)
			totalFill := min(max(totalLevels-base, 0), levelsPerRow)
			if totalFill == 0 {
				continue
			}

			fg, bg := colorMuted.cell, c.GetBackgroundColor()
			cellFill := totalFill
			if frameFill > 0 {
				fg = frameColor
				cellFill = frameFill
				if totalFill > frameFill {
					// 同一格内上半部分是被节流跳过的请求。
					bg = colorSelection.cell
				}
			}
			cellStyle := tcell.StyleDefault.Foreground(fg).Background(bg)
			ch := repaintBlocks[cellFill]
			for cx := colX; cx < colEnd; cx++ {
				screen.SetContent(cx, yRow, ch, nil, cellStyle)
			}
		}
	}
}
