package tui

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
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

// badgeSpan 是 badge 的一段文本及可选前景色；未指定前景色时由 panelView 按焦点状态统一设置。
type badgeSpan struct {
	text       string
	foreground tcell.Color
}

// plainBadge 构造单段 badge，前景色由 panelView 按焦点状态决定。
func plainBadge(text string) []badgeSpan {
	if text == "" {
		return nil
	}
	return []badgeSpan{{text: text}}
}

// labelBadge 构造两段 badge：text 段前景色由 panelView 按焦点状态决定，label 段使用静音色并在两侧留空格。
func labelBadge(text, label string) []badgeSpan {
	return []badgeSpan{
		{text: text},
		{text: " " + label + " ", foreground: colorMuted.cell},
	}
}

// panelView 给任意内容控件包一层统一的内边距、标题、焦点高亮、聚焦底色和右侧 badge。
// 标题和 badge 前景色、面板底色在绘制时按 content 的焦点状态决定；
// badge 底色固定使用控件层背景色（未聚焦 colorElement，聚焦 colorElementFocus），多段 badge 的未指定段跟随面板前景色；
// 不需要维护焦点回调或初始状态。
type panelView struct {
	*tview.Box

	content              panelContent
	title                *tview.TextView
	titleColor           tcell.Color
	focusColor           tcell.Color
	backgroundColor      tcell.Color
	focusBackgroundColor tcell.Color
	focusable            bool
	badge                func() []badgeSpan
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

// SetBadgeFunc 设置面板右侧的加粗单色 badge；有标题时画在标题行右侧，无标题时画在顶部内边距右侧，返回空串时不绘制。
func (p *panelView) SetBadgeFunc(handler func() string) *panelView {
	if handler == nil {
		p.badge = nil
		return p
	}
	p.badge = func() []badgeSpan {
		return plainBadge(handler())
	}
	return p
}

// SetBadgeSpansFunc 设置面板右侧的多段 badge；每段可指定自己的前景色。
func (p *panelView) SetBadgeSpansFunc(handler func() []badgeSpan) *panelView {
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
	badgeBg := colorElement.cell
	if focused {
		color = p.focusColor
		bgColor = p.focusBackgroundColor
		badgeBg = colorElementFocus.cell
	}
	if p.GetBackgroundColor() != bgColor {
		p.applyBackground(bgColor)
	}
	p.Box.DrawForSubclass(screen, p)

	var badge []badgeSpan
	if p.badge != nil {
		badge = p.badge()
	}

	p.layout()
	if p.GetTitle() != "" {
		if tx, ty, tw, th := p.title.GetRect(); tw > 0 && th > 0 {
			if len(badge) > 0 {
				tw -= p.drawBadge(screen, tx, ty, tw, badge, color, badgeBg)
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
	} else if len(badge) > 0 {
		p.drawBadge(screen, x+1, y, width-2, badge, color, badgeBg)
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
func (p *panelView) drawBadge(screen tcell.Screen, x, y, width int, badge []badgeSpan, color, background tcell.Color) int {
	total := 0
	for _, span := range badge {
		total += runewidth.StringWidth(span.text)
	}
	if total == 0 || width < total {
		return 0
	}

	start := x + width - total
	column := start
	for _, span := range badge {
		foreground := color
		if span.foreground != tcell.ColorDefault {
			foreground = span.foreground
		}
		style := tcell.StyleDefault.
			Foreground(foreground).
			Background(background).
			Bold(true)
		for _, r := range span.text {
			screen.SetContent(column, y, r, nil, style)
			column += runewidth.RuneWidth(r)
		}
	}
	return total + 1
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

// MARK: backdrop view

// backdropDimStyle 是弹窗下暗化遮罩统一使用的前背景样式。
var backdropDimStyle = tcell.StyleDefault.
	Foreground(colorSubtle.cell).
	Background(colorCanvas.cell)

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

	for row := y; row < y+height; row++ {
		for col := x; col < x+width; {
			mainc, combc, _, cellWidth := screen.GetContent(col, row)
			if mainc == imagePlaceholder {
				// 占位符前景色编码了 imageID，改写为暗灰样式会破坏 ID，直接替换为空格以遮挡底层图片。
				screen.SetContent(col, row, ' ', nil, backdropDimStyle)
			} else {
				screen.SetContent(col, row, mainc, combc, backdropDimStyle)
			}
			for i := 1; i < cellWidth && col+i < x+width; i++ {
				screen.SetContent(col+i, row, ' ', nil, backdropDimStyle)
			}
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
		switch keyFromEvent(event) {
		case keymap.enter:
			f.accept()
			return nil
		case keymap.escape:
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
			switch keyFromEvent(event) {
			case keymap.down, keymap.right:
				return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
			case keymap.up, keymap.left:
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
