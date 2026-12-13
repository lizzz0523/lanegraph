package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestSetupUISmokeAndDefaults(t *testing.T) {
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/lanegraph", Name: "lane[graph]"},
	})

	// 核心界面控件与默认配置均已就绪。
	if tu.root == nil || tu.mainPanels == nil || tu.sidebar == nil ||
		tu.commitList == nil || tu.commitInfo == nil || tu.fileList == nil || tu.fileDiff == nil ||
		tu.changeList == nil || tu.changeDiff == nil || tu.refFilter == nil || tu.refList == nil ||
		tu.worktreeList == nil || tu.statusBar == nil || tu.statusBusy == nil {
		t.Fatal("setupUI left core widget fields nil")
	}
	if tview.DoubleClickInterval != 0 {
		t.Errorf("DoubleClickInterval = %v, want 0", tview.DoubleClickInterval)
	}
	if tu.activeTab != tabCommit {
		t.Errorf("activeTab = %q, want %q", tu.activeTab, tabCommit)
	}
	if got, want := tu.mainTabs.GetTitle(), " "+tview.Escape("lane[graph]"); got != want {
		t.Errorf("mainTabs title = %q, want %q", got, want)
	}

	// 宽屏与窄屏整树绘制均不应 panic，宽屏底栏应展示快捷键提示。
	wide := newTestScreen(t, 140, 40)
	tu.root.SetRect(0, 0, 140, 40)
	tu.root.Draw(wide)
	if bottom := screenRow(wide, 0, 39, 140); !strings.Contains(bottom, "Keybindings: ?") {
		t.Errorf("bottom status row = %q, want Keybindings: ?", bottom)
	}

	narrow := newTestScreen(t, 40, 12)
	tu.root.SetRect(0, 0, 40, 12)
	tu.root.Draw(narrow)

	// 验证 setupTasks 与 setupClipboard 单独装配完整可用。
	raw := New(&core.State{}, &core.Session{})
	raw.app = tview.NewApplication()
	raw.setupTasks()
	for i, h := range raw.tasks.all() {
		if h == nil {
			t.Fatalf("setupTasks left all()[%d] nil", i)
		}
	}
	raw.tasks.close()
	raw.tasks.wait()

	raw.setupClipboard(wide)
	if raw.clipboard == nil || raw.clipboard.screen != wide {
		t.Error("setupClipboard did not bind screen")
	}
}

func TestSetupUIMouseGuards(t *testing.T) {
	screen := newTestScreen(t, 140, 40)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		AllCommits: []core.Commit{
			{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC), Parents: []string{"1111111"}},
			{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)},
		},
	})
	tu.root.SetRect(0, 0, 140, 40)
	tu.root.Draw(screen)

	setFocus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	cx, cy, _, _ := tu.commitList.GetInnerRect()

	// 1. 弹窗显示时 mainPage 必须拦住 MouseMove，避免下方列表出现悬停高亮；关弹窗后恢复。
	tu.helpVisible = true
	sendMouse(tu.root, tview.MouseMove, cx+1, cy, tcell.ButtonNone, tcell.ModNone, setFocus)
	if tu.commitList.hover != -1 {
		t.Errorf("commitList hover while popup visible = %d, want -1", tu.commitList.hover)
	}
	tu.helpVisible = false
	sendMouse(tu.root, tview.MouseMove, cx+1, cy, tcell.ButtonNone, tcell.ModNone, setFocus)
	if tu.commitList.hover != 0 {
		t.Errorf("commitList hover after popup closed = %d, want 0", tu.commitList.hover)
	}

	// 2. 点击左侧 tab 或底栏 Continue 按钮的 MouseLeftDown 时，不能抢走 commitList 的焦点。
	tu.app.SetFocus(tu.commitList)
	tx, ty, _, _ := tu.changeTab.GetRect()
	consumed, _ := sendMouse(tu.changeTab, tview.MouseLeftDown, tx+1, ty, tcell.ButtonPrimary, tcell.ModNone, setFocus)
	if !consumed || !tu.commitList.HasFocus() {
		t.Errorf("tab MouseLeftDown: consumed=%v commitListFocused=%v, want true, true", consumed, tu.commitList.HasFocus())
	}

	tu.continueButton.SetRect(100, 39, 10, 1)
	consumed, _ = sendMouse(tu.continueButton, tview.MouseLeftDown, 101, 39, tcell.ButtonPrimary, tcell.ModNone, setFocus)
	if !consumed || !tu.commitList.HasFocus() {
		t.Errorf("continueButton MouseLeftDown: consumed=%v commitListFocused=%v, want true, true", consumed, tu.commitList.HasFocus())
	}
}

