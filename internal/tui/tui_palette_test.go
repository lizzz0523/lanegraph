package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func findPaletteCommand(t *testing.T, commands []paletteItem, label string) paletteItem {
	t.Helper()
	for _, command := range commands {
		if command.label == label {
			return command
		}
	}
	t.Fatalf("command %q not found", label)
	return paletteItem{}
}

func paletteTargetLabels(t *testing.T, command paletteItem) []string {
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

func assertSameElements(t *testing.T, name string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s = %v (len=%d), want %v (len=%d)", name, got, len(got), want, len(want))
		return
	}
	for _, item := range want {
		if !slices.Contains(got, item) {
			t.Errorf("%s = %v, missing %q", name, got, item)
		}
	}
}

func openAndRunPalette(t *testing.T, tu *TUI, commandQuery, targetQuery string) {
	t.Helper()
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.openPalette()
	tu.paletteView.input.SetText(commandQuery, false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if targetQuery == "" {
		return
	}
	if !tu.paletteVisible || tu.paletteState == nil || tu.paletteState.depth() != 2 {
		t.Fatalf("command %q did not enter target level (visible=%v)", commandQuery, tu.paletteVisible)
	}
	tu.paletteView.input.SetText(targetQuery, false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
}

func renderedPromptText(t *testing.T, tu *TUI) string {
	t.Helper()
	screen := newTestScreen(t, 120, 40)
	tu.root.SetRect(0, 0, 120, 40)
	tu.root.Draw(screen)
	var lines []string
	for y := 0; y < 40; y++ {
		lines = append(lines, screenRow(screen, 0, y, 120))
	}
	return strings.Join(lines, "\n")
}

func TestCommandPalettePopupLifecycleAndExecution(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.app.SetFocus(tu.commitList)

	// switching 期间禁止打开命令面板。
	tu.switching = true
	tu.openPalette()
	if tu.paletteVisible || tu.paletteView != nil {
		t.Fatal("openPalette should be ignored while switching")
	}
	tu.switching = false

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

	// 导航与滚动回调（End / Home / PgDn / PgUp / Select）通过 TUI 同步到 state 与列表。
	screen := newTestScreen(t, 120, 40)
	tu.paletteView.Draw(screen)
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	total := tu.paletteState.count()
	sendKey(tu.paletteView.input, tcell.KeyEnd, 0, tcell.ModNone, focus)
	if tu.paletteState.current() != total-1 || tu.paletteView.list.CurrentItem() != total-1 {
		t.Errorf("after End: state=%d list=%d, want %d", tu.paletteState.current(), tu.paletteView.list.CurrentItem(), total-1)
	}
	sendKey(tu.paletteView.input, tcell.KeyPgDn, 0, tcell.ModNone, focus)
	if tu.paletteState.current() != total-1 || tu.paletteView.list.CurrentItem() != total-1 {
		t.Errorf("after PgDn at end: state=%d list=%d, want %d", tu.paletteState.current(), tu.paletteView.list.CurrentItem(), total-1)
	}
	sendKey(tu.paletteView.input, tcell.KeyPgUp, 0, tcell.ModNone, focus)
	afterPgUp := tu.paletteState.current()
	if afterPgUp <= 0 || afterPgUp >= total-1 || tu.paletteView.list.CurrentItem() != afterPgUp {
		t.Errorf("after PgUp: state=%d list=%d (total=%d)", afterPgUp, tu.paletteView.list.CurrentItem(), total)
	}
	sendKey(tu.paletteView.input, tcell.KeyHome, 0, tcell.ModNone, focus)
	if tu.paletteState.current() != 0 || tu.paletteView.list.CurrentItem() != 0 {
		t.Errorf("after Home: state=%d list=%d, want 0", tu.paletteState.current(), tu.paletteView.list.CurrentItem())
	}
	sendKey(tu.paletteView.input, tcell.KeyPgUp, 0, tcell.ModNone, focus)
	if tu.paletteState.current() != 0 || tu.paletteView.list.CurrentItem() != 0 {
		t.Errorf("after PgUp at start: state=%d list=%d, want 0", tu.paletteState.current(), tu.paletteView.list.CurrentItem())
	}
	sendKey(tu.paletteView.input, tcell.KeyPgDn, 0, tcell.ModNone, focus)
	if tu.paletteState.current() <= 0 || tu.paletteView.list.CurrentItem() != tu.paletteState.current() {
		t.Errorf("after PgDn: state=%d list=%d", tu.paletteState.current(), tu.paletteView.list.CurrentItem())
	}
	tu.app.SetFocus(tu.paletteView.list)
	beforeListDown := tu.paletteState.current()
	sendKey(tu.paletteView.list, tcell.KeyRune, keymap.listDown.ch, tcell.ModNone, focus)
	if want := (beforeListDown + 1) % total; tu.paletteState.current() != want || tu.paletteView.list.CurrentItem() != want {
		t.Errorf("after list down: state=%d list=%d, want %d", tu.paletteState.current(), tu.paletteView.list.CurrentItem(), want)
	}

	// 关闭后移除页面并恢复打开前的焦点。
	tu.closePalette()
	if tu.paletteVisible || tu.paletteView != nil || tu.paletteState != nil || tu.root.HasPage("palette") || tu.root.HasPage("palette-backdrop") {
		t.Error("closePalette did not clear palette state/pages")
	}
	if !tu.commitList.HasFocus() {
		t.Errorf("focus after closePalette = %T, want commitList", tu.app.GetFocus())
	}

	// commit tab 下无 children 的禁用命令（Toggle amend）和带 children 的禁用命令（Stage file）均不可执行或压栈。
	openAndRunPalette(t, tu, "Toggle amend", "")
	if !tu.paletteVisible || tu.amendCheck.IsChecked() {
		t.Errorf("disabled direct command executed: visible=%v amend=%v", tu.paletteVisible, tu.amendCheck.IsChecked())
	}
	tu.closePalette()

	openAndRunPalette(t, tu, "Stage file", "")
	if !tu.paletteVisible || tu.paletteState.depth() != 1 {
		t.Errorf("disabled children command pushed: visible=%v depth=%d", tu.paletteVisible, tu.paletteState.depth())
	}
	tu.closePalette()

	// 切到 change tab 后 Toggle amend 可用，Enter 关闭面板并切换 Amend。
	tu.activeTab = tabChange
	tu.app.SetFocus(tu.changeList)
	openAndRunPalette(t, tu, "Toggle amend", "")
	if tu.paletteVisible || !tu.amendCheck.IsChecked() {
		t.Errorf("amend command execution: visible=%v amend=%v", tu.paletteVisible, tu.amendCheck.IsChecked())
	}
	if !tu.changeList.HasFocus() {
		t.Errorf("focus after amend command = %T, want changeList", tu.app.GetFocus())
	}

	// Help 先关闭面板再打开帮助，不能被 popupVisible 挡掉。
	tu.app.SetFocus(tu.changeList)
	openAndRunPalette(t, tu, "Help", "")
	if tu.paletteVisible || !tu.helpVisible || !tu.root.HasPage("help") {
		t.Errorf("help command execution: palette=%v help=%v page=%v", tu.paletteVisible, tu.helpVisible, tu.root.HasPage("help"))
	}
	tu.closeHelp()

	// 命令列表按 label 字母顺序排列；可用性随 tab 与未完成操作状态变化。
	tu.activeTab = tabCommit
	commands := tu.paletteCommands()
	for i := 1; i < len(commands); i++ {
		if strings.ToLower(commands[i-1].label) > strings.ToLower(commands[i].label) {
			t.Errorf("paletteCommands not sorted at %d: %q before %q", i, commands[i-1].label, commands[i].label)
		}
	}
	if findPaletteCommand(t, commands, "Help").shortcut != "" {
		t.Error("Help should not have a shortcut")
	}
	if findPaletteCommand(t, commands, "Stash local changes").available() || findPaletteCommand(t, commands, "Toggle amend").available() {
		t.Error("change-tab commands should be unavailable on commit tab")
	}
	if findPaletteCommand(t, commands, "Continue unfinished operation").available() || findPaletteCommand(t, commands, "Abort unfinished operation").available() {
		t.Error("continue/abort should be unavailable without in-progress operation")
	}
	tu.activeTab = tabChange
	tu.Rebasing = true
	commands = tu.paletteCommands()
	if !findPaletteCommand(t, commands, "Stash local changes").available() || !findPaletteCommand(t, commands, "Toggle amend").available() {
		t.Error("change-tab commands should be available on change tab")
	}
	if !findPaletteCommand(t, commands, "Continue unfinished operation").available() || !findPaletteCommand(t, commands, "Abort unfinished operation").available() {
		t.Error("continue/abort should be available while rebasing")
	}

	// 互斥任务进行中（tasks.busy() == true）时，写操作命令均不可用。
	tu.tasks.sync.Close()
	tu.tasks.sync.Wait()
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan struct{})
	tu.tasks.sync = async.New(async.Config[string, syncOpRequest]{
		Key: func(syncOpRequest) string { return "sync" },
		Run: func(context.Context, syncOpRequest) (string, error) {
			close(started)
			<-release
			return "", nil
		},
		OnResult:  func(syncOpRequest, string, error) { close(done) },
		NoCache:   true,
		Exclusive: true,
	})
	t.Cleanup(func() {
		tu.tasks.sync.Close()
		tu.tasks.sync.Wait()
	})
	tu.tasks.sync.Execute(syncOpRequest{op: opFetch})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for blocking sync task")
	}

	busyCommands := tu.paletteCommands()
	for _, label := range []string{
		"Pull current branch",
		"Reset branch to commit",
		"Delete branch, tag or stash",
		"Stage file",
	} {
		if findPaletteCommand(t, busyCommands, label).available() {
			t.Errorf("%q should be unavailable while tasks.busy()", label)
		}
	}
	close(release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for sync task completion")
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

	commands := tu.paletteCommands()

	// 不同 Sidebar 命令只提供其合法目标类型。
	commitRefCommands := []string{
		"Reset branch to branch or tag",
		"Rebase branch onto branch or tag",
		"Interactive rebase from branch or tag",
		"Merge branch or tag into branch",
		"Revert branch or tag",
		"Cherry-pick branch or tag",
	}
	for _, label := range commitRefCommands {
		targets := paletteTargetLabels(t, findPaletteCommand(t, commands, label))
		assertSameElements(t, label+" targets", targets, []string{
			"Branch: main",
			"Branch: feat",
			"Branch: origin/main",
			"Tag: v1.0",
		})
	}

	rename := paletteTargetLabels(t, findPaletteCommand(t, commands, "Rename branch or tag"))
	if !slices.Contains(rename, "Branch: main") || !slices.Contains(rename, "Branch: feat") || !slices.Contains(rename, "Tag: v1.0") {
		t.Errorf("rename targets = %v, want local branches and tags", rename)
	}
	if slices.Contains(rename, "Branch: origin/main") || slices.Contains(rename, "Stash: wip local changes") {
		t.Errorf("rename targets = %v, should not include remote branch or stash", rename)
	}
	fastForward := paletteTargetLabels(t, findPaletteCommand(t, commands, "Fast-forward branch"))
	if !slices.Contains(fastForward, "Branch: main") || slices.Contains(fastForward, "Tag: v1.0") ||
		slices.Contains(fastForward, "Branch: origin/main") || slices.Contains(fastForward, "Stash: wip local changes") {
		t.Errorf("fast-forward targets = %v, want local branches only", fastForward)
	}
	worktree := paletteTargetLabels(t, findPaletteCommand(t, commands, "Create worktree from branch"))
	if !slices.Contains(worktree, "Branch: feat") || slices.Contains(worktree, "Branch: origin/main") ||
		slices.Contains(worktree, "Tag: v1.0") || slices.Contains(worktree, "Stash: wip local changes") {
		t.Errorf("worktree targets = %v, want local branches only", worktree)
	}
	checkout := paletteTargetLabels(t, findPaletteCommand(t, commands, "Checkout branch, tag or stash"))
	if !slices.Contains(checkout, "Branch: origin/main") || !slices.Contains(checkout, "Tag: v1.0") || !slices.Contains(checkout, "Stash: wip local changes") {
		t.Errorf("checkout targets = %v, want branches, tags and stash subject", checkout)
	}
	for _, label := range checkout {
		if strings.Contains(label, "stash@{0}") {
			t.Errorf("stash target %q should not contain stash@{0}", label)
		}
	}
	copyTargets := paletteTargetLabels(t, findPaletteCommand(t, commands, "Copy ref name"))
	if !slices.Contains(copyTargets, "Branch: feat") || !slices.Contains(copyTargets, "Tag: v1.0") || !slices.Contains(copyTargets, "Stash: wip local changes") {
		t.Errorf("copy targets = %v, want all ref kinds", copyTargets)
	}

	// 通过二级选择执行 Show only commits of branch。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Show only commits of branch", "feat")
	if tu.paletteVisible || tu.RefSelection["feat"] != core.RefSelectInclude {
		t.Errorf("include execution: visible=%v selection=%v", tu.paletteVisible, tu.RefSelection)
	}

	// 通过二级选择执行 Delete，确认弹窗目标确实是选中的 feat 分支。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Delete branch, tag or stash", "feat")
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("delete-ref") {
		t.Fatalf("delete execution: palette=%v prompt=%v page=%v", tu.paletteVisible, tu.promptVisible, tu.root.HasPage("delete-ref"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, "Delete branch feat?") {
		t.Errorf("delete-ref prompt missing feat target:\n%s", prompt)
	}
	tu.promptVisible = false
	tu.closePopup("delete-ref")

	// Checkout branch, tag or stash 分别正确分发 checkoutRequest（分支）和 applyRequest（stash）。
	tu.tasks.checkout.Close()
	tu.tasks.checkout.Wait()
	checkoutReqs := make(chan checkoutRequest, 1)
	checkoutDone := make(chan struct{}, 1)
	tu.tasks.checkout = async.New(async.Config[string, checkoutRequest]{
		Key:       func(r checkoutRequest) string { return r.name() },
		Run:       func(_ context.Context, r checkoutRequest) (string, error) { checkoutReqs <- r; return "", nil },
		OnResult:  func(checkoutRequest, string, error) { checkoutDone <- struct{}{} },
		NoCache:   true,
		Exclusive: true,
	})
	t.Cleanup(func() {
		tu.tasks.checkout.Close()
		tu.tasks.checkout.Wait()
	})

	tu.tasks.apply.Close()
	tu.tasks.apply.Wait()
	applyReqs := make(chan applyRequest, 1)
	applyDone := make(chan struct{}, 1)
	tu.tasks.apply = async.New(async.Config[string, applyRequest]{
		Key:       func(r applyRequest) string { return r.name() },
		Run:       func(_ context.Context, r applyRequest) (string, error) { applyReqs <- r; return "", nil },
		OnResult:  func(applyRequest, string, error) { applyDone <- struct{}{} },
		NoCache:   true,
		Exclusive: true,
	})
	t.Cleanup(func() {
		tu.tasks.apply.Close()
		tu.tasks.apply.Wait()
	})

	openAndRunPalette(t, tu, "Checkout branch, tag or stash", "Branch: feat")
	select {
	case req := <-checkoutReqs:
		if req.branch.Name != "feat" {
			t.Errorf("checkoutRequest branch = %q, want feat", req.branch.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for checkoutRequest")
	}
	select {
	case <-checkoutDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for checkout task")
	}

	openAndRunPalette(t, tu, "Checkout branch, tag or stash", "wip local changes")
	select {
	case req := <-applyReqs:
		if req.stash.Name != "stash@{0}" {
			t.Errorf("applyRequest stash = %q, want stash@{0}", req.stash.Name)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for applyRequest")
	}
	select {
	case <-applyDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for apply task")
	}

	// paletteBack 在二级返回上一级并恢复第一级输入，第一级才关闭面板。
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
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

func TestCommandPaletteRefCommitExecution(t *testing.T) {
	c1 := newTestCommit("1111111111", "first commit")
	c2 := newTestCommit("2222222222", "second commit", c1.Hash)
	c3 := newTestCommit("3333333333", "third commit", c2.Hash)

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo", User: core.User{Name: "Alice"}},
		Refs: core.Refs{
			HeadRef:    "feature",
			HeadHash:   c3.Hash,
			HeadBranch: "feature",
			Branches: []core.Branch{
				{Name: "feature", Hash: c3.Hash},
				{Name: "main", Hash: c2.Hash},
				{Name: "origin/main", Remote: true, RemoteName: "origin", Hash: c2.Hash},
			},
			Tags:    []core.Tag{{Name: "v1.0", Hash: c1.Hash}},
			Stashes: []core.Stash{{Name: "stash@{0}", Hash: "stash00000", Parents: []string{c3.Hash}, Subject: "wip local changes"}},
		},
		AllCommits:    []core.Commit{c3, c2, c1},
		CurrentCommit: c3,
	})

	cases := []struct {
		command string
		target  string
		page    string
		prompt  string
	}{
		{"Reset branch to branch or tag", "Branch: main", "reset", "Reset feature to 2222222?"},
		{"Rebase branch onto branch or tag", "Branch: main", "rebase", "Rebase feature onto 2222222?"},
		{"Interactive rebase from branch or tag", "Branch: main", "interactive-rebase", ""},
		{"Merge branch or tag into branch", "Branch: main", "merge", "Merge 2222222 into feature?"},
		{"Revert branch or tag", "Tag: v1.0", "revert", "Revert 1111111 on feature?"},
		{"Cherry-pick branch or tag", "Branch: origin/main", "cherry-pick", "Cherry-pick 2222222 onto feature?"},
	}
	for _, tc := range cases {
		tu.app.SetFocus(tu.commitList)
		openAndRunPalette(t, tu, tc.command, tc.target)
		if tc.page == "interactive-rebase" {
			if !tu.rebaseVisible || !tu.root.HasPage(tc.page) || tu.rebaseState == nil || tu.rebaseState.base.Hash != c2.Hash {
				t.Fatalf("%s: visible=%v page=%v state=%+v", tc.command, tu.rebaseVisible, tu.root.HasPage(tc.page), tu.rebaseState)
			}
			tu.closeRebaseInteractive()
			continue
		}
		if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage(tc.page) {
			t.Fatalf("%s: palette=%v prompt=%v page=%v, want %s", tc.command, tu.paletteVisible, tu.promptVisible, tu.root.HasPage(tc.page), tc.page)
		}
		if text := renderedPromptText(t, tu); !strings.Contains(text, tc.prompt) {
			t.Errorf("%s prompt missing %q:\n%s", tc.command, tc.prompt, text)
		}
		tu.promptVisible = false
		tu.closePopup(tc.page)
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

	commands := tu.paletteCommands()

	// Switch 只提供非当前 worktree。
	switchTargets := paletteTargetLabels(t, findPaletteCommand(t, commands, "Switch to worktree"))
	if !slices.Contains(switchTargets, "Worktree: repo") || !slices.Contains(switchTargets, "Worktree: repo-fix") {
		t.Errorf("switch targets = %v, want non-current worktrees", switchTargets)
	}
	if slices.Contains(switchTargets, "Worktree: repo-feat") {
		t.Errorf("switch targets = %v, should not include current worktree", switchTargets)
	}

	// Delete / Lock 排除主工作区，保留 linked worktree。
	for _, desc := range []string{"Delete worktree", "Lock or unlock worktree"} {
		targets := paletteTargetLabels(t, findPaletteCommand(t, commands, desc))
		if !slices.Contains(targets, "Worktree: repo-feat") || !slices.Contains(targets, "Worktree: repo-fix") {
			t.Errorf("%s targets = %v, want linked worktrees", desc, targets)
		}
		if slices.Contains(targets, "Worktree: repo") {
			t.Errorf("%s targets = %v, should not include main worktree", desc, targets)
		}
	}

	// Copy 包含全部 worktree。
	copyTargets := paletteTargetLabels(t, findPaletteCommand(t, commands, "Copy worktree path"))
	assertSameElements(t, "copy worktree targets", copyTargets, []string{
		"Worktree: repo",
		"Worktree: repo-feat",
		"Worktree: repo-fix",
	})

	// 通过面板删除 linked worktree，确认弹窗目标确实为 /tmp/repo-feat。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Delete worktree", "repo-feat")
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("delete-worktree") {
		t.Fatalf("delete worktree execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("delete-worktree"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, "/tmp/repo-feat") {
		t.Errorf("delete-worktree prompt missing /tmp/repo-feat:\n%s", prompt)
	}
	tu.promptVisible = false
	tu.closePopup("delete-worktree")

	// 只有单个当前 worktree 时，进入 Switch to worktree 为空子菜单，可正常返回第一级。
	tu.Worktrees = []core.Worktree{{Path: "/tmp/repo", Branch: "main", Current: true}}
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.openPalette()
	tu.paletteView.input.SetText("Switch to worktree", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if !tu.paletteVisible || tu.paletteState.depth() != 2 || tu.paletteState.count() != 0 || tu.paletteState.current() != -1 {
		t.Fatalf("empty switch worktree state: visible=%v depth=%d count=%d current=%d",
			tu.paletteVisible, tu.paletteState.depth(), tu.paletteState.count(), tu.paletteState.current())
	}
	tu.paletteBack()
	if !tu.paletteVisible || tu.paletteState.depth() != 1 {
		t.Errorf("back from empty target list: visible=%v depth=%d", tu.paletteVisible, tu.paletteState.depth())
	}
	tu.closePalette()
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
		AllCommits:    []core.Commit{c3, c2, c1},
		CurrentCommit: c3,
	})

	commands := tu.paletteCommands()

	// 提交目标显示为非 stash 的 Commit 条目，且包含完整提交历史。
	resetTargets := paletteTargetLabels(t, findPaletteCommand(t, commands, "Reset branch to commit"))
	assertSameElements(t, "commit targets", resetTargets, []string{
		"Commit: 3333333 third commit",
		"Commit: 2222222 second commit",
		"Commit: 1111111 first commit",
	})

	// 只读操作（Copy commit / Show commit detail）与快捷键一致，包含 stash 行。
	wantWithStash := []string{
		"Stash: stash00 wip local changes",
		"Commit: 3333333 third commit",
		"Commit: 2222222 second commit",
		"Commit: 1111111 first commit",
	}
	assertSameElements(t, "copy commit targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Copy commit")), wantWithStash)
	assertSameElements(t, "commit detail targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Show commit detail")), wantWithStash)

	// Show only my commits 是直接命令，不进入二级列表。
	if findPaletteCommand(t, commands, "Show only my commits").children != nil {
		t.Error("Show only my commits should be a direct command")
	}

	// 通过二级选择对目标 commit 执行 Reset，确认弹窗目标确实为 c2（而非 CurrentCommit c3）。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Reset branch to commit", "second commit")
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("reset") {
		t.Fatalf("reset execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("reset"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, c2.ShortHash()) {
		t.Errorf("reset prompt missing target hash %s:\n%s", c2.ShortHash(), prompt)
	}
	tu.promptVisible = false
	tu.closePopup("reset")

	// 直接执行 Show only my commits。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Show only my commits", "")
	if tu.paletteVisible || tu.FilterByUser == nil || !tu.FilterByUser.Mine || tu.FilterByUser.User != tu.User {
		t.Errorf("only-mine execution: palette=%v filter=%+v want mine=%+v", tu.paletteVisible, tu.FilterByUser, tu.User)
	}

	// Show only commits by user 在已有 M 过滤时打开输入弹窗，取消后保留 M。
	openAndRunPalette(t, tu, "Show only commits by user", "")
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("filter-user") {
		t.Fatalf("filter-by-user execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("filter-user"))
	}
	tu.promptVisible = false
	tu.closePopup("filter-user")

	// 通过二级选择打开指定 commit 的详情弹窗（展示选中项而非 CurrentCommit）。
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Show commit detail", "second commit")
	if tu.paletteVisible || !tu.commitVisible || !tu.root.HasPage("commit") {
		t.Errorf("show commit detail: palette=%v commit=%v page=%v",
			tu.paletteVisible, tu.commitVisible, tu.root.HasPage("commit"))
	}
	if view, ok := tu.app.GetFocus().(*textView); !ok || !strings.Contains(view.GetText(true), c2.Hash) {
		t.Errorf("commit detail view did not render %s", c2.Hash)
	}
	tu.closeCommit()

	// 通过二级选择复制 stash 行并查看 stash 详情。
	screen := newTestScreen(t, 80, 20)
	tu.setupClipboard(screen)
	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Copy commit", "wip local changes")
	if tu.paletteVisible {
		t.Fatal("copy stash commit did not close palette")
	}
	if got := readClipboard(t, screen); got != "stash00 wip local changes" {
		t.Errorf("copied stash commit = %q, want 'stash00 wip local changes'", got)
	}

	openAndRunPalette(t, tu, "Show commit detail", "wip local changes")
	if tu.paletteVisible || !tu.commitVisible || !tu.root.HasPage("commit") {
		t.Fatalf("show stash commit detail: palette=%v commit=%v page=%v",
			tu.paletteVisible, tu.commitVisible, tu.root.HasPage("commit"))
	}
	if view, ok := tu.app.GetFocus().(*textView); !ok || !strings.Contains(view.GetText(true), "stash00000") {
		t.Errorf("stash commit detail view did not render stash00000")
	}
	tu.closeCommit()
}

func TestCommandPaletteJump(t *testing.T) {
	c1 := newTestCommit("1111111111", "first commit")
	c2 := newTestCommit("2222222222", "second commit", c1.Hash)
	c3 := newTestCommit("3333333333", "third commit", c2.Hash)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo", User: core.User{Name: "Alice"}},
		Refs: core.Refs{
			HeadRef:    "main",
			HeadHash:   c3.Hash,
			HeadBranch: "main",
			Branches: []core.Branch{
				{Name: "main", Hash: c3.Hash},
				{Name: "feat", Hash: c2.Hash},
			},
			Tags: []core.Tag{{Name: "v1.0", Hash: c1.Hash}},
			Stashes: []core.Stash{
				{Name: "stash@{0}", Hash: "stash00000", Parents: []string{c3.Hash}, Subject: "wip local changes"},
			},
		},
		AllCommits:    []core.Commit{c3, c2, c1},
		CurrentCommit: c3,
	})

	commands := tu.paletteCommands()
	assertSameElements(t, "jump commit targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Jump to commit")), []string{
		"Stash: stash00 wip local changes",
		"Commit: 3333333 third commit",
		"Commit: 2222222 second commit",
		"Commit: 1111111 first commit",
	})
	assertSameElements(t, "jump ref targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Jump to branch, tag or stash")), []string{
		"Branch: main",
		"Branch: feat",
		"Tag: v1.0",
		"Stash: wip local changes",
	})

	// 在 commit tab 下定位到目标行并聚焦 commitList。
	tu.app.SetFocus(tu.refList)
	for _, tc := range []struct {
		command string
		target  string
		hash    string
	}{
		{command: "Jump to commit", target: "first commit", hash: c1.Hash},
		{command: "Jump to branch, tag or stash", target: "Branch: feat", hash: c2.Hash},
		{command: "Jump to branch, tag or stash", target: "wip local changes", hash: "stash00000"},
	} {
		openAndRunPalette(t, tu, tc.command, tc.target)
		row := tu.commitRow(tc.hash)
		if tu.paletteVisible || tu.activeTab != tabCommit || row < 0 || tu.commitList.CurrentItem() != row ||
			tu.pendingCommit != pendingNone() || !tu.commitList.HasFocus() {
			t.Errorf("jump %q -> %q: palette=%v tab=%q row=%d current=%d pending=%+v focused=%v",
				tc.command, tc.target, tu.paletteVisible, tu.activeTab, row, tu.commitList.CurrentItem(), tu.pendingCommit, tu.commitList.HasFocus())
		}
	}

	// 在 change tab 下切到 commit tab，并保留 pendingCommit 等待刷新后选中目标。
	tu.activeTab = tabChange
	tu.app.SetFocus(tu.changeList)
	openAndRunPalette(t, tu, "Jump to branch, tag or stash", "Branch: main")
	if tu.paletteVisible || tu.activeTab != tabCommit || tu.pendingCommit != pendingValue(c3.Hash) || !tu.commitList.HasFocus() {
		t.Errorf("jump from change tab: palette=%v tab=%q pending=%+v focused=%v",
			tu.paletteVisible, tu.activeTab, tu.pendingCommit, tu.commitList.HasFocus())
	}
}

