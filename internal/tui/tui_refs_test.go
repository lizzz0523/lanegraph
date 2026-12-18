package tui

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestRefreshWorktreesVisibilityAndFocus(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo-main", Name: "repo-main"},
		Refs: core.Refs{
			Worktrees: []core.Worktree{
				{Path: "/tmp/repo-main", Current: true},
				{Path: "/tmp/repo-wt1"},
			},
		},
	})
	tu.refreshWorktrees("/tmp/repo-wt1")
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	if _, _, _, h := tu.worktreePanel.GetRect(); h == 0 {
		t.Fatal("worktreePanel height = 0 with 2 worktrees")
	}

	// 再次刷新且传空 selected 时，应保留当前选中的 linked worktree（不跳回主工作区）。
	tu.refreshWorktrees("")
	cur, ok := tu.worktreeList.GetCurrentNode().GetReference().(core.Worktree)
	if !ok || cur.Path != "/tmp/repo-wt1" {
		t.Errorf("worktree selection after refresh = %+v, want /tmp/repo-wt1", cur)
	}

	// 只剩一个工作区且原本焦点在 worktreeList 上时，收起面板并把焦点迁回 refList。
	tu.app.SetFocus(tu.worktreeList)
	tu.Worktrees = []core.Worktree{{Path: "/tmp/repo-main", Current: true}}
	tu.refreshWorktrees("")
	tu.root.Draw(screen)

	if _, _, _, h := tu.worktreePanel.GetRect(); h != 0 {
		t.Errorf("worktreePanel height = %d with single worktree, want 0", h)
	}
	if !tu.refList.HasFocus() || tu.worktreeList.HasFocus() {
		t.Errorf("focus after hiding worktreePanel: refList=%v worktreeList=%v", tu.refList.HasFocus(), tu.worktreeList.HasFocus())
	}
}

func TestToggleRefFolderAndSelection(t *testing.T) {
	c2 := core.Commit{Hash: "2222222", Subject: "on main", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)}
	c1 := core.Commit{Hash: "1111111", Subject: "on feat", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadBranch: "main",
			Branches: []core.Branch{
				{Name: "main", Hash: c2.Hash},
				{Name: "feat/a", Hash: c1.Hash},
			},
			Tags: []core.Tag{{Name: "v1", Hash: c2.Hash}},
		},
		AllCommits: []core.Commit{c2, c1},
	})
	tu.refreshRefs("")

	// 1. toggleRefFolder 切换折叠状态并记录在 refFolderExpanded 中。
	featFolder := findFolderByKey(tu.refList.GetRoot(), "local/feat")
	if featFolder == nil || !featFolder.IsExpanded() {
		t.Fatal("expected expanded local/feat folder")
	}
	tu.toggleRefFolder(featFolder)
	if featFolder.IsExpanded() || tu.refFolderExpanded["local/feat"] {
		t.Errorf("after collapse: expanded=%v map=%v", featFolder.IsExpanded(), tu.refFolderExpanded["local/feat"])
	}

	// 2. Include -> Exclude -> 再次 Exclude 取消过滤，实时同步 t.Commits；非分支节点忽略。
	featNode := tu.refNode("feat/a")
	featTarget, ok := refTargetFromNode(featNode)
	if !ok {
		t.Fatal("feat node did not produce a ref target")
	}
	tu.toggleRefInclude(featTarget)
	if tu.RefSelection["feat/a"] != core.RefSelectInclude {
		t.Fatalf("RefSelection = %+v, want feat/a=Include", tu.RefSelection)
	}
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != c1.Hash {
		t.Errorf("included commits = %+v, want [c1]", tu.Commits)
	}

	tu.toggleRefExclude(featTarget)
	if tu.RefSelection["feat/a"] != core.RefSelectExclude {
		t.Fatalf("RefSelection = %+v, want feat/a=Exclude", tu.RefSelection)
	}
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != c2.Hash {
		t.Errorf("excluded commits = %+v, want [c2]", tu.Commits)
	}

	tu.toggleRefExclude(featTarget)
	if len(tu.RefSelection) != 0 || len(tu.Commits) != 2 {
		t.Errorf("cleared filter: selection=%+v commits=%d, want empty, 2", tu.RefSelection, len(tu.Commits))
	}

	tagNode := tu.refNode("v1")
	tagTarget, ok := refTargetFromNode(tagNode)
	if !ok {
		t.Fatal("tag node did not produce a ref target")
	}
	tu.toggleRefInclude(tagTarget)
	if folderTarget, ok := refTargetFromNode(featFolder); ok {
		t.Errorf("folder node produced ref target: %+v", folderTarget)
	}
	if len(tu.RefSelection) != 0 {
		t.Errorf("non-branch nodes modified RefSelection: %+v", tu.RefSelection)
	}
}

