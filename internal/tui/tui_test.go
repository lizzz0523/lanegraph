package tui

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// newTestTUI 构造装配完整 UI 树和空操作任务的测试 TUI 实例。
// 默认不启动 app.Run()，也不触发真实 git 命令，供各模块测试安全驱动界面回调。
func newTestTUI(t *testing.T, state *core.State) *TUI {
	t.Helper()
	if state == nil {
		state = &core.State{Repo: core.Repo{Path: "/tmp/repo", Name: "repo"}}
	}
	session := core.NewSession(false)
	tu := New(state, &session)
	tu.app = tview.NewApplication()
	tu.setupUI()
	tu.tasks = *newTestTasks(t, nil, nil)
	tu.setupAnim()
	return tu
}

// readClipboard 从 SimulationScreen 读回通过 SetClipboard 写入的最新文本。
func readClipboard(t *testing.T, screen tcell.SimulationScreen) string {
	t.Helper()
	screen.GetClipboard()
	ev := screen.PollEvent()
	clip, ok := ev.(*tcell.EventClipboard)
	if !ok {
		t.Fatalf("PollEvent = %T, want *tcell.EventClipboard", ev)
	}
	return string(clip.Data())
}

func TestTUIQuitAndReason(t *testing.T) {
	tu := newTestTUI(t, nil)
	screen := tcell.NewSimulationScreen("UTF-8")
	tu.app.SetScreen(screen).SetRoot(tu.root, true)

	// 让一个在途任务通过 QueueUpdateDraw 投递结果：若 quit() 同步 wait() 会死锁事件循环。
	postCalled := make(chan struct{})
	var postOnce sync.Once
	tu.tasks.refs.Close()
	tu.tasks.refs.Wait()
	tu.tasks.refs = async.New(async.Config[core.Refs, refsRequest]{
		Key: func(refsRequest) string { return "refs" },
		Run: func(context.Context, refsRequest) (core.Refs, error) { return core.Refs{}, nil },
		Post: func(f func()) {
			postOnce.Do(func() { close(postCalled) })
			tu.app.QueueUpdateDraw(f)
		},
		NoCache: true,
	})

	runDone := make(chan error, 1)
	go func() {
		runDone <- tu.app.Run()
	}()
	tu.app.QueueUpdate(func() {})
	t.Cleanup(tu.app.Stop)

	// 连续多次触发退出时，只保留第一个 quitReason，并在后台任务 Post 排空后停止事件循环。
	tu.app.QueueUpdate(func() {
		tu.tasks.refs.Execute(refsRequest{})
		select {
		case <-postCalled:
		case <-time.After(2 * time.Second):
			t.Error("timeout waiting for inflight task Post")
		}
		tu.quitForReason("first reason")
		tu.quitForReason("second reason")
	})

	if !tu.quitting || tu.quitReason != "first reason" {
		t.Errorf("quit state = (quitting=%v, reason=%q), want (true, first reason)", tu.quitting, tu.quitReason)
	}
	select {
	case err := <-runDone:
		if err != nil {
			t.Errorf("app.Run exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for quit() to stop app.Run()")
	}
}

func TestTUIFocusChainAndNextFocus(t *testing.T) {
	tu := newTestTUI(t, nil)

	// 1. 默认 commit tab（无多 worktree、无进行中操作）。
	wantCommit := []tview.Primitive{
		tu.commitTab, tu.changeTab, tu.refFilter, tu.refList,
		tu.commitList, tu.commitInfo, tu.fileList, tu.fileDiff,
	}
	if got := tu.focusChain(); !slices.Equal(got, wantCommit) {
		t.Errorf("default commit focusChain len=%d, want %d", len(got), len(wantCommit))
	}

	// 2. 多 worktree 与未完成 rebase 时，焦点链动态插入 worktreeList 并末尾追加 Continue/Abort。
	tu.Worktrees = []core.Worktree{{Path: "/tmp/a", Current: true}, {Path: "/tmp/b"}}
	tu.Rebasing = true
	wantFull := []tview.Primitive{
		tu.commitTab, tu.changeTab, tu.worktreeList, tu.refFilter, tu.refList,
		tu.commitList, tu.commitInfo, tu.fileList, tu.fileDiff,
		tu.continueButton, tu.abortButton,
	}
	if got := tu.focusChain(); !slices.Equal(got, wantFull) {
		t.Errorf("worktree+rebasing commit focusChain mismatch: got len=%d want len=%d", len(got), len(wantFull))
	}

	// 3. nextFocus 首尾环绕与焦点不在链上时的兜底。
	tu.app.SetFocus(tu.abortButton)
	if got := tu.nextFocus(1); got != tu.commitTab {
		t.Errorf("nextFocus(+1) wrap = %T, want commitTab", got)
	}
	tu.app.SetFocus(tu.commitTab)
	if got := tu.nextFocus(-1); got != tu.abortButton {
		t.Errorf("nextFocus(-1) wrap = %T, want abortButton", got)
	}
	tu.app.SetFocus(nil)
	if got := tu.nextFocus(1); got != tu.commitTab {
		t.Errorf("off-chain nextFocus(+1) = %v, want commitTab", got)
	}
	if got := tu.nextFocus(-1); got != tu.abortButton {
		t.Errorf("off-chain nextFocus(-1) = %v, want abortButton", got)
	}

	// 4. change tab 焦点链。
	tu.Worktrees = nil
	tu.Rebasing = false
	tu.activeTab = tabChange
	wantChange := []tview.Primitive{
		tu.commitTab, tu.changeTab, tu.refFilter, tu.refList,
		tu.changeList, tu.changeDiff, tu.commitSubject, tu.commitDescription, tu.amendCheck, tu.commitButton,
	}
	if got := tu.focusChain(); !slices.Equal(got, wantChange) {
		t.Errorf("change focusChain len=%d, want %d", len(got), len(wantChange))
	}

	// 5. 各类弹窗打开时，焦点链收窄为各自弹窗内部控件。
	tu.rebaseForm = newRebaseForm("rebase", []string{"c1"}, []core.RebaseAction{core.RebasePick}, tcell.StyleDefault, func(int) {}, func(int) {}, func() {}, func() {})
	tu.rebaseVisible = true
	if got := tu.focusChain(); !slices.Equal(got, tu.rebaseForm.focusables()) {
		t.Error("rebaseVisible did not switch focusChain to rebaseForm")
	}
	tu.rebaseVisible = false

	tu.rewordForm = newRewordForm(core.Commit{Hash: "abc", Subject: "s"}, tcell.StyleDefault, func() {}, func() {})
	tu.rewordVisible = true
	if got := tu.focusChain(); !slices.Equal(got, tu.rewordForm.focusables()) {
		t.Error("rewordVisible did not switch focusChain to rewordForm")
	}
	tu.rewordVisible = false

	tu.historyView = newHistoryView("a.go", tcell.StyleDefault, func() string { return "" }, func() {}, func() {}, func() {}, func() {}, func() {}, func(int) {}, func() {})
	tu.historyVisible = true
	if got := tu.focusChain(); !slices.Equal(got, tu.historyView.focusables()) {
		t.Error("historyVisible did not switch focusChain to historyView")
	}
	tu.historyVisible = false

	tu.consoleView = newConsoleView(&core.DebugLog{}, nil)
	tu.consoleVisible = true
	if got := tu.focusChain(); !slices.Equal(got, tu.consoleView.focusables()) {
		t.Error("consoleVisible did not switch focusChain to consoleView")
	}
}

func TestTUIRefreshIfNeeded(t *testing.T) {
	repoDir := t.TempDir()
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: repoDir, Name: "repo"},
		Refs: core.Refs{Snapshot: "snap-1"},
	})

	var refsRuns, commitsRuns, localRuns atomic.Int32
	var refsMu sync.Mutex
	var refsGate chan struct{}
	refsStarted := make(chan struct{}, 4)

	checkoutStarted := make(chan struct{})
	checkoutRelease := make(chan struct{})
	checkoutDone := make(chan struct{})

	tu.tasks.close()
	tu.tasks.wait()
	tu.tasks = *newTestTasks(t,
		func(ctx context.Context, _ refsRequest) (core.Refs, error) {
			refsRuns.Add(1)
			select {
			case refsStarted <- struct{}{}:
			default:
			}
			refsMu.Lock()
			gate := refsGate
			refsMu.Unlock()
			if gate != nil {
				select {
				case <-gate:
				case <-ctx.Done():
				}
			}
			return core.Refs{}, nil
		},
		func(ctx context.Context, _ checkoutRequest) (string, error) {
			defer close(checkoutDone)
			close(checkoutStarted)
			select {
			case <-checkoutRelease:
			case <-ctx.Done():
			}
			return "", nil
		},
	)
	tu.tasks.commits = async.New(async.Config[[]core.Commit, commitsRequest]{
		Key:     func(commitsRequest) string { return "commits" },
		Run:     func(context.Context, commitsRequest) ([]core.Commit, error) { commitsRuns.Add(1); return nil, nil },
		NoCache: true,
	})
	tu.tasks.localFiles = async.New(async.Config[[]core.FileChange, localFilesRequest]{
		Key:     func(localFilesRequest) string { return "local" },
		Run:     func(context.Context, localFilesRequest) ([]core.FileChange, error) { localRuns.Add(1); return nil, nil },
		NoCache: true,
	})

	waitCount := func(counter *atomic.Int32, want int32) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if counter.Load() >= want {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("counter = %d, want >= %d", counter.Load(), want)
	}

	// 1. notifyLocal 仅在 tabChange 刷新 localFiles，在 tabCommit 直接忽略。
	tu.activeTab = tabCommit
	tu.refreshIfNeeded(notifyEvent{kind: notifyLocal})
	time.Sleep(15 * time.Millisecond)
	if localRuns.Load() != 0 || refsRuns.Load() != 0 {
		t.Errorf("notifyLocal on tabCommit triggered runs: local=%d refs=%d", localRuns.Load(), refsRuns.Load())
	}

	tu.activeTab = tabChange
	tu.refreshIfNeeded(notifyEvent{kind: notifyLocal})
	waitCount(&localRuns, 1)
	if refsRuns.Load() != 0 {
		t.Errorf("notifyLocal should not reload refs, got %d", refsRuns.Load())
	}

	// 2. notifyRefs：空基准指纹、指纹一致或 refs 仍在跑时均跳过；指纹变化按当前 tab 刷新。
	tu.Snapshot = ""
	tu.refreshIfNeeded(notifyEvent{kind: notifyRefs, snapshot: "snap-2"})
	tu.Snapshot = "snap-1"
	tu.refreshIfNeeded(notifyEvent{kind: notifyRefs, snapshot: "snap-1"})
	time.Sleep(15 * time.Millisecond)
	if refsRuns.Load() != 0 {
		t.Fatalf("unchanged/empty snapshot should skip refs reload, got %d", refsRuns.Load())
	}

	// refs 正在执行时，新来的 notifyRefs 不得打断重跑。
	gate := make(chan struct{})
	refsMu.Lock()
	refsGate = gate
	refsMu.Unlock()
	tu.activeTab = tabCommit
	tu.refreshIfNeeded(notifyEvent{kind: notifyRefs, snapshot: "snap-2"})
	<-refsStarted
	waitCount(&commitsRuns, 1)
	tu.refreshIfNeeded(notifyEvent{kind: notifyRefs, snapshot: "snap-3"})
	time.Sleep(15 * time.Millisecond)
	if refsRuns.Load() != 1 {
		t.Errorf("notifyRefs interrupted inflight refs: refsRuns=%d, want 1", refsRuns.Load())
	}
	close(gate)
	refsMu.Lock()
	refsGate = nil
	refsMu.Unlock()
	for deadline := time.Now().Add(2 * time.Second); tu.tasks.refs.Running() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if tu.tasks.refs.Running() {
		t.Fatal("timeout waiting for inflight refs task to finish")
	}

	// 3. notifyFocus 按当前 tab 刷新对应 scope。
	tu.activeTab = tabChange
	tu.refreshIfNeeded(notifyEvent{kind: notifyFocus})
	waitCount(&localRuns, 2)
	waitCount(&refsRuns, 2)

	// 4. 互斥写任务执行期间，跳过一切外部刷新。
	tu.tasks.checkout.Execute(checkoutRequest{branch: core.Branch{Name: "feat"}})
	<-checkoutStarted
	prevLocal := localRuns.Load()
	tu.refreshIfNeeded(notifyEvent{kind: notifyFocus})
	time.Sleep(15 * time.Millisecond)
	if localRuns.Load() != prevLocal {
		t.Error("refreshIfNeeded should skip while tasks.busy() is true")
	}
	close(checkoutRelease)
	select {
	case <-checkoutDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for checkout task to exit")
	}
	for deadline := time.Now().Add(2 * time.Second); tu.tasks.busy() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if tu.tasks.busy() {
		t.Fatal("tasks.busy() still true after checkout finished")
	}

	// 5. 仓库目录被删除后，触发自动退出并记录原因。
	if err := os.RemoveAll(repoDir); err != nil {
		t.Fatalf("remove repoDir: %v", err)
	}
	tu.refreshIfNeeded(notifyEvent{kind: notifyLocal})
	if !tu.quitting || !strings.Contains(tu.quitReason, repoDir) {
		t.Errorf("RepoGone quit = (quitting=%v, reason=%q), want true and path %q", tu.quitting, tu.quitReason, repoDir)
	}
}

