package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// MARK: event

// worktreeVisible 表示仓库里有 linked worktree，需要在 sidebar 显示 worktree 面板。
func (t *TUI) worktreeVisible() bool {
	return len(t.Worktrees) > 1
}

// refreshWorktrees 按当前 Worktrees 重建面板，并调整面板高度。
// selected 非空时选中该路径的 worktree，为空时沿用重建前的选中项；
// 只有当前工作区时把高度收缩为 0，隐藏面板。
func (t *TUI) refreshWorktrees(selected string) {
	if t.worktreeList == nil || t.sidebar == nil {
		return
	}
	t.stopMarquee()

	// 重建前记下光标所在的 worktree，刷新后按路径恢复，避免总是跳回主工作区。
	if selected == "" {
		if worktree, ok := worktreeFromNode(t.worktreeList.GetCurrentNode()); ok {
			selected = worktree.Path
		}
	}

	root := buildWorktreeTree(t.Worktrees, t.selectedStyle)
	t.worktreeList.SetRoot(root)
	if node := findWorktreeNode(root, selected); node != nil {
		t.worktreeList.SetCurrentNode(node)
	} else if children := root.GetChildren(); len(children) > 0 {
		t.worktreeList.SetCurrentNode(children[0])
	}

	height, gap := 0, 0
	if t.worktreeVisible() {
		height = min(len(t.Worktrees), 6) + 2
		gap = 1
	} else if t.app != nil && t.worktreeList.HasFocus() {
		// 面板收起时焦点不能留在看不见的控件上。
		t.app.SetFocus(t.refList)
	}
	t.sidebar.ResizeItem(t.worktreePanel, height, 0)
	if t.worktreeGap != nil {
		t.sidebar.ResizeItem(t.worktreeGap, gap, 0)
	}
}

// switchWorktree 把仓库上下文切到选中的 linked worktree。
func (t *TUI) switchWorktree(worktree core.Worktree) {
	if worktree.Current || t.tasks.busy() {
		return
	}
	info, err := os.Stat(worktree.Path)
	if err != nil || !info.IsDir() {
		t.statusDone("worktree", "cannot switch to "+worktree.Path)
		return
	}
	t.executeWorktreeSwitch(worktree.Path, core.Worktree{})
}

// deleteWorktree 先弹窗确认，再删除 linked worktree。
// 主工作区不能删除；删除当前工作区时由切换任务先删再一次性切到主工作区。
func (t *TUI) deleteWorktree(worktree core.Worktree) {
	if t.tasks.delete == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	if len(t.Worktrees) == 0 {
		return
	}
	mainPath := t.Worktrees[0].Path
	if worktree.Path == mainPath {
		t.statusDone("delete", "cannot delete main worktree: "+worktree.Path)
		return
	}
	if worktree.Locked {
		t.statusDone("delete", "worktree "+filepath.Base(worktree.Path)+" is locked, press "+
			keymap.worktreeLock.label()+" to unlock first")
		return
	}

	message := fmt.Sprintf("Delete worktree %s?\n\n%s", tview.Escape(worktree.Path),
		colorDanger.markup("This cannot be undone."))
	if worktree.Current {
		message += "\n\n" + colorMuted.markup("Deleting the current worktree will open the main worktree.")
	}

	const page = "delete-worktree"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Delete"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex != 1 {
				return
			}
			if worktree.Current {
				t.executeWorktreeSwitch(mainPath, worktree)
			} else {
				t.executeDeleteWorktree(worktree, false)
			}
		})

	t.setupPrompt(page, prompt)
}

// toggleWorktreeLock 锁定或解锁选中的 linked worktree；主工作区不能 lock。
func (t *TUI) toggleWorktreeLock(worktree core.Worktree) {
	if t.tasks.worktreeLock == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	if len(t.Worktrees) > 0 && worktree.Path == t.Worktrees[0].Path {
		t.statusDone("worktree", "cannot lock main worktree: "+worktree.Path)
		return
	}
	t.executeWorktreeLock(worktree, !worktree.Locked)
}

// setRefFilter 同步过滤框文字和状态；不触发重建，由调用方决定何时刷新。
func (t *TUI) setRefFilter(text string) {
	t.refFilterText = text
	if t.refFilter != nil {
		// ChangedFunc 会看到控件文本和状态相同而直接返回。
		t.refFilter.SetText(text, false)
	}
}

// refreshRefs 按当前 Branches / Tags / Stashes 重建引用树；selected 为要选中的引用名，
// 为空或找不到时默认选中第一个引用。
func (t *TUI) refreshRefs(selected string) {
	if t.refList == nil {
		return
	}
	t.stopMarquee()

	filter := strings.ToLower(strings.TrimSpace(t.refFilterText))

	refRoot := buildRefTree(t.Branches, t.Tags, t.Stashes, t.RefSelection, filter, t.HeadBranch, t.syncRef, t.syncSpinner.frame(), t.refFolderExpanded, t.headerStyle, t.headerSelectedStyle, t.selectedStyle)
	t.refList.SetRoot(refRoot)

	if node := t.refNode(selected); node != nil {
		t.refList.SetCurrentNode(node)
		return
	}
	// 默认选中第一个引用，而不是分组标题或目录。
	if node := firstRefNode(refRoot); node != nil {
		t.refList.SetCurrentNode(node)
	}
}

