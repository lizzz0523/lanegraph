package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// MARK: event

// openFile 用系统默认应用打开当前选中的文件；目录、分组和占位节点忽略。
func (t *TUI) openFile(node *tview.TreeNode) {
	if node == nil {
		return
	}
	change, ok := node.GetReference().(core.FileChange)
	if !ok {
		return
	}
	if err := t.OpenFile(t.Path, change.Path); err != nil {
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("open", "open failed: "+change.Path+": "+message)
		return
	}
	t.statusDone("open", "open "+change.Path)
}

func (t *TUI) selectFile(node *tview.TreeNode) {
	// 文件列表加载中时，旧树节点属于旧 commit，不能拿来请求新 commit 的 diff。
	if t.tasks.files.Running() {
		return
	}
	t.requestFileDiff(t.CurrentCommit, t.CompareCommit, node)
}

func (t *TUI) selectLocalFile(node *tview.TreeNode) {
	t.setCurrentChange(node)
	// 列表加载中时，旧树节点属于旧数据，不能拿来发起新的 diff 请求。
	if t.tasks.localFiles.Running() {
		return
	}
	t.requestLocalDiff(node)
}

// setCurrentChange 同步 State 中当前选中的本地文件；目录、分组和占位节点置零。
func (t *TUI) setCurrentChange(node *tview.TreeNode) {
	var change core.FileChange
	if node != nil {
		change, _ = node.GetReference().(core.FileChange)
	}
	t.CurrentChange = change
}

// openHistory 弹出文件历史窗口；目录、分组和占位节点忽略。
func (t *TUI) openHistory(node *tview.TreeNode) {
	if t.root == nil || t.historyVisible || node == nil {
		return
	}
	change, ok := node.GetReference().(core.FileChange)
	if !ok {
		return
	}

	view := newHistoryView(
		change.Path,
		t.selectedStyle,
		t.diffBadge,
		t.selectHistory,
		t.locateHistory,
		t.syncHistoryDiffWidth,
		t.toggleWhitespace,
		t.toggleSideBySide,
		t.changeDiffContext,
		t.toggleFullContext,
	)

	t.historyPopup = &historyPopup{change: change}
	t.historyView = view
	t.historyVisible = true
	t.openPopup("history", view.view, view.list, view.list)

	t.requestHistory(change.Path)
}

// closeHistory 关闭文件历史弹窗。
func (t *TUI) closeHistory() {
	if !t.historyVisible {
		return
	}
	t.historyVisible = false
	t.tasks.fileHistory.Cancel()
	t.tasks.fileHistoryDiff.Cancel()
	t.statusCancel("history")
	t.statusCancel("history-diff")
	t.historyPopup = nil
	t.historyView = nil
	t.closePopup("history")
}

// selectHistory 在历史列表中切换选中项时请求对应 commit 的文件 diff。
func (t *TUI) selectHistory() {
	if !t.historyVisible {
		return
	}
	commit, ok := t.historyPopup.commitAt(t.historyView.list.CurrentItem())
	if !ok {
		return
	}
	t.requestHistoryDiff(commit)
}

// locateHistory 关闭历史弹窗，切到 commit tab 并定位到选中的 commit。
func (t *TUI) locateHistory() {
	if !t.historyVisible {
		return
	}
	commit, ok := t.historyPopup.commitAt(t.historyView.list.CurrentItem())
	if !ok {
		return
	}
	hash := commit.Hash

	t.closeHistory()
	t.pendingCommit = pendingValue(hash)
	if t.activeTab != tabCommit {
		t.switchTab(tabCommit)
	} else if row := t.commitRow(hash); row >= 0 {
		t.pendingCommit = pendingNone()
		t.commitList.SetCurrentItem(row)
	} else {
		t.reload(scopeCommits)
	}
	t.app.SetFocus(t.commitList)
}

// toggleLocalFolder 切换本地变更目录的展开状态，并记住用户的选择以便重建列表时恢复。
func (t *TUI) toggleLocalFolder(node *tview.TreeNode) {
	folder, ok := node.GetReference().(folder)
	if !ok {
		return
	}
	expanded := !node.IsExpanded()
	setFolderExpanded(node, expanded)
	if t.changeFolderExpanded == nil {
		t.changeFolderExpanded = make(map[string]bool)
	}
	t.changeFolderExpanded[folder.key] = expanded
}

