package tui

import (
	"errors"
	"fmt"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/rivo/tview"
)

// MARK: event

// refreshCommit 刷新选中 commit 的信息，并异步请求文件列表。
// selected 为要选中的 commit hash；为空或找不到时沿用列表当前项。
func (t *TUI) refreshCommit(selected string) {
	row := t.commitList.CurrentItem()
	if selected != "" {
		if found := t.commitRow(selected); found >= 0 && found != row {
			// SetCurrentItem 会触发 selected 回调，由回调完成本次刷新。
			t.commitList.SetCurrentItem(found)
			return
		}
	}
	if row >= len(t.Commits) {
		return
	}

	commit := t.Commits[row]
	changed := commit.Hash != t.CurrentCommit.Hash
	t.CurrentCommit = commit

	// 当前 commit 变化后回到默认的 first-parent 对比；compare 只对触发时的当前 commit 生效。
	if changed && t.CompareCommit != nil {
		t.setCompare(nil)
	}

	// selected 非空表示显式定位，和原来的 force 一样无条件重绘。
	if selected != "" || changed {
		t.commitInfo.SetText(renderCommitInfo(commit, t.infoWidth))
	}
	t.requestFiles(commit, t.CompareCommit)
}

// compareCommit 由 Ctrl+点击触发：把 row 对应的 commit 设为对比基准。
func (t *TUI) compareCommit(row int) {
	if t.commitList == nil || row < 0 || row >= len(t.Commits) {
		return
	}
	compare := t.Commits[row]

	// 当前 commit 不能和自己比较；再次点击已标记的 commit 视为取消对比。
	if compare.Hash == t.CurrentCommit.Hash ||
		(t.CompareCommit != nil && compare.Hash == t.CompareCommit.Hash) {
		if t.CompareCommit != nil {
			t.applyCompare(nil)
		}
		return
	}

	t.applyCompare(&compare)
}

// jumpToParent 把选中项移动到当前 commit 在当前视图主线上的 parent。
// 按作者过滤后 parent 可能被隐藏，此时沿 graph 的虚线跳到最近的可见祖先。
func (t *TUI) jumpToParent() {
	row := t.commitList.CurrentItem()
	if row < 0 || row >= len(t.Commits) {
		return
	}
	parent := t.Commits[row].LinkedParent()
	if parent == "" {
		return
	}
	if target := t.commitRow(parent); target >= 0 {
		t.commitList.SetCurrentItem(target)
	}
}

// jumpToChild 把选中项移动到列表上方最近的主线 child（当前 commit 是其第一条连线）。
func (t *TUI) jumpToChild() {
	row := t.commitList.CurrentItem()
	if row <= 0 || row >= len(t.Commits) {
		return
	}
	hash := t.Commits[row].Hash
	// topo-order 下 child 都在当前行上方，从近到远查找；只认 first-parent 以和 jumpToParent 对偶。
	// stash 不是提交历史的一部分，跳过 stash 行。
	for i := row - 1; i >= 0; i-- {
		if t.Commits[i].IsStash() {
			continue
		}
		if t.Commits[i].LinkedParent() == hash {
			t.commitList.SetCurrentItem(i)
			return
		}
	}
}

// jumpToCommit 切到 commit tab 并定位到指定 commit；目标尚未加载时等刷新后按 hash 选中。
func (t *TUI) jumpToCommit(commit core.Commit) {
	if commit.Hash == "" {
		return
	}
	t.pendingCommit = pendingValue(commit.Hash)
	if t.activeTab != tabCommit {
		t.switchTab(tabCommit)
	} else if row := t.commitRow(commit.Hash); row >= 0 {
		t.pendingCommit = pendingNone()
		t.commitList.SetCurrentItem(row)
	} else {
		t.reload(scopeCommits)
	}
	t.app.SetFocus(t.commitList)
}