func TestCommandPaletteCommitFileTargets(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.fileList.SetRoot(buildFileTree([]core.FileChange{
		{Path: "internal/tui/tui_palette.go", Status: "M"},
		{Path: "README.md", Status: "A"},
	}, "", tu.selectedStyle))

	tu.activeTab = tabChange
	if findPaletteCommand(t, tu.paletteCommands(), "Open commit file").available() {
		t.Error("commit file commands should be unavailable on change tab")
	}

	tu.activeTab = tabCommit
	commands := tu.paletteCommands()
	openCmd := findPaletteCommand(t, commands, "Open commit file")
	if !openCmd.available() {
		t.Fatal("commit file commands should be available on commit tab")
	}
	assertSameElements(t, "commit file targets", paletteTargetLabels(t, openCmd), []string{
		"File: tui_palette.go internal/tui/tui_palette.go",
		"File: README.md",
	})

	tu.app.SetFocus(tu.commitList)
	openAndRunPalette(t, tu, "Show commit file history", "tui_palette.go")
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

	tu.activeTab = tabCommit
	if findPaletteCommand(t, tu.paletteCommands(), "Stage file").available() ||
		findPaletteCommand(t, tu.paletteCommands(), "Open local file").available() {
		t.Error("local file commands should be unavailable on commit tab")
	}

	tu.activeTab = tabChange
	commands := tu.paletteCommands()
	if !findPaletteCommand(t, commands, "Stage file").available() ||
		!findPaletteCommand(t, commands, "Open local file").available() {
		t.Fatal("local file commands should be available on change tab")
	}

	assertSameElements(t, "Stage file targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Stage file")), []string{
		"File: a.go pkg/a.go",
		"File: README.md",
	})
	assertSameElements(t, "Unstage file targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Unstage file")), []string{
		"File: a.go pkg/a.go",
		"File: b.go pkg/b.go",
	})
	assertSameElements(t, "Open local file targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Open local file")), []string{
		"File: a.go pkg/a.go",
		"File: README.md",
		"File: b.go pkg/b.go",
	})
	assertSameElements(t, "Discard file changes targets", paletteTargetLabels(t, findPaletteCommand(t, commands, "Discard file changes")), []string{
		"Unstaged: a.go pkg/a.go",
		"Untracked: README.md",
		"Staged: a.go pkg/a.go",
		"Staged: b.go pkg/b.go",
	})

	// Stage file / Unstage file 真正下发对应的 opStage / opUnstage 与路径。
	tu.tasks.change.Close()
	tu.tasks.change.Wait()
	changeReqs := make(chan changeOpRequest, 1)
	changeDone := make(chan struct{}, 1)
	tu.tasks.change = async.New(async.Config[string, changeOpRequest]{
		Key:       func(r changeOpRequest) string { return r.path },
		Run:       func(_ context.Context, r changeOpRequest) (string, error) { changeReqs <- r; return "", nil },
		OnResult:  func(changeOpRequest, string, error) { changeDone <- struct{}{} },
		NoCache:   true,
		Exclusive: true,
	})
	t.Cleanup(func() {
		tu.tasks.change.Close()
		tu.tasks.change.Wait()
	})
	nextChangeReq := func() changeOpRequest {
		t.Helper()
		var req changeOpRequest
		select {
		case req = <-changeReqs:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for changeOpRequest")
		}
		select {
		case <-changeDone:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for change task completion")
		}
		return req
	}

	tu.app.SetFocus(tu.changeList)
	openAndRunPalette(t, tu, "Stage file", "README.md")
	if req := nextChangeReq(); req.op != opStage || req.path != "README.md" {
		t.Errorf("Stage file request = %+v, want opStage README.md", req)
	}

	openAndRunPalette(t, tu, "Unstage file", "b.go")
	if req := nextChangeReq(); req.op != opUnstage || req.path != "pkg/b.go" {
		t.Errorf("Unstage file request = %+v, want opUnstage pkg/b.go", req)
	}

	// 同名文件同时存在于 Unstaged 和 Staged 时，选中 Staged 条目会打开对应 reset to HEAD 文案的弹窗。
	focus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	tu.openPalette()
	tu.paletteView.input.SetText("Discard file changes", false)
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if !tu.paletteVisible || tu.paletteState.depth() != 2 {
		t.Fatalf("Discard file changes did not enter target level (visible=%v)", tu.paletteVisible)
	}
	tu.paletteView.input.SetText("pkg/a.go", false)
	entries := tu.paletteState.entries()
	if len(entries) != 2 {
		t.Fatalf("pkg/a.go discard targets = %d, want 2", len(entries))
	}
	stagedIdx := -1
	for i, entry := range entries {
		if entry.item.label == "Staged: a.go pkg/a.go" {
			stagedIdx = i
			break
		}
	}
	if stagedIdx < 0 {
		t.Fatalf("Staged: a.go pkg/a.go not found in %+v", entries)
	}
	for i := 0; i < stagedIdx; i++ {
		sendKey(tu.paletteView.input, tcell.KeyDown, 0, tcell.ModNone, focus)
	}
	if got := entries[tu.paletteState.current()].item.label; got != "Staged: a.go pkg/a.go" {
		t.Fatalf("selected discard target = %q, want Staged: a.go pkg/a.go", got)
	}
	sendKey(tu.paletteView.input, tcell.KeyEnter, 0, tcell.ModNone, focus)
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("discard") {
		t.Fatalf("discard execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("discard"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, "pkg/a.go") || !strings.Contains(prompt, "reset to HEAD") {
		t.Errorf("discard prompt should target staged pkg/a.go (reset to HEAD):\n%s", prompt)
	}
	tu.promptVisible = false
	tu.closePopup("discard")

	// 未跟踪文件标为 Untracked，选中后弹出删除未跟踪文件确认窗。
	openAndRunPalette(t, tu, "Discard file changes", "Untracked: README.md")
	if tu.paletteVisible || !tu.promptVisible || !tu.root.HasPage("discard") {
		t.Fatalf("discard untracked execution: palette=%v prompt=%v page=%v",
			tu.paletteVisible, tu.promptVisible, tu.root.HasPage("discard"))
	}
	if prompt := renderedPromptText(t, tu); !strings.Contains(prompt, "Delete untracked file README.md?") {
		t.Errorf("discard prompt should target untracked README.md:\n%s", prompt)
	}
	tu.promptVisible = false
	tu.closePopup("discard")
}

