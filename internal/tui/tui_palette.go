package tui

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// MARK: palette

// openPalette 打开命令面板，展示当前可用状态下的全局命令。
func (t *TUI) openPalette() {
	if t.root == nil || t.popupVisible() || t.switching {
		return
	}

	view := newPaletteView(
		t.selectedStyle,
		t.paletteQuery,
		t.paletteMove,
		t.palettePage,
		t.paletteFirst,
		t.paletteLast,
		t.paletteSelect,
		t.paletteActivate,
	)

	state := &paletteState{stack: []paletteFrame{{items: t.paletteCommands()}}}
	state.setQuery("")
	t.paletteState = state
	t.paletteView = view
	t.paletteVisible = true
	t.paletteRefresh()
	t.openPopup("palette", view, view.input)
}

// closePalette 关闭命令面板，把焦点还给打开前的控件。
func (t *TUI) closePalette() {
	if !t.paletteVisible {
		return
	}
	t.paletteVisible = false
	t.paletteState = nil
	t.paletteView = nil
	t.closePopup("palette")
}

// paletteBack 从任意下级返回上一级；已经在第一级时关闭命令面板。
func (t *TUI) paletteBack() {
	if t.paletteState == nil || t.paletteView == nil || !t.paletteState.pop() {
		t.closePalette()
		return
	}
	t.paletteView.SetInput(t.paletteState.query())
	t.paletteRefresh()
}

// paletteRefresh 把 state 的可见条目和选中项同步到视图。
func (t *TUI) paletteRefresh() {
	if t.paletteState == nil || t.paletteView == nil {
		return
	}
	t.paletteView.SetEntries(t.paletteState.entries())
	t.paletteView.SetCurrent(t.paletteState.current())
}

// paletteQuery 按输入框文本过滤当前层级，并让选中项回到第一项。
func (t *TUI) paletteQuery(query string) {
	if !t.paletteVisible || t.paletteState == nil {
		return
	}
	t.paletteState.setQuery(query)
	t.paletteRefresh()
}

// paletteMove 移动当前层选中项。
func (t *TUI) paletteMove(delta int) {
	if !t.paletteVisible || t.paletteState == nil || t.paletteView == nil {
		return
	}
	t.paletteState.move(delta)
	t.paletteView.SetCurrent(t.paletteState.current())
}

// palettePage 按列表一页的高度移动选中项。
func (t *TUI) palettePage(direction int) {
	if !t.paletteVisible || t.paletteState == nil || t.paletteView == nil {
		return
	}
	t.paletteState.page(direction * t.paletteView.pageItems())
	t.paletteView.SetCurrent(t.paletteState.current())
}

// paletteFirst 选中当前层第一项。
func (t *TUI) paletteFirst() {
	if !t.paletteVisible || t.paletteState == nil || t.paletteView == nil {
		return
	}
	t.paletteState.setCurrent(0)
	t.paletteView.SetCurrent(t.paletteState.current())
}

// paletteLast 选中当前层最后一项。
func (t *TUI) paletteLast() {
	if !t.paletteVisible || t.paletteState == nil || t.paletteView == nil {
		return
	}
	t.paletteState.setCurrent(t.paletteState.count() - 1)
	t.paletteView.SetCurrent(t.paletteState.current())
}

// paletteSelect 同步列表自身导航（方向键、j/k 或鼠标点击）后的选中项。
func (t *TUI) paletteSelect(index int) {
	if !t.paletteVisible || t.paletteState == nil {
		return
	}
	t.paletteState.setCurrent(index)
}

// paletteActivate 激活当前条目：有下一级则进入下一级，否则关闭面板后执行命令。
func (t *TUI) paletteActivate() {
	if !t.paletteVisible || t.paletteState == nil || t.paletteView == nil {
		return
	}
	action, execute := t.paletteState.activate()
	switch action {
	case paletteActivatePush:
		t.paletteView.SetInput("")
		t.paletteRefresh()
	case paletteActivateRun:
		t.closePalette()
		if execute != nil {
			execute()
		}
	}
}

