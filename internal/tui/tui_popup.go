package tui

import (
	"path/filepath"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: popup

// setupPrompt 给确认弹窗铺上无边框浮层底色，并作为独立页面打开。
// Modal 默认用蓝色 ContrastBackgroundColor 并带边框，Box 和按钮都需要单独覆盖。
func (t *TUI) setupPrompt(name string, prompt *tview.Modal) {
	prompt.SetBackgroundColor(colorPopup.cell)
	prompt.Box.SetBackgroundColor(colorPopup.cell).
		SetBorder(false).
		SetBorderPadding(1, 1, 1, 1)
	prompt.SetTextColor(colorText.cell)
	prompt.SetButtonStyle(tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell))
	prompt.SetButtonActivatedStyle(tcell.StyleDefault.
		Background(colorAccent.cell).
		Foreground(colorOnAccent.cell).
		Bold(true))

	t.promptVisible = true
	t.openPopup(name, prompt, prompt)
}

// openPopup 记录打开前的焦点，并把弹窗页面覆盖到主界面上。
// page 是添加到 Pages 的容器，focus 是实际接收键盘的控件；两者相同时传同一个值。
// marquee 是该弹窗内启用悬停跑马灯与行尾渐隐的列表控件。
// 弹窗下面先垫一层 backdropView：把背后主界面压暗，并吞掉弹窗未消费的鼠标事件，
// 防止 MouseLeftUp / MouseLeftClick 等穿透到下面的列表。
func (t *TUI) openPopup(name string, page, focus tview.Primitive, marquee ...marqueeView) {
	t.stopMarquee()
	if t.returnFocus == nil {
		t.returnFocus = t.app.GetFocus()
	}

	t.popupMarquee = marquee
	t.root.AddPage(name+"-backdrop", newBackdropView(), true, true)
	t.root.AddPage(name, page, true, true)
	t.app.SetFocus(focus)
}

// closePopup 关闭弹窗页面，并把焦点还给打开前的控件。
// 打开时焦点为空时，回到当前 tab 的列表。
func (t *TUI) closePopup(name string) {
	t.stopMarquee()
	t.popupMarquee = nil
	t.root.RemovePage(name)
	t.root.RemovePage(name + "-backdrop")
	if t.returnFocus != nil {
		t.app.SetFocus(t.returnFocus)
		t.returnFocus = nil
		return
	}
	if t.activeTab == tabChange {
		t.app.SetFocus(t.changeList)
	} else {
		t.app.SetFocus(t.commitList)
	}
}

// popupVisible 表示有弹窗正在显示；用于屏蔽底层快捷键和防止弹窗叠加。
func (t *TUI) popupVisible() bool {
	return t.helpVisible || t.promptVisible || t.rebaseVisible || t.rewordVisible || t.historyVisible || t.commitVisible || t.paletteVisible || t.consoleVisible
}

// fixWideOverlaps 让被弹窗压住半个格子的宽字符让位。
// tcell 画宽字符时会连它的第二格一起跳过（tScreen.draw 里 x += width-1），
// 第二格如果被后画的弹窗边框占用，这一格就永远发不到终端，看起来像边框缺了一段。
// tview 画出来的宽字符第二格都是空格，所以第二格不是空格时就是被上层控件覆盖了。
func (t *TUI) fixWideOverlaps(screen tcell.Screen) {
	width, height := screen.Size()
	for y := 0; y < height; y++ {
		for x := 0; x < width-1; x++ {
			_, _, style, cellWidth := screen.GetContent(x, y)
			if cellWidth < 2 {
				continue
			}
			if mainc, _, _, _ := screen.GetContent(x+1, y); mainc != ' ' {
				screen.SetContent(x, y, ' ', nil, style)
			}
		}
	}
}

// MARK: help

