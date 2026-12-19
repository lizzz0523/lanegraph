package tui

import (
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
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

	// 无边框弹窗用带弹窗背景的空格覆盖宽字符第二格时（含 OSC 11 改写为 ColorDefault 的场景），也必须让位；
	// 未被覆盖的遮罩宽字符与弹窗内部带不同背景高亮的宽字符都不能误删。
	for _, bgSynced := range []bool{false, true} {
		sim := newTestScreen(t, 12, 3)
		var s tcell.Screen = sim
		if bgSynced {
			ts := &tuiScreen{Screen: sim}
			ts.bgSynced.Store(true)
			s = ts
		}

		panelStyle := tcell.StyleDefault.Foreground(colorText.cell).Background(colorPanel.cell)
		for x := 0; x < 12; x++ {
			s.SetContent(x, 1, ' ', nil, panelStyle)
		}
		s.SetContent(0, 1, '先', nil, panelStyle)
		s.SetContent(1, 1, ' ', nil, panelStyle)
		s.SetContent(2, 1, '关', nil, panelStyle)
		s.SetContent(3, 1, ' ', nil, panelStyle)

		backdrop := newBackdropView()
		backdrop.SetRect(0, 0, 12, 3)
		backdrop.Draw(s)

		popupStyle := tcell.StyleDefault.Foreground(colorText.cell).Background(colorPanel.cell)
		for x := 3; x < 12; x++ {
			s.SetContent(x, 1, ' ', nil, popupStyle)
		}
		highlightStyle := tcell.StyleDefault.Foreground(colorText.cell).Background(colorHighlight.cell)
		s.SetContent(4, 1, '汉', nil, highlightStyle)
		s.SetContent(5, 1, ' ', nil, popupStyle)

		tu.fixWideOverlaps(s)

		if r, _ := cellAt(s, 0, 1); r != '先' {
			t.Errorf("bgSynced=%v: uncovered backdrop wide cell = %q, want '先'", bgSynced, r)
		}
		if r, st := cellAt(s, 2, 1); r != ' ' || st != backdropDimStyle {
			t.Errorf("bgSynced=%v: half-covered backdrop wide cell = (%q, %v), want (' ', %v)", bgSynced, r, st, backdropDimStyle)
		}
		r, _ := cellAt(s, 3, 1)
		if bg := cellBG(s, 3, 1); r != ' ' || bg != colorPanel.cell {
			t.Errorf("bgSynced=%v: popup left edge cell = (%q, %v), want (' ', colorPanel)", bgSynced, r, bg)
		}
		if r, _ := cellAt(s, 4, 1); r != '汉' {
			t.Errorf("bgSynced=%v: popup internal wide cell = %q, want '汉'", bgSynced, r)
		}
	}

	// backdropView 遇到 U+10EEEE 占位符必须改写为空格并清空组合符，避免破坏前景色编码的 imageID。
	origCond := runewidth.DefaultCondition.EastAsianWidth
	origPkg := runewidth.EastAsianWidth
	runewidth.DefaultCondition.EastAsianWidth = false
	runewidth.EastAsianWidth = false
	t.Cleanup(func() {
		runewidth.DefaultCondition.EastAsianWidth = origCond
		runewidth.EastAsianWidth = origPkg
	})
	imgScreen := newTestScreen(t, 6, 2)
	idStyle := tcell.StyleDefault.Foreground(imageIDColor(0x010203)).Background(colorPanel.cell)
	imgScreen.SetContent(1, 0, imagePlaceholder, []rune{imageDiacritics[0], imageDiacritics[0]}, idStyle)
	imgScreen.SetContent(2, 0, imagePlaceholder, nil, idStyle)
	bd := newBackdropView()
	bd.SetRect(0, 0, 6, 2)
	bd.Draw(imgScreen)
	for _, x := range []int{1, 2} {
		mainc, combc, st, _ := imgScreen.GetContent(x, 0)
		if mainc != ' ' || len(combc) != 0 || st != backdropDimStyle {
			t.Errorf("backdrop placeholder cell (%d,0) = (%U, comb=%v, %v), want (' ', empty, %v)", x, mainc, combc, st, backdropDimStyle)
		}
	}
}

func TestHelpPopupWidth(t *testing.T) {
	tu := newPopupTestTUI(false)
	tu.root.SetRect(0, 0, 120, 40)
	tu.openHelp()

	view, ok := tu.root.GetPage("help").(*helpView)
	if !ok {
		t.Fatalf("help page = %T, want *helpView", tu.root.GetPage("help"))
	}

	screen := newTestScreen(t, 120, 40)
	tu.root.Draw(screen)
	if x, y, w, h := view.GetRect(); x != 8 || y != 0 || w != 104 || h != 40 {
		t.Errorf("help rect = (%d, %d, %d, %d), want (8, 0, 104, 40)", x, y, w, h)
	}

	// 窄屏下宽度收缩到屏幕宽度。
	tu.root.SetRect(0, 0, 80, 24)
	screen = newTestScreen(t, 80, 24)
	tu.root.Draw(screen)
	if x, _, w, _ := view.GetRect(); x != 0 || w != 80 {
		t.Errorf("narrow help rect x, width = (%d, %d), want (0, 80)", x, w)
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