// resetCommit 先弹窗选择 reset 模式，确认后把当前分支重置到选中的 commit。
func (t *TUI) resetCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	message := fmt.Sprintf("Reset %s to %s?\n\n%s\n\n",
		tview.Escape(t.HeadRef), tview.Escape(commit.ShortHash()), tview.Escape(commit.Subject))

	message += colorMuted.markup("Soft") + " keeps index and working tree\n"
	message += colorMuted.markup("Mixed") + " resets index, keeps working tree\n"
	message += colorDanger.markup("Hard") + " discards index and working tree changes"

	const page = "reset"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Soft", "Mixed", "Hard"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			switch buttonIndex {
			case 1:
				t.executeReset(commit, core.ResetSoft)
			case 2:
				t.executeReset(commit, core.ResetMixed)
			case 3:
				t.executeReset(commit, core.ResetHard)
			}
		})

	t.setupPrompt(page, prompt)
}

// rebaseCommit 先弹窗确认，再把当前分支 rebase 到选中的 commit。
func (t *TUI) rebaseCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	message := fmt.Sprintf("Rebase %s onto %s?\n\n%s\n\n",
		tview.Escape(t.HeadRef), tview.Escape(commit.ShortHash()), tview.Escape(commit.Subject))

	message += colorMuted.markup("Local changes will be stashed and restored automatically.")

	const page = "rebase"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Rebase"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeRebase(commit)
			}
		})

	t.setupPrompt(page, prompt)
}

// rebaseCommitInteractive 先弹窗选择每个 commit 的动作，确认后执行 interactive rebase。
func (t *TUI) rebaseCommitInteractive(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.rebaseVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	commits := rebaseCommits(t.AllCommits, t.HeadHash, commit.Hash)
	if len(commits) == 0 {
		t.statusDone("commit", "no commits to rebase")
		return
	}

	state := &rebaseState{
		base:    commit,
		commits: commits,
		actions: make([]core.RebaseAction, len(commits)),
	}
	for i := range state.actions {
		state.actions[i] = core.RebasePick
	}

	message := fmt.Sprintf("Rebase %s onto %s?\n\n%s",
		tview.Escape(t.HeadRef), tview.Escape(commit.ShortHash()), tview.Escape(commit.Subject))

	rebase := newRebaseForm(
		message,
		renderRebaseGraph(commits),
		state.actions,
		t.selectedStyle,
		t.moveRebaseCommit,
		t.cycleRebaseAction,
		t.closeRebaseInteractive,
		t.confirmRebaseInteractive,
	)

	t.rebaseState = state
	t.rebaseForm = rebase
	t.rebaseVisible = true
	t.openPopup("interactive-rebase", rebase.view, rebase.list)
}

// cycleRebaseAction 切换当前选中 commit 的 rebase 动作并刷新列表。
func (t *TUI) cycleRebaseAction(delta int) {
	if !t.rebaseVisible {
		return
	}
	t.rebaseState.cycleAction(t.rebaseForm.list.CurrentItem(), delta)
	t.rebaseForm.SetActions(t.rebaseState.actions)
	t.rebaseForm.ResetHint()
}

// moveRebaseCommit 把当前选中的 commit 上移或下移，并让选中项跟随它。
func (t *TUI) moveRebaseCommit(delta int) {
	if !t.rebaseVisible {
		return
	}
	row := t.rebaseForm.list.CurrentItem()
	target := t.rebaseState.move(row, delta)
	if target == row {
		return
	}
	lines := renderRebaseGraph(t.rebaseState.commits)
	t.rebaseForm.SetCommits(lines, t.rebaseState.actions)
	t.rebaseForm.list.SetCurrentItem(target)
	t.rebaseForm.ResetHint()
}

// closeRebaseInteractive 关闭 interactive rebase 弹窗，把焦点还给 commit 列表。
func (t *TUI) closeRebaseInteractive() {
	if !t.rebaseVisible {
		return
	}
	t.rebaseState = nil
	t.rebaseForm = nil
	t.rebaseVisible = false
	t.closePopup("interactive-rebase")
}

// confirmRebaseInteractive 校验动作后关闭弹窗并执行 interactive rebase。
func (t *TUI) confirmRebaseInteractive() {
	if !t.rebaseVisible {
		return
	}
	state, form := t.rebaseState, t.rebaseForm
	actions, err := state.validateActions()
	if err != nil {
		form.SetErrorHint(err.Error())
		return
	}
	base := state.base
	order := state.order()
	t.closeRebaseInteractive()
	t.executeRebaseInteractive(base, actions, order)
}

