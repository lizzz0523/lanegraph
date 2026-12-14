package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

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
		v.list.SetMarqueeFunc(nil)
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
	v.list.SetMarqueeFunc(func(item, line int) (marqueeLabel, bool) {
		if line != 1 || item < 0 || item >= len(commits) {
			return marqueeLabel{}, false
		}
		return marqueeLabel{prefix: " ", text: commits[item].Subject, bold: true}, true
	})
	v.list.SetCurrentItem(0)
}

// SetError 清空历史列表并在 diff 面板显示错误。
func (v *historyView) SetError(message string) {
	v.listPanel.SetTitle("History")
	v.list.SetItems(nil)
	v.list.SetMarqueeFunc(nil)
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

// MARK: palette

// paletteItem 是命令面板中的一个条目；children 非 nil 时表示下一级条目。
type paletteItem struct {
	label      string
	labelStyle func(label string) string // 可选，把纯文本 label 转成带 tview 标记的展示文本
	shortcut   string
	available  func() bool
	children   func() []paletteItem
	execute    func()
}

type paletteFrame struct {
	items    []paletteItem
	filtered []int
	query    string
	current  int
}

// paletteView 是命令面板弹窗：上方是搜索输入框，下方是当前层级的条目列表。
type paletteView struct {
	*tview.Flex

	input      *textArea
	inputPanel *panelView
	list       *listView
	listPanel  *panelView

	stack []paletteFrame

	rowWidth   int
	inputLock  bool
	onActivate func(execute func())
}

func newPaletteView(items []paletteItem, selectedStyle tcell.Style, onActivate func(execute func())) *paletteView {
	p := &paletteView{
		stack:      []paletteFrame{{items: items}},
		rowWidth:   -1,
		onActivate: onActivate,
	}

	elementStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell)

	input := newTextArea()
	input.SetPlaceholder("Search").
		SetPlaceholderStyle(elementStyle.Foreground(colorMuted.cell)).
		SetTextStyle(elementStyle).
		SetSelectedStyle(selectedStyle)
	input.SetBackgroundColor(colorElement.cell)
	input.SetChangedFunc(func() {
		if p.inputLock {
			return
		}
		p.SetQuery(input.GetText())
	})
	input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyUp:
			p.list.move(-1)
			return nil
		case tcell.KeyDown:
			p.list.move(1)
			return nil
		case tcell.KeyPgUp:
			p.list.move(-p.list.pageItems())
			return nil
		case tcell.KeyPgDn:
			p.list.move(p.list.pageItems())
			return nil
		case tcell.KeyHome:
			p.list.SetCurrentItem(0)
			return nil
		case tcell.KeyEnd:
			p.list.SetCurrentItem(len(p.top().filtered) - 1)
			return nil
		case tcell.KeyEnter:
			p.activate()
			return nil
		}
		return event
	})

	inputPanel := newPanelView().
		SetBackgroundColor(colorElement.cell).
		SetFocusBackgroundColor(colorElementFocus.cell).
		SetContent(input)

	list := newListView(selectedStyle, tcell.StyleDefault)
	list.SetHoverEnabled(false)
	list.SetActivatedFunc(p.activate)

	listPanel := newPanelView().
		SetContent(list)

	flex := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(inputPanel, 3, 0, false).
		AddItem(listPanel, 0, 1, true)
	flex.Box = tview.NewBox().SetBackgroundColor(colorPopup.cell)

	p.Flex = flex
	p.input = input
	p.inputPanel = inputPanel
	p.list = list
	p.listPanel = listPanel
	p.SetQuery("")
	return p
}

func (p *paletteView) Draw(screen tcell.Screen) {
	screenWidth, screenHeight := screen.Size()
	width := min(80, screenWidth)
	if width <= 0 || screenHeight <= 0 {
		return
	}

	maxHeight := screenHeight / 2
	// 输入 panel 高 3 行，list panel 上下默认各留 1 行 padding；无结果时保留一行显示占位。
	height := 3 + 2 + max(len(p.top().filtered), 1)
	height = min(height, maxHeight)
	if height <= 0 {
		return
	}

	x := (screenWidth - width) / 2
	// 顶部留 1/4 屏高，高度达到上限 1/2 屏高时正好垂直居中。
	y := screenHeight / 4
	if y+height > screenHeight {
		y = max(screenHeight-height, 0)
	}
	p.SetRect(x, y, width, height)

	contentWidth := max(width-2, 1)
	if contentWidth != p.rowWidth {
		p.rowWidth = contentWidth
		p.syncRows()
	}
	p.Flex.Draw(screen)
	if len(p.top().filtered) == 0 {
		lx, ly, lw, lh := p.list.GetInnerRect()
		const noResult = "No Result"
		textWidth := runewidth.StringWidth(noResult)
		if lw >= textWidth && lh > 0 {
			tview.Print(screen, noResult, lx+(lw-textWidth)/2, ly, textWidth, tview.AlignLeft, colorMuted.cell)
		}
	}
}