// paletteCommands 返回命令面板的一级命令及可用性判断，按 label 字母顺序排列。
func (t *TUI) paletteCommands() []paletteItem {
	canSync := func() bool {
		return t.tasks.sync != nil && !t.tasks.busy()
	}
	canCreate := func() bool {
		return t.tasks.create != nil && !t.tasks.busy()
	}
	canStash := func() bool {
		return t.activeTab == tabChange && t.tasks.stash != nil && t.changeList != nil && !t.tasks.busy() && (t.tasks.localFiles == nil || !t.tasks.localFiles.Running())
	}
	canAmend := func() bool {
		return t.activeTab == tabChange && t.amendCheck != nil
	}
	canContinue := func() bool {
		_, _, continueFunc, _ := t.inProgressActions()
		return continueFunc != nil
	}
	canAbort := func() bool {
		_, _, _, abortFunc := t.inProgressActions()
		return abortFunc != nil
	}
	canCheckout := func() bool {
		return t.tasks.checkout != nil && t.tasks.apply != nil && !t.tasks.busy()
	}
	canDelete := func() bool {
		return t.tasks.delete != nil && !t.tasks.busy()
	}
	canRename := func() bool {
		return t.tasks.rename != nil && !t.tasks.busy()
	}
	canSwitchWorktree := func() bool {
		return t.tasks.worktreeSwitch != nil && !t.tasks.busy()
	}
	canLockWorktree := func() bool {
		return t.tasks.worktreeLock != nil && !t.tasks.busy()
	}
	canCommit := func() bool {
		return t.tasks.commit != nil && !t.tasks.busy()
	}
	canCommitFiles := func() bool {
		return t.activeTab == tabCommit && t.fileList != nil && (t.tasks.files == nil || !t.tasks.files.Running())
	}
	canLocalFiles := func() bool {
		return t.activeTab == tabChange && t.changeList != nil && (t.tasks.localFiles == nil || !t.tasks.localFiles.Running())
	}
	canLocalChange := func() bool {
		return canLocalFiles() && t.tasks.change != nil && !t.tasks.busy()
	}

	var focus tview.Primitive
	if t.app != nil {
		focus = t.app.GetFocus()
	}
	shortcutFor := func(target tview.Primitive, k key) string {
		if target != nil && focus == target {
			return k.label()
		}
		return ""
	}

	commands := []paletteItem{
		{label: "Help", execute: t.openHelp},
		{label: "Quit", shortcut: keymap.quit.label(), execute: t.quit},
		{label: "Suspend to background", shortcut: keymap.suspend.label(), execute: t.suspend},
		{label: "Pull current branch", shortcut: keymap.globalPull.label(), available: canSync, execute: func() { t.syncBranch(opPull) }},
		{label: "Push current branch", shortcut: keymap.globalPush.label(), available: canSync, execute: func() { t.syncBranch(opPush) }},
		{label: "Fetch remotes", shortcut: keymap.globalFetch.label(), available: canSync, execute: func() { t.syncBranch(opFetch) }},
		{label: "New worktree from HEAD", shortcut: keymap.globalCreateWorktree.label(), available: func() bool { return canCreate() && len(t.Worktrees) > 0 }, execute: func() { t.createWorktree(nil) }},
		{label: "Create branch from HEAD", shortcut: keymap.globalCreateBranch.label(), available: canCreate, execute: func() { t.createRef(opCreateBranch, nil) }},
		{label: "Create tag from HEAD", shortcut: keymap.globalCreateTag.label(), available: canCreate, execute: func() { t.createRef(opCreateTag, nil) }},
		{label: "Stash local changes", shortcut: keymap.globalStash.label(), available: canStash, execute: t.pushStash},
		{label: "Toggle amend", shortcut: keymap.amend.label(), available: canAmend, execute: t.toggleAmend},
		{label: "Continue unfinished operation", shortcut: keymap.globalContinue.label(), available: canContinue, execute: func() {
			if _, _, continueFunc, _ := t.inProgressActions(); continueFunc != nil {
				continueFunc()
			}
		}},
		{label: "Abort unfinished operation", shortcut: keymap.globalAbort.label(), available: canAbort, execute: func() {
			if _, _, _, abortFunc := t.inProgressActions(); abortFunc != nil {
				abortFunc()
			}
		}},
		{
			label:     "Checkout branch, tag or stash",
			shortcut:  shortcutFor(t.refList, keymap.refPrimary),
			available: canCheckout,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, func(target refTarget) {
					if target.stash != nil {
						t.applyStash(target)
						return
					}
					t.checkoutRef(target)
				})
			},
		},
		{
			label:     "Delete branch, tag or stash",
			shortcut:  shortcutFor(t.refList, keymap.refDelete),
			available: canDelete,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, t.deleteRef)
			},
		},
		{
			label:     "Rename branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.refRename),
			available: canRename,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, false, true, t.renameRef)
			},
		},
		{
			label:     "Fast-forward branch",
			shortcut:  shortcutFor(t.refList, keymap.refFastForward),
			available: canSync,
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, true, t.fastForwardBranch)
			},
		},
		{
			label:    "Show only commits of branch",
			shortcut: shortcutFor(t.refList, keymap.refInclude),
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, false, t.toggleRefInclude)
			},
		},
		{
			label:    "Hide commits of branch",
			shortcut: shortcutFor(t.refList, keymap.refExclude),
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, false, t.toggleRefExclude)
			},
		},
		{
			label:     "Create worktree from branch",
			shortcut:  shortcutFor(t.refList, keymap.refWorktree),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, true, t.createWorktreeFromBranch)
			},
		},
		{
			label: "Jump to branch, tag or stash",
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, func(target refTarget) {
					if commit, ok := t.refCommit(target); ok {
						t.jumpToCommit(commit)
					}
				})
			},
		},
		{
			label:     "Reset branch to branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.reset),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.resetCommit) },
		},
		{
			label:     "Rebase branch onto branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.rebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.rebaseCommit) },
		},
		{
			label:     "Interactive rebase from branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.interactiveRebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.rebaseCommitInteractive) },
		},
		{
			label:     "Merge branch or tag into branch",
			shortcut:  shortcutFor(t.refList, keymap.merge),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.mergeCommit) },
		},
		{
			label:     "Revert branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.revert),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.revertCommit) },
		},
		{
			label:     "Cherry-pick branch or tag",
			shortcut:  shortcutFor(t.refList, keymap.cherryPick),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteRefCommitItems(t.cherryPickCommit) },
		},
		{
			label:    "Copy ref name",
			shortcut: shortcutFor(t.refList, keymap.copy),
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, t.copyRef)
			},
		},
		{
			label:     "Switch to worktree",
			shortcut:  shortcutFor(t.worktreeList, keymap.worktreeSwitch),
			available: canSwitchWorktree,
			children: func() []paletteItem {
				return t.paletteWorktreeItems(func(worktree core.Worktree) bool {
					return !worktree.Current
				}, t.switchWorktree)
			},
		},
		{
			label:     "Delete worktree",
			shortcut:  shortcutFor(t.worktreeList, keymap.worktreeDelete),
			available: canDelete,
			children: func() []paletteItem {
				return t.paletteWorktreeItems(func(worktree core.Worktree) bool {
					if len(t.Worktrees) == 0 {
						return false
					}
					return worktree.Path != t.Worktrees[0].Path
				}, t.deleteWorktree)
			},
		},
		{
			label:     "Lock or unlock worktree",
			shortcut:  shortcutFor(t.worktreeList, keymap.worktreeLock),
			available: canLockWorktree,
			children: func() []paletteItem {
				return t.paletteWorktreeItems(func(worktree core.Worktree) bool {
					if len(t.Worktrees) == 0 {
						return false
					}
					return worktree.Path != t.Worktrees[0].Path
				}, t.toggleWorktreeLock)
			},
		},
		{
			label:    "Copy worktree path",
			shortcut: shortcutFor(t.worktreeList, keymap.copy),
			children: func() []paletteItem {
				return t.paletteWorktreeItems(nil, t.copyWorktree)
			},
		},
		{
			label:     "Reset branch to commit",
			shortcut:  shortcutFor(t.commitList, keymap.reset),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.resetCommit) },
		},
		{
			label:     "Rebase branch onto commit",
			shortcut:  shortcutFor(t.commitList, keymap.rebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.rebaseCommit) },
		},
		{
			label:     "Interactive rebase from commit",
			shortcut:  shortcutFor(t.commitList, keymap.interactiveRebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.rebaseCommitInteractive) },
		},
		{
			label:     "Reword commit",
			shortcut:  shortcutFor(t.commitList, keymap.reword),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.rewordCommit) },
		},
		{
			label:     "Merge commit into branch",
			shortcut:  shortcutFor(t.commitList, keymap.merge),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.mergeCommit) },
		},
		{
			label:     "Revert commit",
			shortcut:  shortcutFor(t.commitList, keymap.revert),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.revertCommit) },
		},
		{
			label:     "Cherry-pick commit",
			shortcut:  shortcutFor(t.commitList, keymap.cherryPick),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(false, t.cherryPickCommit) },
		},
		{
			label:     "Create branch from commit",
			shortcut:  shortcutFor(t.commitList, keymap.commitCreateBranch),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteCommitItems(false, func(commit core.Commit) {
					t.createRef(opCreateBranch, &commit)
				})
			},
		},
		{
			label:     "Create tag from commit",
			shortcut:  shortcutFor(t.commitList, keymap.commitCreateTag),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteCommitItems(false, func(commit core.Commit) {
					t.createRef(opCreateTag, &commit)
				})
			},
		},
		{
			label:    "Jump to commit",
			children: func() []paletteItem { return t.paletteCommitItems(true, t.jumpToCommit) },
		},
		{
			label:    "Show only my commits",
			shortcut: shortcutFor(t.commitList, keymap.commitOnlyMine),
			execute:  t.toggleOnlyMine,
		},
		{
			label:    "Show only commits by user",
			shortcut: shortcutFor(t.commitList, keymap.commitFilterUser),
			execute:  t.toggleFilterByUser,
		},
		{
			label:    "Copy commit",
			shortcut: shortcutFor(t.commitList, keymap.copy),
			children: func() []paletteItem { return t.paletteCommitItems(true, t.copyCommit) },
		},
		{
			label:    "Show commit detail",
			shortcut: shortcutFor(t.commitInfo, keymap.commitDetail),
			children: func() []paletteItem { return t.paletteCommitItems(true, t.openCommit) },
		},
		{
			label:     "Open commit file",
			shortcut:  shortcutFor(t.fileList, keymap.fileOpen),
			available: canCommitFiles,
			children:  func() []paletteItem { return t.paletteFileItems(true, false, false, false, t.openFile) },
		},
		{
			label:     "Show commit file history",
			shortcut:  shortcutFor(t.fileList, keymap.fileHistory),
			available: canCommitFiles,
			children:  func() []paletteItem { return t.paletteFileItems(true, false, false, false, t.openHistory) },
		},
		{
			label:     "Copy commit file path",
			shortcut:  shortcutFor(t.fileList, keymap.copy),
			available: canCommitFiles,
			children:  func() []paletteItem { return t.paletteFileItems(true, false, false, false, t.copyFilePath) },
		},
		{
			label:     "Stage file",
			shortcut:  shortcutFor(t.changeList, keymap.changeStage),
			available: canLocalChange,
			children:  func() []paletteItem { return t.paletteFileItems(false, true, false, false, t.toggleLocalChange) },
		},
		{
			label:     "Unstage file",
			shortcut:  shortcutFor(t.changeList, keymap.changeStage),
			available: canLocalChange,
			children:  func() []paletteItem { return t.paletteFileItems(false, false, true, false, t.toggleLocalChange) },
		},
		{
			label:     "Discard file changes",
			shortcut:  shortcutFor(t.changeList, keymap.changeDiscard),
			available: canLocalChange,
			children:  func() []paletteItem { return t.paletteFileItems(false, true, true, false, t.discardLocalChange) },
		},
		{
			label:     "Open local file",
			shortcut:  shortcutFor(t.changeList, keymap.fileOpen),
			available: canLocalFiles,
			children:  func() []paletteItem { return t.paletteFileItems(false, true, true, true, t.openFile) },
		},
		{
			label:     "Show local file history",
			shortcut:  shortcutFor(t.changeList, keymap.fileHistory),
			available: canLocalFiles,
			children:  func() []paletteItem { return t.paletteFileItems(false, true, true, true, t.openHistory) },
		},
		{
			label:     "Copy local file path",
			shortcut:  shortcutFor(t.changeList, keymap.copy),
			available: canLocalFiles,
			children:  func() []paletteItem { return t.paletteFileItems(false, true, true, true, t.copyChangePath) },
		},
	}
	slices.SortStableFunc(commands, func(a, b paletteItem) int {
		return strings.Compare(strings.ToLower(a.label), strings.ToLower(b.label))
	})
	return commands
}

