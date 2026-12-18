package tui

import (
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// newTestScreen 初始化指定尺寸的模拟屏幕，并在测试结束时自动释放。
func newTestScreen(t *testing.T, width, height int) tcell.SimulationScreen {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		t.Fatalf("SimulationScreen.Init: %v", err)
	}
	screen.SetSize(width, height)
	t.Cleanup(screen.Fini)
	return screen
}

// focusTracker 模拟 tview.Application 的焦点切换（Blur 旧控件并 Focus 新控件）。
type focusTracker struct {
	current tview.Primitive
}

func (f *focusTracker) set(p tview.Primitive) {
	if f.current == p {
		return
	}
	if f.current != nil {
		f.current.Blur()
	}
	f.current = p
	if p != nil {
		p.Focus(f.set)
	}
}

// screenRow 读取屏幕指定行区域的文本，按单元格宽度跳过宽字符续格。
func screenRow(screen tcell.Screen, x, y, width int) string {
	var b strings.Builder
	for col := x; col < x+width; {
		r, _, _, cw := screen.GetContent(col, y)
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
		col += max(cw, 1)
	}
	return b.String()
}

// cellAt 读取屏幕指定位置的主字符和样式。
func cellAt(screen tcell.Screen, x, y int) (rune, tcell.Style) {
	mainc, _, style, _ := screen.GetContent(x, y)
	return mainc, style
}

// cellBG 返回屏幕指定位置的背景色。
func cellBG(screen tcell.Screen, x, y int) tcell.Color {
	_, style := cellAt(screen, x, y)
	_, bg, _ := style.Decompose()
	return bg
}

// cellFG 返回屏幕指定位置的前景色。
func cellFG(screen tcell.Screen, x, y int) tcell.Color {
	_, style := cellAt(screen, x, y)
	fg, _, _ := style.Decompose()
	return fg
}

// sendKey 向控件派发一次键盘事件。
func sendKey(p tview.Primitive, key tcell.Key, r rune, mod tcell.ModMask, setFocus func(tview.Primitive)) {
	if handler := p.InputHandler(); handler != nil {
		handler(tcell.NewEventKey(key, r, mod), setFocus)
	}
}

// sendMouse 向控件派发一次鼠标事件，并返回消费和捕获结果。
func sendMouse(p tview.Primitive, action tview.MouseAction, x, y int, btn tcell.ButtonMask, mod tcell.ModMask, setFocus func(tview.Primitive)) (bool, tview.Primitive) {
	handler := p.MouseHandler()
	if handler == nil {
		return false, nil
	}
	return handler(action, tcell.NewEventMouse(x, y, btn, mod), setFocus)
}

