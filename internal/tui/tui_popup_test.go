package tui

import (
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