// toggleLocalChange 用空格暂存/取消暂存当前文件；目录节点处理目录内的全部变更。
func (t *TUI) toggleLocalChange() {
	if t.tasks.change == nil || t.tasks.localFiles.Running() || t.tasks.busy() {
		return
	}
	node := t.changeList.GetCurrentNode()
	if node == nil {
		return
	}

	if change, ok := node.GetReference().(core.FileChange); ok {
		op := opStage
		if change.Scope == core.ScopeStaged {
			op = opUnstage
		}
		t.executeChangeOp(op, []core.FileChange{change}, change.Path, nil)
		return
	}

	if _, isFolder := node.GetReference().(folder); !isFolder {
		return
	}
	changes := folderChanges(node)
	if len(changes) == 0 {
		// 没有可操作的文件时保留展开/收起行为。
		t.toggleLocalFolder(node)
		return
	}

	// 同一组内的文件 scope 一致，用第一项决定方向；目录路径用于状态栏文案。
	op := opStage
	if changes[0].Scope == core.ScopeStaged {
		op = opUnstage
	}
	t.executeChangeOp(op, changes, folderPath(t.changeList.GetPath(node)), nil)
}

// discardLocalChange 先弹窗确认，再丢弃当前文件的改动。
func (t *TUI) discardLocalChange() {
	if t.tasks.change == nil || t.root == nil || t.promptVisible || t.tasks.localFiles.Running() || t.tasks.busy() {
		return
	}
	node := t.changeList.GetCurrentNode()
	if node == nil {
		return
	}
	change, ok := node.GetReference().(core.FileChange)
	if !ok {
		return
	}

	var message string
	switch change.Scope {
	case core.ScopeStaged:
		message = fmt.Sprintf("Discard all changes to %s?\n\nThe file will be reset to HEAD. This cannot be undone.", tview.Escape(change.Path))
	case core.ScopeUntracked:
		message = fmt.Sprintf("Delete untracked file %s?\n\nThis cannot be undone.", tview.Escape(change.Path))
	default:
		message = fmt.Sprintf("Discard changes to %s?\n\nThis cannot be undone.", tview.Escape(change.Path))
	}

	const page = "discard"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Discard"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeChangeOp(opDiscard, []core.FileChange{change}, change.Path, nil)
			}
		})

	t.setupPrompt(page, prompt)
}

// toggleLocalLines 把本地变更 diff 中鼠标选中的连续行暂存或取消暂存。
// 未跟踪、已删除的文件也能按行处理；rename 无法用单文件补丁表达，退回整文件操作。
func (t *TUI) toggleLocalLines() {
	if t.tasks.change == nil || t.tasks.localDiff.Running() ||
		t.tasks.localFiles.Running() || t.tasks.busy() {
		return
	}
	change, lines, ok := t.selectedLocalLines("staged")
	if !ok {
		return
	}

	op := opStageLines
	if change.Scope == core.ScopeStaged {
		op = opUnstageLines
	}
	t.executeChangeOp(op, []core.FileChange{change}, change.Path, lines)
}

// discardLocalLines 先弹窗确认，再丢弃本地 diff 中选中的改动行。
func (t *TUI) discardLocalLines() {
	if t.tasks.change == nil || t.root == nil || t.promptVisible ||
		t.tasks.localDiff.Running() || t.tasks.localFiles.Running() || t.tasks.busy() {
		return
	}
	change, lines, ok := t.selectedLocalLines("discarded")
	if !ok {
		return
	}

	var message string
	switch change.Scope {
	case core.ScopeStaged:
		message = fmt.Sprintf("Discard selected changes to %s?\n\nThe selected lines will be reset to HEAD. This cannot be undone.", tview.Escape(change.Path))
	case core.ScopeUntracked:
		message = fmt.Sprintf("Discard selected lines of untracked file %s?\n\nThis cannot be undone.", tview.Escape(change.Path))
	default:
		message = fmt.Sprintf("Discard selected changes to %s?\n\nThis cannot be undone.", tview.Escape(change.Path))
	}

	const page = "discard"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Discard"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeChangeOp(opDiscardLines, []core.FileChange{change}, change.Path, lines)
			}
		})

	t.setupPrompt(page, prompt)
}