// toggleRefFolder 切换引用树目录的展开状态，并记住用户的选择以便重建引用树时恢复。
func (t *TUI) toggleRefFolder(node *tview.TreeNode) {
	folder, ok := node.GetReference().(folder)
	if !ok {
		return
	}
	expanded := !node.IsExpanded()
	setFolderExpanded(node, expanded)
	if t.refFolderExpanded == nil {
		t.refFolderExpanded = make(map[string]bool)
	}
	t.refFolderExpanded[folder.key] = expanded
}

// toggleRefInclude 切换当前分支是否只看其提交；非分支目标忽略。
func (t *TUI) toggleRefInclude(target refTarget) {
	t.toggleRefSelection(target, core.RefSelectInclude)
}

// toggleRefExclude 切换当前分支是否屏蔽其提交；非分支目标忽略。
func (t *TUI) toggleRefExclude(target refTarget) {
	t.toggleRefSelection(target, core.RefSelectExclude)
}

// toggleRefSelection 把分支切换到 mode；已经是 mode 时取消选择。
func (t *TUI) toggleRefSelection(target refTarget, mode core.RefSelectMode) {
	if target.branch == nil {
		return
	}
	branch := *target.branch
	if t.RefSelection[branch.Name] == mode {
		delete(t.RefSelection, branch.Name)
	} else {
		if t.RefSelection == nil {
			t.RefSelection = make(map[string]core.RefSelectMode)
		}
		t.RefSelection[branch.Name] = mode
	}
	// 重建引用树画出圆点，并把过滤立即应用到已有提交列表。
	t.refreshRefs(branch.Name)
	t.setCommits(t.displayCommits())
}

// clearRefSelection 清除所有分支的 include/exclude 过滤，并刷新引用树和提交列表。
func (t *TUI) clearRefSelection() {
	if len(t.RefSelection) == 0 {
		return
	}
	t.RefSelection = nil
	t.refreshRefs(t.currentRef())
	t.setCommits(t.displayCommits())
}

// checkoutRef 对目标分支或标签执行 checkout：
// 本地分支直接切换；远端分支切换到同名本地分支，不存在时创建跟踪分支；标签进入 detached HEAD。
func (t *TUI) checkoutRef(target refTarget) {
	if t.tasks.checkout == nil || t.tasks.busy() {
		return
	}
	t.executeCheckout(target)
}

// pushStash 弹出 stash 表单，让用户填写说明并选择是否包含未跟踪文件。
func (t *TUI) pushStash() {
	if t.tasks.stash == nil || t.root == nil || t.changeList == nil || t.promptVisible || t.tasks.busy() || t.tasks.localFiles.Running() {
		return
	}

	root := t.changeList.GetRoot()
	if root == nil {
		return
	}
	changes := folderChanges(root)
	if countLocalFiles(changes, true) == 0 {
		t.statusDone("stash", "no local changes to stash")
		return
	}

	const page = "stash"

	stashMessage := func(includeUntracked bool) string {
		count := countLocalFiles(changes, includeUntracked)
		if count == 0 {
			return "No local changes to stash."
		}
		return fmt.Sprintf("Stash %d files?", count)
	}

	prompt := newModalForm(80).
		SetText(stashMessage(false)).
		SetLabel("Stash subject").
		SetCheck("Include untracked", false, t.selectedStyle).
		SetButtons([]string{"Cancel", "Stash"})

	prompt.SetCheckChangedFunc(func(checked bool) {
		prompt.SetText(stashMessage(checked))
	})

	prompt.SetDoneFunc(func(buttonIndex int, _ string) {
		subject := strings.TrimSpace(prompt.GetInputText())
		includeUntracked := prompt.IsChecked()
		files := countLocalFiles(changes, includeUntracked)
		t.promptVisible = false
		t.closePopup(page)
		if buttonIndex == 1 {
			t.executeStash(subject, includeUntracked, files)
		}
	})

	t.promptVisible = true
	t.openPopup(page, prompt, prompt)
}

// applyStash 把选中的 stash 应用到工作区；stash 应用后仍保留在列表里。
func (t *TUI) applyStash(target refTarget) {
	if target.stash == nil || t.tasks.apply == nil || t.tasks.busy() {
		return
	}
	t.executeApply(*target.stash)
}

// syncBranch 拉取当前分支、推送当前分支或拉取远端引用；写操作同一时间只允许一个。
func (t *TUI) syncBranch(op syncOp) {
	if t.tasks.sync == nil || t.tasks.busy() {
		return
	}
	t.executeSync(op, false)
}

// fastForwardBranch 把选中的本地分支快进到它的 upstream；远端分支和标签不处理。
func (t *TUI) fastForwardBranch(target refTarget) {
	if t.tasks.sync == nil || t.tasks.busy() {
		return
	}
	if target.branch == nil || target.branch.Remote {
		return
	}
	t.executeFastForward(*target.branch)
}