// paletteRefItems 按类型收集 sidebar 引用作为下一级条目；localOnly 只保留本地分支。
func (t *TUI) paletteRefItems(branches, tags, stashes, localOnly bool, run func(refTarget)) []paletteItem {
	style := func(label string) string {
		prefix, value, _ := strings.Cut(label, ": ")
		return colorMuted.markup(tview.Escape(prefix+":")) + " " + colorText.markup(tview.Escape(value))
	}
	items := make([]paletteItem, 0, len(t.Branches)+len(t.Tags)+len(t.Stashes))
	add := func(prefix, value string, target refTarget) {
		items = append(items, paletteItem{
			label:      prefix + ": " + value,
			labelStyle: style,
			execute:    func() { run(target) },
		})
	}
	if branches {
		for _, branch := range t.Branches {
			if localOnly && branch.Remote {
				continue
			}
			add("Branch", branch.Name, branchTarget(branch))
		}
	}
	if tags {
		for _, tag := range t.Tags {
			add("Tag", tag.Name, tagTarget(tag))
		}
	}
	if stashes {
		for _, stash := range t.Stashes {
			add("Stash", stash.Subject, stashTarget(stash))
		}
	}
	return items
}

// paletteRefCommitItems 收集分支和标签作为 commit 操作的下一级条目；stash 不参与这些操作。
func (t *TUI) paletteRefCommitItems(run func(core.Commit)) []paletteItem {
	return t.paletteRefItems(true, true, false, false, func(target refTarget) {
		if commit, ok := t.refCommit(target); ok {
			run(commit)
		}
	})
}

