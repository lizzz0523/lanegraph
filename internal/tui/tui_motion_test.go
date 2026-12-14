package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func newMotionTestTUI(t *testing.T, app *tview.Application) (*TUI, *tview.TreeNode, *tview.TreeNode) {
	t.Helper()
	screen := newTestScreen(t, 20, 8)
	session := core.NewSession(false)

	shortBranch := core.Branch{Name: "main"}
	longBranch := core.Branch{Name: "feature/very-long-branch-name"}

	shortNode := tview.NewTreeNode(branchLabel(shortBranch, core.RefSelectNone, "main", "", "")).
		SetReference(shortBranch).
		SetColor(colorText.cell)
	longNode := tview.NewTreeNode(branchLabel(longBranch, core.RefSelectNone, "main", "", "")).
		SetReference(longBranch).
		SetColor(colorText.cell)

	root := tview.NewTreeNode("")
	root.AddChild(shortNode).AddChild(longNode)

	refList := newTreeView()
	refList.SetBackgroundColor(colorPanel.cell)
	refList.SetRoot(root)
	refList.SetRect(0, 0, 16, 4)
	refList.Draw(screen)

	tu := &TUI{
		State:   &core.State{Refs: core.Refs{HeadBranch: "main"}},
		Session: &session,
		app:     app,
		refList: refList,
	}
	refList.SetMarqueeFunc(func(node *tview.TreeNode) (marqueeLabel, bool) {
		if b, ok := node.GetReference().(core.Branch); ok {
			prefix := branchPrefix(b, tu.RefSelection[b.Name], tu.HeadBranch, tu.syncRef, tu.syncSpinner.frame())
			return marqueeLabel{prefix: prefix, text: refLabel(b.LocalName()), bold: isBranchHead(b, tu.HeadBranch)}, true
		}
		return marqueeLabel{}, false
	})
	t.Cleanup(func() {
		app.QueueUpdate(func() { tu.stopMarquee() })
	})
	return tu, shortNode, longNode
}