// createRef 弹出输入框，创建分支或标签。
// commit 为 nil 时从 HEAD 创建，否则从该 commit 创建。
func (t *TUI) createRef(op createOp, commit *core.Commit) {
	if t.tasks.create == nil || t.root == nil || t.promptVisible || t.tasks.busy() || (commit != nil && commit.IsStash()) {
		return
	}

	label := "Branch name "
	action := "Create and checkout a new branch"
	if op == opCreateTag {
		label = "Tag name "
		action = "Create a new tag"
	}

	message := action + " from HEAD"
	if commit != nil {
		message = action + " from " + commit.ShortHash()
		if commit.Subject != "" {
			message += "\n\n" + commit.Subject
		}
	}

	const page = "create-ref"

	prompt := newModalForm(80).
		SetText(message).
		SetLabel(label).
		SetButtons([]string{"Cancel", "Create"})

	prompt.SetDoneFunc(func(buttonIndex int, _ string) {
		name := ""
		if buttonIndex == 1 {
			name = strings.TrimSpace(prompt.GetInputText())
			if name == "" {
				return
			}
		}
		t.promptVisible = false
		t.closePopup(page)
		if buttonIndex == 1 {
			t.executeCreate(op, name, commit)
		}
	})

	t.promptVisible = true
	t.openPopup(page, prompt, prompt)
}

// createWorktreeFromBranch 从选中的 branch 创建 worktree。
func (t *TUI) createWorktreeFromBranch(target refTarget) {
	if target.branch != nil {
		t.createWorktree(target.branch)
	}
}

// createWorktree 创建 worktree。target 为 nil 时弹输入框，从 HEAD 新建分支；
// 否则以选中的本地分支为目标并弹窗确认。
func (t *TUI) createWorktree(target *core.Branch) {
	if t.tasks.create == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	if len(t.Worktrees) == 0 {
		return
	}

	if target == nil {
		const page = "create-worktree"

		prompt := newModalForm(80).
			SetText("Create a worktree with a new branch from HEAD").
			SetLabel("Branch name ").
			SetButtons([]string{"Cancel", "Create"})

		prompt.SetDoneFunc(func(buttonIndex int, _ string) {
			name := ""
			if buttonIndex == 1 {
				name = strings.TrimSpace(prompt.GetInputText())
				if name == "" {
					return
				}
			}
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeWorktreeCreate(name, true)
			}
		})

		t.promptVisible = true
		t.openPopup(page, prompt, prompt)
		return
	}

	if target.Remote {
		t.statusDone("create", "cannot create worktree from remote branch: "+target.Name)
		return
	}
	for _, worktree := range t.Worktrees {
		if worktree.Branch == target.Name {
			t.statusDone("create", "branch is already checked out at "+worktree.Path)
			return
		}
	}

	message := "Create a worktree for branch " + tview.Escape(target.Name) + "?"

	const page = "create-worktree-branch"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Create"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeWorktreeCreate(target.Name, false)
			}
		})

	t.setupPrompt(page, prompt)
}

// deleteRef 先弹窗确认，再删除选中的本地分支、远端分支、标签或 stash。
func (t *TUI) deleteRef(target refTarget) {
	if t.tasks.delete == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	buttons := []string{"Cancel", "Delete"}
	var message string
	switch {
	case target.branch != nil:
		branch := *target.branch
		// 当前分支无法删除，直接拒绝，不必弹窗后再让 git 报错。
		if isBranchHead(branch, t.HeadBranch) {
			t.statusDone("delete", "cannot delete current branch: "+branch.Name)
			return
		}
		if branch.Remote {
			message = fmt.Sprintf("Delete remote branch %s on %s?\n\n%s",
				tview.Escape(branch.LocalName()), tview.Escape(branch.RemoteName),
				colorDanger.markup("This cannot be undone."))
		} else {
			buttons = []string{"Cancel", "Delete", "Force"}
			message = fmt.Sprintf("Delete branch %s?\n\n%s\n\n", tview.Escape(branch.Name),
				colorDanger.markup("This cannot be undone."))
			message += colorMuted.markup("Force") + " deletes the branch even if it has unmerged commits"
		}
	case target.tag != nil:
		tag := *target.tag
		message = fmt.Sprintf("Delete tag %s?\n\n%s", tview.Escape(tag.Name),
			colorDanger.markup("This cannot be undone."))
	case target.stash != nil:
		stash := *target.stash
		message = fmt.Sprintf("Delete stash %s?\n\n%s\n\n%s", tview.Escape(stash.Name),
			tview.Escape(stash.Subject), colorDanger.markup("This cannot be undone."))
	default:
		return
	}

	const page = "delete-ref"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons(buttons).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			switch buttonIndex {
			case 1:
				t.executeDelete(target, false)
			case 2:
				t.executeDelete(target, true)
			}
		})

	t.setupPrompt(page, prompt)
}