// rewordCommit 先弹窗编辑提交信息，确认后改写选中的 commit。
func (t *TUI) rewordCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.popupVisible() || t.tasks.busy() || commit.IsStash() {
		return
	}
	state := &rewordState{commit: commit}

	if message := rewordValidation(t.AllCommits, t.HeadHash, commit); message != "" {
		t.statusDone("commit", message)
		return
	}

	reword := newRewordForm(
		commit,
		t.selectedStyle,
		t.closeReword,
		t.confirmReword,
	)
	t.rewordState = state
	t.rewordForm = reword
	t.rewordVisible = true
	t.openPopup("reword", reword.view, reword.subject)
}

// closeReword 关闭 reword 弹窗，把焦点还给 commit 列表。
func (t *TUI) closeReword() {
	if !t.rewordVisible {
		return
	}
	t.rewordState = nil
	t.rewordForm = nil
	t.rewordVisible = false
	t.closePopup("reword")
}

// confirmReword 读取表单内容，关闭弹窗并改写提交信息。
func (t *TUI) confirmReword() {
	if !t.rewordVisible {
		return
	}
	subject := strings.TrimSpace(t.rewordForm.subject.GetText())
	if subject == "" {
		t.rewordForm.SetErrorHint("commit subject is required")
		return
	}
	description := strings.TrimSpace(t.rewordForm.description.GetText())
	commit := t.rewordState.commit
	t.closeReword()
	t.executeReword(commit, subject, description)
}

// continueRebase 在冲突解决并暂存后继续 rebase。
func (t *TUI) continueRebase() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	t.executeCommitOp(opRebaseContinue)
}

// abortRebase 先弹窗确认，再取消未完成的 rebase。
func (t *TUI) abortRebase() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	const page = "rebase-abort"

	prompt := tview.NewModal().
		SetText("Abort rebase?\n\nAll conflict resolutions will be lost.").
		AddButtons([]string{"Cancel", "Abort"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCommitOp(opRebaseAbort)
			}
		})

	t.setupPrompt(page, prompt)
}

// mergeCommit 先弹窗确认，再把选中的 commit merge 到当前分支。
func (t *TUI) mergeCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	message := fmt.Sprintf("Merge %s into %s?\n\n%s\n\n",
		tview.Escape(commit.ShortHash()), tview.Escape(t.HeadRef), tview.Escape(commit.Subject))

	message += colorMuted.markup("Merge") + " fast-forwards when possible, otherwise creates a merge commit\n"
	message += colorMuted.markup("Squash") + " combines changes into one new commit\n"
	message += colorMuted.markup("No FF") + " always creates a merge commit\n\n"
	message += colorMuted.markup("Local changes will be stashed and restored automatically.")

	const page = "merge"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Merge", "Squash", "No FF"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			switch buttonIndex {
			case 1:
				t.executeMerge(commit, core.MergeFF)
			case 2:
				t.executeMerge(commit, core.MergeSquash)
			case 3:
				t.executeMerge(commit, core.MergeNoFF)
			}
		})

	t.setupPrompt(page, prompt)
}

// continueMerge 在冲突解决并暂存后继续 merge。
func (t *TUI) continueMerge() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	t.executeCommitOp(opMergeContinue)
}

// abortMerge 先弹窗确认，再取消未完成的 merge。
func (t *TUI) abortMerge() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	const page = "merge-abort"

	prompt := tview.NewModal().
		SetText("Abort merge?\n\nAll conflict resolutions will be lost.").
		AddButtons([]string{"Cancel", "Abort"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCommitOp(opMergeAbort)
			}
		})

	t.setupPrompt(page, prompt)
}

// continueSquash 提交待完成的 squash（冲突解决或自动提交失败后）；冲突未解决时 git 会报错。
func (t *TUI) continueSquash() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	t.executeCommitOp(opSquashContinue)
}

// abortSquash 先弹窗确认，再取消待完成的 squash。
func (t *TUI) abortSquash() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	const page = "squash-abort"

	prompt := tview.NewModal().
		SetText("Abort squash?\n\nStaged squash changes and conflict resolutions will be lost.\n\n" + colorMuted.markup("Local changes stashed before the merge will be restored.")).
		AddButtons([]string{"Cancel", "Abort"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCommitOp(opSquashAbort)
			}
		})

	t.setupPrompt(page, prompt)
}