func TestTUISwitchTabFocusAndStyles(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, nil)
	tu.root.SetRect(0, 0, 120, 30)

	var refsRuns, commitsRuns, localRuns atomic.Int32
	tu.tasks.close()
	tu.tasks.wait()
	tu.tasks = *newTestTasks(t,
		func(context.Context, refsRequest) (core.Refs, error) { refsRuns.Add(1); return core.Refs{}, nil },
		nil,
	)
	tu.tasks.commits = async.New(async.Config[[]core.Commit, commitsRequest]{
		Key:     func(commitsRequest) string { return "commits" },
		Run:     func(context.Context, commitsRequest) ([]core.Commit, error) { commitsRuns.Add(1); return nil, nil },
		NoCache: true,
	})
	tu.tasks.localFiles = async.New(async.Config[[]core.FileChange, localFilesRequest]{
		Key:     func(localFilesRequest) string { return "local" },
		Run:     func(context.Context, localFilesRequest) ([]core.FileChange, error) { localRuns.Add(1); return nil, nil },
		NoCache: true,
	})

	waitUntil := func(fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("timeout waiting for tab reload")
	}

	readButtonStyle := func(btn *tview.Button) (tcell.Color, tcell.Color) {
		x, y, w, _ := btn.GetRect()
		for col := x; col < x+w; col++ {
			r, s := cellAt(screen, col, y)
			if r != ' ' && r != 0 {
				fg, bg, _ := s.Decompose()
				return fg, bg
			}
		}
		t.Fatalf("button at (%d,%d,%d) rendered no non-space glyph", x, y, w)
		return 0, 0
	}

	assertTabStyles := func(activeBtn, inactiveBtn *tview.Button, wantPage string) {
		t.Helper()
		if page, _ := tu.mainPanels.GetFrontPage(); page != wantPage {
			t.Errorf("mainPanels front page = %q, want %q", page, wantPage)
		}
		tu.root.Draw(screen)
		activeFG, activeBG, _ := tu.tabActiveStyle.Decompose()
		inactiveFG, inactiveBG, _ := tu.tabStyle.Decompose()

		if gotFG, gotBG := readButtonStyle(activeBtn); gotFG != activeFG || gotBG != activeBG {
			t.Errorf("active tab rendered = (fg=%v, bg=%v), want (%v, %v)", gotFG, gotBG, activeFG, activeBG)
		}
		if gotFG, gotBG := readButtonStyle(inactiveBtn); gotFG != inactiveFG || gotBG != inactiveBG {
			t.Errorf("inactive tab rendered = (fg=%v, bg=%v), want (%v, %v)", gotFG, gotBG, inactiveFG, inactiveBG)
		}
	}

	// 初始化 tab 样式（生产中在 Run() 初始化），之后再测试切换。
	tu.refreshTabStyles()

	// 1. 再次点击当前 tab（tabCommit）触发刷新而不切走，保持 commitTab 激活样式。
	tu.switchTab(tabCommit)
	waitUntil(func() bool { return refsRuns.Load() >= 1 && commitsRuns.Load() >= 1 })
	if tu.activeTab != tabCommit {
		t.Fatalf("activeTab = %q, want commit", tu.activeTab)
	}
	assertTabStyles(tu.commitTab, tu.changeTab, tabCommit)

	// 2. 焦点原本在 commitPanel 内，切到 tabChange 后焦点应交给 changeList，样式和页面同步切换。
	tu.app.SetFocus(tu.commitList)
	tu.switchTab(tabChange)
	waitUntil(func() bool { return localRuns.Load() >= 1 })
	if tu.activeTab != tabChange || !tu.changeList.HasFocus() {
		t.Errorf("after switch to change: tab=%q changeListFocused=%v", tu.activeTab, tu.changeList.HasFocus())
	}
	assertTabStyles(tu.changeTab, tu.commitTab, tabChange)

	// 3. 焦点原本在左侧边栏（refList）时切 tab，焦点保留在 refList 不动。
	tu.app.SetFocus(tu.refList)
	tu.switchTab(tabCommit)
	waitUntil(func() bool { return commitsRuns.Load() >= 2 })
	if !tu.refList.HasFocus() || tu.commitList.HasFocus() {
		t.Errorf("sidebar focus stolen on switchTab: refList=%v commitList=%v", tu.refList.HasFocus(), tu.commitList.HasFocus())
	}
	assertTabStyles(tu.commitTab, tu.changeTab, tabCommit)

	// 4. 焦点在 changeDiff（属于 changePanel）时切到 tabCommit，焦点应移到 commitList。
	tu.switchTab(tabChange)
	tu.app.SetFocus(tu.changeDiff)
	tu.switchTab(tabCommit)
	if !tu.commitList.HasFocus() {
		t.Error("switching from changePanel did not focus commitList")
	}
	assertTabStyles(tu.commitTab, tu.changeTab, tabCommit)
}