// renameRef 弹出输入框，重命名选中的本地分支或标签。
func (t *TUI) renameRef(target refTarget) {
	if t.tasks.rename == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	var label, message, oldName string
	switch {
	case target.branch != nil:
		branch := *target.branch
		if branch.Remote {
			t.statusDone("rename", "cannot rename remote branch: "+branch.Name)
			return
		}
		label = "Branch name "
		message = "Rename branch " + branch.Name
		oldName = branch.Name
	case target.tag != nil:
		tag := *target.tag
		label = "Tag name "
		message = "Rename tag " + tag.Name
		oldName = tag.Name
	default:
		return
	}

	const page = "rename-ref"

	prompt := newModalForm(80).
		SetText(message).
		SetLabel(label).
		SetInputText(oldName).
		SetButtons([]string{"Cancel", "Rename"})

	prompt.SetDoneFunc(func(buttonIndex int, _ string) {
		name := ""
		if buttonIndex == 1 {
			name = strings.TrimSpace(prompt.GetInputText())
			if name == "" {
				return
			}
		}
		t.promptVisible = false
		t.closePopup(page)
		if buttonIndex == 1 && name != oldName {
			t.executeRename(target, name)
		}
	})

	t.promptVisible = true
	t.openPopup(page, prompt, prompt)
}

// refreshHeadLabel 把提交栏左侧的标识更新为 仓库路径:HEAD；
// 路径在 home 目录下时用 ~ 前缀缩短。
func (t *TUI) refreshHeadLabel() {
	if t.headLabel == nil {
		return
	}
	path := t.Path
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if path == home {
			path = "~"
		} else if strings.HasPrefix(path, home+string(filepath.Separator)) {
			path = "~" + path[len(home):]
		}
	}
	t.headLabel.SetText(colorMuted.markup(tview.Escape(path + ":" + t.HeadRef)))
}

// MARK: refs

// reloadRefs 重新读取仓库级 refs（分支、标签、stash 和 HEAD）。
func (t *TUI) reloadRefs() {
	t.tasks.refs.Execute(refsRequest{repo: t.Repo})
}

func (t *TUI) showRefsRunning(_ refsRequest) {
	t.statusStart("refs", "loading refs")
}

func (t *TUI) showRefs(_ refsRequest, refs core.Refs, err error) {
	if err != nil {
		t.statusDone("refs", "refs: "+err.Error())
		return
	}
	t.statusDone("refs", "")

	// 成功加载后再恢复 pending 意图；失败时保留，等下次刷新再定位。
	selected := t.currentRef()
	switch t.pendingRef.kind {
	case pendingKindHead:
		selected = refs.HeadRef
	case pendingKindValue:
		selected = t.pendingRef.value
	}
	t.pendingRef = pendingNone()

	stashesChanged := !sameStashes(t.Stashes, refs.Stashes)

	t.Refs = refs

	// 分支删除后清掉残留的过滤条件，提交列表也立即恢复完整。
	// stash 增删后同样要重建列表，才能同步 stash 行；commits 正在刷新时交给 showCommits，
	// 免得用旧的 AllCommits 重绘一遍再被覆盖。
	if pruned := t.pruneRefSelection(); (stashesChanged || pruned) && !t.tasks.commits.Running() {
		t.setCommits(t.displayCommits())
	}
	t.refreshRefs(selected)
	t.refreshWorktrees("")
	t.refreshHeadLabel()
	t.renderInProgressActions()

	// 需要选中 HEAD 提交时，用本次刷新后的 HeadHash 定位；
	// commits 刷新已由 refreshTab 或调用方发起，这里只应用选择。
	if t.pendingCommit.kind == pendingKindHead {
		if row := t.commitRow(t.HeadHash); row >= 0 {
			t.commitList.SetCurrentItem(row)
			t.pendingCommit = pendingNone()
		} else {
			// commits 还没加载，转成具体 hash 等 setCommits 消费。
			t.pendingCommit = pendingValue(t.HeadHash)
		}
	}
}

// refCommit 返回引用目标对应的 commit：分支和标签从完整提交列表里查，stash 转成对应的提交行；
// 无效目标或找不到对应 commit 时返回 false。
func (t *TUI) refCommit(target refTarget) (core.Commit, bool) {
	hash := target.hash()
	if hash == "" {
		return core.Commit{}, false
	}
	if target.stash != nil {
		return stashCommit(*target.stash), true
	}
	for _, commit := range t.AllCommits {
		if commit.Hash == hash {
			return commit, true
		}
	}
	return core.Commit{}, false
}

// refNode 返回引用 name 对应的节点，分支和标签都会匹配；name 为空或不存在时返回 nil。
func (t *TUI) refNode(name string) *tview.TreeNode {
	if t.refList == nil {
		return nil
	}
	return findRefNode(t.refList.GetRoot(), name)
}

// currentRef 返回引用列表当前选中节点的名字；分组标题和目录返回空。
func (t *TUI) currentRef() string {
	if t.refList == nil {
		return ""
	}
	node := t.refList.GetCurrentNode()
	if node == nil {
		return ""
	}
	return refName(node)
}

// pruneRefSelection 删除 RefSelection 中已不存在的分支名，返回是否有变化。
func (t *TUI) pruneRefSelection() bool {
	if len(t.RefSelection) == 0 {
		return false
	}
	exists := make(map[string]bool, len(t.Branches))
	for _, branch := range t.Branches {
		exists[branch.Name] = true
	}
	changed := false
	for name := range t.RefSelection {
		if !exists[name] {
			delete(t.RefSelection, name)
			changed = true
		}
	}
	return changed
}

// MARK: checkout