// selectedLocalLines 返回本地 diff 面板中当前选中的改动行。
// action 是重命名文件无法按行处理时提示里的动作词，如 "staged"、"discarded"。
// ok 为 false 时已经在状态栏说明原因。
func (t *TUI) selectedLocalLines(action string) (core.FileChange, []core.LineRef, bool) {
	view := t.changeDiff
	change, isChange := view.GetReference().(core.FileChange)
	current := t.CurrentChange
	switch {
	case current.Path == "":
		t.statusDone("change", "select a file")
		return core.FileChange{}, nil, false
	case !isChange || change.Path != current.Path || change.Scope != current.Scope:
		t.statusDone("change", "diff is still loading")
		return core.FileChange{}, nil, false
	case change.OldPath != "":
		t.statusDone("change", "renames are "+action+" as a whole")
		return core.FileChange{}, nil, false
	}

	lines := view.SelectedLines()
	if len(lines) == 0 {
		t.statusDone("change", "no changed lines selected")
		return core.FileChange{}, nil, false
	}
	return change, lines, true
}

// toggleWhitespace 切换 diff 是否忽略纯空白改动，并重新加载当前 diff。
func (t *TUI) toggleWhitespace() {
	t.IgnoreWhitespace = !t.IgnoreWhitespace
	t.refreshViewedDiff()
}

// toggleSideBySide 切换 diff 是否使用左右对照布局，并重新加载当前 diff。
func (t *TUI) toggleSideBySide() {
	t.SideBySide = !t.SideBySide
	t.refreshViewedDiff()
}

// changeDiffContext 调整 diff 的 hunk 上下文行数，并重新加载当前 diff。
func (t *TUI) changeDiffContext(delta int) {
	size := min(max(t.ContextSize+delta, core.DefaultDiffContextSize), core.FullDiffContextSize)
	if size == t.ContextSize {
		return
	}
	t.ContextSize = size
	t.refreshViewedDiff()
}

// toggleFullContext 在完整文件和默认 hunk 视图之间切换，并重新加载当前 diff。
func (t *TUI) toggleFullContext() {
	if t.ContextSize >= core.FullDiffContextSize {
		t.ContextSize = core.DefaultDiffContextSize
	} else {
		t.ContextSize = core.FullDiffContextSize
	}
	t.refreshViewedDiff()
}

// refreshViewedDiff 重新请求当前可见的 diff；history 弹窗打开时刷新弹窗内的 diff。
func (t *TUI) refreshViewedDiff() {
	if t.historyVisible {
		t.refreshHistoryDiff()
		return
	}
	t.refreshActiveDiff()
}

// refreshActiveDiff 重新请求当前 tab 中选中文件的 diff。
func (t *TUI) refreshActiveDiff() {
	if t.activeTab == tabChange {
		if t.changeList == nil || (t.tasks.localFiles != nil && t.tasks.localFiles.Running()) {
			return
		}
		if node := t.changeList.GetCurrentNode(); node != nil {
			if _, ok := node.GetReference().(core.FileChange); ok {
				t.requestLocalDiff(node)
			}
		}
		return
	}

	if t.fileList == nil || (t.tasks.files != nil && t.tasks.files.Running()) {
		return
	}
	if node := t.fileList.GetCurrentNode(); node != nil {
		if _, ok := node.GetReference().(core.FileChange); ok {
			t.requestFileDiff(t.CurrentCommit, t.CompareCommit, node)
		}
	}
}

// refreshHistoryDiff 按当前选中的历史 commit 重新请求 diff。
func (t *TUI) refreshHistoryDiff() {
	commit, ok := t.historyPopup.commitAt(t.historyView.list.CurrentItem())
	if ok {
		t.requestHistoryDiff(commit)
	}
}

// MARK: files

// requestFiles 请求 commit 相对 compare 的文件列表；相同 commit+compare 的重复请求由 Task 去重。
func (t *TUI) requestFiles(commit core.Commit, compare *core.Commit) {
	t.tasks.files.Execute(filesRequest{repo: t.Repo, commit: commit, compare: compare})
	// 命中缓存时文件树可能不重建，树的 changed 不会发 diff，按当前选项补一次。
	if t.activeTab == tabCommit && !t.tasks.files.Running() {
		t.refreshActiveDiff()
	}
}

// showFilesRunning 保留旧文件树，只通过 statusBar 提示加载。
func (t *TUI) showFilesRunning(_ filesRequest) {
	// 保留旧 diff 内容，但停掉在途请求，避免旧结果在文件加载期间回写面板。
	t.tasks.diff.Cancel()
	t.statusCancel("diff")

	t.statusStart("files", "loading commit files")
}