func TestTUICopyScenarios(t *testing.T) {
	screen := newTestScreen(t, 80, 20)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		AllCommits: []core.Commit{
			{Hash: "abcdef1234567890", Subject: "feat: copy support", Author: "Alice", Date: time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)},
		},
	})
	tu.setupClipboard(screen)

	// 1. Worktree 路径复制与非 worktree 兜底。
	tu.copyWorktree(nil)
	tu.copyWorktree(tview.NewTreeNode("not-wt"))
	if got := tu.statusBar.GetText(true); got != "nothing to copy" {
		t.Errorf("non-worktree status = %q, want nothing to copy", got)
	}
	tu.copyWorktree(tview.NewTreeNode("wt").SetReference(core.Worktree{Path: "/tmp/wt-main"}))
	if got := readClipboard(t, screen); got != "/tmp/wt-main" {
		t.Errorf("copied worktree = %q, want /tmp/wt-main", got)
	}

	// 2. Ref 复制（分支有效、目录无效）。
	tu.copyRef(tview.NewTreeNode("dir").SetReference(folder{key: "feat", name: "feat"}))
	if got := tu.statusBar.GetText(true); got != "nothing to copy" {
		t.Errorf("folder ref status = %q, want nothing to copy", got)
	}
	tu.copyRef(tview.NewTreeNode("branch").SetReference(core.Branch{Name: "feat/ui"}))
	if got := readClipboard(t, screen); got != "feat/ui" {
		t.Errorf("copied ref = %q, want feat/ui", got)
	}

	// 3. Commit 复制（"短hash subject"）、空 commit 防护及空列表选中项兜底。
	commit, ok := tu.selectedCommit()
	if !ok {
		t.Fatal("selectedCommit returned false for non-empty commit list")
	}
	tu.copyCommit(commit)
	if got := readClipboard(t, screen); got != "abcdef1 feat: copy support" {
		t.Errorf("copied commit = %q, want 'abcdef1 feat: copy support'", got)
	}
	if got := tu.statusBar.GetText(true); got != "copied abcdef1" {
		t.Errorf("commit copy status = %q, want 'copied abcdef1'", got)
	}
	tu.copyCommit(core.Commit{})
	if got := tu.statusBar.GetText(true); got != "nothing to copy" {
		t.Errorf("empty commit copy status = %q, want nothing to copy", got)
	}
	if got := readClipboard(t, screen); got != "abcdef1 feat: copy support" {
		t.Errorf("empty commit should not overwrite clipboard, got %q", got)
	}
	tu.Commits = nil
	if _, ok := tu.selectedCommit(); ok {
		t.Error("selectedCommit should return false for empty commit list")
	}

	// 4. 文件树与变更树（文件及合并目录路径）。
	fileRoot := tview.NewTreeNode("")
	dirNode := newFolderNode("internal/tui", "internal/tui", true)
	leafNode := newLeafNode("tui.go", core.FileChange{Path: "internal/tui/tui.go"})
	dirNode.AddChild(leafNode)
	fileRoot.AddChild(dirNode)
	tu.fileList.SetRoot(fileRoot)
	tu.changeList.SetRoot(fileRoot)

	tu.copyFilePath(leafNode)
	if got := readClipboard(t, screen); got != "internal/tui/tui.go" {
		t.Errorf("copied file path = %q", got)
	}
	tu.copyChangePath(dirNode)
	if got := readClipboard(t, screen); got != "internal/tui" {
		t.Errorf("copied change folder path = %q", got)
	}

	// 5. Diff 选区复制与无选区提示。
	doc := buildRenderedDiff(sampleMultiHunkRaw, 50)
	tu.fileDiff.SetDiff(doc)
	tu.copyDiff(tu.fileDiff)
	if got := tu.statusBar.GetText(true); got != "no lines selected" {
		t.Errorf("empty diff copy status = %q, want no lines selected", got)
	}
	tu.fileDiff.toggleHunk(&doc.Blocks[0])
	tu.copyDiff(tu.fileDiff)
	if got := readClipboard(t, screen); !strings.Contains(got, "var next = 2") {
		t.Errorf("copied diff = %q, want var next = 2", got)
	}
	if got := tu.statusBar.GetText(true); got != "copied diff" {
		t.Errorf("diff copy status = %q, want copied diff", got)
	}
}

