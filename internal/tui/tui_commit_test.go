package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestRefreshCommitAndCompareLifecycle(t *testing.T) {
	c3 := core.Commit{Hash: "3333333", Subject: "third", Author: "Alice", Date: time.Date(2026, 2, 3, 12, 0, 0, 0, time.UTC)}
	c2 := core.Commit{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Date(2026, 2, 2, 12, 0, 0, 0, time.UTC)}
	c1 := core.Commit{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)}

	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo"},
		AllCommits: []core.Commit{c3, c2, c1},
	})
	tu.refreshCommit("")
	if tu.CurrentCommit.Hash != c3.Hash {
		t.Fatalf("initial CurrentCommit = %q, want %q", tu.CurrentCommit.Hash, c3.Hash)
	}

	// Ctrl+点击第 2 行设为对比基准，再点击同一行取消对比；不能把自己设为对比基准。
	tu.compareCommit(2)
	if tu.CompareCommit == nil || tu.CompareCommit.Hash != c1.Hash || tu.commitList.marked != 2 {
		t.Fatalf("compareCommit(2) = (%+v, marked=%d), want c1, 2", tu.CompareCommit, tu.commitList.marked)
	}
	tu.compareCommit(2)
	if tu.CompareCommit != nil || tu.commitList.marked != -1 {
		t.Fatalf("second compareCommit(2) did not clear compare: %+v, marked=%d", tu.CompareCommit, tu.commitList.marked)
	}

	tu.compareCommit(2)
	tu.compareCommit(0) // 点到当前 commit 本身也应取消对比
	if tu.CompareCommit != nil || tu.commitList.marked != -1 {
		t.Fatalf("compareCommit(current) should clear compare: %+v", tu.CompareCommit)
	}

	// 切换当前选中 commit 后，原对比基准自动清除。
	tu.compareCommit(2)
	tu.refreshCommit(c2.Hash)
	if tu.CurrentCommit.Hash != c2.Hash || tu.CompareCommit != nil || tu.commitList.marked != -1 {
		t.Errorf("switching commit did not clear compare: cur=%s cmp=%+v marked=%d", tu.CurrentCommit.Hash, tu.CompareCommit, tu.commitList.marked)
	}

	// 重建提交列表时，若对比基准还在新列表里则同步更新 marked 行号，否则清除对比基准。
	tu.compareCommit(2) // 当前在 c2，对比 c1
	tu.setCommits([]core.Commit{c1, c2, c3})
	if tu.CompareCommit == nil || tu.CompareCommit.Hash != c1.Hash || tu.commitList.marked != 0 {
		t.Errorf("syncCompare did not follow moved c1: cmp=%+v marked=%d", tu.CompareCommit, tu.commitList.marked)
	}
	tu.setCommits([]core.Commit{c2, c3})
	if tu.CompareCommit != nil || tu.commitList.marked != -1 {
		t.Errorf("syncCompare did not clear missing c1: cmp=%+v marked=%d", tu.CompareCommit, tu.commitList.marked)
	}
}

func TestJumpToParentAndChild(t *testing.T) {
	c3 := core.Commit{
		Hash:    "3333333",
		Subject: "top",
		Author:  "Alice",
		Date:    time.Now(),
		Links:   []core.CommitLink{{Parent: "1111111", Dotted: true}},
	}
	c1 := core.Commit{
		Hash:    "1111111",
		Subject: "base",
		Author:  "Alice",
		Date:    time.Now(),
	}
	stash := core.Stash{
		Name:    "stash@{0}",
		Hash:    "s000000",
		Parents: []string{c1.Hash},
		Author:  "Alice",
		Subject: "wip",
	}

	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs:       core.Refs{Stashes: []core.Stash{stash}},
		AllCommits: []core.Commit{c3, c1},
	})
	// displayCommits 顺序应为 [c3, stash@{0}, c1]。
	if len(tu.Commits) != 3 || !tu.Commits[1].IsStash() {
		t.Fatalf("unexpected commit rows: %+v", tu.Commits)
	}

	// 从 c3 跳到 LinkedParent（c1），在根提交 c1 上继续跳 parent 保持不变。
	tu.commitList.SetCurrentItem(0)
	tu.jumpToParent()
	if tu.commitList.CurrentItem() != 2 {
		t.Errorf("jumpToParent from c3 landed on row %d, want 2 (c1)", tu.commitList.CurrentItem())
	}
	tu.jumpToParent()
	if tu.commitList.CurrentItem() != 2 {
		t.Errorf("jumpToParent on root moved to row %d, want 2", tu.commitList.CurrentItem())
	}

	// 从 c1 跳到 child：跳过紧邻的 stash 行，直接命中 c3；在首行 c3 继续跳保持不变。
	tu.jumpToChild()
	if tu.commitList.CurrentItem() != 0 {
		t.Errorf("jumpToChild from c1 landed on row %d, want 0 (c3)", tu.commitList.CurrentItem())
	}
	tu.jumpToChild()
	if tu.commitList.CurrentItem() != 0 {
		t.Errorf("jumpToChild on top moved to row %d, want 0", tu.commitList.CurrentItem())
	}
}