// revertCommit 先弹窗确认，再生成一条撤销选中 commit 的新提交。
func (t *TUI) revertCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	message := fmt.Sprintf("Revert %s on %s?\n\n%s\n\n",
		tview.Escape(commit.ShortHash()), tview.Escape(t.HeadRef), tview.Escape(commit.Subject))

	message += colorMuted.markup("Local changes will be stashed and restored automatically.")

	const page = "revert"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Revert"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeRevert(commit)
			}
		})

	t.setupPrompt(page, prompt)
}

// continueRevert 在冲突解决并暂存后继续 revert。
func (t *TUI) continueRevert() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	t.executeCommitOp(opRevertContinue)
}

// abortRevert 先弹窗确认，再取消未完成的 revert。
func (t *TUI) abortRevert() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	const page = "revert-abort"

	prompt := tview.NewModal().
		SetText("Abort revert?\n\nAll conflict resolutions will be lost.\n\n" + colorMuted.markup("Local changes stashed before the revert will be restored.")).
		AddButtons([]string{"Cancel", "Abort"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCommitOp(opRevertAbort)
			}
		})

	t.setupPrompt(page, prompt)
}

// cherryPickCommit 先弹窗确认，再把选中的 commit cherry-pick 到当前分支。
func (t *TUI) cherryPickCommit(commit core.Commit) {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() || commit.IsStash() {
		return
	}
	message := fmt.Sprintf("Cherry-pick %s onto %s?\n\n%s\n\n",
		tview.Escape(commit.ShortHash()), tview.Escape(t.HeadRef), tview.Escape(commit.Subject))

	message += colorMuted.markup("Local changes will be stashed and restored automatically.")

	const page = "cherry-pick"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Cherry-pick"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCherryPick(commit)
			}
		})

	t.setupPrompt(page, prompt)
}

// continueCherryPick 在冲突解决并暂存后继续 cherry-pick。
func (t *TUI) continueCherryPick() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	t.executeCommitOp(opCherryPickContinue)
}

// abortCherryPick 先弹窗确认，再取消未完成的 cherry-pick。
func (t *TUI) abortCherryPick() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	const page = "cherry-pick-abort"

	prompt := tview.NewModal().
		SetText("Abort cherry-pick?\n\nAll conflict resolutions will be lost.\n\n" + colorMuted.markup("Local changes stashed before the cherry-pick will be restored.")).
		AddButtons([]string{"Cancel", "Abort"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeCommitOp(opCherryPickAbort)
			}
		})

	t.setupPrompt(page, prompt)
}

// toggleAmend 切换 Amend 勾选状态；键盘 Ctrl+A 和点击 Amend 标签共用。
func (t *TUI) toggleAmend() {
	t.amendCheck.SetChecked(!t.amendCheck.IsChecked())
}

// commitChanges 用表单内容提交暂存区改动；Amend 勾选时改写 HEAD。
func (t *TUI) commitChanges() {
	if t.tasks.commit == nil || t.tasks.busy() {
		return
	}
	subject := strings.TrimSpace(t.commitSubject.GetText())
	if subject == "" {
		t.statusDone("commit", "commit subject is required")
		return
	}
	description := strings.TrimSpace(t.commitDescription.GetText())
	t.executeCommit(subject, description, t.amendCheck.IsChecked())
}

// openCommit 弹窗显示指定 commit 的完整信息；j/k、PgUp/PgDn 可滚动。
func (t *TUI) openCommit(commit core.Commit) {
	if t.root == nil || t.popupVisible() {
		return
	}
	if commit.Hash == "" {
		return
	}

	view := newTextView()
	view.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true).
		SetText(renderCommitFull(commit))

	viewPanel := newPanelView().
		SetContent(view)

	// 弹窗铺满 mainPage 所在区域，左右各留 42 列、上下各留 15 行。
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 15, 0, false).
		AddItem(viewPanel, 0, 1, true).
		AddItem(nil, 15, 0, false)

	popup := tview.NewFlex().
		AddItem(nil, 42, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(nil, 42, 0, false)

	t.commitVisible = true
	t.openPopup("commit", popup, view)
}

