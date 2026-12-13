package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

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
	if app != nil {
		t.Cleanup(func() {
			app.QueueUpdate(func() { tu.stopMarquee() })
		})
	}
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
	if firstHover == nil || firstHover.node != longNode {
		t.Fatalf("firstHover = %+v, want longNode", firstHover)
	}
	if sameRowHover != firstHover || sameRowHover.x != 5 || sameRowHover.y != 1 {
		t.Errorf("same-row move replaced or missed coords: %+v", sameRowHover)
	}
	if otherRowHover == nil || otherRowHover == firstHover || otherRowHover.node != shortNode {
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
	tu, _, _ := newMotionTestTUI(t, nil)
	tu.HeadBranch = "main"
	tu.RefSelection = map[string]core.RefSelectMode{"origin/feat/ui": core.RefSelectInclude}

	wtNode := tview.NewTreeNode("").SetReference(core.Worktree{Path: "/tmp/wt-main", Current: true})
	if prefix, name, bold, ok := tu.marqueeLabel(wtNode); !ok || !bold || name != "wt-main" || prefix == "" {
		t.Errorf("worktree marqueeLabel = (%q, %q, %v, %v)", prefix, name, bold, ok)
	}

	brNode := tview.NewTreeNode("").SetReference(core.Branch{Name: "origin/feat/ui", Remote: true})
	if prefix, name, bold, ok := tu.marqueeLabel(brNode); !ok || bold || name != "ui" || prefix == "" {
		t.Errorf("remote branch marqueeLabel = (%q, %q, %v, %v)", prefix, name, bold, ok)
	}

	headNode := tview.NewTreeNode("").SetReference(core.Branch{Name: "main"})
	if _, name, bold, ok := tu.marqueeLabel(headNode); !ok || !bold || name != "main" {
		t.Errorf("head branch marqueeLabel = (%q, %v, %v)", name, bold, ok)
	}

	tagNode := tview.NewTreeNode("").SetReference(core.Tag{Name: "v1.2[rc]"})
	if prefix, name, bold, ok := tu.marqueeLabel(tagNode); !ok || bold || prefix != "" || name != "v1.2[rc]" {
		t.Errorf("tag marqueeLabel = (%q, %q, %v, %v)", prefix, name, bold, ok)
	}

	stashNode := tview.NewTreeNode("").SetReference(core.Stash{Name: "stash@{0}", Subject: "WIP"})
	if prefix, name, bold, ok := tu.marqueeLabel(stashNode); !ok || bold || prefix != "" || name != "WIP" {
		t.Errorf("stash marqueeLabel = (%q, %q, %v, %v)", prefix, name, bold, ok)
	}

	folderNode := tview.NewTreeNode("").SetReference(folder{key: "a", name: "a"})
	if _, _, _, ok := tu.marqueeLabel(folderNode); ok {
		t.Error("folder node should not be marquee-able")
	}
}

func TestDrawMarqueeFadeSelective(t *testing.T) {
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
	tu.drawMarqueeFade(screen)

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