// executeCheckout 通过引用目标取分支或标签并强制执行，保证每次按空格都真正执行 git checkout。
func (t *TUI) executeCheckout(target refTarget) {
	switch {
	case target.branch != nil:
		t.tasks.checkout.Execute(checkoutRequest{repo: t.Repo, branch: *target.branch})
	case target.tag != nil:
		t.tasks.checkout.Execute(checkoutRequest{repo: t.Repo, tag: *target.tag})
	}
}

func (t *TUI) showCheckoutRunning(req checkoutRequest) {
	t.statusStart("checkout", "checking out "+req.name())
}

func (t *TUI) showCheckout(_ checkoutRequest, ref string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("checkout", "checkout failed: "+message)
		return
	}
	t.statusDone("checkout", "checkout "+ref)

	// checkout 会换 HEAD：refs 刷新后选中刚检出的引用，commit 列表定位到 HEAD。
	t.pendingRef = pendingValue(ref)
	t.pendingCommit = pendingHead()
	// commit list 只在 All Commits tab 里可见，checkout 后切过去并聚焦。
	if t.activeTab != tabCommit {
		t.switchTab(tabCommit)
	} else {
		t.reload(scopeRefs | scopeCommits)
	}
	t.app.SetFocus(t.commitList)
}

// MARK: create

// executeCreate 通过 Execute 强制执行，保证每次创建都真正执行 git 命令。
func (t *TUI) executeCreate(op createOp, name string, commit *core.Commit) {
	t.tasks.create.Execute(createRequest{repo: t.Repo, op: op, name: name, commit: commit})
}

// executeWorktreeCreate 通过 create task 创建工作区；newBranch 为 true 时从 HEAD 新建分支。
func (t *TUI) executeWorktreeCreate(branch string, newBranch bool) {
	main := t.Worktrees[0].Path
	name := strings.ReplaceAll(branch, "/", "-")
	t.tasks.create.Execute(createRequest{
		repo:      t.Repo,
		op:        opCreateWorktree,
		name:      branch,
		path:      filepath.Join(filepath.Dir(main), filepath.Base(main)+"-"+name),
		newBranch: newBranch,
	})
}

func (t *TUI) showCreateRunning(req createRequest) {
	t.statusStart("create", t.createOpLabel(req, false))
}

func (t *TUI) showCreate(req createRequest, ref string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		var prefix string
		switch req.op {
		case opCreateWorktree:
			prefix = "create worktree failed: "
		case opCreateBranch:
			prefix = "create branch failed: "
		case opCreateTag:
			prefix = "create tag failed: "
		}
		t.statusDone("create", prefix+message)
		return
	}

	// worktree 创建成功后直接切到新工作区；切换过程由 worktreeSwitch 接管状态栏。
	if req.op == opCreateWorktree {
		t.executeWorktreeSwitch(req.path, core.Worktree{})
		return
	}

	t.statusDone("create", t.createOpLabel(req, true))

	// refs 刷新后选中刚创建的引用；commit 列表里的 HEAD 标记也随 checkout 变化。
	t.pendingRef = pendingValue(ref)
	t.reload(scopeRefs | scopeCommits)
}

// createOpLabel 返回创建操作的进行中/完成文案。
func (t *TUI) createOpLabel(req createRequest, done bool) string {
	var noun string
	switch req.op {
	case opCreateWorktree:
		noun = "worktree"
	case opCreateBranch:
		noun = "branch"
	case opCreateTag:
		noun = "tag"
	}
	if done {
		return "created " + noun + " " + req.name
	}
	return "creating " + noun + " " + req.name
}

// MARK: delete

// executeDelete 通过引用目标取分支、标签或 stash 并强制执行，保证每次删除都真正执行 git 命令。
func (t *TUI) executeDelete(target refTarget, force bool) {
	switch {
	case target.branch != nil:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, branch: *target.branch, force: force})
	case target.tag != nil:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, tag: *target.tag})
	case target.stash != nil:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, stash: *target.stash})
	}
}

// executeDeleteWorktree 通过 worktree 目标并强制执行，保证每次删除都真正执行 git 命令。
func (t *TUI) executeDeleteWorktree(worktree core.Worktree, force bool) {
	t.tasks.delete.Execute(deleteRequest{repo: t.Repo, worktree: worktree, force: force})
}

func (t *TUI) showDeleteRunning(req deleteRequest) {
	t.statusStart("delete", t.deleteOpLabel(req, false))
}

func (t *TUI) showDelete(req deleteRequest, _ string, err error) {
	if errors.Is(err, core.ErrWorktreeDirty) {
		t.statusDone("delete", "worktree "+req.name()+" has local changes")
		t.promptForceDeleteWorktree(req.worktree)
		return
	}
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		var prefix string
		switch {
		case req.worktree.Path != "":
			prefix = "delete worktree failed: "
		case req.tag.Name != "":
			prefix = "delete tag failed: "
		case req.branch.Remote:
			prefix = "delete remote branch failed: "
		case req.branch.Name != "":
			prefix = "delete branch failed: "
		case req.stash.Name != "":
			prefix = "delete stash failed: "
		}
		t.statusDone("delete", prefix+message)
		return
	}
	t.statusDone("delete", t.deleteOpLabel(req, true))

	// 删除引用后分支/标签列表和 commit 图都可能变化。
	t.reload(scopeRefs | scopeCommits)
}