func (t *TUI) showFiles(_ filesRequest, changes []core.FileChange, err error) {
	title := "Commit Files"
	var fileRoot *tview.TreeNode
	switch {
	case err != nil:
		fileRoot = tview.NewTreeNode("")
		fileRoot.AddChild(tview.NewTreeNode(colorDanger.markup("error") + " " + tview.Escape(err.Error())))
	case len(changes) == 0:
		title = "Commit Files (0)"
		fileRoot = tview.NewTreeNode("")
		fileRoot.AddChild(tview.NewTreeNode(colorMuted.markup("(no changes)")))
	default:
		title = fmt.Sprintf("Commit Files (%d)", len(changes))
		fileRoot = buildFileTree(changes, "", t.selectedStyle)
	}
	t.fileListPanel.SetTitle(title)
	t.fileList.SetRoot(fileRoot)

	switch {
	case err != nil:
		// SetRoot 不会重置选中项，指向占位节点，避免后续按旧树的文件请求 diff。
		t.fileList.SetCurrentNode(fileRoot.GetChildren()[0])
		// 失败由 Task 记录，下次请求同一 commit 时会重试。
		t.clearFileDiff("failed to load commit files")
	case len(changes) == 0:
		t.fileList.SetCurrentNode(fileRoot.GetChildren()[0])
		t.clearFileDiff("no changes")
	default:
		node := firstFileNode(fileRoot)
		if node == nil {
			t.clearFileDiff("select a file")
			break
		}
		// 只设置选中项；下一次 Draw 的 changed 回调会统一发起 diff 请求。
		t.fileList.SetCurrentNode(node)
	}
	t.statusDone("files", "")
}

// MARK: file diff

func (t *TUI) requestFileDiff(commit core.Commit, compare *core.Commit, node *tview.TreeNode) {
	change, ok := node.GetReference().(core.FileChange)
	if !ok {
		// 目录节点提示选择文件；错误/无变更占位节点保留当前内容
		if _, isFolder := node.GetReference().(folder); isFolder {
			t.clearFileDiff("select a file")
		}
		return
	}
	options := t.diffOptions(t.fileDiff)
	if options.Width == 0 {
		options.Width = t.diffWidth
	} else {
		t.diffWidth = options.Width
	}
	t.tasks.diff.Execute(diffRequest{
		repo:    t.Repo,
		commit:  commit,
		change:  change,
		compare: compare,
		options: options,
	})
}

// showFileDiffRunning 保留旧 diff，只通过 statusBar 提示加载。
func (t *TUI) showFileDiffRunning(req diffRequest) {
	t.statusStart("diff", "loading diff "+req.change.Path)
}

func (t *TUI) showFileDiff(req diffRequest, diff core.Diff, err error) {
	message := "diff: " + req.change.Path
	switch {
	case err != nil:
		text := colorDanger.markup("error") + " " + tview.Escape(err.Error())
		t.setDiffText(t.fileDiffPanel, t.fileDiff, "diff", req.change, text, "diff failed: "+req.change.Path)
	case diff.Text == "":
		text := colorMuted.markup("(no diff)")
		t.setDiffText(t.fileDiffPanel, t.fileDiff, "diff", req.change, text, "no diff: "+req.change.Path)
	default:
		t.setDiff(t.fileDiffPanel, t.fileDiff, "diff", req.change, diff, message)
	}
}

// clearFileDiff 清空 diff 并让在途请求失效；Task 会取消对应的 git 进程。
func (t *TUI) clearFileDiff(message string) {
	t.tasks.diff.Cancel()
	t.clearDiff(t.fileDiffPanel, t.fileDiff, "diff", message)
}

// MARK: local

// reloadLocal 重新读取本地变更；加载期间保留旧列表，避免切 tab 时闪空。
func (t *TUI) reloadLocal() {
	t.tasks.localFiles.Execute(localFilesRequest{repo: t.Repo})
}

// showLocalRunning 保留旧变更树，只通过 statusBar 提示加载。
func (t *TUI) showLocalRunning(_ localFilesRequest) {
	// 保留旧 diff 内容，但停掉在途请求并丢弃缓存：
	// 文件内容可能已经变化，不能再用 scope+path 命中旧结果。
	t.tasks.localDiff.Reset()
	t.statusCancel("local-diff")

	t.statusStart("local", "loading local changes")
}