func TestCommandPaletteContextualShortcuts(t *testing.T) {
	tu := newTestTUI(t, nil)

	panelCases := []struct {
		name  string
		focus tview.Primitive
		want  map[string]string
		hide  []string
	}{
		{
			name:  "refList",
			focus: tu.refList,
			want: map[string]string{
				"Pull current branch":                   "p",
				"Help":                                  "",
				"Checkout branch, tag or stash":         "space",
				"Delete branch, tag or stash":           "d",
				"Copy ref name":                         "y",
				"Reset branch to branch or tag":         "shift + r",
				"Rebase branch onto branch or tag":      "r",
				"Interactive rebase from branch or tag": "i",
				"Merge branch or tag into branch":       "m",
				"Revert branch or tag":                  "v",
				"Cherry-pick branch or tag":             "c",
			},
			hide: []string{"Delete worktree", "Reset branch to commit", "Show commit detail", "Discard file changes"},
		},
		{
			name:  "worktreeList",
			focus: tu.worktreeList,
			want: map[string]string{
				"Pull current branch": "p",
				"Switch to worktree":  "space",
				"Delete worktree":     "d",
				"Copy worktree path":  "y",
			},
			hide: []string{"Delete branch, tag or stash", "Copy ref name", "Reset branch to commit"},
		},
		{
			name:  "commitList",
			focus: tu.commitList,
			want: map[string]string{
				"Pull current branch":       "p",
				"Reset branch to commit":    "shift + r",
				"Rebase branch onto commit": "r",
				"Show only my commits":      "shift + m",
				"Show only commits by user": "shift + u",
				"Copy commit":               "y",
			},
			hide: []string{
				"Show commit detail", "Delete branch, tag or stash", "Open commit file",
				"Reset branch to branch or tag", "Rebase branch onto branch or tag",
				"Interactive rebase from branch or tag", "Merge branch or tag into branch",
				"Revert branch or tag", "Cherry-pick branch or tag",
			},
		},
		{
			name:  "commitInfo",
			focus: tu.commitInfo,
			want: map[string]string{
				"Pull current branch": "p",
				"Show commit detail":  "space",
			},
			hide: []string{"Reset branch to commit", "Copy commit", "Delete branch, tag or stash"},
		},
		{
			name:  "fileList",
			focus: tu.fileList,
			want: map[string]string{
				"Pull current branch":      "p",
				"Open commit file":         "o",
				"Show commit file history": "h",
				"Copy commit file path":    "y",
			},
			hide: []string{"Open local file", "Reset branch to commit", "Delete branch, tag or stash"},
		},
		{
			name:  "changeList",
			focus: tu.changeList,
			want: map[string]string{
				"Pull current branch":  "p",
				"Stage file":           "space",
				"Unstage file":         "space",
				"Discard file changes": "d",
				"Copy local file path": "y",
			},
			hide: []string{"Open commit file", "Delete branch, tag or stash", "Delete worktree"},
		},
		{
			name:  "nil",
			focus: nil,
			want: map[string]string{
				"Pull current branch": "p",
				"Quit":                "q",
				"Help":                "",
			},
			hide: []string{"Delete branch, tag or stash", "Reset branch to commit", "Show commit detail", "Stage file"},
		},
	}

	for _, tc := range panelCases {
		t.Run(tc.name, func(t *testing.T) {
			tu.app.SetFocus(tc.focus)
			commands := tu.paletteCommands()
			for label, want := range tc.want {
				if got := findPaletteCommand(t, commands, label).shortcut; got != want {
					t.Errorf("shortcut(%q) = %q, want %q", label, got, want)
				}
			}
			for _, label := range tc.hide {
				if got := findPaletteCommand(t, commands, label).shortcut; got != "" {
					t.Errorf("shortcut(%q) = %q, want empty when focus is %s", label, got, tc.name)
				}
			}
		})
	}

	// 验证真实 openPalette() 流程在焦点切换进面板输入前就按当前焦点生成快捷键。
	tu.app.SetFocus(tu.refList)
	tu.openPalette()
	entryShortcut := func(label string) string {
		for _, entry := range tu.paletteState.entries() {
			if entry.item.label == label {
				return entry.item.shortcut
			}
		}
		t.Fatalf("entry %q not found", label)
		return ""
	}
	if got := entryShortcut("Delete branch, tag or stash"); got != "d" {
		t.Errorf("openPalette Delete branch shortcut = %q, want d", got)
	}
	if got := entryShortcut("Delete worktree"); got != "" {
		t.Errorf("openPalette Delete worktree shortcut = %q, want empty", got)
	}
	if got := entryShortcut("Rebase branch onto branch or tag"); got != "r" {
		t.Errorf("openPalette Rebase branch onto branch or tag shortcut = %q, want r", got)
	}
	if got := entryShortcut("Rebase branch onto commit"); got != "" {
		t.Errorf("openPalette Rebase branch onto commit shortcut = %q, want empty", got)
	}
	tu.closePalette()
}