// deleteOpLabel 返回删除操作的进行中/完成文案。
func (t *TUI) deleteOpLabel(req deleteRequest, done bool) string {
	var noun string
	switch {
	case req.worktree.Path != "":
		noun = "worktree "
	case req.tag.Name != "":
		noun = "tag "
	case req.branch.Remote:
		noun = "remote branch "
	case req.branch.Name != "":
		noun = "branch "
	}
	if done {
		return "deleted " + noun + req.name()
	}
	return "deleting " + noun + req.name()
}

// MARK: rename

// executeRename 通过引用目标取分支或标签并强制执行，保证每次重命名都真正执行 git 命令。
func (t *TUI) executeRename(target refTarget, newName string) {
	switch {
	case target.branch != nil:
		t.tasks.rename.Execute(renameRequest{repo: t.Repo, branch: *target.branch, newName: newName})
	case target.tag != nil:
		t.tasks.rename.Execute(renameRequest{repo: t.Repo, tag: *target.tag, newName: newName})
	}
}

func (t *TUI) showRenameRunning(req renameRequest) {
	t.statusStart("rename", t.renameOpLabel(req, false))
}

func (t *TUI) showRename(req renameRequest, ref string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		prefix := "rename branch failed: "
		if req.tag.Name != "" {
			prefix = "rename tag failed: "
		}
		t.statusDone("rename", prefix+message)
		return
	}

	// 本地分支若参与提交过滤，将过滤状态迁移到新分支名，避免刷新时被 prune 清掉。
	if req.branch.Name != "" {
		if mode, ok := t.RefSelection[req.branch.Name]; ok {
			delete(t.RefSelection, req.branch.Name)
			t.RefSelection[ref] = mode
		}
	}

	t.statusDone("rename", t.renameOpLabel(req, true))

	// refs 刷新后选中重命名后的引用；commit 列表里的引用装饰和 HEAD 标记也随之更新。
	t.pendingRef = pendingValue(ref)
	t.reload(scopeRefs | scopeCommits)
}

// renameOpLabel 返回重命名操作的进行中/完成文案。
func (t *TUI) renameOpLabel(req renameRequest, done bool) string {
	noun := "branch "
	if req.tag.Name != "" {
		noun = "tag "
	}
	if done {
		return "renamed " + noun + req.name() + " to " + req.newName
	}
	return "renaming " + noun + req.name() + " to " + req.newName
}

// MARK: stash

// executeStash 通过 Execute 强制执行，保证每次 stash 都真正执行 git 命令。
func (t *TUI) executeStash(subject string, includeUntracked bool, files int) {
	t.tasks.stash.Execute(stashRequest{repo: t.Repo, subject: subject, includeUntracked: includeUntracked, files: files})
}

func (t *TUI) showStashRunning(_ stashRequest) {
	t.statusStart("stash", "stashing local changes")
}

func (t *TUI) showStash(req stashRequest, name string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("stash", "stash failed: "+message)
		return
	}

	// 没有本地改动时 git 不会生成新的 stash，只刷新列表即可。
	if name == "" {
		t.statusDone("stash", "no local changes to stash")
		t.reload(scopeLocal)
		return
	}
	message := "stashed local changes as " + name
	if req.files > 0 {
		message = fmt.Sprintf("stashed %d files as %s", req.files, name)
	}
	t.statusDone("stash", message)
	t.reload(scopeRefs | scopeLocal)
}

// MARK: apply

// executeApply 通过 Execute 强制执行，保证每次应用 stash 都真正执行 git 命令。
func (t *TUI) executeApply(stash core.Stash) {
	t.tasks.apply.Execute(applyRequest{repo: t.Repo, stash: stash})
}

func (t *TUI) showApplyRunning(req applyRequest) {
	t.statusStart("apply", "applying "+req.name())
}

func (t *TUI) showApply(req applyRequest, _ string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("apply", "apply failed: "+message)
	} else {
		t.statusDone("apply", "applied "+req.name())
	}

	// stash apply 只改动工作区，stash 本身仍在；切到 Local Changes 查看结果或冲突。
	if t.activeTab != tabChange {
		t.switchTab(tabChange)
	} else {
		t.reload(scopeRefs | scopeLocal)
	}
	t.app.SetFocus(t.changeList)
}

// MARK: sync op

// executeSync 通过 Execute 强制执行，保证每次按键都真正执行 git 命令。
// track 仅对 push 生效，表示同时把远端分支设为 upstream。
func (t *TUI) executeSync(op syncOp, track bool) {
	t.tasks.sync.Execute(syncOpRequest{repo: t.Repo, op: op, track: track})
}

// executeFastForward 把指定本地分支快进到它的 upstream。
func (t *TUI) executeFastForward(branch core.Branch) {
	t.tasks.sync.Execute(syncOpRequest{repo: t.Repo, op: opFastForward, branch: branch})
}