func TestEscClearsRefSelectionOnly(t *testing.T) {
	c2 := core.Commit{Hash: "2222222", Subject: "on main", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)}
	c1 := core.Commit{Hash: "1111111", Subject: "on feat", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadBranch: "main",
			Branches: []core.Branch{
				{Name: "main", Hash: c2.Hash},
				{Name: "feat/a", Hash: c1.Hash},
			},
		},
		AllCommits: []core.Commit{c2, c1},
	})
	tu.refreshRefs("")
	tu.FilterByUser = &core.CommitUserFilter{User: core.User{Name: "Alice"}, Mine: true}
	tu.setCommits(tu.displayCommits())

	featTarget, ok := refTargetFromNode(tu.refNode("feat/a"))
	if !ok {
		t.Fatal("feat/a node did not produce a ref target")
	}
	tu.toggleRefInclude(featTarget)
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != c1.Hash {
		t.Fatalf("included commits = %+v, want [c1]", tu.Commits)
	}

	// ref list 按 Esc 只清除 RefSelection，不影响 FilterByUser，并恢复对应的提交列表。
	tu.app.SetFocus(tu.refList)
	setFocus := func(p tview.Primitive) { tu.app.SetFocus(p) }
	sendKey(tu.refList, tcell.KeyEscape, 0, tcell.ModNone, setFocus)
	if len(tu.RefSelection) != 0 {
		t.Errorf("RefSelection after Esc = %+v, want empty", tu.RefSelection)
	}
	if tu.FilterByUser == nil || !tu.FilterByUser.Mine || tu.FilterByUser.User.Name != "Alice" {
		t.Errorf("FilterByUser after Esc = %+v, want preserved Alice M filter", tu.FilterByUser)
	}
	if len(tu.Commits) != 2 || tu.Commits[0].Hash != c2.Hash || tu.Commits[1].Hash != c1.Hash {
		t.Errorf("commits after Esc = %+v, want [c2 c1]", tu.Commits)
	}
}

func TestRefreshHeadLabel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: filepath.Join(home, "work", "repo"), Name: "repo"},
		Refs: core.Refs{HeadRef: "main"},
	})
	tu.refreshHeadLabel()
	if got := tu.headLabel.GetText(true); got != "~/work/repo:main" {
		t.Errorf("headLabel = %q, want ~/work/repo:main", got)
	}
}