func TestTUIStatusSlotsAndDebugLog(t *testing.T) {
	session := core.NewSession(true)
	tu := New(&core.State{}, &session)
	tu.app = tview.NewApplication()
	tu.setupUI()

	// 多槽位进行中按字典序展示并带省略号，重复更新同槽位不产生重复项。
	tu.statusStart("sync", "syncing [main]")
	tu.statusStart("fetch", "loading")
	tu.statusStart("fetch", "fetching")
	if got := tu.statusBar.GetText(true); got != "fetching, syncing [main]…" {
		t.Errorf("busy status = %q, want 'fetching, syncing [main]…'", got)
	}

	// statusCancel 对未知槽位忽略，对进行中槽位清除并记日志。
	tu.statusCancel("unknown")
	tu.statusCancel("fetch")
	if got := tu.statusBar.GetText(true); got != "syncing [main]…" {
		t.Errorf("after cancel status = %q, want 'syncing [main]…'", got)
	}

	// 全部进行中项完成后回落到 statusMsg；清空后传空串不覆写，无消息则清空底栏。
	tu.statusDone("sync", "synced [main]")
	if got := tu.statusBar.GetText(true); got != "synced [main]" {
		t.Errorf("done status = %q, want 'synced [main]'", got)
	}
	tu.statusMsg = ""
	tu.statusDone("other", "")
	if got := tu.statusBar.GetText(true); got != "" {
		t.Errorf("cleared status = %q, want empty", got)
	}

	entries := tu.DebugLog.Entries()
	if len(entries) < 5 {
		t.Fatalf("expected debug log entries for status lifecycle, got %d", len(entries))
	}
	if !strings.Contains(entries[0].Message, "sync") || !strings.Contains(entries[len(entries)-1].Message, "done") {
		t.Errorf("unexpected debug log entries: first=%q last=%q", entries[0].Message, entries[len(entries)-1].Message)
	}
}