func (t *TUI) showLocal(_ localFilesRequest, changes []core.FileChange, err error) {
	if err != nil {
		t.applyChangesError(err)
		t.statusDone("local", "")
		return
	}
	// 列表没有变化时只刷新当前文件的 diff：文件内容可能已经变化，
	// 但重建 changeList 会丢掉目录折叠和选中状态。
	if t.LocalChanges != nil && slices.Equal(t.LocalChanges, changes) {
		if t.activeTab == tabChange {
			t.refreshActiveDiff()
		}
		t.statusDone("local", "")
		return
	}
	// 刷新后尽量恢复原来的选中项，避免每次切 tab 都跳回第一项。
	// 目录节点按完整路径恢复，这样 stage/unstage 目录后光标会跟到另一组。
	previous := t.CurrentChange
	target := ""
	if previous.Path == "" {
		target = folderPath(t.changeList.GetPath(t.changeList.GetCurrentNode()))
	}
	t.applyChanges(changes, previous, target)
	t.statusDone("local", "")
}

// applyChanges 用 changes 重建本地变更列表；previous/target 用于恢复选中项，
// 切换 worktree 时两者传空。只设置选中项，diff 由下一次 Draw 的 changed 回调发起。
func (t *TUI) applyChanges(changes []core.FileChange, previous core.FileChange, target string) {
	// 用空切片区分“加载成功但没有变更”和尚未加载/加载失败的 nil。
	if changes == nil {
		changes = []core.FileChange{}
	}
	t.LocalChanges = changes

	// 即使没有变更也保留分组 header，和初始化时的占位树保持一致，
	// 避免第一次切到本页时列表从两组 header 跳成一行占位文本。
	changeRoot := buildLocalTree(changes, t.changeFolderExpanded, t.selectedStyle, t.headerStyle)
	t.changeListPanel.SetTitle(fmt.Sprintf("Local Changes (%d)", len(changes)))
	t.changeList.SetRoot(changeRoot)

	if len(changes) == 0 {
		t.setCurrentChange(nil)
		t.clearLocalDiff("no changes")
		return
	}

	node := findLocalNode(changeRoot, previous)
	if node == nil && target != "" {
		node = findLocalFolder(changeRoot, target)
	}
	if node == nil {
		node = firstFileNode(changeRoot)
	}
	if node == nil {
		t.setCurrentChange(nil)
		t.clearLocalDiff("select a file")
		return
	}
	// 只设置选中项；下一次 Draw 的 changed 回调会统一发起 diff 请求。
	t.changeList.SetCurrentNode(node)
	t.setCurrentChange(node)
}

// applyChangesError 在本地变更加载失败时显示错误节点并清空 diff。
func (t *TUI) applyChangesError(err error) {
	changeRoot := tview.NewTreeNode("")
	changeRoot.AddChild(tview.NewTreeNode(colorDanger.markup("error") + " " + tview.Escape(err.Error())))
	t.changeListPanel.SetTitle("Local Changes")
	t.changeList.SetRoot(changeRoot)
	// 失败由 Task 记录，下次请求本地变更时会重试。
	t.LocalChanges = nil
	t.setCurrentChange(nil)
	t.clearLocalDiff("failed to load local changes")
}

// MARK: local diff

func (t *TUI) requestLocalDiff(node *tview.TreeNode) {
	change, ok := node.GetReference().(core.FileChange)
	if !ok {
		// 目录节点提示选择文件；错误/无变更占位节点保留当前内容
		if _, isFolder := node.GetReference().(folder); isFolder {
			t.clearLocalDiff("select a file")
		}
		return
	}
	options := t.diffOptions(t.changeDiff)
	if options.Width == 0 {
		options.Width = t.diffWidth
	} else {
		t.diffWidth = options.Width
	}
	t.tasks.localDiff.Execute(localDiffRequest{
		repo:    t.Repo,
		change:  change,
		options: options,
	})
}

// showLocalDiffRunning 保留旧 diff，只通过 statusBar 提示加载。
func (t *TUI) showLocalDiffRunning(req localDiffRequest) {
	t.statusStart("local-diff", "loading diff "+req.change.Path)
}