func TestSetupUITreeAndFilterBindings(t *testing.T) {
	screen := newTestScreen(t, 140, 40)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadBranch: "main",
			Branches: []core.Branch{
				{Name: "main", Hash: "2222222"},
				{Name: "feat", Hash: "1111111"},
			},
		},
		AllCommits: []core.Commit{
			{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC), Parents: []string{"1111111"}},
			{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)},
		},
	})
	tu.refreshRefs("")
	tu.root.SetRect(0, 0, 140, 40)
	tu.root.Draw(screen)

	setFocus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// 1. fileList 目录节点：首次点击只移动光标（保持展开），再次点击已选中的目录才折叠。
	fileRoot := buildFileTree([]core.FileChange{
		{Path: "pkg/a.go", Status: "M"},
		{Path: "z.go", Status: "A"},
	}, "", tu.selectedStyle)
	tu.fileList.SetRoot(fileRoot)
	var dirNode *tview.TreeNode
	for _, ch := range fileRoot.GetChildren() {
		if len(ch.GetChildren()) > 0 {
			dirNode = ch
			break
		}
	}
	if dirNode == nil || !dirNode.IsExpanded() {
		t.Fatal("expected expanded folder node in fileList")
	}
	tu.fileList.SetCurrentNode(fileRoot.GetChildren()[len(fileRoot.GetChildren())-1])
	tu.fileList.Draw(screen)

	fx, fy, _, _ := tu.fileList.GetInnerRect()
	dirRow := tu.fileList.row(dirNode)
	sendMouse(tu.fileList, tview.MouseLeftClick, fx+1, fy+dirRow, tcell.ButtonPrimary, tcell.ModNone, setFocus)
	if tu.fileList.GetCurrentNode() != dirNode || !dirNode.IsExpanded() {
		t.Fatalf("first click on folder: current=%v expanded=%v, want dirNode, true", tu.fileList.GetCurrentNode(), dirNode.IsExpanded())
	}
	sendMouse(tu.fileList, tview.MouseLeftClick, fx+1, fy+dirRow, tcell.ButtonPrimary, tcell.ModNone, setFocus)
	if dirNode.IsExpanded() {
		t.Error("second click on already-selected folder did not collapse it")
	}

	// 2. refList 选中分支节点后，commitList 应跳转到对应的提交行。
	featNode := tu.refNode("feat")
	if featNode == nil {
		t.Fatal("expected feat node in refList")
	}
	tu.refList.SetCurrentNode(featNode)
	sendKey(tu.refList, tcell.KeyEnter, 0, tcell.ModNone, setFocus)
	if tu.commitList.CurrentItem() != 1 {
		t.Errorf("commitList.CurrentItem after selecting feat = %d, want 1", tu.commitList.CurrentItem())
	}

	// 3. refFilter：程序化同步相同文本时不触发重建，输入新过滤词时更新 refFilterText 并过滤分支。
	tu.refFilterText = "feat"
	tu.refFilter.SetText("feat", false)
	if tu.refNode("main") == nil {
		t.Error("programmatic sync matching refFilterText should not rebuild refList")
	}

	tu.refFilter.SetText("main", false)
	if tu.refFilterText != "main" {
		t.Errorf("refFilterText = %q, want main", tu.refFilterText)
	}
	if tu.refNode("main") == nil || tu.refNode("feat") != nil {
		t.Errorf("filtered refList = (main=%v, feat=%v), want (non-nil, nil)", tu.refNode("main"), tu.refNode("feat"))
	}
}