// SetQuery 按当前层级的条目标签过滤，并让选中项回到第一项。
func (p *paletteView) SetQuery(query string) {
	top := p.top()
	top.query = query
	query = strings.ToLower(strings.TrimSpace(query))
	top.filtered = top.filtered[:0]
	for i, item := range top.items {
		if query == "" || strings.Contains(strings.ToLower(item.label), query) {
			top.filtered = append(top.filtered, i)
		}
	}
	p.rowWidth = -1
	p.syncRows()
	p.list.SetCurrentItem(0)
}

func (p *paletteView) top() *paletteFrame {
	return &p.stack[len(p.stack)-1]
}

func (p *paletteView) syncRows() {
	width := p.rowWidth
	if width <= 0 {
		width = 80 - 2
	}
	p.rowWidth = width

	top := p.top()
	items := make([][]string, 0, len(top.filtered))
	for _, index := range top.filtered {
		item := top.items[index]
		label := item.label
		shortcut := item.shortcut
		available := item.available == nil || item.available()
		marker := ""
		if item.children != nil {
			marker = "›"
		}
		labelColor, shortcutColor := colorText, colorAccent
		if !available {
			labelColor, shortcutColor = colorMuted, colorMuted
		}
		var labelText string
		if available && item.labelStyle != nil {
			labelText = item.labelStyle(label)
		} else {
			labelText = labelColor.markup(tview.Escape(label))
		}
		rightWidth := runewidth.StringWidth(shortcut)
		if marker != "" {
			rightWidth += runewidth.StringWidth(marker)
			if shortcut != "" {
				rightWidth++
			}
		}
		gap := width - 2 - runewidth.StringWidth(label) - rightWidth
		if gap < 1 {
			gap = 1
		}
		line := " " + labelText + strings.Repeat(" ", gap)
		if shortcut != "" {
			line += shortcutColor.markup(tview.Escape(shortcut))
		}
		if marker != "" {
			if shortcut != "" {
				line += " "
			}
			line += colorMuted.markup(tview.Escape(marker))
		}
		line += " "
		items = append(items, []string{line})
	}
	p.list.SetItems(items)
}

func (p *paletteView) activate() {
	top := p.top()
	itemIndex := p.list.CurrentItem()
	if itemIndex < 0 || itemIndex >= len(top.filtered) {
		return
	}
	item := top.items[top.filtered[itemIndex]]
	if item.available != nil && !item.available() {
		return
	}
	if item.children != nil {
		p.pushItems(item.children())
		return
	}
	if p.onActivate != nil {
		p.onActivate(item.execute)
	}
}

func (p *paletteView) setInput(text string) {
	p.inputLock = true
	p.input.SetText(text, true)
	p.inputLock = false
}

func (p *paletteView) pushItems(items []paletteItem) {
	parent := p.top()
	parent.query = p.input.GetText()
	parent.current = p.list.CurrentItem()
	p.stack = append(p.stack, paletteFrame{items: items})
	p.setInput("")
	p.SetQuery("")
}

// popItems 返回上一级并恢复该层的搜索文本和选中项；已在第一级时返回 false。
func (p *paletteView) popItems() bool {
	if len(p.stack) <= 1 {
		return false
	}
	p.stack = p.stack[:len(p.stack)-1]
	top := p.top()
	p.setInput(top.query)
	p.SetQuery(top.query)
	if top.current >= 0 && top.current < len(top.filtered) {
		p.list.SetCurrentItem(top.current)
	}
	return true
}

// focusables 返回 Tab 循环的焦点顺序。
func (p *paletteView) focusables() []tview.Primitive {
	return []tview.Primitive{p.input, p.list}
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

// focusables 返回 Tab 循环的焦点顺序。
func (v *consoleView) focusables() []tview.Primitive {
	return []tview.Primitive{v.text}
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