// paletteWorktreeItems 按 keep 过滤收集 worktree 作为下一级条目；keep 为 nil 时保留全部。
func (t *TUI) paletteWorktreeItems(keep func(core.Worktree) bool, run func(core.Worktree)) []paletteItem {
	style := func(label string) string {
		prefix, name, _ := strings.Cut(label, ": ")
		return colorMuted.markup(tview.Escape(prefix+":")) + " " + colorText.markup(tview.Escape(name))
	}
	items := make([]paletteItem, 0, len(t.Worktrees))
	for _, worktree := range t.Worktrees {
		if keep != nil && !keep(worktree) {
			continue
		}
		items = append(items, paletteItem{
			label:      "Worktree: " + filepath.Base(worktree.Path),
			labelStyle: style,
			execute:    func() { run(worktree) },
		})
	}
	return items
}

// paletteCommitItems 将当前提交列表中的提交包装为下一级条目；stashes 为 false 时跳过 stash 行。
func (t *TUI) paletteCommitItems(stashes bool, run func(core.Commit)) []paletteItem {
	style := func(label string) string {
		prefix, rest, _ := strings.Cut(label, ": ")
		hash, subject, _ := strings.Cut(rest, " ")
		text := colorMuted.markup(tview.Escape(prefix+":")) + " " + colorHash.markup(tview.Escape(hash))
		if subject != "" {
			text += " " + colorText.markup(tview.Escape(subject))
		}
		return text
	}

	items := make([]paletteItem, 0, len(t.Commits))
	for _, commit := range t.Commits {
		if commit.IsStash() && !stashes {
			continue
		}
		prefix := "Commit"
		if commit.IsStash() {
			prefix = "Stash"
		}
		hash := commit.ShortHash()
		items = append(items, paletteItem{
			label:      prefix + ": " + hash + " " + commit.Subject,
			labelStyle: style,
			execute:    func() { run(commit) },
		})
	}
	return items
}