func TestDisplayCommitsFilterAndStashPlacement(t *testing.T) {
	cAlice := core.Commit{Hash: "a1", Subject: "alice", Author: "Alice", Email: "alice@corp.com", Date: time.Now()}
	cBob := core.Commit{Hash: "b1", Subject: "bob", Author: "Bob", Email: "bob@corp.com", Date: time.Now()}
	sAlice1 := core.Stash{Name: "stash@{0}", Hash: "sa1", Parents: []string{cAlice.Hash}, Subject: "s-alice-1"}
	sAlice2 := core.Stash{Name: "stash@{1}", Hash: "sa2", Parents: []string{cAlice.Hash}, Subject: "s-alice-2"}
	sBob := core.Stash{Name: "stash@{2}", Hash: "sb1", Parents: []string{cBob.Hash}, Subject: "s-bob"}
	sOrphan := core.Stash{Name: "stash@{3}", Hash: "so1", Parents: []string{"missing"}, Subject: "s-orphan"}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{
			Path: "/tmp/repo",
			Name: "repo",
			User: core.User{Name: "Alice", Email: "alice@corp.com"},
		},
		Refs:       core.Refs{Stashes: []core.Stash{sAlice1, sAlice2, sBob, sOrphan}},
		AllCommits: []core.Commit{cAlice, cBob},
	})

	// 未过滤时：孤立 stash 置顶，挂载到基准提交的 stash 按原顺序插在基准提交上方。
	var gotHashes []string
	for _, c := range tu.Commits {
		gotHashes = append(gotHashes, c.Hash)
	}
	wantUnfiltered := []string{"so1", "sa1", "sa2", "a1", "sb1", "b1"}
	if !slices.Equal(gotHashes, wantUnfiltered) {
		t.Errorf("unfiltered displayCommits = %v, want %v", gotHashes, wantUnfiltered)
	}

	// selectedCommit 允许取到 stash 行；提交操作自身忽略 stash 行，仅对普通 commit 行生效。
	tu.commitList.SetCurrentItem(0)
	stashCommit, ok := tu.selectedCommit()
	if !ok || !stashCommit.IsStash() {
		t.Fatalf("selectedCommit on stash row = (%+v, %v)", stashCommit, ok)
	}
	tu.resetCommit(stashCommit)
	tu.createRef(opCreateBranch, &stashCommit)
	if tu.promptVisible {
		t.Error("commit operations should ignore stash row")
	}

	tu.commitList.SetCurrentItem(3)
	commit, ok := tu.selectedCommit()
	if !ok || commit.Hash != cAlice.Hash {
		t.Fatalf("selectedCommit on cAlice = (%+v, %v)", commit, ok)
	}
	tu.resetCommit(commit)
	if !tu.promptVisible || !tu.root.HasPage("reset") {
		t.Errorf("resetCommit on cAlice did not open reset prompt: prompt=%v page=%v", tu.promptVisible, tu.root.HasPage("reset"))
	}
	tu.promptVisible = false
	tu.closePopup("reset")

	// 开启 M 过滤：只保留 Alice 提交及其基准 stash，丢弃 Bob、Bob 的 stash 与孤立 stash。
	tu.toggleOnlyMine()
	if tu.FilterByUser == nil || !tu.FilterByUser.Mine || tu.FilterByUser.User != tu.User {
		t.Errorf("M filter = %+v, want mine=%+v", tu.FilterByUser, tu.User)
	}
	if badge := tu.commitBadge(); len(badge) != 1 || badge[0].text != "M" || badge[0].foreground != tcell.ColorDefault {
		t.Errorf("M badge = %+v, want single M with default foreground", badge)
	}
	gotHashes = nil
	for _, c := range tu.Commits {
		gotHashes = append(gotHashes, c.Hash)
	}
	wantFiltered := []string{"sa1", "sa2", "a1"}
	if !slices.Equal(gotHashes, wantFiltered) {
		t.Errorf("filtered displayCommits = %v, want %v", gotHashes, wantFiltered)
	}

	// 再按 M 清空过滤，恢复完整列表（包含孤立 stash）。
	tu.toggleOnlyMine()
	if tu.FilterByUser != nil || len(tu.commitBadge()) != 0 {
		t.Errorf("clearing M filter = (%+v, badge=%+v), want nil/empty", tu.FilterByUser, tu.commitBadge())
	}
	if len(tu.Commits) != len(wantUnfiltered) {
		t.Errorf("unfiltered commits after clearing = %d, want %d", len(tu.Commits), len(wantUnfiltered))
	}
}