func TestShowRefsPendingAndPrune(t *testing.T) {
	c2 := core.Commit{Hash: "2222222", Subject: "second", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC), Parents: []string{"1111111"}}
	c1 := core.Commit{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Date(2026, 2, 1, 11, 0, 0, 0, time.UTC)}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			HeadRef:    "main",
			HeadBranch: "main",
			HeadHash:   c2.Hash,
			Branches: []core.Branch{
				{Name: "main", Hash: c2.Hash},
				{Name: "feat", Hash: c1.Hash},
				{Name: "gone", Hash: c1.Hash},
			},
		},
		AllCommits: []core.Commit{c2, c1},
	})
	tu.RefSelection = map[string]core.RefSelectMode{"gone": core.RefSelectInclude}

	// 1. 加载失败时不得丢弃 pendingRef。
	tu.pendingRef = pendingValue("feat")
	tu.pendingCommit = pendingHead()
	tu.showRefs(refsRequest{}, core.Refs{}, errors.New("git failed"))
	if tu.pendingRef != pendingValue("feat") {
		t.Errorf("showRefs error discarded pendingRef: %+v", tu.pendingRef)
	}

	// 2. 加载成功时：恢复 pendingRef，prune 掉已删除分支 "gone"，并在 HeadHash 已在列表内时定位并清零 pendingCommit。
	nextRefs := core.Refs{
		HeadRef:    "feat",
		HeadBranch: "feat",
		HeadHash:   c1.Hash,
		Branches: []core.Branch{
			{Name: "main", Hash: c2.Hash},
			{Name: "feat", Hash: c1.Hash},
		},
		Stashes: []core.Stash{{Name: "stash@{0}", Hash: "s0", Subject: "wip", Parents: []string{c2.Hash}}},
	}
	tu.showRefs(refsRequest{}, nextRefs, nil)
	if tu.currentRef() != "feat" || tu.pendingRef.kind != pendingKindNone {
		t.Errorf("after showRefs: currentRef=%q pendingRef=%+v, want feat, none", tu.currentRef(), tu.pendingRef)
	}
	if _, ok := tu.RefSelection["gone"]; ok {
		t.Error("pruneRefSelection did not remove deleted branch 'gone'")
	}
	if tu.pendingCommit.kind != pendingKindNone || tu.Commits[tu.commitList.CurrentItem()].Hash != c1.Hash {
		t.Errorf("pendingCommit not resolved to c1: pending=%+v current=%s", tu.pendingCommit, tu.Commits[tu.commitList.CurrentItem()].Hash)
	}

	// 3. 若新的 HeadHash 尚未出现在旧提交列表里，pendingHead 应降级为 pendingValue(HeadHash) 留给 setCommits 消费。
	tu.pendingCommit = pendingHead()
	futureRefs := nextRefs
	futureRefs.HeadHash = "9999999"
	tu.showRefs(refsRequest{}, futureRefs, nil)
	if tu.pendingCommit != pendingValue("9999999") {
		t.Errorf("pendingCommit for unseen HeadHash = %+v, want pendingValue(9999999)", tu.pendingCommit)
	}
}

func TestShowRenameMigratesRefSelection(t *testing.T) {
	tu := newTestTUI(t, nil)
	tu.RefSelection = map[string]core.RefSelectMode{"old-feat": core.RefSelectInclude}

	req := renameRequest{branch: core.Branch{Name: "old-feat"}, newName: "new-feat"}
	// 失败路径不迁移过滤状态。
	tu.showRename(req, "", errors.New("rename failed"))
	if tu.RefSelection["old-feat"] != core.RefSelectInclude || len(tu.RefSelection) != 1 {
		t.Errorf("failed showRename mutated RefSelection: %+v", tu.RefSelection)
	}

	// 成功后将过滤条件迁移到新分支名并设置 pendingRef。
	tu.showRename(req, "new-feat", nil)
	if _, oldExists := tu.RefSelection["old-feat"]; oldExists || tu.RefSelection["new-feat"] != core.RefSelectInclude {
		t.Errorf("RefSelection after rename = %+v, want only new-feat=Include", tu.RefSelection)
	}
	if tu.pendingRef != pendingValue("new-feat") {
		t.Errorf("pendingRef after rename = %+v, want pendingValue(new-feat)", tu.pendingRef)
	}
}

