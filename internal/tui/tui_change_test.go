package tui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"
)

func TestHistoryLocateAndClose(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	c3 := core.Commit{Hash: "3333333", Subject: "third", Author: "Alice", Date: time.Now()}
	c1 := core.Commit{Hash: "1111111", Subject: "first", Author: "Alice", Date: time.Now()}

	tu := newTestTUI(t, &core.State{
		Repo:       core.Repo{Path: "/tmp/repo", Name: "repo"},
		AllCommits: []core.Commit{c3, c1},
	})
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	// 目录或 nil 节点不得打开文件历史弹窗。
	tu.openHistory(nil)
	tu.openHistory(newFolderNode("pkg", "pkg", true))
	if tu.historyVisible {
		t.Fatal("openHistory should ignore nil and folder nodes")
	}

	// 打开历史弹窗、关闭后收到迟到的 showHistory 回调应安全退出。
	fileNode := newLeafNode("a.go", core.FileChange{Path: "a.go"})
	tu.openHistory(fileNode)
	if !tu.historyVisible || tu.historyView == nil || tu.historyState == nil {
		t.Fatal("openHistory did not open history popup")
	}
	tu.closeHistory()
	if tu.historyVisible || tu.historyView != nil || tu.historyState != nil {
		t.Fatal("closeHistory did not clear history state")
	}
	tu.statusStart("history", "loading file history a.go")
	tu.showHistory(historyRequest{path: "a.go"}, []core.Commit{c3, c1}, nil)
	if tu.historyVisible || tu.historyView != nil || tu.historyState != nil {
		t.Fatal("late showHistory reopened closed history popup")
	}
	if _, busy := tu.statusBusy["history"]; busy {
		t.Errorf("late showHistory did not cancel history status slot: %+v", tu.statusBusy)
	}

	// 在弹窗内选中 c1 并 locateHistory：在 tabCommit 下直接定位到 c1；在 tabChange 下切回 tabCommit。
	tu.openHistory(fileNode)
	tu.showHistory(historyRequest{path: "a.go"}, []core.Commit{c3, c1}, nil)
	tu.historyView.list.SetCurrentItem(1)
	tu.locateHistory()
	if tu.historyVisible || tu.commitList.CurrentItem() != 1 || tu.pendingCommit.kind != pendingKindNone || !tu.commitList.HasFocus() {
		t.Errorf("locateHistory on tabCommit: visible=%v row=%d pending=%+v focused=%v",
			tu.historyVisible, tu.commitList.CurrentItem(), tu.pendingCommit, tu.commitList.HasFocus())
	}

	tu.activeTab = tabChange
	tu.openHistory(fileNode)
	unloaded := core.Commit{Hash: "9999999", Subject: "older", Author: "Alice", Date: time.Now()}
	tu.showHistory(historyRequest{path: "a.go"}, []core.Commit{unloaded}, nil)
	tu.locateHistory()
	if tu.activeTab != tabCommit || tu.pendingCommit != pendingValue("9999999") || !tu.commitList.HasFocus() {
		t.Errorf("locateHistory from tabChange: tab=%q pending=%+v focused=%v",
			tu.activeTab, tu.pendingCommit, tu.commitList.HasFocus())
	}
}