// paletteFileItems 按来源收集 commit 文件或本地变更文件作为下一级条目；dedup 为 true 时按路径去重。
func (t *TUI) paletteFileItems(commit, unstaged, staged, dedup bool, run func(*tview.TreeNode)) []paletteItem {
	var items []paletteItem
	var seen map[string]struct{}
	if dedup {
		seen = make(map[string]struct{})
	}
	add := func(prefix string, change core.FileChange) {
		if dedup {
			if _, ok := seen[change.Path]; ok {
				return
			}
			seen[change.Path] = struct{}{}
		}
		name := path.Base(change.Path)
		filePath := change.Path
		label := prefix + ": " + name
		styled := colorMuted.markup(tview.Escape(prefix+":")) + " " + colorText.markup(tview.Escape(name))
		if filePath != name {
			label += " " + filePath
			styled += " " + colorMuted.markup(tview.Escape(filePath))
		}
		node := tview.NewTreeNode("").SetReference(change)
		items = append(items, paletteItem{
			label:      label,
			labelStyle: func(string) string { return styled },
			execute:    func() { run(node) },
		})
	}
	if commit && t.fileList != nil && t.fileList.GetRoot() != nil {
		for _, change := range folderChanges(t.fileList.GetRoot()) {
			add("File", change)
		}
	}
	if (unstaged || staged) && t.changeList != nil && t.changeList.GetRoot() != nil {
		for _, change := range folderChanges(t.changeList.GetRoot()) {
			isStaged := change.Scope == core.ScopeStaged
			if (isStaged && !staged) || (!isStaged && !unstaged) {
				continue
			}
			prefix := "File"
			if unstaged && staged && !dedup {
				switch change.Scope {
				case core.ScopeStaged:
					prefix = "Staged"
				case core.ScopeUnstaged:
					prefix = "Unstaged"
				case core.ScopeUntracked:
					prefix = "Untracked"
				}
			}
			add(prefix, change)
		}
	}
	return items
}
