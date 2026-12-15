package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestCommandPalettePopupLifecycleAndExecution(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.app.SetFocus(tu.commitList)

	tu.openPalette()
	if !tu.paletteVisible || tu.paletteView == nil || tu.paletteState == nil || !tu.popupVisible() {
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

	// 输入过滤 q 仍保持面板打开，只留下 Quit 命令。
	tu.paletteView.input.SetText("q", false)
	if !tu.paletteVisible || len(tu.paletteState.top().filtered) != 1 {
		t.Fatalf("typing q closed palette or did not filter: visible=%v filtered=%v", tu.paletteVisible, tu.paletteState.top().filtered)
	}
	if desc := tu.paletteState.top().items[tu.paletteState.top().filtered[0]].label; desc != "Quit" {
		t.Errorf("filter q matched %q, want Quit", desc)
	}

	// 关闭后移除页面并恢复打开前的焦点。
	tu.closePalette()
	if tu.paletteVisible || tu.paletteView != nil || tu.paletteState != nil || tu.root.HasPage("palette") || tu.root.HasPage("palette-backdrop") {
		t.Error("closePalette did not clear palette state/pages")
	}
	if !tu.commitList.HasFocus() {
		t.Errorf("focus after closePalette = %T, want commitList", tu.app.GetFocus())
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// commit tab 下 Toggle amend 不可用：Enter 不执行也不关闭面板。
	tu.openPalette()
	tu.paletteView.input.SetText("amend", false)
	if len(tu.paletteState.top().filtered) != 1 {
		t.Fatalf("amend filter = %v, want one command", tu.paletteState.top().filtered)
	}
	amendCommand := tu.paletteState.top().items[tu.paletteState.top().filtered[0]]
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
	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	tu.activeTab = tabCommit
	commands := tu.paletteCommands()
	for i := 1; i < len(commands); i++ {
		if strings.ToLower(commands[i-1].label) > strings.ToLower(commands[i].label) {
			t.Errorf("paletteCommands not sorted at %d: %q before %q", i, commands[i-1].label, commands[i].label)
		}
	}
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

func TestCommandPaletteSidebarTargets(t *testing.T) {
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadBranch: "main",
			Branches: []core.Branch{
				{Name: "main", Hash: "1111111"},
				{Name: "feat", Hash: "2222222"},
				{Name: "origin/main", Remote: true, RemoteName: "origin", Hash: "3333333"},
			},
			Tags:    []core.Tag{{Name: "v1.0", Hash: "4444444"}},
			Stashes: []core.Stash{{Name: "stash@{0}", Subject: "wip local changes"}},
		},
	})

	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	targetLabels := func(command paletteItem) []string {
		t.Helper()
		if command.children == nil {
			t.Fatalf("command %q has no targets", command.label)
		}
		var labels []string
		for _, target := range command.children() {
			labels = append(labels, target.label)
		}
		return labels
	}
	contains := func(labels []string, want string) bool {
		return slices.Contains(labels, want)
	}

	commands := tu.paletteCommands()

	// 不同 Sidebar 命令只提供其合法目标类型。
	rename := targetLabels(find(commands, "Rename branch or tag"))
	if !contains(rename, "Branch: main") || !contains(rename, "Branch: feat") || !contains(rename, "Tag: v1.0") {
		t.Errorf("rename targets = %v, want local branches and tags", rename)
	}
	if contains(rename, "Branch: origin/main") || contains(rename, "Stash: wip local changes") {
		t.Errorf("rename targets = %v, should not include remote branch or stash", rename)
	}
	fastForward := targetLabels(find(commands, "Fast-forward branch"))
	if !contains(fastForward, "Branch: main") || contains(fastForward, "Tag: v1.0") ||
		contains(fastForward, "Branch: origin/main") || contains(fastForward, "Stash: wip local changes") {
		t.Errorf("fast-forward targets = %v, want local branches only", fastForward)
	}
	worktree := targetLabels(find(commands, "Create worktree from branch"))
	if !contains(worktree, "Branch: feat") || contains(worktree, "Branch: origin/main") ||
		contains(worktree, "Tag: v1.0") || contains(worktree, "Stash: wip local changes") {
		t.Errorf("worktree targets = %v, want local branches only", worktree)
	}
	checkout := targetLabels(find(commands, "Checkout branch, tag or stash"))
	if !contains(checkout, "Branch: origin/main") || !contains(checkout, "Tag: v1.0") || !contains(checkout, "Stash: wip local changes") {
		t.Errorf("checkout targets = %v, want branches, tags and stash subject", checkout)
	}
	for _, label := range checkout {
		if strings.Contains(label, "stash@{0}") {
			t.Errorf("stash target %q should not contain stash@{0}", label)
		}
	}
	copyTargets := targetLabels(find(commands, "Copy ref name"))
	if !contains(copyTargets, "Branch: feat") || !contains(copyTargets, "Tag: v1.0") || !contains(copyTargets, "Stash: wip local changes") {
		t.Errorf("copy targets = %v, want all ref kinds", copyTargets)
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// 通过二级选择执行 Include branch commits。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Include branch commits", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteState.depth() != 2 {
		t.Fatalf("include did not enter target level, depth=%d", tu.paletteState.depth())
	}
	tu.paletteView.input.SetText("feat", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || tu.RefSelection["feat"] != core.RefSelectInclude {
		t.Errorf("include execution: visible=%v selection=%v", tu.paletteVisible, tu.RefSelection)
	}

	// 通过二级选择执行 Delete，关闭面板后打开原有的删除确认弹窗。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Delete branch, tag or stash", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	tu.paletteView.input.SetText("feat", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("delete-ref") {
		t.Errorf("delete execution: palette=%v prompt=%v page=%v", tu.paletteVisible, tu.promptVisible, tu.root.HasPage("delete-ref"))
	}
	tu.promptVisible = false
	tu.closePopup("delete-ref")

	// paletteBack 在二级返回上一级并恢复第一级输入，第一级才关闭面板。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Delete", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	tu.paletteBack()
	if !tu.paletteVisible || tu.paletteState.depth() != 1 || tu.paletteView.input.GetText() != "Delete" {
		t.Errorf("back to command level: visible=%v depth=%d input=%q", tu.paletteVisible, tu.paletteState.depth(), tu.paletteView.input.GetText())
	}
	tu.paletteBack()
	if tu.paletteVisible || tu.paletteView != nil || tu.paletteState != nil {
		t.Error("second back did not close palette")
	}
}

