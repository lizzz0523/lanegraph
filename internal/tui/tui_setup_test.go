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

	// 宽屏绘制应完整渲染，底栏展示命令面板提示。
	wide := newTestScreen(t, 140, 40)
	tu.root.SetRect(0, 0, 140, 40)
	tu.root.Draw(wide)
	if bottom := screenRow(wide, 0, 39, 140); !strings.Contains(bottom, "Command Palette: ?") {
		t.Errorf("bottom status row = %q, want Command Palette: ?", bottom)
	}
}

func TestSetupUISidebarKeyActions(t *testing.T) {
	screen := newTestScreen(t, 100, 30)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadBranch: "main",
			Branches:   []core.Branch{{Name: "main"}, {Name: "feat"}, {Name: "feat/x"}},
			Worktrees: []core.Worktree{
				{Path: "/tmp/repo", Branch: "main", Current: true},
				{Path: "/tmp/repo-feat", Branch: "feat"},
			},
		},
	})
	tu.refreshRefs("feat")
	tu.refreshWorktrees("/tmp/repo-feat")
	tu.setupClipboard(screen)
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// refList 快捷键在入口解包节点：复制引用名、切换提交过滤。
	featNode := tu.refNode("feat")
	if featNode == nil {
		t.Fatal("expected feat node in refList")
	}
	tu.refList.SetCurrentNode(featNode)
	sendKey(tu.refList, tcell.KeyRune, keymap.copy.ch, tcell.ModNone, focus)
	if got := readClipboard(t, screen); got != "feat" {
		t.Errorf("copied ref via key = %q, want feat", got)
	}

	// 目录节点按复制键静默忽略：保留之前复制的值和状态栏。
	featFolder := findFolderByKey(tu.refList.GetRoot(), "local/feat")
	if featFolder == nil || !featFolder.IsExpanded() {
		t.Fatal("expected expanded local/feat folder in refList")
	}
	tu.refList.SetCurrentNode(featFolder)
	sendKey(tu.refList, tcell.KeyRune, keymap.copy.ch, tcell.ModNone, focus)
	if got := readClipboard(t, screen); got != "feat" {
		t.Errorf("copy on folder changed clipboard to %q, want feat", got)
	}
	if got := tu.statusBar.GetText(true); got != "copied feat" {
		t.Errorf("copy on folder status = %q, want copied feat", got)
	}

	tu.refList.SetCurrentNode(featNode)
	sendKey(tu.refList, tcell.KeyRune, keymap.refInclude.ch, tcell.ModNone, focus)
	if tu.RefSelection["feat"] != core.RefSelectInclude {
		t.Errorf("RefSelection = %+v, want feat=Include", tu.RefSelection)
	}

	// 目录节点：过滤快捷键不产生副作用，主键切换折叠状态。
	featFolder = findFolderByKey(tu.refList.GetRoot(), "local/feat")
	if featFolder == nil || !featFolder.IsExpanded() {
		t.Fatal("expected expanded local/feat folder after refreshRefs")
	}
	tu.refList.SetCurrentNode(featFolder)
	sendKey(tu.refList, tcell.KeyRune, keymap.refInclude.ch, tcell.ModNone, focus)
	if len(tu.RefSelection) != 1 || tu.RefSelection["feat"] != core.RefSelectInclude {
		t.Errorf("include on folder modified RefSelection: %+v", tu.RefSelection)
	}
	sendKey(tu.refList, tcell.KeyRune, keymap.refPrimary.ch, tcell.ModNone, focus)
	if featFolder.IsExpanded() {
		t.Error("primary key on folder did not collapse it")
	}

	// worktreeList 快捷键：复制路径、打开删除确认弹窗。
	wtNode := findWorktreeNode(tu.worktreeList.GetRoot(), "/tmp/repo-feat")
	if wtNode == nil {
		t.Fatal("expected /tmp/repo-feat node in worktreeList")
	}
	tu.worktreeList.SetCurrentNode(wtNode)
	sendKey(tu.worktreeList, tcell.KeyRune, keymap.copy.ch, tcell.ModNone, focus)
	if got := readClipboard(t, screen); got != "/tmp/repo-feat" {
		t.Errorf("copied worktree via key = %q, want /tmp/repo-feat", got)
	}
	sendKey(tu.worktreeList, tcell.KeyRune, keymap.worktreeDelete.ch, tcell.ModNone, focus)
	if !tu.promptVisible || !tu.root.HasPage("delete-worktree") {
		t.Errorf("delete worktree via key: prompt=%v page=%v", tu.promptVisible, tu.root.HasPage("delete-worktree"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, "/tmp/repo-feat") {
		t.Errorf("delete-worktree prompt missing /tmp/repo-feat:\n%s", prompt)
	}
}

func TestSetupUIRefListCommitActions(t *testing.T) {
	c3 := core.Commit{Hash: "3333333", Subject: "third", Author: "Alice", Date: time.Date(2026, 2, 1, 13, 0, 0, 0, time.UTC), Parents: []string{"2222222"}}
	c2 := core.Commit{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC), Parents: []string{"1111111"}}
	c1 := core.Commit{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)}
	stash := core.Stash{Name: "stash@{0}", Hash: "s000000", Parents: []string{c3.Hash}, Subject: "wip"}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadRef:    "feature",
			HeadHash:   c3.Hash,
			HeadBranch: "feature",
			Branches: []core.Branch{
				{Name: "feature", Hash: c3.Hash},
				{Name: "main", Hash: c2.Hash},
				{Name: "feat/x", Hash: c1.Hash},
			},
			Tags:    []core.Tag{{Name: "v1", Hash: c1.Hash}},
			Stashes: []core.Stash{stash},
		},
		AllCommits: []core.Commit{c3, c2, c1},
	})
	tu.app.SetFocus(tu.refList)
	tu.refreshRefs("main")

	prompts := []struct {
		key  key
		page string
		text string
	}{
		{keymap.reset, "reset", "Reset feature to 2222222?"},
		{keymap.rebase, "rebase", "Rebase feature onto 2222222?"},
		{keymap.merge, "merge", "Merge 2222222 into feature?"},
		{keymap.revert, "revert", "Revert 2222222 on feature?"},
		{keymap.cherryPick, "cherry-pick", "Cherry-pick 2222222 onto feature?"},
	}
	for _, tc := range prompts {
		tu.refList.SetCurrentNode(tu.refNode("main"))
		sendKey(tu.refList, tc.key.code, tc.key.ch, tcell.ModNone, func(p tview.Primitive) { tu.app.SetFocus(p) })
		if !tu.promptVisible || !tu.root.HasPage(tc.page) {
			t.Fatalf("key %s on main: prompt=%v page=%v, want %s", tc.key.label(), tu.promptVisible, tu.root.HasPage(tc.page), tc.page)
		}
		if text := renderedPromptText(t, tu); !strings.Contains(text, tc.text) {
			t.Errorf("key %s prompt missing %q:\n%s", tc.key.label(), tc.text, text)
		}
		tu.promptVisible = false
		tu.closePopup(tc.page)
	}

	// interactive rebase 以选中分支的提交为 base，只重放其后的提交。
	tu.refList.SetCurrentNode(tu.refNode("main"))
	sendKey(tu.refList, keymap.interactiveRebase.code, keymap.interactiveRebase.ch, tcell.ModNone, func(p tview.Primitive) { tu.app.SetFocus(p) })
	if !tu.rebaseVisible || !tu.root.HasPage("interactive-rebase") || tu.rebaseState == nil {
		t.Fatalf("interactive rebase on main did not open: visible=%v state=%v", tu.rebaseVisible, tu.rebaseState)
	}
	if tu.rebaseState.base.Hash != c2.Hash || len(tu.rebaseState.commits) != 1 || tu.rebaseState.commits[0].Hash != c3.Hash {
		t.Errorf("interactive rebase state = base %s commits %+v, want base %s commits [%s]",
			tu.rebaseState.base.Hash, tu.rebaseState.commits, c2.Hash, c3.Hash)
	}
	tu.closeRebaseInteractive()

	// 标签指向的提交同样支持这些操作。
	tu.refList.SetCurrentNode(tu.refNode("v1"))
	sendKey(tu.refList, keymap.reset.code, keymap.reset.ch, tcell.ModNone, func(p tview.Primitive) { tu.app.SetFocus(p) })
	if !tu.promptVisible || !tu.root.HasPage("reset") {
		t.Fatalf("reset on tag v1 did not open reset prompt")
	}
	if text := renderedPromptText(t, tu); !strings.Contains(text, "Reset feature to 1111111?") {
		t.Errorf("reset on tag prompt missing target hash:\n%s", text)
	}
	tu.promptVisible = false
	tu.closePopup("reset")

	// stash 和目录节点不触发这些操作。
	stashNode := tu.refNode("stash@{0}")
	if stashNode == nil {
		t.Fatal("expected stash@{0} node in refList")
	}
	folderNode := findFolderByKey(tu.refList.GetRoot(), "local/feat")
	if folderNode == nil {
		t.Fatal("expected local/feat folder in refList")
	}
	for _, node := range []*tview.TreeNode{stashNode, folderNode} {
		tu.refList.SetCurrentNode(node)
		for _, k := range []key{keymap.reset, keymap.rebase, keymap.interactiveRebase, keymap.merge, keymap.revert, keymap.cherryPick} {
			sendKey(tu.refList, k.code, k.ch, tcell.ModNone, func(p tview.Primitive) { tu.app.SetFocus(p) })
			if tu.promptVisible || tu.rebaseVisible {
				t.Errorf("key %s on %q opened a popup", k.label(), node.GetText())
			}
			for _, page := range []string{"reset", "rebase", "interactive-rebase", "merge", "revert", "cherry-pick"} {
				if tu.root.HasPage(page) {
					t.Errorf("key %s on %q opened page %q", k.label(), node.GetText(), page)
				}
			}
		}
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