func TestToggleLocalChangeAndSelectedLinesGuard(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, nil)

	reqs := make(chan changeOpRequest, 8)
	done := make(chan struct{}, 8)
	tu.tasks.change.Close()
	tu.tasks.change.Wait()
	tu.tasks.change = async.New(async.Config[string, changeOpRequest]{
		Key: func(r changeOpRequest) string { return r.path },
		Run: func(_ context.Context, req changeOpRequest) (string, error) {
			reqs <- req
			return "", nil
		},
		OnResult: func(changeOpRequest, string, error) {
			done <- struct{}{}
		},
		NoCache:   true,
		Exclusive: true,
	})
	nextReq := func() changeOpRequest {
		t.Helper()
		var req changeOpRequest
		select {
		case req = <-reqs:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for changeOpRequest")
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timeout waiting for change task completion")
		}
		return req
	}

	// 1. 构造本地变更树并测试目录展开持久化与文件/目录 stage/unstage 分发。
	unstagedA := core.FileChange{Path: "pkg/a.go", Scope: core.ScopeUnstaged, Status: "M"}
	unstagedB := core.FileChange{Path: "pkg/b.go", Scope: core.ScopeUnstaged, Status: "M"}
	stagedC := core.FileChange{Path: "c.go", Scope: core.ScopeStaged, Status: "A"}
	tu.applyChanges([]core.FileChange{unstagedA, unstagedB, stagedC}, core.FileChange{}, "")
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	pkgFolder := findFolderByKey(tu.changeList.GetRoot(), "Unstaged Changes/pkg")
	if pkgFolder == nil || !pkgFolder.IsExpanded() {
		t.Fatal("expected expanded pkg folder")
	}
	tu.toggleLocalFolder(pkgFolder)
	if pkgFolder.IsExpanded() || tu.changeFolderExpanded["Unstaged Changes/pkg"] {
		t.Errorf("toggleLocalFolder did not persist collapsed state")
	}

	// 目录节点 stage 目录内全部文件并带上目录路径。
	tu.changeList.SetCurrentNode(pkgFolder)
	tu.toggleLocalChange(tu.changeList.GetCurrentNode())
	if r := nextReq(); r.op != opStage || len(r.changes) != 2 || r.path != "pkg" {
		t.Errorf("folder toggleLocalChange = %+v", r)
	}

	// 单文件节点按 Scope 区分 opStage / opUnstage。
	tu.changeList.SetCurrentNode(findLocalNode(tu.changeList.GetRoot(), stagedC))
	tu.toggleLocalChange(tu.changeList.GetCurrentNode())
	if r := nextReq(); r.op != opUnstage || r.path != "c.go" {
		t.Errorf("staged toggleLocalChange = %+v", r)
	}

	// 2. selectedLocalLines 守卫与按行 stage/unstage。
	tu.setCurrentChange(nil)
	if _, _, ok := tu.selectedLocalLines("staged"); ok {
		t.Error("expected false when CurrentChange is empty")
	}

	tu.CurrentChange = unstagedA
	tu.changeDiff.SetReference(stagedC) // Scope/Path 不匹配（模拟加载中旧 diff）
	if _, _, ok := tu.selectedLocalLines("staged"); ok {
		t.Error("expected false when diff reference mismatches CurrentChange")
	}

	renamed := core.FileChange{Path: "new.go", OldPath: "old.go", Scope: core.ScopeUnstaged}
	tu.CurrentChange = renamed
	tu.changeDiff.SetReference(renamed)
	if _, _, ok := tu.selectedLocalLines("staged"); ok {
		t.Error("expected false for renamed file")
	}

	doc := buildRenderedDiff(sampleMultiHunkRaw, 60)
	tu.CurrentChange = unstagedA
	tu.changeDiff.SetReference(unstagedA)
	tu.changeDiff.SetDiff(doc)
	if _, _, ok := tu.selectedLocalLines("staged"); ok {
		t.Error("expected false when no lines selected")
	}

	tu.changeDiff.toggleHunk(&doc.Blocks[0])
	tu.toggleLocalLines()
	if r := nextReq(); r.op != opStageLines || len(r.lines) == 0 || r.path != unstagedA.Path {
		t.Errorf("unstaged toggleLocalLines = %+v", r)
	}

	tu.CurrentChange = stagedC
	tu.changeDiff.SetReference(stagedC)
	tu.toggleLocalLines()
	if r := nextReq(); r.op != opUnstageLines || len(r.lines) == 0 || r.path != stagedC.Path {
		t.Errorf("staged toggleLocalLines = %+v", r)
	}
}

