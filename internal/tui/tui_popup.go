package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: popup

// setupPrompt 给确认弹窗铺上无边框浮层底色，并作为独立页面打开。
// Modal 默认用蓝色 ContrastBackgroundColor 并带边框，Box 和按钮都需要单独覆盖。
func (t *TUI) setupPrompt(name string, prompt *tview.Modal) {
	prompt.SetBackgroundColor(colorPopup.cell)
	prompt.Box.SetBackgroundColor(colorPopup.cell).
		SetBorder(false).
		SetBorderPadding(1, 1, 1, 1)
	prompt.SetTextColor(colorText.cell)
	prompt.SetButtonStyle(tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell))
	prompt.SetButtonActivatedStyle(tcell.StyleDefault.
		Background(colorAccent.cell).
		Foreground(colorOnAccent.cell).
		Bold(true))

	t.promptVisible = true
	t.openPopup(name, prompt, prompt)
}

// openPopup 记录打开前的焦点，并把弹窗页面覆盖到主界面上。
// page 是添加到 Pages 的容器，focus 是实际接收键盘的控件；两者相同时传同一个值。
// marquee 是该弹窗内启用悬停跑马灯与行尾渐隐的列表控件。
// 弹窗下面先垫一层 backdropView：把背后主界面压暗，并吞掉弹窗未消费的鼠标事件，
// 防止 MouseLeftUp / MouseLeftClick 等穿透到下面的列表。
func (t *TUI) openPopup(name string, page, focus tview.Primitive, marquee ...marqueeView) {
	t.stopMarquee()
	if t.returnFocus == nil {
		t.returnFocus = t.app.GetFocus()
	}

	t.popupMarquee = marquee
	t.root.AddPage(name+"-backdrop", newBackdropView(), true, true)
	t.root.AddPage(name, page, true, true)
	t.app.SetFocus(focus)
}

// closePopup 关闭弹窗页面，并把焦点还给打开前的控件。
// 打开时焦点为空时，回到当前 tab 的列表。
func (t *TUI) closePopup(name string) {
	t.stopMarquee()
	t.popupMarquee = nil
	t.root.RemovePage(name)
	t.root.RemovePage(name + "-backdrop")
	if t.returnFocus != nil {
		t.app.SetFocus(t.returnFocus)
		t.returnFocus = nil
		return
	}
	if t.activeTab == tabChange {
		t.app.SetFocus(t.changeList)
	} else {
		t.app.SetFocus(t.commitList)
	}
}

// popupVisible 表示有弹窗正在显示；用于屏蔽底层快捷键和防止弹窗叠加。
func (t *TUI) popupVisible() bool {
	return t.helpVisible || t.promptVisible || t.rebaseVisible || t.rewordVisible || t.historyVisible || t.commitVisible || t.paletteVisible || t.consoleVisible
}

// fixWideOverlaps 让被弹窗压住半个格子的宽字符让位。
// tcell 画宽字符时会连它的第二格一起跳过（tScreen.draw 里 x += width-1），
// 第二格如果被后画的弹窗占用，这一格就永远发不到终端，看起来像弹窗边缘缺了一段。
// tview 画出来的宽字符第二格都是空格，且 backdropView 会把未遮挡宽字符的两格都压成 backdropDimStyle
// （开启 OSC 11 背景同步后，tuiScreen.SetContent 会把 colorCanvas 改写为 ColorDefault）；
// 因此第二格是非空格，或第一格为遮罩暗灰样式而第二格样式已被无边框弹窗空格改写时，均视为被覆盖。
func (t *TUI) fixWideOverlaps(screen tcell.Screen) {
	dimDefault := backdropDimStyle.Background(tcell.ColorDefault)
	width, height := screen.Size()
	for y := 0; y < height; y++ {
		for x := 0; x < width-1; x++ {
			_, _, style, cellWidth := screen.GetContent(x, y)
			if cellWidth < 2 {
				continue
			}
			mainc, _, nextStyle, _ := screen.GetContent(x+1, y)
			if mainc != ' ' || ((style == backdropDimStyle || style == dimDefault) && nextStyle != style) {
				screen.SetContent(x, y, ' ', nil, style)
			}
		}
	}
}

// MARK: help

// openHelp 弹出快捷键帮助窗口。
func (t *TUI) openHelp() {
	if t.root == nil || t.popupVisible() {
		return
	}

	help := newTextView()
	help.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false).
		SetText(renderKeyBindings())
	help.SetBackgroundColor(colorPanelFocus.cell)

	hint := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText(colorMuted.markup("j/k or ↑/↓ scroll · esc/q close"))
	hint.SetBackgroundColor(colorPanelFocus.cell)

	// 提示固定在顶部，只有下面的快捷键列表随内容滚动；提示上下各留一行空行。
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(hint, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(help, 0, 1, true)

	bodyPanel := newPanelView().
		SetPadding(1, 3, 3).
		SetBackgroundColor(colorPanelFocus.cell).
		SetContent(body)

	// 左右按比例留白，窄终端下也能保留足够的说明宽度。
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 10, 0, false).
		AddItem(bodyPanel, 0, 1, true).
		AddItem(nil, 10, 0, false)

	popup := tview.NewFlex().
		AddItem(nil, 0, 2, false).
		AddItem(inner, 0, 3, true).
		AddItem(nil, 0, 2, false)

	t.helpVisible = true
	t.openPopup("help", popup, help)
}

// closeHelp 关闭快捷键帮助弹窗。
func (t *TUI) closeHelp() {
	if !t.helpVisible {
		return
	}
	t.helpVisible = false
	t.closePopup("help")
}

// MARK: console

// openConsole 打开 Debug 控制台，展示最近记录的状态信息。
func (t *TUI) openConsole() {
	if !t.Debug || t.root == nil || t.popupVisible() {
		return
	}

	view := newConsoleView(t.DebugLog, t.Repaint)

	t.consoleView = view
	t.consoleVisible = true
	t.openPopup("console", view.view, view.text)
}

// closeConsole 关闭 Debug 控制台。
func (t *TUI) closeConsole() {
	if !t.consoleVisible {
		return
	}
	t.consoleVisible = false
	t.consoleView = nil
	t.closePopup("console")
}