// closeCommit 关闭 commit 详情弹窗。
func (t *TUI) closeCommit() {
	if !t.commitVisible {
		return
	}
	t.commitVisible = false
	t.closePopup("commit")
}

// MARK: commits

// reloadCommits 重新读取 git log；加载期间保留旧列表，避免切 tab 时闪空。
func (t *TUI) reloadCommits() {
	t.tasks.commits.Execute(commitsRequest{repo: t.Repo})
}

func (t *TUI) showCommitsRunning(_ commitsRequest) {
	t.statusStart("commits", "loading commits")
}

func (t *TUI) showCommits(_ commitsRequest, commits []core.Commit, err error) {
	if err != nil {
		// 保留旧列表，只提示失败原因；下次切 tab 会重试。
		t.statusDone("commits", "commits: "+err.Error())
		return
	}
	t.applyCommits(commits)
	t.statusDone("commits", "")
}

// applyCommits 用 commits 重建提交列表。
func (t *TUI) applyCommits(commits []core.Commit) {
	t.AllCommits = commits
	t.setCommits(t.displayCommits())
}

// toggleOnlyMine 切换提交列表是否只显示当前用户的提交。
// 当前是当前用户过滤时清空，否则切换到当前用户过滤。
func (t *TUI) toggleOnlyMine() {
	if t.FilterByUser != nil && t.FilterByUser.Mine {
		t.FilterByUser = nil
	} else {
		t.FilterByUser = &core.CommitUserFilter{User: t.User, Mine: true}
	}
	t.setCommits(t.displayCommits())
}

// toggleFilterByUser 处理自定义用户过滤：
// 当前是自定义用户过滤时直接清空，否则弹出输入框。
func (t *TUI) toggleFilterByUser() {
	if t.FilterByUser != nil && !t.FilterByUser.Mine {
		t.FilterByUser = nil
		t.setCommits(t.displayCommits())
		return
	}
	t.promptFilterByUser()
}

// promptFilterByUser 弹出与 rename 同布局的表单，确认后按输入的用户名过滤提交。
func (t *TUI) promptFilterByUser() {
	if t.root == nil || t.promptVisible {
		return
	}

	const page = "filter-user"

	prompt := newModalForm(80).
		SetText("Show only commits by user").
		SetLabel("User name ").
		SetButtons([]string{"Cancel", "Confirm"})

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
			t.FilterByUser = &core.CommitUserFilter{User: core.User{Name: name}}
			t.setCommits(t.displayCommits())
		}
	})

	t.promptVisible = true
	t.openPopup(page, prompt, prompt)
}

// clearFilterByUser 清除提交列表的用户过滤（M 或 U）。
func (t *TUI) clearFilterByUser() {
	if t.FilterByUser == nil {
		return
	}
	t.FilterByUser = nil
	t.setCommits(t.displayCommits())
}

// filteredCommits 返回按 RefSelection 和 FilterByUser 过滤后的提交：
// 只看 Include 分支可达的提交，并排除 Exclude 分支可达的提交，再按需只保留匹配用户的提交；
// 都没有设置时返回完整列表。
func (t *TUI) filteredCommits() []core.Commit {
	commits := t.AllCommits
	if len(t.RefSelection) > 0 {
		var included, excluded []string
		for _, branch := range t.Branches {
			switch t.RefSelection[branch.Name] {
			case core.RefSelectInclude:
				included = append(included, branch.Hash)
			case core.RefSelectExclude:
				excluded = append(excluded, branch.Hash)
			}
		}
		// 选中的分支可能已经不存在，此时两边都为空，退回完整列表。
		commits = core.FilterCommits(t.AllCommits, included, excluded)
	}
	if t.FilterByUser != nil {
		commits = core.FilterCommitsByUser(commits, t.FilterByUser.User)
	}
	return commits
}