func (t *TUI) showSyncRunning(req syncOpRequest) {
	t.statusStart("sync", t.syncOpLabel(req, false))
	ref := t.HeadBranch
	if req.op == opFastForward {
		ref = req.branch.Name
	}
	t.startSyncSpinner(ref)
}

func (t *TUI) showSync(req syncOpRequest, _ string, err error) {
	t.stopSyncSpinner()

	message := t.syncOpLabel(req, true)
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message = strings.Join(strings.Fields(err.Error()), " ")
		switch req.op {
		case opFastForward:
			message = "fast-forward failed: " + req.branch.Name + ": " + message
		case opPull:
			message = "pull failed: " + message
		case opPush, opPushForce:
			message = "push failed: " + message
		default:
			message = "fetch failed: " + message
		}
	}
	t.statusDone("sync", message)

	// pull / 当前分支 fast-forward 成功后 HEAD 前进：refs 刷新后把 commit 列表定位到新的 HEAD。
	if err == nil && (req.op == opPull || (req.op == opFastForward && req.branch.Name == t.HeadBranch)) {
		t.pendingCommit = pendingHead()
	}

	// pull 失败也可能留下冲突或已更新的 refs，统一按当前 tab 刷新。
	t.refreshTab(t.activeTab)

	// rebase / amend 后历史分叉，push 会因非快进而被拒；提示改用 force push。
	if req.op == opPush && errors.Is(err, core.ErrNonFastForward) {
		t.promptForcePush(req.track)
	}

	// 纯本地分支没有 upstream，push 会被拒；提示推送并设置 upstream。
	if req.op == opPush && !req.track && errors.Is(err, core.ErrNoUpstream) {
		t.promptSetUpstream()
	}
}

// syncOpLabel 返回同步操作的进行中/完成文案。
func (t *TUI) syncOpLabel(req syncOpRequest, done bool) string {
	switch req.op {
	case opFastForward:
		if done {
			return "fast-forwarded " + req.branch.Name
		}
		return "fast-forwarding " + req.branch.Name
	case opPull:
		if done {
			return "pulled " + t.HeadRef
		}
		return "pulling " + t.HeadRef
	case opPush, opPushForce:
		if done {
			return "pushed " + t.HeadRef
		}
		return "pushing " + t.HeadRef
	default:
		if done {
			return "fetched"
		}
		return "fetching"
	}
}

// promptForcePush 在 push 因非快进被拒后弹窗确认，确认后用 force push 重推当前分支。
// track 表示这次 push 同时要设置 upstream，force push 需要沿用，否则会再次因没有 upstream 被拒。
func (t *TUI) promptForcePush(track bool) {
	// 已有弹窗时只保留 statusBar 的错误信息，避免叠出多个弹窗。
	if t.root == nil || t.popupVisible() {
		return
	}

	message := fmt.Sprintf("The remote branch has commits that are not in your local branch.\n\nForce push %s to its upstream?\n\n",
		tview.Escape(t.HeadRef))

	message += colorDanger.markup("This rewrites remote history and cannot be undone.")

	const page = "force-push"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Force Push"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeSync(opPushForce, track)
			}
		})

	t.setupPrompt(page, prompt)
}

// promptSetUpstream 在 push 因分支没有 upstream 被拒后弹窗确认，
// 确认后推送当前分支并把远端分支设为它的 upstream。
func (t *TUI) promptSetUpstream() {
	// 已有弹窗时只保留 statusBar 的错误信息，避免叠出多个弹窗。
	if t.root == nil || t.popupVisible() {
		return
	}

	message := fmt.Sprintf("Branch %s has no upstream branch.\n\nPush it to the remote and set the upstream?",
		tview.Escape(t.HeadRef))

	const page = "set-upstream"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Push"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeSync(opPush, true)
			}
		})

	t.setupPrompt(page, prompt)
}

// MARK: worktree lock

// executeWorktreeLock 通过 Execute 强制执行锁定/解锁，保证每次操作都真正执行 git 命令。
func (t *TUI) executeWorktreeLock(worktree core.Worktree, locked bool) {
	t.tasks.worktreeLock.Execute(worktreeLockRequest{repo: t.Repo, worktree: worktree, locked: locked})
}

func (t *TUI) showWorktreeLockRunning(req worktreeLockRequest) {
	t.statusStart("worktree", t.worktreeLockLabel(req, false))
}

func (t *TUI) showWorktreeLock(req worktreeLockRequest, _ string, err error) {
	if err != nil {
		// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("worktree", "worktree lock failed: "+message)
		return
	}
	t.statusDone("worktree", t.worktreeLockLabel(req, true))

	// 先更新模型并重建面板，避免 refs 刷新回来之前再次 toggle 用旧状态判断方向。
	for i := range t.Worktrees {
		if t.Worktrees[i].Path == req.worktree.Path {
			t.Worktrees[i].Locked = req.locked
			break
		}
	}
	t.refreshWorktrees("")

	// 再用 git 的真实数据覆盖，确保状态最终一致。
	t.reload(scopeRefs)
}

// worktreeLockLabel 返回锁定/解锁操作的进行中/完成文案。
func (t *TUI) worktreeLockLabel(req worktreeLockRequest, done bool) string {
	verb, past := "locking", "locked"
	if !req.locked {
		verb, past = "unlocking", "unlocked"
	}
	if done {
		return past + " worktree " + req.name()
	}
	return verb + " worktree " + req.name()
}