func TestCommitFilterByUserPopupAndToggle(t *testing.T) {
	cAlice := core.Commit{Hash: "a1", Subject: "alice", Author: "Alice", Email: "alice@corp.com", Date: time.Now()}
	cBob := core.Commit{Hash: "b1", Subject: "bob", Author: "Bob", Email: "bob@corp.com", Date: time.Now()}
	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo", User: core.User{Name: "Alice", Email: "alice@corp.com"}},
		AllCommits: []core.Commit{cAlice, cBob},
	})
	tu.app.SetFocus(tu.commitList)
	setFocus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// 无过滤时按 U 打开与 rename 同布局的弹窗：标题、输入行标签和按钮。
	sendKey(tu.commitList, tcell.KeyRune, keymap.commitFilterUser.ch, tcell.ModShift, setFocus)
	if !tu.promptVisible || !tu.root.HasPage("filter-user") {
		t.Fatalf("U did not open filter prompt: prompt=%v page=%v", tu.promptVisible, tu.root.HasPage("filter-user"))
	}
	prompt, ok := tu.root.GetPage("filter-user").(*modalForm)
	if !ok {
		t.Fatalf("filter page = %T, want *modalForm", tu.root.GetPage("filter-user"))
	}
	if got := prompt.text.GetText(true); got != "Show only commits by user" {
		t.Errorf("filter prompt title = %q, want Show only commits by user", got)
	}
	if got := prompt.input.GetLabel(); got != "User name " {
		t.Errorf("filter prompt label = %q, want 'User name '", got)
	}
	if !slices.Equal(prompt.buttons, []string{"Cancel", "Confirm"}) {
		t.Errorf("filter prompt buttons = %v, want [Cancel Confirm]", prompt.buttons)
	}

	// 取消不改变过滤状态。
	sendKey(prompt.input, tcell.KeyEscape, 0, tcell.ModNone, setFocus)
	if tu.promptVisible || tu.root.HasPage("filter-user") || tu.FilterByUser != nil {
		t.Errorf("cancel filter prompt: prompt=%v page=%v filter=%+v", tu.promptVisible, tu.root.HasPage("filter-user"), tu.FilterByUser)
	}

	// 空输入确认保持弹窗打开，不设置过滤。
	sendKey(tu.commitList, tcell.KeyRune, keymap.commitFilterUser.ch, tcell.ModShift, setFocus)
	prompt = tu.root.GetPage("filter-user").(*modalForm)
	prompt.input.SetText("   ")
	sendKey(prompt.input, tcell.KeyEnter, 0, tcell.ModNone, setFocus)
	if !tu.promptVisible || !tu.root.HasPage("filter-user") || tu.FilterByUser != nil {
		t.Errorf("empty confirm should keep prompt open: prompt=%v filter=%+v", tu.promptVisible, tu.FilterByUser)
	}

	// 输入用户名校验为只有 Name 的虚拟用户；确认后按该用户过滤并显示 U+用户名 badge。
	prompt.input.SetText(" alice ")
	sendKey(prompt.input, tcell.KeyEnter, 0, tcell.ModNone, setFocus)
	if tu.promptVisible || tu.root.HasPage("filter-user") {
		t.Errorf("confirm did not close filter prompt: prompt=%v", tu.promptVisible)
	}
	if tu.FilterByUser == nil || tu.FilterByUser.Mine || tu.FilterByUser.User != (core.User{Name: "alice"}) {
		t.Fatalf("custom filter = %+v, want name-only alice", tu.FilterByUser)
	}
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != cAlice.Hash {
		t.Errorf("custom filtered commits = %+v, want only Alice", tu.Commits)
	}
	badge := tu.commitBadge()
	if len(badge) != 2 ||
		badge[0].text != "U" || badge[0].foreground != tcell.ColorDefault ||
		badge[1].text != " alice " || badge[1].foreground != colorMuted.cell {
		t.Errorf("custom badge = %+v, want U(default)+' alice '(colorMuted)", badge)
	}

	// 当前是自定义过滤时再按 U：直接清空，不打开弹窗。
	sendKey(tu.commitList, tcell.KeyRune, keymap.commitFilterUser.ch, tcell.ModShift, setFocus)
	if tu.promptVisible || tu.FilterByUser != nil || len(tu.commitBadge()) != 0 || len(tu.Commits) != 2 {
		t.Errorf("U clear custom filter: prompt=%v filter=%+v badge=%+v commits=%d",
			tu.promptVisible, tu.FilterByUser, tu.commitBadge(), len(tu.Commits))
	}

	// M 与 U 互相切换；各自只能在自身激活时清空自己。
	tu.toggleOnlyMine()
	if tu.FilterByUser == nil || !tu.FilterByUser.Mine {
		t.Fatalf("M filter not active: %+v", tu.FilterByUser)
	}
	sendKey(tu.commitList, tcell.KeyRune, keymap.commitFilterUser.ch, tcell.ModShift, setFocus)
	if !tu.promptVisible || tu.FilterByUser == nil || !tu.FilterByUser.Mine {
		t.Fatalf("U while M active should open prompt and keep M: prompt=%v filter=%+v", tu.promptVisible, tu.FilterByUser)
	}
	prompt = tu.root.GetPage("filter-user").(*modalForm)
	prompt.input.SetText("bob")
	sendKey(prompt.input, tcell.KeyEnter, 0, tcell.ModNone, setFocus)
	if tu.FilterByUser == nil || tu.FilterByUser.Mine || tu.FilterByUser.User.Name != "bob" {
		t.Fatalf("U while M active did not switch to custom: %+v", tu.FilterByUser)
	}
	tu.toggleOnlyMine()
	if tu.FilterByUser == nil || !tu.FilterByUser.Mine {
		t.Fatalf("M while U active did not switch to M: %+v", tu.FilterByUser)
	}
	tu.toggleOnlyMine()
	if tu.FilterByUser != nil {
		t.Fatalf("second M did not clear M filter: %+v", tu.FilterByUser)
	}
}