func TestCellCacheLifecycle(t *testing.T) {
	screen := newTestScreen(t, 20, 6)
	var cache cellCache[int]

	renders := 0
	paint := func(x, y int, ch rune, fg tcell.Color) {
		style := tcell.StyleDefault.Foreground(fg).Background(colorPanel.cell)
		screen.SetContent(x, y, ch, []rune{'\u0301'}, style)
		screen.SetContent(x+1, y, 'x', nil, style)
	}

	// 第 1 帧：key=1 与 key=2 均未命中，触发 render 并写入 curr。
	cache.next()
	cache.draw(screen, 1, 2, 1, 2, 1, func() int {
		renders++
		paint(2, 1, 'a', colorAccent.cell)
		return 1
	})
	cache.draw(screen, 2, 2, 2, 2, 1, func() int {
		renders++
		paint(2, 2, 'b', colorDanger.cell)
		return 2
	})
	if renders != 2 {
		t.Fatalf("frame 1 renders = %d, want 2", renders)
	}

	// 第 2 帧：清空屏幕后仅使用 key=1，并在新坐标回放缓存内容（含组合字符和样式）。
	screen.Clear()
	cache.next()
	cache.draw(screen, 1, 5, 3, 2, 1, func() int {
		renders++
		return 1
	})
	if renders != 2 {
		t.Fatalf("frame 2 hit should not call render, got %d", renders)
	}
	mainc, combc, style, _ := screen.GetContent(5, 3)
	fg, bg, _ := style.Decompose()
	if mainc != 'a' || len(combc) != 1 || combc[0] != '\u0301' || fg != colorAccent.cell || bg != colorPanel.cell {
		t.Errorf("cached cell = (%q, %v, fg=%v, bg=%v), want ('a', U+0301, accent, panel)", mainc, combc, fg, bg)
	}
	if r, _ := cellAt(screen, 6, 3); r != 'x' {
		t.Errorf("second cached cell = %q, want 'x'", r)
	}

	// 第 3 帧：key=1 在第 2 帧被复用保留，key=2 连续两帧未使用应被淘汰。
	screen.Clear()
	cache.next()
	cache.draw(screen, 1, 0, 0, 2, 1, func() int {
		renders++
		return 1
	})
	if renders != 2 {
		t.Errorf("key=1 should stay cached across frame 3, renders = %d", renders)
	}
	cache.draw(screen, 2, 0, 1, 2, 1, func() int {
		renders++
		paint(0, 1, 'B', colorSuccess.cell)
		return 2
	})
	if renders != 3 {
		t.Errorf("evicted key=2 should miss in frame 3, renders = %d", renders)
	}

	// render 修正 key（例如越界偏移被钳制）：应按返回的修正 key 存表并命中后续帧。
	cache.draw(screen, 99, 0, 2, 2, 1, func() int {
		renders++
		paint(0, 2, 'c', colorText.cell)
		return 42
	})
	cache.next()
	cache.draw(screen, 42, 0, 3, 2, 1, func() int {
		renders++
		return 42
	})
	if renders != 4 {
		t.Errorf("corrected key 42 should hit, renders = %d", renders)
	}

	// reset 后所有帧缓存都应失效。
	cache.reset()
	cache.next()
	cache.draw(screen, 42, 0, 3, 2, 1, func() int {
		renders++
		paint(0, 3, 'd', colorText.cell)
		return 42
	})
	if renders != 5 {
		t.Errorf("key 42 should miss after reset, renders = %d", renders)
	}
}