func TestCommandPaletteWorktreeTargets(t *testing.T) {
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			Worktrees: []core.Worktree{
				{Path: "/tmp/repo", Branch: "main"},
				{Path: "/tmp/repo-feat", Branch: "feat", Current: true},
				{Path: "/tmp/repo-fix", Branch: "fix", Locked: true},
			},
		},
	})

	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	targetLabels := func(command paletteItem) []string {
		t.Helper()
		if command.children == nil {
			t.Fatalf("command %q has no targets", command.label)
		}
		var labels []string
		for _, target := range command.children() {
			labels = append(labels, target.label)
		}
		return labels
	}
	contains := func(labels []string, want string) bool {
		return slices.Contains(labels, want)
	}

	commands := tu.paletteCommands()

	// Switch 只提供非当前 worktree。
	switchTargets := targetLabels(find(commands, "Switch to worktree"))
	if !contains(switchTargets, "Worktree: repo") || !contains(switchTargets, "Worktree: repo-fix") {
		t.Errorf("switch targets = %v, want non-current worktrees", switchTargets)
	}
	if contains(switchTargets, "Worktree: repo-feat") {
		t.Errorf("switch targets = %v, should not include current worktree", switchTargets)
	}

	// Delete / Lock 排除主工作区，保留 linked worktree。
	for _, desc := range []string{"Delete worktree", "Lock or unlock worktree"} {
		targets := targetLabels(find(commands, desc))
		if !contains(targets, "Worktree: repo-feat") || !contains(targets, "Worktree: repo-fix") {
			t.Errorf("%s targets = %v, want linked worktrees", desc, targets)
		}
		if contains(targets, "Worktree: repo") {
			t.Errorf("%s targets = %v, should not include main worktree", desc, targets)
		}
	}

	// Copy 包含全部 worktree。
	copyTargets := targetLabels(find(commands, "Copy worktree path"))
	for _, want := range []string{"Worktree: repo", "Worktree: repo-feat", "Worktree: repo-fix"} {
		if !contains(copyTargets, want) {
			t.Errorf("copy targets = %v, missing %q", copyTargets, want)
		}
	}

	// 通过面板删除 linked worktree，关闭面板后打开原有的删除确认弹窗。
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Delete worktree", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteState.depth() != 2 {
		t.Fatalf("delete worktree did not enter target level, depth=%d", tu.paletteState.depth())
	}
	tu.paletteView.input.SetText("repo-feat", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("delete-worktree") {
		t.Errorf("delete worktree execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("delete-worktree"))
	}
	tu.promptVisible = false
	tu.closePopup("delete-worktree")
}

func TestCommandPaletteCommitTargets(t *testing.T) {
	c1 := newTestCommit("1111111111", "first commit")
	c2 := newTestCommit("2222222222", "second commit", c1.Hash)
	c3 := newTestCommit("3333333333", "third commit", c2.Hash)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo", User: core.User{Name: "Alice"}},
		Refs: core.Refs{
			HeadRef:    "main",
			HeadHash:   c3.Hash,
			HeadBranch: "main",
			Stashes: []core.Stash{
				{Name: "stash@{0}", Hash: "stash00000", Parents: []string{c3.Hash}, Subject: "wip local changes"},
			},
		},
		AllCommits: []core.Commit{c3, c2, c1},
	})

	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	commands := tu.paletteCommands()

	// 提交目标显示为非 stash 的 Commit 条目，且包含完整提交历史。
	reset := find(commands, "Reset branch to commit")
	if reset.children == nil {
		t.Fatal("Reset branch to commit has no target list")
	}
	var labels []string
	for _, target := range reset.children() {
		labels = append(labels, target.label)
	}
	if len(labels) != 3 || !slices.Contains(labels, "Commit: 3333333 third commit") ||
		!slices.Contains(labels, "Commit: 2222222 second commit") || !slices.Contains(labels, "Commit: 1111111 first commit") {
		t.Errorf("commit targets = %v, want three non-stash commits", labels)
	}
	for _, label := range labels {
		if strings.Contains(label, "wip local changes") {
			t.Errorf("commit targets include stash row: %q", label)
		}
	}

	// Show only my commits 是直接命令，不进入二级列表。
	onlyMine := find(commands, "Show only my commits")
	if onlyMine.children != nil {
		t.Error("Show only my commits should be a direct command")
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// 通过二级选择对目标 commit 执行 Reset，关闭面板并打开原有确认弹窗。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Reset branch to commit", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteState.depth() != 2 {
		t.Fatalf("reset did not enter target level, depth=%d", tu.paletteState.depth())
	}
	tu.paletteView.input.SetText("second commit", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("reset") {
		t.Errorf("reset execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("reset"))
	}
	tu.promptVisible = false
	tu.closePopup("reset")

	// 直接执行 Show only my commits。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Show only my commits", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.OnlyMine {
		t.Errorf("only-mine execution: palette=%v onlyMine=%v", tu.paletteVisible, tu.OnlyMine)
	}

	// 通过二级选择打开指定 commit 的详情弹窗（展示选中项而非 CurrentCommit）。
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Show commit detail", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	tu.paletteView.input.SetText("second commit", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.commitVisible || !tu.root.HasPage("commit") {
		t.Errorf("show commit detail: palette=%v commit=%v page=%v",
			tu.paletteVisible, tu.commitVisible, tu.root.HasPage("commit"))
	}
	if view, ok := tu.app.GetFocus().(*textView); !ok || !strings.Contains(view.GetText(true), c2.Hash) {
		t.Errorf("commit detail view did not render %s", c2.Hash)
	}
	tu.closeCommit()
}