func TestEscClearsFilterByUserOnly(t *testing.T) {
	cAlice := core.Commit{Hash: "a1", Subject: "alice", Author: "Alice", Email: "alice@corp.com", Date: time.Now()}
	cBob := core.Commit{Hash: "b1", Subject: "bob", Author: "Bob", Email: "bob@corp.com", Date: time.Now()}
	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo", User: core.User{Name: "Alice", Email: "alice@corp.com"}},
		Refs:       core.Refs{Branches: []core.Branch{{Name: "main", Hash: cBob.Hash}, {Name: "feat", Hash: cAlice.Hash}}},
		AllCommits: []core.Commit{cAlice, cBob},
	})
	tu.RefSelection = map[string]core.RefSelectMode{"main": core.RefSelectInclude}
	tu.FilterByUser = &core.CommitUserFilter{User: core.User{Name: "Alice"}}
	tu.setCommits(tu.displayCommits())
	if len(tu.Commits) != 0 {
		t.Fatalf("combined filter commits = %+v, want empty", tu.Commits)
	}

	tu.app.SetFocus(tu.commitList)
	setFocus := func(p tview.Primitive) { tu.app.SetFocus(p) }

	// commit list 按 Esc 只清除 FilterByUser，不影响 RefSelection，并恢复对应提交。
	sendKey(tu.commitList, tcell.KeyEscape, 0, tcell.ModNone, setFocus)
	if tu.FilterByUser != nil || len(tu.commitBadge()) != 0 {
		t.Errorf("FilterByUser after Esc = %+v badge=%+v, want cleared", tu.FilterByUser, tu.commitBadge())
	}
	if tu.RefSelection["main"] != core.RefSelectInclude {
		t.Errorf("RefSelection after Esc = %+v, want main include preserved", tu.RefSelection)
	}
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != cBob.Hash {
		t.Errorf("commits after Esc = %+v, want [cBob]", tu.Commits)
	}

	// M 过滤同样可以通过 Esc 清除，且仍然保留 RefSelection。
	tu.toggleOnlyMine()
	if tu.FilterByUser == nil || !tu.FilterByUser.Mine || len(tu.Commits) != 0 {
		t.Fatalf("M filter state = %+v commits=%+v, want active and empty", tu.FilterByUser, tu.Commits)
	}
	sendKey(tu.commitList, tcell.KeyEscape, 0, tcell.ModNone, setFocus)
	if tu.FilterByUser != nil || tu.RefSelection["main"] != core.RefSelectInclude ||
		len(tu.Commits) != 1 || tu.Commits[0].Hash != cBob.Hash {
		t.Errorf("after Esc M filter=%+v selection=%+v commits=%+v, want cleared filter and [cBob]",
			tu.FilterByUser, tu.RefSelection, tu.Commits)
	}
}