// displayCommits 返回提交列表实际展示的行：在每条 stash 的基准提交上方插入 stash 行。
// 多个 stash 共享基准提交时按 git stash list 的顺序堆叠；基准提交不在列表里的放最上方兜底。
func (t *TUI) displayCommits() []core.Commit {
	commits := t.filteredCommits()
	if len(t.Stashes) == 0 {
		return commits
	}

	// 有分支或作者过滤时，只保留基准提交仍在结果里的 stash，避免连线悬空。
	visible := make(map[string]bool, len(commits))
	for _, commit := range commits {
		visible[commit.Hash] = true
	}
	filtered := len(t.RefSelection) > 0 || t.FilterByUser != nil

	byBase := make(map[string][]core.Commit, len(t.Stashes))
	var orphan []core.Commit
	for _, stash := range stashCommits(t.Stashes) {
		if len(stash.Parents) == 0 {
			if !filtered {
				orphan = append(orphan, stash)
			}
			continue
		}
		if !visible[stash.Parents[0]] {
			// 过滤时基准提交不可见就不显示；无过滤时基准提交不在历史里则放最上方。
			if !filtered {
				orphan = append(orphan, stash)
			}
			continue
		}
		byBase[stash.Parents[0]] = append(byBase[stash.Parents[0]], stash)
	}

	rows := make([]core.Commit, 0, len(commits)+len(t.Stashes))
	rows = append(rows, orphan...)
	for _, commit := range commits {
		rows = append(rows, byBase[commit.Hash]...)
		rows = append(rows, commit)
	}
	return rows
}

// selectedCommit 返回提交列表当前行对应的 commit；允许 stash 行。
func (t *TUI) selectedCommit() (core.Commit, bool) {
	row := t.commitList.CurrentItem()
	if row < 0 || row >= len(t.Commits) {
		return core.Commit{}, false
	}
	return t.Commits[row], true
}

// setCommits 用 commits 重建提交列表，并按 hash 恢复选中项。
func (t *TUI) setCommits(commits []core.Commit) {
	// 按 hash 恢复选中项：topo-order 下刷新可能重排已有提交，不能依赖行号不变。
	row := t.commitList.CurrentItem()
	previous := ""
	if row < len(t.Commits) {
		previous = t.Commits[row].Hash
	}

	target := previous
	// 显式指定的 commit 优先于按原选中项恢复。
	if t.pendingCommit.kind == pendingKindValue {
		target = t.pendingCommit.value
		t.pendingCommit = pendingNone()
	}

	t.Commits = commits
	t.commitList.SetLines(renderCommitGraph(commits))
	// 刷新后 compare 可能已不存在（rebase/切分支），按 hash 重新确认。
	t.syncCompare()

	if len(commits) == 0 {
		t.CurrentCommit = core.Commit{}
		t.tasks.files.Cancel()
		t.statusCancel("files")
		t.commitInfo.SetText("")
		t.fileListPanel.SetTitle("Commit Files")
		t.fileList.SetRoot(tview.NewTreeNode(""))
		t.clearFileDiff("no commits")
		return
	}

	if found := t.commitRow(target); found >= 0 {
		row = found
	} else if found := t.commitRow(previous); found >= 0 {
		row = found
	} else {
		// 过滤后原选中项可能已不可见，回到最新的提交。
		row = 0
	}
	// SetCurrentItem 会像用户选中一样触发 refreshCommit，这里不再额外请求。
	t.commitList.SetCurrentItem(row)
}

// applyCompare 设置对比基准并重新加载当前 commit 的文件列表。
func (t *TUI) applyCompare(commit *core.Commit) {
	t.setCompare(commit)
	if t.CurrentCommit.Hash != "" {
		t.requestFiles(t.CurrentCommit, t.CompareCommit)
	}
}

// syncCompare 在提交列表重建后按 hash 重新定位 compare；commit 已不存在时清除。
func (t *TUI) syncCompare() {
	if t.CompareCommit == nil {
		return
	}
	if t.commitRow(t.CompareCommit.Hash) < 0 {
		t.setCompare(nil)
		return
	}
	t.setCompare(t.CompareCommit)
}

// setCompare 更新对比基准和列表标记，不发起文件/diff 请求。
func (t *TUI) setCompare(commit *core.Commit) {
	t.CompareCommit = commit

	row := -1
	if commit != nil {
		row = t.commitRow(commit.Hash)
	}
	if t.commitList != nil {
		t.commitList.SetMarkedItem(row)
	}
}

// commitRow 返回 hash 在提交列表中的行号；hash 为空或不存在时返回 -1。
// 刷新 commits 后行号会整体移动，引用跳转必须按当前列表重新查询。
func (t *TUI) commitRow(hash string) int {
	if hash == "" {
		return -1
	}
	for i, commit := range t.Commits {
		if commit.Hash == hash {
			return i
		}
	}
	return -1
}