func TestPanelViewFocusAndLayout(t *testing.T) {
	screen := newTestScreen(t, 30, 8)
	var focus focusTracker

	content := newTextView()
	content.SetText("body line")
	panel := newPanelView().
		SetTitle("Changes").
		SetBadgeFunc(func() string { return "3" }).
		SetContent(content)
	panel.SetRect(0, 0, 30, 8)

	// 未聚焦时：标题在内容区第 0 行、内容在第 2 行（中间留 1 行空行），标题/badge 用静音色、底色为常态面板色，badge 底色为控件色。
	panel.Draw(screen)
	_, iy, _, _ := panel.GetInnerRect()
	_, cy, _, _ := content.GetRect()
	if cy != iy+2 {
		t.Fatalf("content y = %d, want %d (title + blank row)", cy, iy+2)
	}
	if row := screenRow(screen, 1, iy, 28); !strings.HasPrefix(row, "Changes") || !strings.HasSuffix(row, "3") {
		t.Errorf("title row = %q, want prefix Changes and suffix 3", row)
	}
	if got := strings.TrimSpace(screenRow(screen, 1, iy+1, 28)); got != "" {
		t.Errorf("spacer row = %q, want blank", got)
	}
	if got := strings.TrimSpace(screenRow(screen, 1, cy, 28)); got != "body line" {
		t.Errorf("content row = %q, want body line", got)
	}
	if fg := cellFG(screen, 1, iy); fg != colorMuted.cell {
		t.Errorf("unfocused title fg = %v, want colorMuted", fg)
	}
	if fg := cellFG(screen, 28, iy); fg != colorMuted.cell {
		t.Errorf("unfocused badge fg = %v, want colorMuted", fg)
	}
	if bg := cellBG(screen, 28, iy); bg != colorElement.cell {
		t.Errorf("unfocused badge bg = %v, want colorElement", bg)
	}
	if bg := cellBG(screen, 27, iy); bg != colorPanel.cell {
		t.Errorf("unfocused separator bg = %v, want colorPanel", bg)
	}
	if bg := cellBG(screen, 1, iy); bg != colorPanel.cell {
		t.Errorf("unfocused title bg = %v, want colorPanel", bg)
	}
	if bg := cellBG(screen, 0, 0); bg != colorPanel.cell {
		t.Errorf("unfocused panel bg = %v, want colorPanel", bg)
	}

	// 聚焦到 panel 时，Focus 应委托给 content，且标题、badge 前景色和面板/内容底色同步切为聚焦态，badge 底色切为聚焦控件色。
	focus.set(panel)
	if !content.HasFocus() || !panel.HasFocus() {
		t.Fatal("focusing panel did not delegate focus to content")
	}
	panel.Draw(screen)
	if fg := cellFG(screen, 1, iy); fg != colorAccent.cell {
		t.Errorf("focused title fg = %v, want colorAccent", fg)
	}
	if fg := cellFG(screen, 28, iy); fg != colorAccent.cell {
		t.Errorf("focused badge fg = %v, want colorAccent", fg)
	}
	if bg := cellBG(screen, 28, iy); bg != colorElementFocus.cell {
		t.Errorf("focused badge bg = %v, want colorElementFocus", bg)
	}
	if bg := cellBG(screen, 27, iy); bg != colorPanelFocus.cell {
		t.Errorf("focused separator bg = %v, want colorPanelFocus", bg)
	}
	if bg := cellBG(screen, 1, iy); bg != colorPanelFocus.cell {
		t.Errorf("focused title bg = %v, want colorPanelFocus", bg)
	}
	if bg := cellBG(screen, 0, 0); bg != colorPanelFocus.cell {
		t.Errorf("focused panel bg = %v, want colorPanelFocus", bg)
	}
	if bg := content.GetBackgroundColor(); bg != colorPanelFocus.cell {
		t.Errorf("content bg = %v, want colorPanelFocus", bg)
	}

	// 取消聚焦能力后：即便 content 有焦点，也不应高亮标题或响应内边距点击。
	focus.set(nil)
	panel.SetFocusable(false)
	consumed, _ := sendMouse(panel, tview.MouseLeftDown, 0, 0, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if consumed || panel.HasFocus() {
		t.Errorf("non-focusable panel padding click: consumed=%v, focused=%v", consumed, panel.HasFocus())
	}
	focus.set(content)
	panel.Draw(screen)
	if fg := cellFG(screen, 1, iy); fg != colorMuted.cell {
		t.Errorf("non-focusable title fg = %v, want colorMuted", fg)
	}
	if bg := cellBG(screen, 0, 0); bg != colorPanel.cell {
		t.Errorf("non-focusable panel bg = %v, want colorPanel", bg)
	}

	// 零尺寸绘制应安全退出，不触发 panic。
	panel.SetRect(0, 0, 0, 0)
	panel.Draw(screen)
}

func TestPanelViewBadgeAndNarrowSpace(t *testing.T) {
	screen := newTestScreen(t, 24, 6)

	// 有标题且宽度充足时：badge 占用右侧 len(badge)+1 列，标题不覆盖 badge。
	panel := newPanelView().
		SetTitle("Commit History Details").
		SetBadgeFunc(func() string { return "12/34" }).
		SetContent(newTextView())
	panel.SetRect(0, 0, 18, 5)
	panel.Draw(screen)

	row := screenRow(screen, 1, 1, 16)
	if !strings.HasSuffix(row, "12/34") {
		t.Errorf("title row = %q, want right-aligned badge 12/34", row)
	}
	// badge 左侧必须留出 1 格间隔，badge 背景覆盖自身但不溢出到间隔。
	if ch, _ := cellAt(screen, 1+16-len("12/34")-1, 1); ch != ' ' {
		t.Errorf("cell before badge = %q, want space separator", ch)
	}
	if bg := cellBG(screen, 1+16-len("12/34"), 1); bg != colorElement.cell {
		t.Errorf("badge bg = %v, want colorElement", bg)
	}
	if bg := cellBG(screen, 1+16-len("12/34")-1, 1); bg != colorPanel.cell {
		t.Errorf("separator bg = %v, want colorPanel", bg)
	}

	// 无标题时：自定义 padding 生效，且 badge 画在顶部内边距（y=0）右侧。
	screen.Clear()
	noTitleContent := newTextView()
	noTitle := newPanelView().
		SetPadding(0, 2, 3).
		SetBadgeFunc(func() string { return "5" }).
		SetContent(noTitleContent)
	noTitle.SetRect(0, 0, 16, 4)
	noTitle.Draw(screen)
	if cx, cy, cw, ch := noTitleContent.GetRect(); cx != 2 || cy != 1 || cw != 11 || ch != 3 {
		t.Errorf("custom padded content rect = (%d,%d,%d,%d), want (2,1,11,3)", cx, cy, cw, ch)
	}
	if top := screenRow(screen, 1, 0, 14); !strings.HasSuffix(top, "5") {
		t.Errorf("top padding row = %q, want badge 5", top)
	}
	if bg := cellBG(screen, 14, 0); bg != colorElement.cell {
		t.Errorf("top padding badge bg = %v, want colorElement", bg)
	}

	// 宽度不足容纳 badge 时：不绘制 badge 也不 panic。
	screen.Clear()
	narrow := newPanelView().
		SetBadgeFunc(func() string { return "too-wide" }).
		SetContent(newTextView())
	narrow.SetRect(0, 0, 6, 4)
	narrow.Draw(screen)
	if top := strings.TrimSpace(screenRow(screen, 0, 0, 6)); top != "" {
		t.Errorf("narrow top row = %q, want empty when badge does not fit", top)
	}
}

func TestPanelViewMultiSpanBadge(t *testing.T) {
	screen := newTestScreen(t, 30, 8)
	var focus focusTracker

	content := newTextView()
	panel := newPanelView().
		SetTitle("Commits").
		SetBadgeSpansFunc(func() []badgeSpan {
			return labelBadge("U", "alice")
		}).
		SetContent(content)
	panel.SetRect(0, 0, 24, 8)

	panel.Draw(screen)
	_, iy, _, _ := panel.GetInnerRect()
	row := screenRow(screen, 1, iy, 22)
	if !strings.HasPrefix(row, "Commits") || !strings.HasSuffix(row, "U alice ") {
		t.Fatalf("title row = %q, want prefix Commits and suffix 'U alice '", row)
	}
	start := 1 + 22 - len("U alice ")
	if fg := cellFG(screen, start, iy); fg != colorMuted.cell {
		t.Errorf("unfocused badge U fg = %v, want colorMuted", fg)
	}
	if bg := cellBG(screen, start, iy); bg != colorElement.cell {
		t.Errorf("badge U bg = %v, want colorElement", bg)
	}
	for _, offset := range []int{1, 2, len("U alice ") - 1} {
		if fg := cellFG(screen, start+offset, iy); fg != colorMuted.cell {
			t.Errorf("badge label fg at offset %d = %v, want colorMuted", offset, fg)
		}
		if bg := cellBG(screen, start+offset, iy); bg != colorElement.cell {
			t.Errorf("badge label bg at offset %d = %v, want colorElement", offset, bg)
		}
	}
	if bg := cellBG(screen, start-1, iy); bg != colorPanel.cell {
		t.Errorf("badge separator bg = %v, want colorPanel", bg)
	}
	if bg := cellBG(screen, start-2, iy); bg != colorPanel.cell {
		t.Errorf("title row before badge bg = %v, want colorPanel", bg)
	}

	focus.set(panel)
	panel.Draw(screen)
	if fg := cellFG(screen, start, iy); fg != colorAccent.cell {
		t.Errorf("focused badge U fg = %v, want colorAccent", fg)
	}
	if fg := cellFG(screen, start+len("U alice ")-1, iy); fg != colorMuted.cell {
		t.Errorf("focused badge label fg = %v, want colorMuted", fg)
	}
	if bg := cellBG(screen, start+1, iy); bg != colorElementFocus.cell {
		t.Errorf("focused badge label bg = %v, want colorElementFocus", bg)
	}

	// 宽度不足时整段 badge 都不画。
	screen.Clear()
	narrow := newPanelView().
		SetTitle("Commits").
		SetBadgeSpansFunc(func() []badgeSpan {
			return labelBadge("U", "alice")
		}).
		SetContent(newTextView())
	narrow.SetRect(0, 0, 5, 4)
	narrow.Draw(screen)
	if row := screenRow(screen, 1, 1, 3); strings.Contains(row, "U") {
		t.Errorf("narrow row = %q, should not draw badge", row)
	}
}

func TestPanelViewMouseForwarding(t *testing.T) {
	var focus focusTracker
	list := newListView(tcell.StyleDefault, tcell.StyleDefault)
	list.SetLines([]string{"commit 1", "commit 2"})
	panel := newPanelView().SetContent(list)
	panel.SetRect(2, 2, 20, 6)

	// 先将鼠标移入列表产生悬停高亮。
	_, iy, _, _ := list.GetInnerRect()
	consumed, _ := sendMouse(panel, tview.MouseMove, 5, iy, tcell.ButtonNone, tcell.ModNone, focus.set)
	if !consumed || list.hover != 0 {
		t.Fatalf("hover inside panel: consumed=%v hover=%d, want true, 0", consumed, list.hover)
	}

	// 鼠标直接移出 panel 外部时，panel 不得提前拦截 MouseMove，否则子列表的 hover 无法清除。
	consumed, _ = sendMouse(panel, tview.MouseMove, 0, 0, tcell.ButtonNone, tcell.ModNone, focus.set)
	if !consumed || list.hover != -1 {
		t.Errorf("hover outside panel: consumed=%v hover=%d, want true, -1", consumed, list.hover)
	}

	// 点击 panel 内边距区域（内容矩形之外）应把焦点赋给子控件。
	consumed, _ = sendMouse(panel, tview.MouseLeftDown, 2, 2, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !consumed || !list.HasFocus() {
		t.Errorf("padding click: consumed=%v focused=%v, want true, true", consumed, list.HasFocus())
	}
}

func TestTextViewRapidWheelScroll(t *testing.T) {
	screen := newTestScreen(t, 20, 6)
	var focus focusTracker

	tv := newTextView()
	tv.SetScrollable(true).SetWrap(false)
	var lines []string
	for i := 0; i < 30; i++ {
		lines = append(lines, "line")
	}
	tv.SetText(strings.Join(lines, "\n"))
	tv.SetRect(0, 0, 20, 6)
	tv.Draw(screen)

	// 在同一帧内（下一次 Draw 之前）连续触发 3 次向下滚轮：
	// textView 自己累加滚动行，不应被 tview.TextView 误判成已到底部而跳到末尾。
	for i := 0; i < 3; i++ {
		consumed, _ := sendMouse(tv, tview.MouseScrollDown, 5, 2, tcell.ButtonNone, tcell.ModNone, focus.set)
		if !consumed {
			t.Fatalf("wheel down %d was not consumed", i)
		}
	}
	if !tv.HasFocus() {
		t.Error("wheel inside textView did not focus it")
	}
	tv.Draw(screen)
	if row, _ := tv.GetScrollOffset(); row != 3 {
		t.Errorf("scroll row after 3 downs = %d, want 3", row)
	}

	// 再向上滚 2 次，应精确回到第 1 行。
	for i := 0; i < 2; i++ {
		sendMouse(tv, tview.MouseScrollUp, 5, 2, tcell.ButtonNone, tcell.ModNone, focus.set)
	}
	tv.Draw(screen)
	if row, _ := tv.GetScrollOffset(); row != 1 {
		t.Errorf("scroll row after 2 ups = %d, want 1", row)
	}

	// 区域外滚轮不应消费。
	consumed, _ := sendMouse(tv, tview.MouseScrollDown, 25, 2, tcell.ButtonNone, tcell.ModNone, focus.set)
	if consumed {
		t.Error("wheel outside rect should not be consumed")
	}
}

func TestTextAreaPanelFocusBackground(t *testing.T) {
	var focus focusTracker
	area := newTextArea()
	area.SetTextStyle(tcell.StyleDefault.Foreground(colorText.cell).Background(colorElement.cell)).
		SetPlaceholderStyle(tcell.StyleDefault.Foreground(colorMuted.cell).Background(colorElement.cell))

	panel := newPanelView().
		SetBackgroundColor(colorElement.cell).
		SetFocusBackgroundColor(colorElementFocus.cell).
		SetContent(area)
	panel.SetRect(0, 0, 30, 5)
	screen := newTestScreen(t, 30, 5)

	// 聚焦时 panelView 切换底色，textArea 应同步文本与占位符的背景色并保留各自前景色。
	focus.set(panel)
	panel.Draw(screen)

	textFG, textBG, _ := area.GetTextStyle().Decompose()
	phFG, phBG, _ := area.GetPlaceholderStyle().Decompose()
	if textFG != colorText.cell || textBG != colorElementFocus.cell {
		t.Errorf("focused text style = (fg=%v, bg=%v), want (text, elementFocus)", textFG, textBG)
	}
	if phFG != colorMuted.cell || phBG != colorElementFocus.cell {
		t.Errorf("focused placeholder style = (fg=%v, bg=%v), want (muted, elementFocus)", phFG, phBG)
	}

	// 失焦后应恢复到常态背景色。
	focus.set(nil)
	panel.Draw(screen)
	_, textBG, _ = area.GetTextStyle().Decompose()
	_, phBG, _ = area.GetPlaceholderStyle().Decompose()
	if textBG != colorElement.cell || phBG != colorElement.cell {
		t.Errorf("unfocused backgrounds = (%v, %v), want element", textBG, phBG)
	}
}

func TestBackdropViewDimAndSwallow(t *testing.T) {
	screen := newTestScreen(t, 12, 4)
	var focus focusTracker

	// 先在主界面绘制 ASCII 和双宽中文字符。
	baseStyle := tcell.StyleDefault.Foreground(colorAccent.cell).Background(colorPanelFocus.cell)
	screen.SetContent(0, 1, 'A', nil, baseStyle)
	screen.SetContent(1, 1, '中', nil, baseStyle)
	screen.SetContent(3, 1, 'B', nil, baseStyle)

	backdrop := newBackdropView()
	backdrop.SetRect(0, 0, 12, 4)
	backdrop.Draw(screen)

	// 字符应保留且双宽字符步进正确，同时前景色压暗为 colorSubtle、背景色设为 colorCanvas。
	for _, x := range []int{0, 1, 3} {
		fg := cellFG(screen, x, 1)
		bg := cellBG(screen, x, 1)
		if fg != colorSubtle.cell || bg != colorCanvas.cell {
			t.Errorf("col %d style = (fg=%v, bg=%v), want (subtle, canvas)", x, fg, bg)
		}
	}
	if r, _ := cellAt(screen, 0, 1); r != 'A' {
		t.Errorf("col 0 rune = %q, want 'A'", r)
	}
	if r, _ := cellAt(screen, 1, 1); r != '中' {
		t.Errorf("col 1 rune = %q, want '中'", r)
	}
	if r, _ := cellAt(screen, 3, 1); r != 'B' {
		t.Errorf("col 3 rune = %q, want 'B'", r)
	}

	// MouseMove 不消费以避免触发整屏重绘；其余点击和滚轮全部吞掉。
	if consumed, capPrim := sendMouse(backdrop, tview.MouseMove, 2, 1, tcell.ButtonNone, tcell.ModNone, focus.set); consumed || capPrim != nil {
		t.Errorf("backdrop MouseMove = (%v, %v), want (false, nil)", consumed, capPrim)
	}
	for _, action := range []tview.MouseAction{tview.MouseLeftDown, tview.MouseLeftClick, tview.MouseScrollDown} {
		if consumed, _ := sendMouse(backdrop, action, 2, 1, tcell.ButtonPrimary, tcell.ModNone, focus.set); !consumed {
			t.Errorf("backdrop should swallow action %v", action)
		}
	}
}

func TestModalFormInputFlow(t *testing.T) {
	screen := newTestScreen(t, 80, 24)
	var focus focusTracker

	var gotIdx int
	var gotLabel string
	calls := 0
	modal := newModalForm(50).
		SetText("Create branch from [red]main?").
		SetLabel("Branch: ").
		SetInputText("feat/test").
		SetButtons([]string{"Cancel", "Create"}).
		SetDoneFunc(func(idx int, label string) {
			calls++
			gotIdx = idx
			gotLabel = label
		})

	if modal.GetInputText() != "feat/test" {
		t.Fatalf("GetInputText = %q, want feat/test", modal.GetInputText())
	}

	// 绘制后应居中显示，且提示文本中的 [red] 标签应被转义而非当成颜色标签吞掉。
	modal.Draw(screen)
	mx, my, mw, mh := modal.GetRect()
	if mw != 50 || mx != (80-50)/2 || my != (24-mh)/2 {
		t.Errorf("centered rect = (%d,%d,%d,%d), want x=%d w=50 centered", mx, my, mw, mh, (80-50)/2)
	}
	foundEscaped := false
	for row := my; row < my+mh; row++ {
		if strings.Contains(screenRow(screen, mx, row, mw), "[red]main?") {
			foundEscaped = true
			break
		}
	}
	if !foundEscaped {
		t.Error("SetText did not preserve escaped [red] literal in rendered modal")
	}

	// 窄屏时宽度应被钳制到屏幕宽度。
	narrow := newTestScreen(t, 30, 20)
	modal.Draw(narrow)
	if _, _, nw, _ := modal.GetRect(); nw != 30 {
		t.Errorf("narrow screen modal width = %d, want 30", nw)
	}

	// 聚焦输入框按 Enter 应触发最后一个按钮（Create），按 Esc 应取消。
	focus.set(modal.input)
	sendKey(modal, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if calls != 1 || gotIdx != 1 || gotLabel != "Create" {
		t.Errorf("Enter in input = (%d, %q, calls=%d), want (1, Create, 1)", gotIdx, gotLabel, calls)
	}

	sendKey(modal, tcell.KeyEscape, 0, tcell.ModNone, focus.set)
	if calls != 2 || gotIdx != -1 || gotLabel != "" {
		t.Errorf("Esc in input = (%d, %q, calls=%d), want (-1, \"\", 2)", gotIdx, gotLabel, calls)
	}
}

func TestModalFormCheckboxAndButtonNavigation(t *testing.T) {
	screen := newTestScreen(t, 80, 24)
	var focus focusTracker

	noCheck := newModalForm(40)
	if noCheck.IsChecked() || noCheck.GetInputText() != "" {
		t.Fatal("modal without input/check should return empty text and unchecked")
	}

	var checkEvents []bool
	var doneIdx int
	var doneLabel string
	checkStyle := tcell.StyleDefault.Foreground(colorDanger.cell).Background(colorPopup.cell)
	modal := newModalForm(44).
		SetText("Delete branch feat?").
		SetCheck("Force delete", false, checkStyle).
		SetCheckChangedFunc(func(checked bool) {
			checkEvents = append(checkEvents, checked)
		}).
		SetButtons([]string{"Cancel", "Delete"}).
		SetDoneFunc(func(idx int, label string) {
			doneIdx = idx
			doneLabel = label
		})

	modal.Draw(screen)

	// 点击复选框右侧的标签文字，也应能切换勾选状态并触发回调。
	labelText := modal.Form.GetFormItem(1).(*formCheck).label
	lx, ly, lw, _ := labelText.GetRect()
	if lw == 0 {
		t.Fatal("formCheck label rect width is 0 after Draw")
	}
	sendMouse(modal, tview.MouseLeftDown, lx+1, ly, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !modal.IsChecked() {
		t.Error("clicking checkbox label text did not toggle checked state")
	}
	if len(checkEvents) != 1 || !checkEvents[0] {
		t.Errorf("checkChanged events = %v, want [true]", checkEvents)
	}

	// 点击标签文字之外不应误触发勾选切换。
	sendMouse(modal, tview.MouseLeftDown, lx+lw+2, ly, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !modal.IsChecked() || len(checkEvents) != 1 {
		t.Errorf("clicking outside label toggled check: checked=%v events=%v", modal.IsChecked(), checkEvents)
	}

	// 通过 Form 正常获取焦点并切到第一个按钮，按钮之间的方向键应转换成 Tab / Backtab 移动焦点，Esc 仍能关闭弹窗。
	btn0 := modal.GetButton(0)
	btn1 := modal.GetButton(1)
	modal.SetFocus(modal.GetFormItemCount())
	focus.set(modal)
	if !btn0.HasFocus() {
		t.Fatal("modal.SetFocus did not focus first button")
	}
	sendKey(modal, tcell.KeyRight, 0, tcell.ModNone, focus.set)
	if !btn1.HasFocus() {
		t.Error("KeyRight on first button did not move focus to second button")
	}
	sendKey(modal, tcell.KeyLeft, 0, tcell.ModNone, focus.set)
	if !btn0.HasFocus() {
		t.Error("KeyLeft on second button did not move focus back to first button")
	}
	sendKey(modal, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	if !btn1.HasFocus() {
		t.Error("KeyDown on first button did not move focus to second button")
	}
	sendKey(modal, tcell.KeyUp, 0, tcell.ModNone, focus.set)
	if !btn0.HasFocus() {
		t.Error("KeyUp on second button did not move focus back to first button")
	}

	sendKey(modal, tcell.KeyEscape, 0, tcell.ModNone, focus.set)
	if doneIdx != -1 || doneLabel != "" {
		t.Errorf("Esc on button = (%d, %q), want (-1, \"\")", doneIdx, doneLabel)
	}
}