func TestSetCommitsSelectionRecoveryAndEmpty(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	c3 := core.Commit{Hash: "3333333", Subject: "third", Author: "Alice", Date: time.Now(), Body: "long body text for width sync check"}
	c2 := core.Commit{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Now()}
	c1 := core.Commit{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Now()}

	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo"},
		AllCommits: []core.Commit{c3, c2, c1},
	})

	// 1. 重排后按 hash（而非旧行号）恢复选中项。
	tu.commitList.SetCurrentItem(1) // c2
	tu.setCommits([]core.Commit{c1, c3, c2})
	if tu.commitList.CurrentItem() != 2 || tu.CurrentCommit.Hash != c2.Hash {
		t.Errorf("hash recovery landed on row %d (%s), want row 2 (c2)", tu.commitList.CurrentItem(), tu.CurrentCommit.Hash)
	}

	// 2. pendingCommit 显式指定优先于原选中项，并在消费后清空。
	tu.pendingCommit = pendingValue(c1.Hash)
	tu.setCommits([]core.Commit{c3, c2, c1})
	if tu.commitList.CurrentItem() != 2 || tu.CurrentCommit.Hash != c1.Hash || tu.pendingCommit.kind != pendingKindNone {
		t.Errorf("pendingCommit target = (row=%d, cur=%s, pending=%+v)", tu.commitList.CurrentItem(), tu.CurrentCommit.Hash, tu.pendingCommit)
	}

	// 3. 原项与 pending 均已不存在时回落第 0 行。
	tu.setCommits([]core.Commit{c3})
	if tu.commitList.CurrentItem() != 0 || tu.CurrentCommit.Hash != c3.Hash {
		t.Errorf("fallback row = %d (%s), want 0 (c3)", tu.commitList.CurrentItem(), tu.CurrentCommit.Hash)
	}

	// 4. syncCommitInfoWidth 在宽变化时更新 infoWidth 并重排正文。
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)
	if tu.infoWidth <= 0 || !strings.Contains(tu.commitInfo.GetText(true), "long body text") {
		t.Errorf("syncCommitInfoWidth: infoWidth=%d text=%q", tu.infoWidth, tu.commitInfo.GetText(true))
	}

	// 5. 空提交列表清空当前提交详情、文件树和 diff。
	tu.setCommits(nil)
	if tu.CurrentCommit.Hash != "" || tu.commitInfo.GetText(true) != "" || len(tu.fileList.GetRoot().GetChildren()) != 0 || !strings.Contains(tu.fileDiff.GetText(true), "no commits") {
		t.Errorf("empty setCommits did not clear panels: cur=%q info=%q diff=%q",
			tu.CurrentCommit.Hash, tu.commitInfo.GetText(true), tu.fileDiff.GetText(true))
	}
}

func TestShowCommitOpFormReset(t *testing.T) {
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{HeadRef: "main"},
	})
	tu.activeTab = tabChange
	tu.commitSubject.SetText("feat: wip", false)
	tu.commitDescription.SetText("details", false)
	tu.amendCheck.SetChecked(true)

	// 1. opCommit 失败时保留用户草稿，不清空输入栏。
	tu.showCommitOp(commitOpRequest{op: opCommit}, "", errors.New("pre-commit failed"))
	if tu.commitSubject.GetText() != "feat: wip" || tu.commitDescription.GetText() != "details" || !tu.amendCheck.IsChecked() {
		t.Error("failed opCommit should preserve form inputs")
	}

	// 2. opCommit 成功后清空输入栏并将焦点回到 changeList。
	tu.app.SetFocus(tu.commitButton)
	tu.showCommitOp(commitOpRequest{op: opCommit}, "", nil)
	if tu.commitSubject.GetText() != "" || tu.commitDescription.GetText() != "" || tu.amendCheck.IsChecked() || !tu.changeList.HasFocus() {
		t.Errorf("succeeded opCommit state: subj=%q desc=%q amend=%v focused=%v",
			tu.commitSubject.GetText(), tu.commitDescription.GetText(), tu.amendCheck.IsChecked(), tu.changeList.HasFocus())
	}

	// 3. AutostashError 沿用完成文案并附带原因，不报成 failed。
	c1 := core.Commit{Hash: "1234567890"}
	tu.showCommitOp(commitOpRequest{op: opRebase, commit: c1}, "", &core.AutostashError{Err: errors.New("pop conflict")})
	if got := tu.statusBar.GetText(true); !strings.HasPrefix(got, "rebased onto 1234567;") || strings.Contains(got, "failed") {
		t.Errorf("AutostashError status = %q", got)
	}
}