func TestShowWorktreeLockAndSwitchStateReset(t *testing.T) {
	cOld := core.Commit{Hash: "old1111", Subject: "old", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)}
	cNew := core.Commit{Hash: "new2222", Subject: "new", Author: "Bob", Date: time.Date(2026, 2, 2, 12, 0, 0, 0, time.UTC)}

	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/wt-old", Name: "wt-old"},
		Refs: core.Refs{
			HeadRef:    "main",
			HeadBranch: "main",
			HeadHash:   cOld.Hash,
			Worktrees: []core.Worktree{
				{Path: "/tmp/wt-old", Current: true},
				{Path: "/tmp/wt-new"},
			},
			Branches: []core.Branch{{Name: "main", Hash: cOld.Hash}},
		},
		AllCommits: []core.Commit{cOld},
	})

	// 1. showWorktreeLock 应先就地更新内存中的 Locked 状态。
	tu.showWorktreeLock(worktreeLockRequest{worktree: core.Worktree{Path: "/tmp/wt-new"}, locked: true}, "wt-new", nil)
	if !tu.Worktrees[1].Locked {
		t.Error("showWorktreeLock did not optimistically update Locked state")
	}

	// 2. worktreeSwitch 失败时复位 switching 并保持原工作区路径。
	tu.switching = true
	tu.showWorktreeSwitch(worktreeSwitchRequest{repo: core.Repo{Path: "/tmp/wt-new", Name: "wt-new"}}, worktreeSwitchResult{}, errors.New("boom"))
	if tu.switching || tu.Path != "/tmp/wt-old" {
		t.Errorf("failed switch state: switching=%v path=%q", tu.switching, tu.Path)
	}

	// 3. 成功切换时清空旧工作区的所有残留会话状态，一次性上屏新数据（含脏 worktree 强制删除提示）。
	tu.RefSelection = map[string]core.RefSelectMode{"main": core.RefSelectInclude}
	tu.setCompare(&cOld)
	tu.pendingRef = pendingValue("old-ref")
	tu.pendingCommit = pendingValue(cOld.Hash)
	tu.refFolderExpanded = map[string]bool{"local/feat": true}
	tu.changeFolderExpanded = map[string]bool{"Staged Changes/pkg": true}
	tu.setRefFilter("old")
	tu.commitSubject.SetText("draft subject", false)
	tu.commitDescription.SetText("draft body", false)
	tu.amendCheck.SetChecked(true)
	tu.switching = true

	res := worktreeSwitchResult{
		refs: core.Refs{
			HeadRef:    "feat",
			HeadBranch: "feat",
			HeadHash:   cNew.Hash,
			Worktrees:  []core.Worktree{{Path: "/tmp/wt-new", Current: true}},
			Branches:   []core.Branch{{Name: "feat", Hash: cNew.Hash}},
		},
		commits:   []core.Commit{cNew},
		changes:   []core.FileChange{{Path: "new.go", Scope: core.ScopeUnstaged, Status: "M"}},
		deleteErr: core.ErrWorktreeDirty,
	}
	tu.showWorktreeSwitch(worktreeSwitchRequest{
		repo:           core.Repo{Path: "/tmp/wt-new", Name: "wt-new"},
		deleteWorktree: core.Worktree{Path: "/tmp/wt-old"},
	}, res, nil)

	if tu.switching || tu.Path != "/tmp/wt-new" {
		t.Errorf("after switch: switching=%v path=%q", tu.switching, tu.Path)
	}
	if len(tu.RefSelection) != 0 || tu.CompareCommit != nil ||
		tu.pendingRef.kind != pendingKindNone || tu.pendingCommit.kind != pendingKindNone ||
		tu.refFolderExpanded != nil || tu.changeFolderExpanded != nil ||
		tu.refFilterText != "" || tu.refFilter.GetText() != "" ||
		tu.commitSubject.GetText() != "" || tu.commitDescription.GetText() != "" || tu.amendCheck.IsChecked() {
		t.Error("showWorktreeSwitch left stale state from previous worktree")
	}
	if len(tu.Commits) != 1 || tu.Commits[0].Hash != cNew.Hash || len(tu.LocalChanges) != 1 || tu.LocalChanges[0].Path != "new.go" {
		t.Errorf("new worktree data mismatch: commits=%+v changes=%+v", tu.Commits, tu.LocalChanges)
	}
	if !tu.promptVisible || !tu.root.HasPage("force-delete-worktree") {
		t.Error("ErrWorktreeDirty during switch should prompt force-delete")
	}
}

func TestRefCommitResolvesStash(t *testing.T) {
	stash := core.Stash{Name: "stash@{0}", Hash: "s0", Parents: []string{"base0", "index0"}, Author: "Alice", Subject: "wip"}
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{Stashes: []core.Stash{stash}},
	})

	commit, ok := tu.refCommit(stashTarget(stash))
	if !ok || commit.Hash != stash.Hash || !commit.IsStash() || commit.Subject != stash.Subject ||
		len(commit.Parents) != 1 || commit.Parents[0] != "base0" {
		t.Fatalf("refCommit(stash) = (%+v, %v), want stash commit row", commit, ok)
	}
}