func TestDiffOptionsAndBadge(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, nil)
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	if got := tu.diffBadge(); got != "" {
		t.Fatalf("default diffBadge = %q, want empty", got)
	}
	tu.toggleWhitespace()
	if got := tu.diffBadge(); got != "W" {
		t.Errorf("after toggleWhitespace badge = %q, want W", got)
	}
	tu.toggleSideBySide()
	if got := tu.diffBadge(); got != "WS" {
		t.Errorf("after toggleSideBySide badge = %q, want WS", got)
	}
	tu.changeDiffContext(-1)
	if tu.ContextSize != core.DefaultDiffContextSize || tu.diffBadge() != "WS" {
		t.Errorf("clamped ContextSize = %d badge = %q", tu.ContextSize, tu.diffBadge())
	}
	tu.changeDiffContext(2)
	if got := tu.diffBadge(); got != "WSC5" {
		t.Errorf("after +2 context badge = %q, want WSC5", got)
	}
	tu.toggleFullContext()
	if got := tu.diffBadge(); got != "WSA" {
		t.Errorf("full context badge = %q, want WSA", got)
	}
	tu.toggleFullContext()
	if tu.ContextSize != core.DefaultDiffContextSize || tu.diffBadge() != "WS" {
		t.Errorf("after exit full context: size=%d badge=%q", tu.ContextSize, tu.diffBadge())
	}

	opts := tu.diffOptions(tu.fileDiff)
	if opts.Width <= 0 || opts.IgnoreWhitespace || !opts.SideBySide || opts.ContextSize != core.DefaultDiffContextSize {
		t.Errorf("diffOptions = %+v", opts)
	}
}

func TestShowLocalChangesRecoveryAndNoop(t *testing.T) {
	tu := newTestTUI(t, nil)
	f1 := core.FileChange{Path: "pkg/a.go", Scope: core.ScopeUnstaged, Status: "M"}
	f2 := core.FileChange{Path: "b.go", Scope: core.ScopeStaged, Status: "A"}

	// 1. 首次加载建树后，若再次收到完全相同的变更切片，跳过重建保留原树对象（含折叠状态）。
	tu.showLocal(localFilesRequest{}, []core.FileChange{f1, f2}, nil)
	origRoot := tu.changeList.GetRoot()
	pkgNode := findFolderByKey(origRoot, "Unstaged Changes/pkg")
	tu.toggleLocalFolder(pkgNode)

	tu.showLocal(localFilesRequest{}, []core.FileChange{f1, f2}, nil)
	if tu.changeList.GetRoot() != origRoot || pkgNode.IsExpanded() {
		t.Error("identical showLocal should preserve existing tree root and folder state")
	}

	// 2. 文件从 Unstaged 变成 Staged 后，选中项跨分组跟踪恢复到 Staged a.go。
	tu.changeList.SetCurrentNode(findLocalNode(origRoot, f1))
	tu.setCurrentChange(tu.changeList.GetCurrentNode())
	stagedF1 := core.FileChange{Path: "pkg/a.go", Scope: core.ScopeStaged, Status: "M"}
	tu.showLocal(localFilesRequest{}, []core.FileChange{stagedF1, f2}, nil)
	if tu.CurrentChange != stagedF1 {
		t.Errorf("cross-scope selection recovery = %+v, want %+v", tu.CurrentChange, stagedF1)
	}

	// 3. 光标停在目录上刷新时，按完整路径恢复到对应目录节点。
	stagedPkg := findFolderByKey(tu.changeList.GetRoot(), "Staged Changes/pkg")
	tu.changeList.SetCurrentNode(stagedPkg)
	tu.setCurrentChange(stagedPkg)
	tu.showLocal(localFilesRequest{}, []core.FileChange{stagedF1}, nil)
	if cur, ok := tu.changeList.GetCurrentNode().GetReference().(folder); !ok || cur.name != "pkg" {
		t.Errorf("folder recovery = %+v, want folder pkg", tu.changeList.GetCurrentNode().GetReference())
	}

	// 4. 空切片与错误各自正确区分 LocalChanges 状态（[] vs nil）。
	tu.showLocal(localFilesRequest{}, []core.FileChange{}, nil)
	if tu.LocalChanges == nil || len(tu.LocalChanges) != 0 || tu.CurrentChange.Path != "" || tu.changeListPanel.GetTitle() != "Local Changes (0)" {
		t.Errorf("empty local changes state: slice=%v cur=%+v title=%q", tu.LocalChanges, tu.CurrentChange, tu.changeListPanel.GetTitle())
	}
	tu.showLocal(localFilesRequest{}, nil, errors.New("status failed"))
	if tu.LocalChanges != nil || tu.CurrentChange.Path != "" || tu.changeListPanel.GetTitle() != "Local Changes" {
		t.Errorf("error local changes state: slice=%v cur=%+v title=%q", tu.LocalChanges, tu.CurrentChange, tu.changeListPanel.GetTitle())
	}
}