// openHelp 弹出快捷键帮助窗口。
func (t *TUI) openHelp() {
	if t.root == nil || t.popupVisible() {
		return
	}

	help := newTextView()
	help.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(false).
		SetText(renderKeyBindings())
	help.SetBackgroundColor(colorPanelFocus.cell)

	hint := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText(colorMuted.markup("j/k or ↑/↓ scroll · esc/q close"))
	hint.SetBackgroundColor(colorPanelFocus.cell)

	// 提示固定在顶部，只有下面的快捷键列表随内容滚动；提示上下各留一行空行。
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(hint, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(help, 0, 1, true)

	bodyPanel := newPanelView().
		SetPadding(1, 3, 3).
		SetBackgroundColor(colorPanelFocus.cell).
		SetContent(body)

	// 左右按比例留白，窄终端下也能保留足够的说明宽度。
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 10, 0, false).
		AddItem(bodyPanel, 0, 1, true).
		AddItem(nil, 10, 0, false)

	popup := tview.NewFlex().
		AddItem(nil, 0, 2, false).
		AddItem(inner, 0, 3, true).
		AddItem(nil, 0, 2, false)

	t.helpVisible = true
	t.openPopup("help", popup, help)
}

// closeHelp 关闭快捷键帮助弹窗。
func (t *TUI) closeHelp() {
	if !t.helpVisible {
		return
	}
	t.helpVisible = false
	t.closePopup("help")
}

// MARK: palette

// openPalette 打开命令面板，展示当前可用状态下的全局命令。
func (t *TUI) openPalette() {
	if t.root == nil || t.popupVisible() || t.switching {
		return
	}

	items := t.paletteCommands()
	view := newPaletteView(items, t.selectedStyle, func(execute func()) {
		t.closePalette()
		if execute != nil {
			execute()
		}
	})

	t.paletteView = view
	t.paletteVisible = true
	t.openPopup("palette", view, view.input)
}

// closePalette 关闭命令面板，把焦点还给打开前的控件。
func (t *TUI) closePalette() {
	if !t.paletteVisible {
		return
	}
	t.paletteVisible = false
	t.paletteView = nil
	t.closePopup("palette")
}

// paletteBack 从任意下级返回上一级；已经在第一级时关闭命令面板。
func (t *TUI) paletteBack() {
	if t.paletteView != nil && t.paletteView.popItems() {
		return
	}
	t.closePalette()
}