// MARK: worktree switch

// executeWorktreeSwitch 预加载 path 对应的新 worktree；完成前保留旧界面，成功后再一次性替换。
// deleteWorktree.Path 非空时在后台先删除该 worktree，删除和切换一起上屏。
func (t *TUI) executeWorktreeSwitch(path string, deleteWorktree core.Worktree) {
	repo := core.Repo{Path: path, Name: filepath.Base(path), User: t.User}
	// 取消旧 worktree 的在途请求并清掉对应状态，避免它们继续回写旧界面。
	t.tasks.reset()
	t.statusBusy = make(map[string]string)
	t.statusMsg = ""
	t.tasks.worktreeSwitch.Execute(worktreeSwitchRequest{repo: repo, deleteWorktree: deleteWorktree})
}

func (t *TUI) showWorktreeSwitchRunning(req worktreeSwitchRequest) {
	t.switching = true
	message := "switching to " + req.repo.Name
	if req.deleteWorktree.Path != "" {
		message += " and deleting " + filepath.Base(req.deleteWorktree.Path)
	}
	t.statusStart("worktree", message)
}

// showWorktreeSwitch 在新 worktree 数据就绪后一次性切换 State 和界面。
func (t *TUI) showWorktreeSwitch(req worktreeSwitchRequest, res worktreeSwitchResult, err error) {
	t.switching = false
	if err != nil {
		message := strings.Join(strings.Fields(err.Error()), " ")
		t.statusDone("worktree", "cannot switch to "+req.repo.Name+": "+message)
		// executeWorktreeSwitch 取消了旧 worktree 的在途请求，重新加载当前 worktree。
		t.refreshTab(t.activeTab)
		return
	}

	t.stopSyncSpinner()
	t.stopMarquee()

	// WithWorktree 返回新 State，清空旧 worktree 的仓库数据。
	t.State = t.State.WithWorktree(req.repo.Path)
	// 分支过滤按分支名记录，属于旧 worktree 的会话设置，切换后必须清掉。
	t.RefSelection = nil
	t.setCompare(nil)
	t.pendingRef = pendingNone()
	t.pendingCommit = pendingNone()
	t.refFolderExpanded = nil
	t.changeFolderExpanded = nil

	t.Refs = res.refs

	if t.mainTabs != nil {
		t.mainTabs.SetTitle(" " + tview.Escape(t.Name))
	}
	t.setRefFilter("")
	t.refreshRefs(t.HeadRef)
	t.refreshWorktrees(t.Path)
	t.refreshHeadLabel()
	t.renderInProgressActions()

	// 先清掉旧 worktree 的提交/文件列表，再选中新 HEAD，避免旧路径或旧 hash 留在界面上。
	t.setCommits(nil)
	if res.commitsErr == nil {
		t.pendingCommit = pendingValue(res.refs.HeadHash)
		t.applyCommits(res.commits)
	}

	// 本地变更一起应用，两个 tab 都不会残留旧 worktree 的路径。
	if res.changesErr != nil {
		t.applyChangesError(res.changesErr)
	} else {
		t.applyChanges(res.changes, core.FileChange{}, "")
	}

	t.commitSubject.SetText("", false)
	t.commitDescription.SetText("", false)
	t.amendCheck.SetChecked(false)

	t.statusBusy = make(map[string]string)
	t.statusMsg = ""
	message := "switched to " + t.Name
	if res.commitsErr != nil {
		message += "; commits: " + strings.Join(strings.Fields(res.commitsErr.Error()), " ")
	}
	switch {
	case errors.Is(res.deleteErr, core.ErrWorktreeDirty):
		message += "; worktree " + filepath.Base(req.deleteWorktree.Path) + " has local changes"
	case res.deleteErr != nil:
		message += "; delete worktree failed: " + strings.Join(strings.Fields(res.deleteErr.Error()), " ")
	case req.deleteWorktree.Path != "":
		message += "; deleted worktree " + filepath.Base(req.deleteWorktree.Path)
	}
	t.statusDone("worktree", message)

	if t.notify != nil {
		t.notify.setRepo(t.Repo)
	}

	// 删除因本地改动没有执行时，切换已经完成，继续在主工作区上确认强制删除。
	if errors.Is(res.deleteErr, core.ErrWorktreeDirty) {
		t.promptForceDeleteWorktree(req.deleteWorktree)
	}
}

// promptForceDeleteWorktree 在 worktree 有本地改动时弹窗确认强制删除。
func (t *TUI) promptForceDeleteWorktree(worktree core.Worktree) {
	// 已有弹窗时只保留 statusBar 的提示，避免叠出多个弹窗。
	if t.root == nil || t.popupVisible() {
		return
	}

	message := fmt.Sprintf("Worktree %s contains modified or untracked files.\n\n%s",
		tview.Escape(worktree.Path), colorDanger.markup("Force deleting it will lose those changes."))

	const page = "force-delete-worktree"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Force Delete"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex != 1 {
				return
			}
			t.executeDeleteWorktree(worktree, true)
		})

	t.setupPrompt(page, prompt)
}