func TestTrackHoverDebounceAndReset(t *testing.T) {
	app := startTestApp(t)
	tu, shortNode, longNode := newMotionTestTUI(t, app)

	// 1. 移入树节点会创建 hover 待定定时器；同一行内移动仅更新坐标而不重建定时器。
	var firstHover, sameRowHover, otherRowHover *hover
	app.QueueUpdate(func() {
		tu.trackHover(2, 1) // 第 1 行：longNode
		firstHover = tu.hover
		tu.trackHover(5, 1)
		sameRowHover = tu.hover
		tu.trackHover(2, 0) // 换到第 0 行：shortNode
		otherRowHover = tu.hover
	})
	if firstHover == nil || firstHover.target != (treeTarget{tree: tu.refList, node: longNode}) {
		t.Fatalf("firstHover = %+v, want longNode", firstHover)
	}
	if sameRowHover != firstHover || sameRowHover.x != 5 || sameRowHover.y != 1 {
		t.Errorf("same-row move replaced or missed coords: %+v", sameRowHover)
	}
	if otherRowHover == nil || otherRowHover == firstHover || otherRowHover.target != (treeTarget{tree: tu.refList, node: shortNode}) {
		t.Errorf("row change did not reschedule hover: %+v", otherRowHover)
	}

	// 2. 通过真实的 scheduleHover 定时器等待防抖触发跑马灯；同一节点内移动不停止，移出树区后停止并恢复原文。
	app.QueueUpdate(func() {
		tu.trackHover(2, 1) // 切回第 1 行：longNode
	})
	var m *hoverMarquee
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var playing bool
		app.QueueUpdate(func() {
			if tu.hoverMarquee != nil && tu.hoverMarquee.playing() {
				m = tu.hoverMarquee
				playing = true
			}
		})
		if playing {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m == nil {
		t.Fatal("scheduleHover did not start marquee on longNode within timeout")
	}

	var stillPlaying bool
	app.QueueUpdate(func() {
		tu.trackHover(6, 1) // 仍在 longNode 同行内移动，不应停止
		stillPlaying = tu.hoverMarquee == m && m.playing() && m.x == 6 && m.y == 1
	})
	if !stillPlaying {
		t.Error("moving within same node stopped or replaced active marquee")
	}

	var cleared bool
	app.QueueUpdate(func() {
		tu.trackHover(19, 7) // 移出树矩形
		cleared = tu.hoverMarquee == nil && tu.hover == nil
	})
	if !cleared {
		t.Error("moving outside tree did not stop marquee and clear hover")
	}
	if !strings.Contains(longNode.GetText(), "very-long-branch-name") {
		t.Errorf("stopped marquee did not restore full text: %q", longNode.GetText())
	}

	// 3. 有弹窗打开时不得调度新的悬停。
	var hoverWhenPopup *hover
	app.QueueUpdate(func() {
		tu.helpVisible = true
		tu.trackHover(2, 1)
		hoverWhenPopup = tu.hover
		tu.helpVisible = false
	})
	if hoverWhenPopup != nil {
		t.Error("trackHover should not schedule while popup is visible")
	}
}

func TestMarqueeLabelByReference(t *testing.T) {
	tu := newTestTUI(t, &core.State{
		Refs: core.Refs{HeadBranch: "main"},
	})
	tu.RefSelection = map[string]core.RefSelectMode{"origin/feat/ui": core.RefSelectInclude}

	wtNode := tview.NewTreeNode("").SetReference(core.Worktree{Path: "/tmp/wt-main", Current: true})
	if label, ok := (treeTarget{tree: tu.worktreeList, node: wtNode}).label(); !ok || !label.bold || label.text != "wt-main" || label.prefix == "" {
		t.Errorf("worktree label = (%+v, %v)", label, ok)
	}

	brNode := tview.NewTreeNode("").SetReference(core.Branch{Name: "origin/feat/ui", Remote: true})
	if label, ok := (treeTarget{tree: tu.refList, node: brNode}).label(); !ok || label.bold || label.text != "ui" || label.prefix == "" {
		t.Errorf("remote branch label = (%+v, %v)", label, ok)
	}

	headNode := tview.NewTreeNode("").SetReference(core.Branch{Name: "main"})
	if label, ok := (treeTarget{tree: tu.refList, node: headNode}).label(); !ok || !label.bold || label.text != "main" {
		t.Errorf("head branch label = (%+v, %v)", label, ok)
	}

	tagNode := tview.NewTreeNode("").SetReference(core.Tag{Name: "v1.2[rc]"})
	if label, ok := (treeTarget{tree: tu.refList, node: tagNode}).label(); !ok || label.bold || label.prefix != "" || label.text != "v1.2[rc]" {
		t.Errorf("tag label = (%+v, %v)", label, ok)
	}

	stashNode := tview.NewTreeNode("").SetReference(core.Stash{Name: "stash@{0}", Subject: "WIP"})
	if label, ok := (treeTarget{tree: tu.refList, node: stashNode}).label(); !ok || label.bold || label.prefix != "" || label.text != "WIP" {
		t.Errorf("stash label = (%+v, %v)", label, ok)
	}

	folderNode := tview.NewTreeNode("").SetReference(folder{key: "a", name: "a"})
	if _, ok := (treeTarget{tree: tu.refList, node: folderNode}).label(); ok {
		t.Error("folder node should not be marquee-able")
	}
}

func TestDrawMarqueeFadingSelective(t *testing.T) {
	screen := newTestScreen(t, 20, 6)
	session := core.NewSession(false)

	shortBranch := core.Branch{Name: "main"}
	longBranch := core.Branch{Name: "feature/very-long-branch-name"}

	shortNode := tview.NewTreeNode("main").SetReference(shortBranch).SetColor(colorText.cell)
	longNode := tview.NewTreeNode("feature/very-long-branch-name").SetReference(longBranch).SetColor(colorText.cell)

	root := tview.NewTreeNode("")
	root.AddChild(shortNode).AddChild(longNode)

	refList := newTreeView()
	refList.SetBackgroundColor(colorPanel.cell)
	refList.SetRoot(root)
	refList.SetRect(0, 0, 16, 4)
	refList.Draw(screen)

	tu := &TUI{
		State:   &core.State{},
		Session: &session,
		refList: refList,
	}
	tu.drawMarqueeFading(screen)

	// 第 0 行（"main"，宽度未超出 16）：不应被渐隐压暗。
	if fg := cellFG(screen, 3, 0); fg != colorText.cell {
		t.Errorf("short row fg = %v, want untouched colorText", fg)
	}

	// 第 1 行（"feature/very-long-branch-name"，超出 16 列）：右边缘列必须被压暗。
	rText, _, _ := colorText.cell.RGB()
	rFadeLeft, _, _ := cellFG(screen, 12, 1).RGB()
	rFadeRight, _, _ := cellFG(screen, 15, 1).RGB()
	if !(rText > rFadeLeft && rFadeLeft > rFadeRight) {
		t.Errorf("overflow row fade R channels = (text=%d, col12=%d, col15=%d), expected progressive dimming", rText, rFadeLeft, rFadeRight)
	}
}

func TestPopupMarqueeHistory(t *testing.T) {
	app := startTestApp(t)
	screen := newTestScreen(t, 100, 20)
	session := core.NewSession(false)

	longNode := tview.NewTreeNode("feature/very-long-branch-name").SetColor(colorText.cell)
	refRoot := tview.NewTreeNode("")
	refRoot.AddChild(longNode)
	refList := newTreeView()
	refList.SetBackgroundColor(colorPanel.cell)
	refList.SetRoot(refRoot)
	refList.SetRect(0, 0, 16, 4)
	refList.Draw(screen)

	commits := []core.Commit{
		{Hash: "aaa", Author: "Alice", Date: time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC), Subject: "selected: [red] very-long-commit-subject-overflowing-edge"},
		{Hash: "bbb", Author: "Bob", Date: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC), Subject: "short"},
		{Hash: "ccc", Author: "Carol", Date: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Subject: "unselected: very-long-commit-subject-overflowing-edge"},
	}
	hv := newHistoryView(
		"a.go",
		tcell.StyleDefault.Background(colorSelection.cell),
		func() string { return "Unified" },
		func() {}, func() {}, func() {}, func() {}, func() {}, func(int) {}, func() {},
	)
	hv.SetCommits(commits)
	hv.view.SetRect(0, 0, 100, 20)
	hv.view.Draw(screen)

	tu := &TUI{
		State:          &core.State{},
		Session:        &session,
		app:            app,
		root:           tview.NewPages(),
		tasks:          *newTestTasks(t, nil, nil),
		returnFocus:    refList,
		refList:        refList,
		historyView:    hv,
		historyPopup:   &historyPopup{commits: commits},
		historyVisible: true,
		popupMarquee:   []marqueeView{hv.list},
	}
	t.Cleanup(func() {
		app.QueueUpdate(func() { tu.stopMarquee() })
	})
	lx, ly, lw, _ := hv.list.GetInnerRect()

	// 1. 仅提交信息的 subject 行可跑马灯，转义方括号保留原文；header 与越界项返回 false。
	wantTarget := listTarget{list: hv.list, item: 0, line: 1}
	if label, ok := wantTarget.label(); !ok || !label.bold || label.prefix != " " || label.text != commits[0].Subject {
		t.Errorf("history listTarget.label = (%+v, %v)", label, ok)
	}
	if _, ok := (listTarget{list: hv.list, item: 0, line: 0}).label(); ok {
		t.Error("header line should not be marquee-able")
	}
	if _, ok := (listTarget{list: hv.list, item: 5, line: 1}).label(); ok {
		t.Error("out-of-range item should not be marquee-able")
	}

	// 2. 弹窗打开时只对 popupMarquee 列表（且按选中/未选中背景区分）做行尾渐隐，不渐隐底层树，清空后停止渐隐。
	tu.drawMarqueeFading(screen)
	if fg := cellFG(screen, 15, 0); fg != colorText.cell {
		t.Errorf("background refList was faded while history popup visible: fg=%v", fg)
	}

	rText, _, _ := colorText.cell.RGB()
	rSelBG, _, _ := colorSelection.cell.RGB()
	rSelFadeLeft, _, _ := cellFG(screen, lx+lw-4, ly+1).RGB()
	rSelFadeRight, _, _ := cellFG(screen, lx+lw-1, ly+1).RGB()
	if !(rText > rSelFadeLeft && rSelFadeLeft > rSelFadeRight && rSelFadeRight >= rSelBG) {
		t.Errorf("selected subject fade R = (text=%d, left=%d, right=%d, selBG=%d)", rText, rSelFadeLeft, rSelFadeRight, rSelBG)
	}
	if fg := cellFG(screen, lx+3, ly+4); fg != colorText.cell {
		t.Errorf("short subject cell fg = %v, want untouched colorText", fg)
	}
	rFadeLeft, _, _ := cellFG(screen, lx+lw-4, ly+7).RGB()
	rFadeRight, _, _ := cellFG(screen, lx+lw-1, ly+7).RGB()
	if !(rText > rFadeLeft && rFadeLeft > rFadeRight) {
		t.Errorf("unselected subject fade R = (text=%d, left=%d, right=%d)", rText, rFadeLeft, rFadeRight)
	}

	hv.view.Draw(screen)
	tu.popupMarquee = nil
	tu.drawMarqueeFading(screen)
	if fg := cellFG(screen, lx+lw-1, ly+7); fg != colorText.cell {
		t.Errorf("history list faded when popup marquee views cleared: fg=%v, want colorText", fg)
	}
	tu.popupMarquee = []marqueeView{hv.list}

	// 3. 弹窗期间屏蔽底层树命中，仅 history subject 行响应悬停，showHistory / closeHistory 均停止跑马灯并清理状态。
	app.QueueUpdate(func() {
		tu.trackHover(2, 0) // 底层 refList
		if tu.hover != nil {
			t.Errorf("expected nil hover on background refList, got %+v", tu.hover)
		}
		tu.trackHover(lx+1, ly)   // 第 0 项 header 行
		tu.trackHover(lx+1, ly+2) // gap 空行
		if tu.hover != nil {
			t.Errorf("expected nil hover on header/gap line, got %+v", tu.hover)
		}
		if tu.inMarqueeArea(2, 0) || !tu.inMarqueeArea(lx+1, ly+1) {
			t.Errorf("inMarqueeArea mismatch: refList=%v historyList=%v", tu.inMarqueeArea(2, 0), tu.inMarqueeArea(lx+1, ly+1))
		}
		tu.trackHover(lx+1, ly+1)
		if tu.hover == nil || tu.hover.target != wantTarget {
			t.Errorf("hover on history subject = %+v, want target %+v", tu.hover, wantTarget)
		}
		tu.stopMarquee()
	})

	wantBase := " " + colorText.markup(tview.Escape(commits[0].Subject), true)
	app.QueueUpdate(func() {
		tu.startMarquee(wantTarget, lx+1, ly+1, lw)
		if tu.hoverMarquee == nil || !tu.hoverMarquee.playing() {
			t.Fatal("startMarquee did not start on history subject")
		}
		tu.showHistory(historyRequest{path: "a.go"}, commits, nil)
	})
	if tu.hoverMarquee != nil || hv.list.items[0][1] != wantBase {
		t.Errorf("showHistory did not stop/restore marquee: marquee=%v text=%q", tu.hoverMarquee, hv.list.items[0][1])
	}

	app.QueueUpdate(func() {
		tu.startMarquee(wantTarget, lx+1, ly+1, lw)
		if tu.hoverMarquee == nil || !tu.hoverMarquee.playing() {
			t.Fatal("startMarquee did not start before closeHistory")
		}
		tu.closeHistory()
	})
	if tu.hoverMarquee != nil || hv.list.items[0][1] != wantBase {
		t.Errorf("closeHistory did not stop/restore marquee: marquee=%v text=%q", tu.hoverMarquee, hv.list.items[0][1])
	}
	if tu.popupMarquee != nil {
		t.Errorf("closeHistory did not clear popupMarquee: %v", tu.popupMarquee)
	}

	// 4. 清空历史列表后会解除跑马灯回调。
	hv.SetCommits(nil)
	if _, ok := wantTarget.label(); ok {
		t.Error("empty list should not be marquee-able")
	}
}