func (t *TUI) showLocalDiff(req localDiffRequest, diff core.Diff, err error) {
	message := "diff: " + req.change.Path
	switch {
	case err != nil:
		text := colorDanger.markup("error") + " " + tview.Escape(err.Error())
		t.setDiffText(t.changeDiffPanel, t.changeDiff, "local-diff", req.change, text, "diff failed: "+req.change.Path)
	case diff.Text == "":
		text := colorMuted.markup("(no diff)")
		t.setDiffText(t.changeDiffPanel, t.changeDiff, "local-diff", req.change, text, "no diff: "+req.change.Path)
	default:
		t.setDiff(t.changeDiffPanel, t.changeDiff, "local-diff", req.change, diff, message)
	}
}

// clearLocalDiff 清空 diff 并让在途请求失效；Task 会取消对应的 git 进程。
func (t *TUI) clearLocalDiff(message string) {
	t.tasks.localDiff.Cancel()
	t.clearDiff(t.changeDiffPanel, t.changeDiff, "local-diff", message)
}

// MARK: history

// requestHistory 请求 path 的文件历史；相同路径的重复请求由 Task 去重。
func (t *TUI) requestHistory(path string) {
	t.tasks.fileHistory.Execute(historyRequest{repo: t.Repo, path: path})
}

// showHistoryRunning 保留弹窗内容，只通过 statusBar 提示加载。
func (t *TUI) showHistoryRunning(req historyRequest) {
	t.statusStart("history", "loading file history "+req.path)
}

// showHistory 用文件历史填充弹窗左侧列表，默认选中第一条并请求 diff。
func (t *TUI) showHistory(req historyRequest, commits []core.Commit, err error) {
	if !t.historyVisible || t.historyPopup == nil || t.historyView == nil {
		t.statusCancel("history")
		return
	}
	t.stopMarquee()
	t.historyPopup.setCommits(commits)

	message := "history: " + req.path
	switch {
	case err != nil:
		t.tasks.fileHistoryDiff.Cancel()
		t.statusCancel("history-diff")
		t.historyView.SetError(err.Error())
		message = "history failed: " + req.path
	case len(commits) == 0:
		t.tasks.fileHistoryDiff.Cancel()
		t.statusCancel("history-diff")
		t.historyView.SetCommits(nil)
		message = "no history: " + req.path
	default:
		t.historyView.SetCommits(commits)
	}
	t.statusDone("history", message)
}

// MARK: history diff

func (t *TUI) requestHistoryDiff(commit core.Commit) {
	if t.historyPopup == nil || t.historyView == nil {
		return
	}
	options := t.diffOptions(t.historyView.diff)
	// 弹窗还没画过时宽度是 0；DrawFunc 量到宽度后会再请求。
	if options.Width <= 0 {
		return
	}
	t.tasks.fileHistoryDiff.Execute(historyDiffRequest{
		repo:    t.Repo,
		commit:  commit,
		change:  core.FileChange{Path: t.historyPopup.change.Path},
		options: options,
	})
}

// showHistoryDiffRunning 保留旧 diff，只通过 statusBar 提示加载。
func (t *TUI) showHistoryDiffRunning(req historyDiffRequest) {
	t.statusStart("history-diff", "loading history diff "+req.change.Path)
}

func (t *TUI) showHistoryDiff(req historyDiffRequest, diff core.Diff, err error) {
	if !t.historyVisible || t.historyView == nil {
		t.statusCancel("history-diff")
		return
	}

	message := "history diff: " + req.change.Path
	switch {
	case err != nil:
		text := colorDanger.markup("error") + " " + tview.Escape(err.Error())
		t.historyView.SetText(req.change.Path, text)
		message = "history diff failed: " + req.change.Path
	case diff.Text == "":
		text := colorMuted.markup("(no diff)")
		t.historyView.SetText(req.change.Path, text)
		message = "no diff: " + req.change.Path
	default:
		t.historyView.SetDiff(req.change.Path, diff)
	}
	t.statusDone("history-diff", message)
}

// syncHistoryDiffWidth 在弹窗内宽变化时按新宽度重新请求 diff。
func (t *TUI) syncHistoryDiffWidth() {
	if !t.historyVisible || t.historyView == nil {
		return
	}
	t.refreshHistoryDiff()
}

// MARK: diff

// setDiff 显示结构化 diff。
func (t *TUI) setDiff(panel *panelView, view *diffView, slot string, change core.FileChange, diff core.Diff, message string) {
	t.statusDone(slot, message)
	t.setDiffTitle(panel, view, change)
	view.SetReference(change)
	view.SetDiff(diff)
}

