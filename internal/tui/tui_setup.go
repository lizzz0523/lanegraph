package tui

import (
	"path/filepath"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func (t *TUI) setupUI() tview.Primitive {
	// 整屏使用固定的深色阶，不依赖终端默认背景色。
	tview.Styles.PrimitiveBackgroundColor = colorPanel.cell
	tview.Styles.ContrastBackgroundColor = colorElement.cell
	tview.Styles.MoreContrastBackgroundColor = colorPopup.cell
	tview.Styles.BorderColor = colorSubtle.cell
	tview.Styles.TitleColor = colorMuted.cell
	tview.Styles.GraphicsColor = colorSubtle.cell
	tview.Styles.PrimaryTextColor = colorText.cell
	tview.Styles.SecondaryTextColor = colorMuted.cell
	tview.Styles.TertiaryTextColor = colorSubtle.cell
	tview.Styles.InverseTextColor = colorOnAccent.cell
	tview.Styles.ContrastSecondaryTextColor = colorMuted.cell

	// 应用没有双击语义；tview 默认按 500ms 判定双击，
	// 快速点击两个不同的 commit 时第二次点击会被当成双击吞掉。
	tview.DoubleClickInterval = 0

	defaultStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorPanel.cell)

	// 选中态用柔和灰蓝底代替默认反色；前景色与未选中行一致。
	selectedStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorSelection.cell)

	// 对比基准行用柔和深蓝底，和当前选中行区分。
	highlightStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorHighlight.cell)

	// 按钮与输入框常态用控件色块，激活/聚焦时用强调色底配深色字保证对比度。
	elementStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorElement.cell)

	// 激活 tab 用克制的浅一级色块配强调色文字；获得焦点时再填满强调色。
	activeStyle := tcell.StyleDefault.
		Foreground(colorAccent.cell).
		Background(colorElement.cell).
		Bold(true)

	accentStyle := tcell.StyleDefault.
		Foreground(colorOnAccent.cell).
		Background(colorAccent.cell).
		Bold(true)

	// 危险操作用柔和红字，配画布底色。
	dangerStyle := tcell.StyleDefault.
		Foreground(colorDanger.cell).
		Background(colorCanvas.cell)

	dangerFocusStyle := tcell.StyleDefault.
		Foreground(colorOnAccent.cell).
		Background(colorDanger.cell).
		Bold(true)

	headerStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorTransparent.cell).
		Bold(true)

	headerSelectedStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorTransparent.cell).
		Bold(true)

	commitList := newListView(selectedStyle, highlightStyle)

	// R 把当前分支 reset 到选中的 commit；
	// r 把当前分支 rebase 到选中的 commit；
	// i 执行 interactive rebase；
	// w 改写选中的 commit 的提交信息；
	// m 把选中的 commit merge 到当前分支；
	// v 生成一条撤销选中 commit 的新提交；
	// c 把选中的 commit cherry-pick 到当前分支；
	// b / t 从选中的 commit 创建分支 / 标签；
	// M 切换是否只显示当前用户的提交；U 按用户名过滤或清除自定义用户过滤。
	commitList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch keyFromEvent(event) {
		case keymap.escape:
			t.clearFilterByUser()
			return nil
		case keymap.commitJumpParent:
			t.jumpToParent()
			return nil
		case keymap.commitJumpChild:
			t.jumpToChild()
			return nil
		case keymap.commitOnlyMine:
			t.toggleOnlyMine()
			return nil
		case keymap.commitFilterUser:
			t.toggleFilterByUser()
			return nil
		}
		commit, ok := t.selectedCommit()
		if !ok {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.reset:
			t.resetCommit(commit)
			return nil
		case keymap.rebase:
			t.rebaseCommit(commit)
			return nil
		case keymap.interactiveRebase:
			t.rebaseCommitInteractive(commit)
			return nil
		case keymap.reword:
			t.rewordCommit(commit)
			return nil
		case keymap.merge:
			t.mergeCommit(commit)
			return nil
		case keymap.revert:
			t.revertCommit(commit)
			return nil
		case keymap.cherryPick:
			t.cherryPickCommit(commit)
			return nil
		case keymap.commitCreateBranch:
			t.createRef(opCreateBranch, &commit)
			return nil
		case keymap.commitCreateTag:
			t.createRef(opCreateTag, &commit)
			return nil
		case keymap.copy:
			t.copyCommit(commit)
			return nil
		}
		return event
	})

	// tasks 尚未就绪，初始化时直接填充列表，不走 setCommits。
	t.Commits = t.displayCommits()
	commitList.SetLines(renderCommitGraph(t.Commits))

	commitList.SetSelectedFunc(func() {
		t.refreshCommit("")
	})

	commitList.SetHighlightFunc(func(row int) {
		t.compareCommit(row)
	})

	commitListPanel := newPanelView().
		SetTitle("All Commits").
		SetPadding(0, 1, 1).
		SetBadgeSpansFunc(t.commitBadge).
		SetContent(commitList)

	commitInfo := tview.NewTextView().
		SetWrap(false).
		SetDynamicColors(true)

	commitInfo.SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
		t.syncCommitInfoWidth(commitInfo)
		return commitInfo.GetInnerRect()
	})

	// 空格弹窗查看完整的 commit 信息。
	commitInfo.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if keyFromEvent(event) == keymap.commitDetail {
			t.openCommit(t.CurrentCommit)
			return nil
		}
		return event
	})

	commitInfoPanel := newPanelView().
		SetContent(commitInfo)

	fileList := newTreeView()
	fileList.SetRoot(buildFileTree(nil, "", selectedStyle))

	// o 用系统默认应用打开选中的文件，h 查看文件历史，y 复制文件或目录路径。
	fileList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		node := fileList.GetCurrentNode()
		if node == nil {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.fileOpen:
			t.openFile(node)
			return nil
		case keymap.fileHistory:
			t.openHistory(node)
			return nil
		case keymap.copy:
			t.copyFilePath(node)
			return nil
		}
		return event
	})

	// 文件预览由 changed 负责，这里只处理目录展开/收起；
	// 鼠标第一次点中目录只移动光标，再次点击已选中的目录才切换。
	fileList.SetSelectedFunc(func(node *tview.TreeNode) {
		if t.tasks.files.Running() || len(node.GetChildren()) == 0 || node != fileList.PreviousNode() {
			return
		}
		setFolderExpanded(node, !node.IsExpanded())
	})

	fileList.SetChangedFunc(func(node *tview.TreeNode) {
		t.selectFile(node)
	})

	fileListPanel := newPanelView().
		SetTitle("Commit Files").
		SetContent(fileList)

	fileDiff := newDiffView()
	fileDiff.SetText(colorMuted.markup("select a file"))

	fileDiff.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch keyFromEvent(event) {
		case keymap.diffWhitespace:
			t.toggleWhitespace()
			return nil
		case keymap.diffSideBySide:
			t.toggleSideBySide()
			return nil
		case keymap.diffContextDown:
			t.changeDiffContext(-1)
			return nil
		case keymap.diffContextUp:
			t.changeDiffContext(1)
			return nil
		case keymap.diffFullContext:
			t.toggleFullContext()
			return nil
		case keymap.diffChangeNext:
			fileDiff.jumpChange(1)
			return nil
		case keymap.diffChangePrev:
			fileDiff.jumpChange(-1)
			return nil
		case keymap.copy:
			t.copyDiff(fileDiff)
			return nil
		}
		return event
	})

	// 在控件绘制前按当前内宽重渲染 diff；此时 Flex 已设置本帧的 rect。
	fileDiff.SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
		t.syncDiffViewWidth(fileDiff)
		return fileDiff.GetInnerRect()
	})

	fileDiffPanel := newPanelView().
		SetTitle("File Diff").
		SetBadgeFunc(t.diffBadge).
		SetContent(fileDiff)

	commitDetail := tview.NewFlex().
		AddItem(fileListPanel, 40, 1, false).
		AddItem(nil, 1, 0, false).
		AddItem(fileDiffPanel, 0, 1, false)

	commitPanel := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(commitListPanel, 0, 3, true).
		AddItem(nil, 1, 0, false).
		AddItem(commitInfoPanel, 4, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(commitDetail, 0, 5, false)

	changeList := newTreeView()
	changeList.SetRoot(buildLocalTree(nil, nil, selectedStyle, headerStyle))

	// 空格 stage/unstage 当前文件或目录内的全部变更，d 丢弃文件改动，o 打开文件，h 查看文件历史，
	// y 复制文件或目录路径；目录的展开/收起用 Enter。
	changeList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		node := changeList.GetCurrentNode()
		if node == nil {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.changeStage:
			t.toggleLocalChange(node)
			return nil
		case keymap.changeDiscard:
			t.discardLocalChange(node)
			return nil
		case keymap.fileOpen:
			t.openFile(node)
			return nil
		case keymap.fileHistory:
			t.openHistory(node)
			return nil
		case keymap.copy:
			t.copyChangePath(node)
			return nil
		}
		return event
	})

	// 文件预览由 changed 负责，这里只处理目录展开/收起；
	// 鼠标第一次点中目录只移动光标，再次点击已选中的目录才切换。
	changeList.SetSelectedFunc(func(node *tview.TreeNode) {
		if t.tasks.localFiles.Running() || len(node.GetChildren()) == 0 || node != changeList.PreviousNode() {
			return
		}
		t.toggleLocalFolder(node)
	})

	changeList.SetChangedFunc(func(node *tview.TreeNode) {
		t.selectLocalFile(node)
	})

	changeListPanel := newPanelView().
		SetTitle("Local Changes").
		SetContent(changeList)

	changeDiff := newDiffView()
	changeDiff.SetText(colorMuted.markup("select a file"))

	changeDiff.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch keyFromEvent(event) {
		case keymap.diffWhitespace:
			t.toggleWhitespace()
			return nil
		case keymap.diffSideBySide:
			t.toggleSideBySide()
			return nil
		case keymap.diffContextDown:
			t.changeDiffContext(-1)
			return nil
		case keymap.diffContextUp:
			t.changeDiffContext(1)
			return nil
		case keymap.diffFullContext:
			t.toggleFullContext()
			return nil
		case keymap.diffChangeNext:
			changeDiff.jumpChange(1)
			return nil
		case keymap.diffChangePrev:
			changeDiff.jumpChange(-1)
			return nil
		case keymap.diffStage:
			t.toggleLocalLines()
			return nil
		case keymap.diffDiscard:
			t.discardLocalLines()
			return nil
		case keymap.copy:
			t.copyDiff(changeDiff)
			return nil
		}
		return event
	})

	// 在控件绘制前按当前内宽重渲染 diff；此时 Flex 已设置本帧的 rect。
	changeDiff.SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
		t.syncDiffViewWidth(changeDiff)
		return changeDiff.GetInnerRect()
	})

	changeDiffPanel := newPanelView().
		SetTitle("File Diff").
		SetBadgeFunc(t.diffBadge).
		SetContent(changeDiff)

	newInputArea := func(placeholder string) (*textArea, *panelView) {
		area := newTextArea()
		area.SetPlaceholder(placeholder).
			SetPlaceholderStyle(elementStyle.Foreground(colorMuted.cell)).
			SetTextStyle(elementStyle).
			SetSelectedStyle(selectedStyle)
		area.SetBackgroundColor(colorElement.cell)
		panel := newPanelView().
			SetBackgroundColor(colorElement.cell).
			SetFocusBackgroundColor(colorElementFocus.cell).
			SetContent(area)
		return area, panel
	}

	commitSubject, commitSubjectPanel := newInputArea("Commit Subject")
	commitDescription, commitDescriptionPanel := newInputArea("Description")

	commitButton := tview.NewButton("Commit").
		SetStyle(elementStyle).
		SetActivatedStyle(accentStyle).
		SetSelectedFunc(func() { t.commitChanges() })

	amendCheck := tview.NewCheckbox().
		SetUncheckedStyle(elementStyle).
		SetCheckedStyle(elementStyle).
		SetActivatedStyle(selectedStyle)
	amendCheck.SetBackgroundColor(colorCanvas.cell)

	amendLabel := tview.NewTextView().
		SetText("Amend")
	amendLabel.SetBackgroundColor(colorCanvas.cell)

	amendLabel.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if !amendLabel.InRect(event.Position()) {
			return action, event
		}
		if action == tview.MouseLeftDown {
			t.toggleAmend()
			return tview.MouseMove, event
		}
		return action, event
	})

	headLabel := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignLeft)
	headLabel.SetBackgroundColor(colorCanvas.cell)

	commitAction := tview.NewFlex().
		AddItem(nil, 1, 0, false).
		AddItem(headLabel, 0, 1, false).
		AddItem(nil, 1, 0, false).
		AddItem(amendCheck, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(amendLabel, 5, 0, false).
		AddItem(nil, 2, 0, false).
		AddItem(commitButton, 16, 0, false).
		AddItem(nil, 1, 0, false)

	changeInfoPanel := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(changeDiffPanel, 0, 1, false).
		AddItem(nil, 1, 0, false).
		AddItem(commitSubjectPanel, 3, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(commitDescriptionPanel, 5, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(commitAction, 1, 0, false).
		AddItem(nil, 1, 0, false)

	changePanel := tview.NewFlex().
		AddItem(changeListPanel, 40, 1, true).
		AddItem(nil, 1, 0, false).
		AddItem(changeInfoPanel, 0, 1, false)

	refFilter, refFilterPanel := newInputArea("Filter")

	refFilter.SetChangedFunc(func() {
		text := refFilter.GetText()
		// 程序化同步（setRefFilter）时文本已经写入状态，不在这里重复重建。
		if text == t.refFilterText {
			return
		}
		t.refFilterText = text
		t.refreshRefs(t.currentRef())
	})

	refList := newTreeView()
	refList.SetMarqueeFunc(func(node *tview.TreeNode) (marqueeLabel, bool) {
		switch ref := node.GetReference().(type) {
		case core.Branch:
			prefix := branchPrefix(ref, t.RefSelection[ref.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame())
			return marqueeLabel{prefix: prefix, text: refLabel(ref.LocalName()), bold: isBranchHead(ref, t.HeadBranch)}, true
		case core.Tag:
			return marqueeLabel{text: refLabel(ref.Name)}, true
		case core.Stash:
			return marqueeLabel{text: ref.Subject}, true
		}
		return marqueeLabel{}, false
	})

	// 空格 checkout 分支或标签、应用 stash，d 删除引用，e 重命名本地分支或标签，o/O 过滤提交，目录切换展开状态；
	// R/r/i/m/v/c 复用 commit list 的重置、rebase、交互式 rebase、合并、revert 和 cherry-pick。
	// TreeView 默认把空格当选中，必须在这里先截获。
	refList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if keyFromEvent(event) == keymap.escape {
			t.clearRefSelection()
			return nil
		}
		node := refList.GetCurrentNode()
		if node == nil {
			return event
		}
		if _, isFolder := node.GetReference().(folder); isFolder {
			if keyFromEvent(event) == keymap.refPrimary {
				t.toggleRefFolder(node)
				return nil
			}
			return event
		}
		target, ok := refTargetFromNode(node)
		if !ok {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.refPrimary:
			if target.stash != nil {
				t.applyStash(target)
			} else {
				t.checkoutRef(target)
			}
			return nil
		case keymap.refFastForward:
			t.fastForwardBranch(target)
			return nil
		case keymap.refDelete:
			t.deleteRef(target)
			return nil
		case keymap.refRename:
			t.renameRef(target)
			return nil
		case keymap.refInclude:
			t.toggleRefInclude(target)
			return nil
		case keymap.refExclude:
			t.toggleRefExclude(target)
			return nil
		case keymap.refWorktree:
			t.createWorktreeFromBranch(target)
			return nil
		case keymap.copy:
			t.copyRef(target)
			return nil
		}
		commit, ok := t.refCommit(target)
		// stash 不参与 commit 操作，避免按键被下面的 commit 分发吞掉。
		if !ok || commit.IsStash() {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.reset:
			t.resetCommit(commit)
			return nil
		case keymap.rebase:
			t.rebaseCommit(commit)
			return nil
		case keymap.interactiveRebase:
			t.rebaseCommitInteractive(commit)
			return nil
		case keymap.merge:
			t.mergeCommit(commit)
			return nil
		case keymap.revert:
			t.revertCommit(commit)
			return nil
		case keymap.cherryPick:
			t.cherryPickCommit(commit)
			return nil
		}
		return event
	})

	// 回车或鼠标点击目录时切换展开状态，点击引用时跳转到对应 commit。
	refList.SetSelectedFunc(func(node *tview.TreeNode) {
		if _, isFolder := node.GetReference().(folder); isFolder {
			t.toggleRefFolder(node)
			return
		}
		// commits 刷新后行号会变化，每次跳转都按当前列表查询。
		if row := t.commitRow(refHash(node)); row >= 0 {
			t.commitList.SetCurrentItem(row)
		}
	})

	refListPanel := newPanelView().
		SetContent(refList)

	worktreeGap := tview.NewBox().
		SetBackgroundColor(colorCanvas.cell)

	// worktree 面板：主工作区是父节点，linked worktree 缩进挂在下面。
	worktreeList := newTreeView()
	worktreeList.SetMarqueeFunc(func(node *tview.TreeNode) (marqueeLabel, bool) {
		if worktree, ok := node.GetReference().(core.Worktree); ok {
			return marqueeLabel{prefix: worktreePrefix(worktree), text: filepath.Base(worktree.Path), bold: worktree.Current}, true
		}
		return marqueeLabel{}, false
	})

	// 空格把仓库上下文切到选中的 worktree；d 删除非主工作区；l 切换锁定状态。
	worktreeList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		node := worktreeList.GetCurrentNode()
		if node == nil {
			return event
		}
		worktree, ok := worktreeFromNode(node)
		if !ok {
			return event
		}
		switch keyFromEvent(event) {
		case keymap.worktreeSwitch:
			t.switchWorktree(worktree)
			return nil
		case keymap.worktreeDelete:
			t.deleteWorktree(worktree)
			return nil
		case keymap.worktreeLock:
			t.toggleWorktreeLock(worktree)
			return nil
		case keymap.copy:
			t.copyWorktree(worktree)
			return nil
		}
		return event
	})

	worktreePanel := newPanelView().
		SetContent(worktreeList)

	changeTab := tview.NewButton("Local Changes")
	commitTab := tview.NewButton("All Commits")

	// 按钮获得焦点时按 Enter 切换 tab；再次按下当前 tab 会刷新数据。
	changeTab.SetSelectedFunc(func() { t.switchTab(tabChange) })
	commitTab.SetSelectedFunc(func() { t.switchTab(tabCommit) })

	// 左键按下也要吞掉，否则 Button 会自己 setFocus，抢走列表焦点。
	bindTab := func(button *tview.Button, tag string) {
		button.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
			switch action {
			case tview.MouseLeftDown, tview.MouseLeftClick:
				if !button.InRect(event.Position()) {
					return action, event
				}
				if action == tview.MouseLeftClick {
					t.switchTab(tag)
				}
				return tview.MouseConsumed, nil
			}
			return action, event
		})
	}

	bindTab(changeTab, tabChange)
	bindTab(commitTab, tabCommit)

	tabList := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(commitTab, 1, 0, false).
		AddItem(changeTab, 1, 0, false)

	mainTabs := newPanelView().
		// mainTabs 左右 padding 为 0 让 tab 高亮条铺满宽度，标题手动补 1 格左缩进对齐下方内容。
		SetTitle(" "+tview.Escape(t.Name)).
		SetPadding(1, 0, 0).
		SetFocusable(false).
		SetContent(tabList)

	// Pages 会先把整块区域刷成画布底色再画当前页，
	// 既避免残留上一个面板的像素，也让面板间空隙呈现画布底色。
	mainPanels := tview.NewPages().
		AddPage(tabChange, changePanel, true, false).
		AddPage(tabCommit, commitPanel, true, true)
	mainPanels.SetBackgroundColor(colorCanvas.cell)

	sidebar := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(mainTabs, 6, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(worktreePanel, 0, 0, false).
		AddItem(worktreeGap, 0, 0, false).
		AddItem(refFilterPanel, 3, 0, false).
		AddItem(refListPanel, 0, 1, false)

	content := tview.NewFlex().
		AddItem(sidebar, 36, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(mainPanels, 0, 1, true)

	statusBar := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false)

	statusBar.SetBackgroundColor(colorCanvas.cell).
		SetBorderPadding(0, 0, 1, 1)

	// 左键按下也要吞掉，否则 Button 会自己 setFocus，抢走面板焦点。
	bindStatusButton := func(button *tview.Button) {
		button.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
			if !button.InRect(event.Position()) {
				return action, event
			}
			if action == tview.MouseLeftDown {
				return tview.MouseConsumed, nil
			}
			return action, event
		})
	}

	// rebase / merge / revert / cherry-pick 未完成时，在 statusBar 右侧显示 Continue / Abort；
	// 文案和动作由 renderInProgressActions 按当前状态切换，平时宽度为 0，不占用状态栏空间。
	continueButton := tview.NewButton("").
		SetStyle(accentStyle).
		SetActivatedStyle(accentStyle)
	bindStatusButton(continueButton)

	abortButton := tview.NewButton("").
		SetStyle(dangerStyle).
		SetActivatedStyle(dangerFocusStyle)
	bindStatusButton(abortButton)

	// 右侧平时显示命令面板入口，有未完成操作时让位给 Continue/Abort。
	hintText := "Command Palette: ?"
	hintWidth := tview.TaggedStringWidth(hintText) + 2

	keybindHint := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignRight).
		SetText(colorMuted.markup("Command Palette: ") + colorAccent.markup("?"))
	keybindHint.SetBackgroundColor(colorCanvas.cell).
		SetBorderPadding(0, 0, 1, 1)

	statusRow := tview.NewFlex().
		AddItem(statusBar, 0, 1, false).
		AddItem(keybindHint, hintWidth, 0, false).
		AddItem(continueButton, 0, 0, false).
		AddItem(abortButton, 0, 0, false).
		AddItem(nil, 1, 0, false)

	mainPage := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(content, 0, 1, true).
		AddItem(statusRow, 1, 0, false)
	mainPage.Box = tview.NewBox().SetBackgroundColor(colorCanvas.cell)

	// 弹窗的挡板放行了鼠标移动，这里不让它触发下面控件的悬停。
	mainPage.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseMove && t.popupVisible() {
			return action, nil
		}
		return action, event
	})

	root := tview.NewPages().
		AddPage("main", mainPage, true, true)
	root.SetBackgroundColor(colorCanvas.cell)

	t.root = root
	t.sidebar = sidebar
	t.mainTabs = mainTabs
	t.mainPanels = mainPanels
	t.changeTab = changeTab
	t.commitTab = commitTab
	t.worktreePanel = worktreePanel
	t.worktreeList = worktreeList
	t.worktreeGap = worktreeGap
	t.refFilter = refFilter
	t.refList = refList
	t.statusBar = statusBar
	t.statusRow = statusRow
	t.keybindHint = keybindHint
	t.continueButton = continueButton
	t.abortButton = abortButton

	t.commitPanel = commitPanel
	t.commitList = commitList
	t.commitInfo = commitInfo
	t.fileListPanel = fileListPanel
	t.fileList = fileList
	t.fileDiffPanel = fileDiffPanel
	t.fileDiff = fileDiff

	t.changePanel = changePanel
	t.changeListPanel = changeListPanel
	t.changeList = changeList
	t.changeDiffPanel = changeDiffPanel
	t.changeDiff = changeDiff
	t.commitSubject = commitSubject
	t.commitDescription = commitDescription
	t.commitButton = commitButton
	t.amendCheck = amendCheck
	t.headLabel = headLabel

	t.tabStyle = defaultStyle
	t.tabActiveStyle = activeStyle
	t.tabActiveFocusStyle = accentStyle
	t.selectedStyle = selectedStyle
	t.headerStyle = headerStyle
	t.headerSelectedStyle = headerSelectedStyle

	t.activeTab = tabCommit
	t.statusBusy = make(map[string]string)

	return root
}