func TestSetDiffScrollPreservationAndWidthSync(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, nil)

	diffRuns := make(chan diffRequest, 4)
	tu.tasks.diff.Close()
	tu.tasks.diff.Wait()
	tu.tasks.diff = async.New(async.Config[core.Diff, diffRequest]{
		Key: func(r diffRequest) string { return r.change.Path + r.options.String() },
		Run: func(_ context.Context, req diffRequest) (core.Diff, error) {
			diffRuns <- req
			return core.Diff{}, nil
		},
	})

	f1 := core.FileChange{Path: "a.go", Status: "M"}
	f2 := core.FileChange{Path: "b.go", Status: "M"}
	doc := buildRenderedDiff(sampleMultiHunkRaw, 60)

	// 1. 同一文件再次 setDiff 时保留用户手动滚动位置；切换新文件才回到顶部；clearDiff 重置标题与滚动。
	tu.setDiff(tu.fileDiffPanel, tu.fileDiff, "diff", f1, doc, "diff: a.go")
	tu.fileDiff.ScrollTo(2, 0)
	tu.setDiff(tu.fileDiffPanel, tu.fileDiff, "diff", f1, doc, "diff: a.go")
	if row, _ := tu.fileDiff.GetScrollOffset(); row != 2 {
		t.Errorf("scroll offset on same file = %d, want 2", row)
	}
	tu.setDiff(tu.fileDiffPanel, tu.fileDiff, "diff", f2, doc, "diff: b.go")
	if row, _ := tu.fileDiff.GetScrollOffset(); row != 0 {
		t.Errorf("scroll offset on new file = %d, want 0", row)
	}
	tu.clearDiff(tu.fileDiffPanel, tu.fileDiff, "diff", "cleared")
	if tu.fileDiffPanel.GetTitle() != "File Diff" || tu.fileDiff.GetReference() != nil {
		t.Errorf("clearDiff left title=%q ref=%v", tu.fileDiffPanel.GetTitle(), tu.fileDiff.GetReference())
	}

	// 2. syncDiffViewWidth 仅在面板内宽实际变化时重请求当前文件 diff。
	tu.fileList.SetRoot(buildFileTree([]core.FileChange{f1}, "", tu.selectedStyle))
	tu.fileList.SetCurrentNode(firstFileNode(tu.fileList.GetRoot()))
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	// 首次绘制期间 fileList 先触发一次，随后 fileDiff 排版出内宽 40 时 syncDiffViewWidth 补发最终宽度的请求。
	deadline := time.After(2 * time.Second)
	for {
		select {
		case req := <-diffRuns:
			if req.options.Width == tu.diffWidth && tu.diffWidth > 0 {
				goto synced
			}
		case <-deadline:
			t.Fatalf("expected diff reload with synced diffWidth=%d", tu.diffWidth)
		}
	}
synced:

	// 同宽再次绘制不应重复请求。
	tu.root.Draw(screen)
	select {
	case extra := <-diffRuns:
		t.Fatalf("unexpected diff reload on unchanged width: %+v", extra)
	case <-time.After(20 * time.Millisecond):
	}

	// 调整终端宽度后应触发一次新请求，且宽度小于之前的 diffWidth。
	prevWidth := tu.diffWidth
	tu.root.SetRect(0, 0, 100, 30)
	tu.root.Draw(screen)
	select {
	case req := <-diffRuns:
		if req.change.Path != "a.go" || req.options.Width >= prevWidth {
			t.Errorf("resize diff request = %+v, want width < %d", req, prevWidth)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected diff reload after width resize")
	}
}