func TestCommandPaletteCommitFileTargets(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.fileList.SetRoot(buildFileTree([]core.FileChange{
		{Path: "internal/tui/tui_palette.go", Status: "M"},
		{Path: "README.md", Status: "A"},
	}, "", tu.selectedStyle))

	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	targetLabels := func(command paletteItem) []string {
		t.Helper()
		var labels []string
		for _, target := range command.children() {
			labels = append(labels, target.label)
		}
		return labels
	}

	tu.activeTab = tabChange
	if find(tu.paletteCommands(), "Open commit file").available() {
		t.Error("commit file commands should be unavailable on change tab")
	}

	tu.activeTab = tabCommit
	commands := tu.paletteCommands()
	openCmd := find(commands, "Open commit file")
	if !openCmd.available() {
		t.Fatal("commit file commands should be available on commit tab")
	}
	labels := targetLabels(openCmd)
	if !slices.Equal(labels, []string{
		"File: tui_palette.go internal/tui/tui_palette.go",
		"File: README.md",
	}) {
		t.Errorf("commit file targets = %v", labels)
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.app.SetFocus(tu.commitList)
	tu.openPalette()
	tu.paletteView.input.SetText("Show commit file history", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	tu.paletteView.input.SetText("tui_palette.go", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.historyVisible || tu.historyState == nil || tu.historyState.change.Path != "internal/tui/tui_palette.go" {
		t.Errorf("commit file history execution: palette=%v history=%v state=%+v",
			tu.paletteVisible, tu.historyVisible, tu.historyState)
	}
	tu.closeHistory()
}

func TestCommandPaletteLocalFileTargets(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.applyChanges([]core.FileChange{
		{Path: "pkg/a.go", Scope: core.ScopeUnstaged, Status: "M"},
		{Path: "README.md", Scope: core.ScopeUntracked, Status: "?"},
		{Path: "pkg/a.go", Scope: core.ScopeStaged, Status: "M"},
		{Path: "pkg/b.go", Scope: core.ScopeStaged, Status: "A"},
	}, core.FileChange{}, "")

	find := func(commands []paletteItem, desc string) paletteItem {
		t.Helper()
		for _, command := range commands {
			if command.label == desc {
				return command
			}
		}
		t.Fatalf("command %q not found", desc)
		return paletteItem{}
	}
	targetLabels := func(command paletteItem) []string {
		t.Helper()
		var labels []string
		for _, target := range command.children() {
			labels = append(labels, target.label)
		}
		return labels
	}

	tu.activeTab = tabCommit
	if find(tu.paletteCommands(), "Stage file").available() || find(tu.paletteCommands(), "Open local file").available() {
		t.Error("local file commands should be unavailable on commit tab")
	}

	tu.activeTab = tabChange
	commands := tu.paletteCommands()
	if !find(commands, "Stage file").available() || !find(commands, "Open local file").available() {
		t.Fatal("local file commands should be available on change tab")
	}

	if got := targetLabels(find(commands, "Stage file")); !slices.Equal(got, []string{
		"File: a.go pkg/a.go",
		"File: README.md",
	}) {
		t.Errorf("Stage file targets = %v", got)
	}
	if got := targetLabels(find(commands, "Unstage file")); !slices.Equal(got, []string{
		"File: a.go pkg/a.go",
		"File: b.go pkg/b.go",
	}) {
		t.Errorf("Unstage file targets = %v", got)
	}
	if got := targetLabels(find(commands, "Open local file")); !slices.Equal(got, []string{
		"File: a.go pkg/a.go",
		"File: README.md",
		"File: b.go pkg/b.go",
	}) {
		t.Errorf("Open local file targets = %v", got)
	}
	if got := targetLabels(find(commands, "Discard file changes")); !slices.Equal(got, []string{
		"Unstaged: a.go pkg/a.go",
		"Unstaged: README.md",
		"Staged: a.go pkg/a.go",
		"Staged: b.go pkg/b.go",
	}) {
		t.Errorf("Discard file changes targets = %v", got)
	}

	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.app.SetFocus(tu.changeList)
	tu.openPalette()
	tu.paletteView.input.SetText("Discard file changes", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	tu.paletteView.input.SetText("Staged: a.go", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("discard") {
		t.Errorf("discard execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("discard"))
	}
	tu.promptVisible = false
	tu.closePopup("discard")
}