// commitBadge 返回提交列表标题右侧的 badge，表示当前按用户过滤：
// 当前用户过滤显示 M；自定义用户过滤显示 U 加用户名，用户名段使用静音色。
func (t *TUI) commitBadge() []badgeSpan {
	if t.FilterByUser == nil {
		return nil
	}
	if t.FilterByUser.Mine {
		return plainBadge("M")
	}
	return labelBadge("U", t.FilterByUser.User.Name)
}

// syncCommitInfoWidth 在 commit 信息面板宽度变化时重排文本。
func (t *TUI) syncCommitInfoWidth(view *tview.TextView) {
	_, _, width, _ := view.GetInnerRect()
	if width <= 0 || width == t.infoWidth {
		return
	}
	t.infoWidth = width
	// 宽度变化只需重排文本，不修改选择状态。
	view.SetText(renderCommitInfo(t.CurrentCommit, width))
}

// MARK: commit op

// executeReset 通过 Execute 强制执行，把当前分支重置到 commit。
func (t *TUI) executeReset(commit core.Commit, mode core.ResetMode) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opReset, commit: commit, resetMode: mode})
}

// executeRebase 通过 Execute 强制执行，把当前分支 rebase 到 commit。
func (t *TUI) executeRebase(commit core.Commit) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opRebase, commit: commit})
}

// executeRebaseInteractive 通过 Execute 强制执行 interactive rebase。
func (t *TUI) executeRebaseInteractive(commit core.Commit, actions map[string]core.RebaseAction, order []string) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opRebaseInteractive, commit: commit, rebaseActions: actions, rebaseOrder: order})
}

// executeReword 通过 Execute 强制执行，改写 commit 的提交信息。
func (t *TUI) executeReword(commit core.Commit, subject, description string) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opReword, commit: commit, subject: subject, description: description})
}

// executeMerge 通过 Execute 强制执行，把 commit 合入当前分支。
func (t *TUI) executeMerge(commit core.Commit, mode core.MergeMode) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opMerge, commit: commit, mergeMode: mode})
}

// executeRevert 通过 Execute 强制执行，生成一条撤销 commit 的新提交。
func (t *TUI) executeRevert(commit core.Commit) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opRevert, commit: commit})
}

// executeCherryPick 通过 Execute 强制执行，把 commit cherry-pick 到当前分支。
func (t *TUI) executeCherryPick(commit core.Commit) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: opCherryPick, commit: commit})
}

// executeCommit 通过 Execute 强制执行，用表单内容提交暂存区改动。
func (t *TUI) executeCommit(subject, description string, amend bool) {
	t.tasks.commit.Execute(commitOpRequest{
		repo:        t.Repo,
		op:          opCommit,
		subject:     subject,
		description: description,
		amend:       amend,
	})
}

// executeCommitOp 执行只带操作类型的 continue / abort。
func (t *TUI) executeCommitOp(op commitOp) {
	t.tasks.commit.Execute(commitOpRequest{repo: t.Repo, op: op})
}

func (t *TUI) showCommitOpRunning(req commitOpRequest) {
	t.statusStart("commit", t.commitOpLabel(req, false))
}