// setupAnim 在 app 就绪后绑定同步动画。
func (t *TUI) setupAnim() {
	t.syncSpinner.init(t)
}

// setupNotify 在 app 就绪后启动外部变化监听，终端焦点事件由 screen 转给 notify。
func (t *TUI) setupNotify(screen *tuiScreen) {
	notify := &notify{
		app:           t.app,
		repo:          t.Repo,
		refsInterval:  notifyRefsInterval,
		localInterval: notifyLocalInterval,
		focused:       true,
	}
	screen.onFocus = notify.focus
	notify.onEvent = t.refreshIfNeeded
	t.notify = notify
	t.notify.start()
}

// setupImages 绑定终端 screen 和 diff 面板，管理 KGP 图片缓存与协议序列。
func (t *TUI) setupImages(screen *tuiScreen) {
	images := newImageStore()
	screen.setImages(images)
	t.images = images
	if t.fileDiff != nil {
		t.fileDiff.SetImageStore(images)
	}
	if t.changeDiff != nil {
		t.changeDiff.SetImageStore(images)
	}
}

// setupClipboard 绑定终端 screen，后续按键复制时通过它写入系统剪贴板。
func (t *TUI) setupClipboard(screen tcell.Screen) {
	t.clipboard = &clipboard{screen: screen}
}