// setDiffText 显示错误、空 diff 等非结构化文本。
func (t *TUI) setDiffText(panel *panelView, view *diffView, slot string, change core.FileChange, text, message string) {
	t.statusDone(slot, message)
	t.setDiffTitle(panel, view, change)
	view.SetReference(change)
	view.SetText(text)
}

// setDiffTitle 更新 diff 面板标题；文件变化时回到顶部。
func (t *TUI) setDiffTitle(panel *panelView, view *diffView, change core.FileChange) {
	title := "File Diff: " + tview.Escape(change.Path)
	if panel.GetTitle() != title {
		view.ScrollToBeginning()
	}
	panel.SetTitle(title)
}

func (t *TUI) clearDiff(panel *panelView, view *diffView, slot, message string) {
	t.statusDone(slot, message)
	panel.SetTitle("File Diff")
	view.SetReference(nil)
	if message == "" {
		view.SetText("")
	} else {
		view.SetText(colorMuted.markup("(" + tview.Escape(message) + ")"))
	}
	view.ScrollToBeginning()
}

// diffOptions 按当前状态和 diff 面板的实际内宽组装展示选项。
// 面板还没画过时 Width 为 0，由调用方决定沿用上次宽度还是等首次绘制后再请求。
func (t *TUI) diffOptions(view *diffView) core.DiffOptions {
	options := core.DiffOptions{
		IgnoreWhitespace: t.IgnoreWhitespace,
		SideBySide:       t.SideBySide,
		ContextSize:      t.ContextSize,
	}
	if view != nil {
		if _, _, width, _ := view.GetInnerRect(); width > 0 {
			options.Width = width
		}
	}
	return options
}

// diffBadge 返回 diff 面板标题右侧的 W / S / A 提示。
func (t *TUI) diffBadge() string {
	var parts []string
	if !t.IgnoreWhitespace {
		parts = append(parts, "W")
	}
	if t.SideBySide {
		parts = append(parts, "S")
	}
	// 整文件用 A 表示；其它非默认上下文显示具体行数，避免出现 C1000000。
	switch {
	case t.ContextSize >= core.FullDiffContextSize:
		parts = append(parts, "A")
	case t.ContextSize != core.DefaultDiffContextSize:
		parts = append(parts, fmt.Sprintf("C%d", t.ContextSize))
	}
	return strings.Join(parts, "")
}

// syncDiffViewWidth 在面板内宽变化时按新宽度重新请求 diff。
// 由 diff 面板的 DrawFunc 调用，此时 Flex 已设置好本帧的 rect。
func (t *TUI) syncDiffViewWidth(view *diffView) {
	_, _, width, _ := view.GetInnerRect()
	if width <= 0 || width == t.diffWidth {
		return
	}
	t.diffWidth = width
	t.refreshActiveDiff()
}

// MARK: change op

func (t *TUI) executeChangeOp(op changeOp, changes []core.FileChange, path string, lines []core.LineRef) {
	t.tasks.change.Execute(changeOpRequest{
		repo:    t.Repo,
		op:      op,
		changes: changes,
		path:    path,
		lines:   lines,
	})
}

func (t *TUI) showChangeOpRunning(req changeOpRequest) {
	t.statusStart("change", t.changeOpLabel(req, false))
}

func (t *TUI) showChangeOp(req changeOpRequest, _ string, err error) {
	message := t.changeOpLabel(req, true)
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message += " failed: " + strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("change", message)
		return
	}
	t.statusDone("change", message)
	t.reload(scopeLocal)
}

// changeOpLabel 返回本地变更操作的进行中/完成文案。
func (t *TUI) changeOpLabel(req changeOpRequest, done bool) string {
	path := req.path
	if len(req.changes) > 1 {
		path = fmt.Sprintf("%s (%d files)", req.path, len(req.changes))
	}
	switch req.op {
	case opStage:
		if done {
			return "staged " + path
		}
		return "staging " + path
	case opUnstage:
		if done {
			return "unstaged " + path
		}
		return "unstaging " + path
	case opStageLines:
		if done {
			return "staged selected lines of " + path
		}
		return "staging selected lines of " + path
	case opUnstageLines:
		if done {
			return "unstaged selected lines of " + path
		}
		return "unstaging selected lines of " + path
	case opDiscardLines:
		if done {
			return "discarded selected lines of " + path
		}
		return "discarding selected lines of " + path
	default:
		if done {
			return "discarded " + path
		}
		return "discarding " + path
	}
}