func (t *TUI) showCommitOp(req commitOpRequest, _ string, err error) {
	message := t.commitOpLabel(req, true)
	if err != nil {
		var autostashErr *core.AutostashError
		if errors.As(err, &autostashErr) {
			// 操作本身已完成，只是暂存的本地改动没恢复；用完成文案加提醒，避免误报为失败。
			message += "; " + strings.Join(strings.Fields(autostashErr.Error()), " ")
		} else {
			// git 的错误可能是多行，压成一行避免撑坏单行 statusBar。
			message = strings.Join(strings.Fields(err.Error()), " ")
			switch req.op {
			case opReset:
				message = "reset failed: " + message
			case opRebase:
				message = "rebase failed: " + message
			case opRebaseInteractive:
				message = "interactive rebase failed: " + message
			case opReword:
				message = "reword failed: " + message
			case opRebaseContinue:
				message = "rebase continue failed: " + message
			case opRebaseAbort:
				message = "rebase abort failed: " + message
			case opMerge:
				if req.mergeMode == core.MergeSquash {
					message = "squash failed: " + message
				} else {
					message = "merge failed: " + message
				}
			case opMergeContinue:
				message = "merge continue failed: " + message
			case opMergeAbort:
				message = "merge abort failed: " + message
			case opSquashContinue:
				message = "squash continue failed: " + message
			case opSquashAbort:
				message = "squash abort failed: " + message
			case opRevert:
				message = "revert failed: " + message
			case opRevertContinue:
				message = "revert continue failed: " + message
			case opRevertAbort:
				message = "revert abort failed: " + message
			case opCherryPick:
				message = "cherry-pick failed: " + message
			case opCherryPickContinue:
				message = "cherry-pick continue failed: " + message
			case opCherryPickAbort:
				message = "cherry-pick abort failed: " + message
			default:
				message = "commit failed: " + message
			}
		}
	}
	t.statusDone("commit", message)

	// 提交成功后清空表单，方便继续下一次提交。
	if err == nil && req.op == opCommit {
		t.commitSubject.SetText("", false)
		t.commitDescription.SetText("", false)
		t.amendCheck.SetChecked(false)
		if t.activeTab == tabChange {
			t.app.SetFocus(t.changeList)
		}
	}

	// reset/rebase 会移动 HEAD，并可能改变索引和工作区；rebase 冲突时还会留下中间状态。
	t.refreshTab(t.activeTab)
}

// commitOpLabel 返回 commit 操作的进行中/完成文案。
func (t *TUI) commitOpLabel(req commitOpRequest, done bool) string {
	switch req.op {
	case opReset:
		if done {
			return "reset --" + req.resetMode.String() + " " + req.commit.ShortHash()
		}
		return "resetting --" + req.resetMode.String() + " " + req.commit.ShortHash()
	case opRebase:
		if done {
			return "rebased onto " + req.commit.ShortHash()
		}
		return "rebasing onto " + req.commit.ShortHash()
	case opRebaseInteractive:
		if done {
			return "interactively rebased onto " + req.commit.ShortHash()
		}
		return "interactively rebasing onto " + req.commit.ShortHash()
	case opReword:
		if done {
			return "reworded " + req.commit.ShortHash()
		}
		return "rewording " + req.commit.ShortHash()
	case opRebaseContinue:
		if done {
			return "rebase continued"
		}
		return "continuing rebase"
	case opRebaseAbort:
		if done {
			return "rebase aborted"
		}
		return "aborting rebase"
	case opMerge:
		if req.mergeMode == core.MergeSquash {
			if done {
				return "squashed " + req.commit.ShortHash()
			}
			return "squashing " + req.commit.ShortHash()
		}
		if done {
			return "merged " + req.commit.ShortHash() + " (" + req.mergeMode.String() + ")"
		}
		return "merging " + req.commit.ShortHash() + " (" + req.mergeMode.String() + ")"
	case opMergeContinue:
		if done {
			return "merge continued"
		}
		return "continuing merge"
	case opMergeAbort:
		if done {
			return "merge aborted"
		}
		return "aborting merge"
	case opSquashContinue:
		if done {
			return "squash committed"
		}
		return "committing squash"
	case opSquashAbort:
		if done {
			return "squash aborted"
		}
		return "aborting squash"
	case opRevert:
		if done {
			return "reverted " + req.commit.ShortHash()
		}
		return "reverting " + req.commit.ShortHash()
	case opRevertContinue:
		if done {
			return "revert continued"
		}
		return "continuing revert"
	case opRevertAbort:
		if done {
			return "revert aborted"
		}
		return "aborting revert"
	case opCherryPick:
		if done {
			return "cherry-picked " + req.commit.ShortHash()
		}
		return "cherry-picking " + req.commit.ShortHash()
	case opCherryPickContinue:
		if done {
			return "cherry-pick continued"
		}
		return "continuing cherry-pick"
	case opCherryPickAbort:
		if done {
			return "cherry-pick aborted"
		}
		return "aborting cherry-pick"
	default:
		if done {
			if req.amend {
				return "amended commit"
			}
			return "committed changes"
		}
		if req.amend {
			return "amending commit"
		}
		return "committing changes"
	}
}
