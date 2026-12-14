package tui

import (
	"slices"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func newPopupTestTUI(debug bool) *TUI {
	commitList := newListView(tcell.StyleDefault, tcell.StyleDefault)
	changeList := newTreeView()
	root := tview.NewPages().AddPage("main", tview.NewBox(), true, true)
	session := core.NewSession(debug)
	return &TUI{
		State:      &core.State{},
		Session:    &session,
		app:        tview.NewApplication(),
		root:       root,
		commitList: commitList,
		changeList: changeList,
		activeTab:  tabCommit,
	}
}

func TestPopupFocusStackAndPages(t *testing.T) {
	tu := newPopupTestTUI(false)
	tu.app.SetFocus(tu.commitList)

	modal := tview.NewModal().SetText("Delete branch?")
	tu.setupPrompt("confirm", modal)

	if !tu.popupVisible() || !tu.promptVisible {
		t.Fatal("setupPrompt did not mark prompt visible")
	}
	if !tu.root.HasPage("confirm") || !tu.root.HasPage("confirm-backdrop") {
		t.Error("setupPrompt missing confirm or backdrop page")
	}
	if !modal.HasFocus() {
		t.Errorf("modal did not receive focus (app focus = %T)", tu.app.GetFocus())
	}
	if tu.returnFocus != tu.commitList {
		t.Errorf("returnFocus = %v, want commitList", tu.returnFocus)
	}

	// 关闭弹窗应同时移走内容页与 backdrop 页，并恢复打开前的焦点。
	tu.promptVisible = false
	tu.closePopup("confirm")
	if tu.root.HasPage("confirm") || tu.root.HasPage("confirm-backdrop") {
		t.Error("closePopup did not remove pages")
	}
	if tu.app.GetFocus() != tu.commitList || tu.returnFocus != nil {
		t.Errorf("focus after close = %v (returnFocus=%v), want commitList, nil", tu.app.GetFocus(), tu.returnFocus)
	}

	// 若打开弹窗时没有记录原焦点，关闭后按 activeTab 回退到当前 tab 主列表。
	tu.app.SetFocus(nil)
	tu.activeTab = tabChange
	tu.openPopup("orphan", tview.NewBox(), tview.NewBox())
	tu.closePopup("orphan")
	if tu.app.GetFocus() != tu.changeList {
		t.Errorf("fallback focus on tabChange = %v, want changeList", tu.app.GetFocus())
	}

	tu.app.SetFocus(nil)
	tu.activeTab = tabCommit
	tu.openPopup("orphan2", tview.NewBox(), tview.NewBox())
	tu.closePopup("orphan2")
	if tu.app.GetFocus() != tu.commitList {
		t.Errorf("fallback focus on tabCommit = %v, want commitList", tu.app.GetFocus())
	}
}

func TestFixWideOverlaps(t *testing.T) {
	screen := newTestScreen(t, 12, 3)
	style := tcell.StyleDefault.Foreground(colorText.cell).Background(colorPanel.cell)

	// 在 (2,1) 画双宽汉字“中”（占 2、3 列，3 列为空格），在 (6,1) 画双宽汉字“文”。
	screen.SetContent(2, 1, '中', nil, style)
	screen.SetContent(3, 1, ' ', nil, style)
	screen.SetContent(6, 1, '文', nil, style)
	screen.SetContent(7, 1, ' ', nil, style)

	// 模拟上层弹窗边框覆盖到“中”的第二格（第 3 列）。
	screen.SetContent(3, 1, '│', nil, style)

	tu := newPopupTestTUI(false)
	tu.fixWideOverlaps(screen)

	if r, _ := cellAt(screen, 2, 1); r != ' ' {
		t.Errorf("overlapped wide lead cell = %q, want space", r)
	}
	if r, _ := cellAt(screen, 3, 1); r != '│' {
		t.Errorf("overlapping border cell = %q, want '│'", r)
	}
	if r, _ := cellAt(screen, 6, 1); r != '文' {
		t.Errorf("untouched wide cell = %q, want '文'", r)
	}
}

func TestHelpAndConsolePopupGuards(t *testing.T) {
	// 非 Debug 模式下打开控制台直接忽略。
	plain := newPopupTestTUI(false)
	plain.openConsole()
	if plain.consoleVisible || plain.root.HasPage("console") {
		t.Error("openConsole should be ignored when Debug is false")
	}

	// Debug 模式下：打开帮助弹窗后不允许叠加控制台；关闭帮助后可打开并正常关闭控制台。
	tu := newPopupTestTUI(true)
	tu.app.SetFocus(tu.commitList)
	tu.openHelp()
	if !tu.helpVisible || !tu.root.HasPage("help") || !tu.root.HasPage("help-backdrop") {
		t.Fatal("openHelp did not open help popup")
	}

	tu.openConsole()
	if tu.consoleVisible || tu.root.HasPage("console") {
		t.Error("openConsole stacked over visible help popup")
	}

	tu.closeHelp()
	if tu.helpVisible || tu.root.HasPage("help") || tu.app.GetFocus() != tu.commitList {
		t.Errorf("closeHelp state: visible=%v page=%v focus=%v", tu.helpVisible, tu.root.HasPage("help"), tu.app.GetFocus())
	}

	tu.openConsole()
	if !tu.consoleVisible || tu.consoleView == nil || tu.app.GetFocus() != tu.consoleView.text {
		t.Fatalf("openConsole did not focus consoleView.text: visible=%v view=%v", tu.consoleVisible, tu.consoleView)
	}
	tu.closeConsole()
	if tu.consoleVisible || tu.consoleView != nil || tu.root.HasPage("console") || tu.app.GetFocus() != tu.commitList {
		t.Errorf("closeConsole state: visible=%v view=%v page=%v", tu.consoleVisible, tu.consoleView, tu.root.HasPage("console"))
	}
}

func TestCommandPalettePopupLifecycleAndExecution(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.app.SetFocus(tu.commitList)

	tu.openPalette()
	if !tu.paletteVisible || tu.paletteView == nil || !tu.popupVisible() {
		t.Fatal("openPalette did not open palette popup")
	}
	if !tu.root.HasPage("palette") || !tu.root.HasPage("palette-backdrop") {
		t.Error("openPalette missing palette or backdrop page")
	}
	if !tu.paletteView.input.HasFocus() {
		t.Errorf("palette focus = %T, want input", tu.app.GetFocus())
	}
	if got := tu.focusChain(); !slices.Equal(got, tu.paletteView.focusables()) {
		t.Errorf("palette focusChain = %v, want %v", got, tu.paletteView.focusables())
	}
	// 面板打开时不允许再次打开或叠加其他弹窗。
	tu.openPalette()
	tu.openHelp()
	if tu.helpVisible || !tu.paletteVisible {
		t.Error("palette allowed another popup to stack over it")
	}

	// q 是输入框的过滤字符，不会关闭面板。
	tu.paletteView.input.SetText("q", false)
	if !tu.paletteVisible || len(tu.paletteView.filtered) != 1 {
		t.Fatalf("typing q closed palette or did not filter: visible=%v filtered=%v", tu.paletteVisible, tu.paletteView.filtered)
	}
	if desc := tu.paletteView.commands[tu.paletteView.filtered[0]].desc; desc != "Quit" {
		t.Errorf("filter q matched %q, want Quit", desc)
	}

	// 关闭后移除页面并恢复打开前的焦点。
	tu.closePalette()
	if tu.paletteVisible || tu.paletteView != nil || tu.root.HasPage("palette") || tu.root.HasPage("palette-backdrop") {
		t.Error("closePalette did not clear palette state/pages")
	}
	if !tu.commitList.HasFocus() {
		t.Errorf("focus after closePalette = %T, want commitList", tu.app.GetFocus())
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// commit tab 下 Toggle amend 不可用：Enter 不执行也不关闭面板。
	tu.openPalette()
	tu.paletteView.input.SetText("amend", false)
	if len(tu.paletteView.filtered) != 1 {
		t.Fatalf("amend filter = %v, want one command", tu.paletteView.filtered)
	}
	amendCommand := tu.paletteView.commands[tu.paletteView.filtered[0]]
	if amendCommand.available == nil || amendCommand.available() {
		t.Fatal("Toggle amend should be unavailable on commit tab")
	}
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if !tu.paletteVisible || tu.amendCheck.IsChecked() {
		t.Errorf("disabled command executed: visible=%v amend=%v", tu.paletteVisible, tu.amendCheck.IsChecked())
	}
	tu.closePalette()

	// 切到 change tab 后相同命令可用，Enter 关闭面板并切换 Amend。
	tu.activeTab = tabChange
	tu.app.SetFocus(tu.changeList)
	tu.openPalette()
	tu.paletteView.input.SetText("amend", false)
	tu.paletteView.list.SetCurrentItem(0)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.amendCheck.IsChecked() {
		t.Errorf("amend command execution: visible=%v amend=%v", tu.paletteVisible, tu.amendCheck.IsChecked())
	}
	if !tu.changeList.HasFocus() {
		t.Errorf("focus after amend command = %T, want changeList", tu.app.GetFocus())
	}

	// Show help 先关闭面板再打开帮助，不能被 popupVisible 挡掉。
	tu.app.SetFocus(tu.changeList)
	tu.openPalette()
	tu.paletteView.input.SetText("Show help", false)
	tu.paletteView.list.SetCurrentItem(0)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.helpVisible || !tu.root.HasPage("help") {
		t.Errorf("help command execution: palette=%v help=%v page=%v", tu.paletteVisible, tu.helpVisible, tu.root.HasPage("help"))
	}
	tu.closeHelp()

	// 可用性随全局状态变化：Stash/Toggle amend 跟随 tab，Continue/Abort 跟随未完成操作。
	find := func(commands []paletteCommand, desc string) paletteCommand {
		t.Helper()
		for _, command := range commands {
			if command.desc == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteCommand{}
	}
	tu.activeTab = tabCommit
	commands := tu.paletteCommands()
	if find(commands, "Stash local changes").available() || find(commands, "Toggle amend").available() {
		t.Error("change-tab commands should be unavailable on commit tab")
	}
	if find(commands, "Continue unfinished operation").available() || find(commands, "Abort unfinished operation").available() {
		t.Error("continue/abort should be unavailable without in-progress operation")
	}
	tu.activeTab = tabChange
	tu.Rebasing = true
	commands = tu.paletteCommands()
	if !find(commands, "Stash local changes").available() || !find(commands, "Toggle amend").available() {
		t.Error("change-tab commands should be available on change tab")
	}
	if !find(commands, "Continue unfinished operation").available() || !find(commands, "Abort unfinished operation").available() {
		t.Error("continue/abort should be available while rebasing")
	}
}