// paletteCommands 返回 Global 和 Sidebar 快捷键对应的命令及可用性判断。
func (t *TUI) paletteCommands() []paletteItem {
	canSync := func() bool {
		return t.tasks.sync != nil && !t.tasks.busy()
	}
	canCreate := func() bool {
		return t.tasks.create != nil && !t.tasks.busy()
	}
	canStash := func() bool {
		return t.activeTab == tabChange && t.tasks.stash != nil && t.changeList != nil && !t.tasks.busy() && !t.tasks.localFiles.Running()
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

	return []paletteItem{
		{label: "Show help", shortcut: keyLabel(keymap.help), execute: t.openHelp},
		{label: "Quit", shortcut: keyLabel(keymap.quit), execute: t.quit},
		{label: "Suspend to background", shortcut: "ctrl + z", execute: t.suspend},
		{label: "Pull current branch", shortcut: keyLabel(keymap.globalPull), available: canSync, execute: func() { t.syncBranch(opPull) }},
		{label: "Push current branch", shortcut: keyLabel(keymap.globalPush), available: canSync, execute: func() { t.syncBranch(opPush) }},
		{label: "Fetch remotes", shortcut: keyLabel(keymap.globalFetch), available: canSync, execute: func() { t.syncBranch(opFetch) }},
		{label: "New worktree from HEAD", shortcut: keyLabel(keymap.globalCreateWorktree), available: func() bool { return canCreate() && len(t.Worktrees) > 0 }, execute: func() { t.createWorktree(nil) }},
		{label: "Create branch from HEAD", shortcut: keyLabel(keymap.globalCreateBranch), available: canCreate, execute: func() { t.createRef(opCreateBranch, nil) }},
		{label: "Create tag from HEAD", shortcut: keyLabel(keymap.globalCreateTag), available: canCreate, execute: func() { t.createRef(opCreateTag, nil) }},
		{label: "Stash local changes", shortcut: keyLabel(keymap.globalStash), available: canStash, execute: t.pushStash},
		{label: "Continue unfinished operation", shortcut: keyLabel(keymap.globalContinue), available: canContinue, execute: func() {
			if _, _, continueFunc, _ := t.inProgressActions(); continueFunc != nil {
				continueFunc()
			}
		}},
		{label: "Abort unfinished operation", shortcut: keyLabel(keymap.globalAbort), available: canAbort, execute: func() {
			if _, _, _, abortFunc := t.inProgressActions(); abortFunc != nil {
				abortFunc()
			}
		}},
		{label: "Toggle amend", shortcut: "ctrl + a", available: canAmend, execute: t.toggleAmend},
		{
			label:     "Checkout branch, tag or stash",
			shortcut:  keyLabel(keymap.refPrimary),
			available: canCheckout,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, func(node *tview.TreeNode) {
					if _, ok := node.GetReference().(core.Stash); ok {
						t.applyStash(node)
						return
					}
					t.checkoutRef(node)
				})
			},
		},
		{
			label:     "Delete branch, tag or stash",
			shortcut:  keyLabel(keymap.refDelete),
			available: canDelete,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, t.deleteRef)
			},
		},
		{
			label:     "Rename branch or tag",
			shortcut:  keyLabel(keymap.refRename),
			available: canRename,
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, false, true, t.renameRef)
			},
		},
		{
			label:     "Fast-forward branch",
			shortcut:  keyLabel(keymap.refFastForward),
			available: canSync,
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, true, t.fastForwardBranch)
			},
		},
		{
			label:    "Include branch commits",
			shortcut: keyLabel(keymap.refInclude),
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, false, func(node *tview.TreeNode) {
					t.toggleRefSelection(node, core.RefSelectInclude)
				})
			},
		},
		{
			label:    "Exclude branch commits",
			shortcut: keyLabel(keymap.refExclude),
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, false, func(node *tview.TreeNode) {
					t.toggleRefSelection(node, core.RefSelectExclude)
				})
			},
		},
		{
			label:     "Create worktree from branch",
			shortcut:  keyLabel(keymap.refWorktree),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteRefItems(true, false, false, true, t.createWorktreeFromBranch)
			},
		},
		{
			label:    "Copy ref name",
			shortcut: keyLabel(keymap.copy),
			children: func() []paletteItem {
				return t.paletteRefItems(true, true, true, false, t.copyRef)
			},
		},
		{
			label:     "Switch to worktree",
			shortcut:  keyLabel(keymap.worktreeSwitch),
			available: canSwitchWorktree,
			children: func() []paletteItem {
				return t.paletteWorktreeItems(func(worktree core.Worktree) bool {
					return !worktree.Current
				}, t.switchWorktree)
			},
		},
		{
			label:     "Delete worktree",
			shortcut:  keyLabel(keymap.worktreeDelete),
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
			shortcut:  keyLabel(keymap.worktreeLock),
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
			shortcut: keyLabel(keymap.copy),
			children: func() []paletteItem {
				return t.paletteWorktreeItems(nil, t.copyWorktree)
			},
		},
		{
			label:     "Reset branch to commit",
			shortcut:  keyLabel(keymap.commitReset),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.resetCommit) },
		},
		{
			label:     "Rebase branch onto commit",
			shortcut:  keyLabel(keymap.commitRebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.rebaseCommit) },
		},
		{
			label:     "Interactive rebase from commit",
			shortcut:  keyLabel(keymap.commitInteractiveRebase),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.rebaseCommitInteractive) },
		},
		{
			label:     "Reword commit",
			shortcut:  keyLabel(keymap.commitReword),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.rewordCommit) },
		},
		{
			label:     "Merge commit into branch",
			shortcut:  keyLabel(keymap.commitMerge),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.mergeCommit) },
		},
		{
			label:     "Revert commit",
			shortcut:  keyLabel(keymap.commitRevert),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.revertCommit) },
		},
		{
			label:     "Cherry-pick commit",
			shortcut:  keyLabel(keymap.commitCherryPick),
			available: canCommit,
			children:  func() []paletteItem { return t.paletteCommitItems(t.cherryPickCommit) },
		},
		{
			label:     "Create branch from commit",
			shortcut:  keyLabel(keymap.commitBranch),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteCommitItems(func(commit core.Commit) {
					t.createRef(opCreateBranch, &commit)
				})
			},
		},
		{
			label:     "Create tag from commit",
			shortcut:  keyLabel(keymap.commitTag),
			available: canCreate,
			children: func() []paletteItem {
				return t.paletteCommitItems(func(commit core.Commit) {
					t.createRef(opCreateTag, &commit)
				})
			},
		},
		{
			label:    "Show only my commits",
			shortcut: keyLabel(keymap.commitOnlyMine),
			execute:  t.toggleOnlyMine,
		},
		{
			label:    "Copy commit",
			shortcut: keyLabel(keymap.copy),
			children: func() []paletteItem { return t.paletteCommitItems(t.copyCommit) },
		},
	}
}