func TestTUIInProgressActionsAndFocusRecovery(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	tu := newTestTUI(t, &core.State{
		Repo: core.Repo{Path: "/tmp/repo", Name: "repo"},
		Refs: core.Refs{
			Rebasing:      true,
			Merging:       true,
			Squashing:     true,
			Reverting:     true,
			CherryPicking: true,
		},
	})

	// 1. 多个未完成状态并存时，按 rebase > merge > squash > revert > cherry-pick 优先级返回。
	wantOrder := []struct {
		flag  *bool
		label string
	}{
		{&tu.Rebasing, "Continue rebase"},
		{&tu.Merging, "Continue merge"},
		{&tu.Squashing, "Continue squash"},
		{&tu.Reverting, "Continue revert"},
		{&tu.CherryPicking, "Continue cherry-pick"},
	}
	for _, tc := range wantOrder {
		got, _, cont, abort := tu.inProgressActions()
		if got != tc.label || cont == nil || abort == nil {
			t.Fatalf("inProgressActions = (%q, cont=%v, abort=%v), want %q", got, cont != nil, abort != nil, tc.label)
		}
		*tc.flag = false
	}
	if got, _, cont, abort := tu.inProgressActions(); got != "" || cont != nil || abort != nil {
		t.Errorf("all cleared inProgressActions = (%q, cont=%v, abort=%v), want empty/false", got, cont != nil, abort != nil)
	}

	// 2. 进行中操作开启时状态栏显示 Continue/Abort 按钮，结束后按钮归零并把按钮焦点还给当前列表。
	tu.Rebasing = true
	tu.renderInProgressActions()
	tu.root.SetRect(0, 0, 120, 30)
	tu.root.Draw(screen)

	_, _, cw, _ := tu.continueButton.GetRect()
	_, _, kw, _ := tu.keybindHint.GetRect()
	if cw <= 0 || kw != 0 || tu.continueButton.GetLabel() != "Continue rebase" {
		t.Errorf("in-progress statusRow: continueW=%d hintW=%d label=%q", cw, kw, tu.continueButton.GetLabel())
	}

	tu.app.SetFocus(tu.continueButton)
	tu.Rebasing = false
	tu.renderInProgressActions()
	tu.root.Draw(screen)
	_, _, cwAfter, _ := tu.continueButton.GetRect()
	_, _, kwAfter, _ := tu.keybindHint.GetRect()
	if cwAfter != 0 || kwAfter <= 0 {
		t.Errorf("cleared statusRow: continueW=%d hintW=%d, want 0, >0", cwAfter, kwAfter)
	}
	if !tu.commitList.HasFocus() {
		t.Error("clearing in-progress actions did not recover focus from continueButton to commitList")
	}

	// change tab 下同理恢复到 changeList。
	tu.activeTab = tabChange
	tu.app.SetFocus(tu.abortButton)
	tu.renderInProgressActions()
	if !tu.changeList.HasFocus() {
		t.Error("clearing in-progress actions on tabChange did not recover focus to changeList")
	}
}