// paletteRefItems 按类型收集 sidebar 引用作为下一级条目；localOnly 只保留本地分支。
func (t *TUI) paletteRefItems(branches, tags, stashes, localOnly bool, run func(*tview.TreeNode)) []paletteItem {
	style := func(label string) string {
		prefix, value, _ := strings.Cut(label, ": ")
		return colorMuted.markup(tview.Escape(prefix+":")) + " " +
			colorText.markup(tview.Escape(value))
	}
	items := make([]paletteItem, 0, len(t.Branches)+len(t.Tags)+len(t.Stashes))
	add := func(prefix, value string, reference any) {
		node := tview.NewTreeNode("").SetReference(reference)
		items = append(items, paletteItem{
			label:      prefix + ": " + value,
			labelStyle: style,
			execute:    func() { run(node) },
		})
	}
	if branches {
		for _, branch := range t.Branches {
			if localOnly && branch.Remote {
				continue
			}
			add("Branch", branch.Name, branch)
		}
	}
	if tags {
		for _, tag := range t.Tags {
			add("Tag", tag.Name, tag)
		}
	}
	if stashes {
		for _, stash := range t.Stashes {
			add("Stash", stash.Subject, stash)
		}
	}
	return items
}

// paletteWorktreeItems 按 keep 过滤收集 worktree 作为下一级条目；keep 为 nil 时保留全部。
func (t *TUI) paletteWorktreeItems(keep func(core.Worktree) bool, run func(*tview.TreeNode)) []paletteItem {
	style := func(label string) string {
		prefix, name, _ := strings.Cut(label, ": ")
		return colorMuted.markup(tview.Escape(prefix+":")) + " " +
			colorText.markup(tview.Escape(name))
	}
	items := make([]paletteItem, 0, len(t.Worktrees))
	for _, worktree := range t.Worktrees {
		if keep != nil && !keep(worktree) {
			continue
		}
		node := tview.NewTreeNode("").SetReference(worktree)
		items = append(items, paletteItem{
			label:      "Worktree: " + filepath.Base(worktree.Path),
			labelStyle: style,
			execute:    func() { run(node) },
		})
	}
	return items
}

// paletteCommitItems 将当前提交列表中的非 stash 提交包装为下一级条目。
func (t *TUI) paletteCommitItems(run func(core.Commit)) []paletteItem {
	style := func(label string) string {
		prefix, rest, _ := strings.Cut(label, ": ")
		hash, subject, _ := strings.Cut(rest, " ")
		text := colorMuted.markup(tview.Escape(prefix+":")) + " " +
			colorHash.markup(tview.Escape(hash))
		if subject != "" {
			text += " " + colorText.markup(tview.Escape(subject))
		}
		return text
	}

	items := make([]paletteItem, 0, len(t.Commits))
	for _, commit := range t.Commits {
		if commit.IsStash() {
			continue
		}
		commit := commit
		hash := commit.ShortHash()
		items = append(items, paletteItem{
			label:      "Commit: " + hash + " " + commit.Subject,
			labelStyle: style,
			execute:    func() { run(commit) },
		})
	}
	return items
}

// MARK: console

// openConsole 打开 Debug 控制台，展示最近记录的状态信息。
func (t *TUI) openConsole() {
	if !t.Debug || t.root == nil || t.popupVisible() {
		return
	}

	view := newConsoleView(t.DebugLog, t.Repaint)

	t.consoleView = view
	t.consoleVisible = true
	t.openPopup("console", view.view, view.text)
}

// closeConsole 关闭 Debug 控制台。
func (t *TUI) closeConsole() {
	if !t.consoleVisible {
		return
	}
	t.consoleVisible = false
	t.consoleView = nil
	t.closePopup("console")
}
