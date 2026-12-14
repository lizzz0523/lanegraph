package tui

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: tab

// 主面板 tab，同时用作 Pages 的页名。
const (
	tabChange = "change"
	tabCommit = "commit"
)

// MARK: pending

// pendingKind 表示某个面板下一次刷新后要恢复的选中项类型。
type pendingKind uint8

const (
	pendingKindNone pendingKind = iota
	pendingKindHead
	pendingKindValue
)

// pending 是某个面板下一次刷新后要恢复的选中项：不指定、HEAD 或具体值。
// value 在 pendingKindValue 时是引用名或 commit hash。
type pending struct {
	kind  pendingKind
	value string
}

// pendingNone 返回“没有待恢复的选中项”的意图。
func pendingNone() pending {
	return pending{kind: pendingKindNone}
}

// pendingHead 返回“下一次刷新后选中 HEAD”的意图。
func pendingHead() pending {
	return pending{kind: pendingKindHead}
}

// pendingValue 返回“下一次刷新后选中具体值”的意图。
func pendingValue(value string) pending {
	return pending{kind: pendingKindValue, value: value}
}

// MARK: TUI

type TUI struct {
	*core.State

	// Session 是 TUI 与后续 GUI 共用的展示偏好和调试信息。
	*core.Session

	app *tview.Application

	// root 包住整个界面，弹窗作为独立页面叠在 main 上，从而覆盖全屏。
	root          *tview.Pages
	sidebar       *tview.Flex
	mainTabs      *panelView
	mainPanels    *tview.Pages
	changeTab     *tview.Button
	commitTab     *tview.Button
	worktreePanel *panelView
	worktreeList  *treeView
	worktreeGap   *tview.Box
	refFilter     *textArea
	refList       *treeView
	statusBar     *tview.TextView
	statusRow     *tview.Flex
	// keybindHint 是状态栏右侧的 “Keybindings: ?” 提示，和 Continue/Abort 互斥显示。
	keybindHint *tview.TextView
	// continueButton / abortButton 按当前未完成的操作（rebase / merge / squash / revert / cherry-pick）显示对应文案和动作；
	// 没有未完成操作时宽度为 0。
	continueButton *tview.Button
	abortButton    *tview.Button

	commitPanel   *tview.Flex
	commitList    *listView
	commitInfo    *tview.TextView
	fileListPanel *panelView
	fileList      *treeView
	fileDiffPanel *panelView
	fileDiff      *diffView

	changePanel       *tview.Flex
	changeListPanel   *panelView
	changeList        *treeView
	changeDiffPanel   *panelView
	changeDiff        *diffView
	commitSubject     *textArea
	commitDescription *textArea
	commitButton      *tview.Button
	amendCheck        *tview.Checkbox
	headLabel         *tview.TextView // 提交栏左侧显示的 仓库路径:HEAD

	rebaseForm  *rebaseForm     // interactive rebase 弹窗
	rewordForm  *rewordForm     // 单条 commit reword 弹窗
	historyView *historyView    // 文件历史弹窗
	paletteView *paletteView    // 命令面板弹窗
	consoleView *consoleView    // Debug 控制台弹窗
	returnFocus tview.Primitive // 打开弹窗前聚焦的控件，关闭弹窗后恢复

	tabStyle            tcell.Style
	tabActiveStyle      tcell.Style
	tabActiveFocusStyle tcell.Style
	selectedStyle       tcell.Style
	headerStyle         tcell.Style
	headerSelectedStyle tcell.Style

	activeTab            string            // 当前显示的主面板 tab
	infoWidth            int               // 当前 commit 信息渲染使用的面板内宽
	diffWidth            int               // 主面板 diff 的内宽缓存，用于检测宽度变化
	pendingRef           pending           // 下次 refs 刷新后要恢复的引用选中项
	pendingCommit        pending           // 下次 commits 刷新后要恢复的提交选中项
	refFilterText        string            // 引用过滤条件的真实状态；refFilter 控件只负责输入和展示
	refFolderExpanded    map[string]bool   // 用户手动展开过的引用树目录，按目录 key 记录
	changeFolderExpanded map[string]bool   // 用户手动展开过的本地变更目录，按分组名和完整路径记录
	hoverMarquee         *hoverMarquee     // 当前的跑马灯状态；nil 表示没有
	hover                *hover            // 鼠标停稳后待启动的跑马灯；nil 表示没有
	popupMarquee         []marqueeView     // 当前弹窗注册的跑马灯控件；无弹窗或弹窗未注册时为空
	syncSpinner          syncSpinner       // 分支同步动画状态；未播放时 frame 返回空串
	syncRef              string            // 当前播放同步动画的分支名
	statusMsg            string            // 最近一次操作结果，进行中项清空后保留
	statusBusy           map[string]string // statusBar 当前展示的进行中项，key 为槽位

	rebaseState    *rebaseState  // interactive rebase 的业务状态
	rewordState    *rewordState  // 单条 commit reword 的业务状态
	historyState   *historyState // 文件历史弹窗的业务状态
	helpVisible    bool          // 快捷键帮助弹窗是否正在显示
	promptVisible  bool          // 确认弹窗是否正在显示
	rebaseVisible  bool          // interactive rebase 弹窗是否正在显示
	rewordVisible  bool          // 单条 commit reword 弹窗是否正在显示
	commitVisible  bool          // commit 详情弹窗是否正在显示
	historyVisible bool          // 文件历史弹窗是否正在显示
	paletteVisible bool          // 命令面板是否正在显示
	consoleVisible bool          // Debug 控制台是否正在显示

	// switching 表示正在预加载新 worktree；期间旧界面保持不变，输入暂时屏蔽。
	switching bool

	quitting   bool   // 退出流程已启动，忽略重复退出
	quitReason string // quitReason 是自动退出的原因；非空时在终端恢复后输出。

	tasks     tasks
	notify    *notify
	clipboard *clipboard
}

func New(state *core.State, session *core.Session) *TUI {
	return &TUI{State: state, Session: session}
}

func (t *TUI) Run() error {
	app := tview.NewApplication()

	base, err := tcell.NewScreen()
	if err != nil {
		return err
	}
	screen := &tuiScreen{Screen: base, app: app}
	screen.onRequest = t.RecordRepaintRequest
	screen.onFrame = t.RecordRepaintFrame

	// SetScreen 必须在 EnableMouse 之前：预先设置的 screen 不会在 Run 中再开启鼠标。
	app.SetScreen(screen).
		SetBeforeDrawFunc(screen.beforeDraw).
		SetRoot(t.setupUI(), true).
		EnableMouse(true)
	defer screen.resetBackground()

	// 鼠标移动只用来驱动悬停跑马灯，其它鼠标事件原样放行。
	// 滚轮滚动时指针不动，不会产生 MouseMove，需要在这里主动取消跑马灯；
	// 滚动本身会触发一次绘制，所以不用 ForceDraw。
	app.SetMouseCapture(func(event *tcell.EventMouse, action tview.MouseAction) (*tcell.EventMouse, tview.MouseAction) {
		// 切换 worktree 期间屏蔽点击和滚轮；鼠标移动只用于悬停，放行。
		if t.switching && action != tview.MouseMove {
			return nil, tview.MouseConsumed
		}
		x, y := event.Position()
		switch action {
		case tview.MouseMove:
			t.trackHover(x, y)
		case tview.MouseScrollUp, tview.MouseScrollDown:
			if t.inMarqueeArea(x, y) {
				t.stopMarquee()
			}
		}
		return event, action
	})

	app.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		// 切换 worktree 期间旧界面还在，新 worktree 数据尚未就绪；先屏蔽输入，Ctrl+C 仍可退出。
		if t.switching {
			if event.Key() == tcell.KeyCtrlC {
				t.quit()
			}
			return nil
		}

		// 弹窗显示时，Esc/q 只关闭弹窗；Ctrl+C 仍然随时可退出。
		// Tab/Backtab 在弹窗内部循环焦点。
		if t.helpVisible {
			switch event.Key() {
			case tcell.KeyEscape:
				t.closeHelp()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose || event.Rune() == keymap.help {
					t.closeHelp()
					return nil
				}
			case tcell.KeyTab, tcell.KeyBacktab:
				return nil
			}
		}

		if t.rebaseVisible {
			switch event.Key() {
			case tcell.KeyEscape:
				t.closeRebaseInteractive()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose {
					t.closeRebaseInteractive()
					return nil
				}
			case tcell.KeyTab:
				app.SetFocus(t.nextFocus(1))
				return nil
			case tcell.KeyBacktab:
				app.SetFocus(t.nextFocus(-1))
				return nil
			}
		}

		if t.rewordVisible {
			editing := t.rewordForm.subject.HasFocus() || t.rewordForm.description.HasFocus()
			switch event.Key() {
			case tcell.KeyEscape:
				t.closeReword()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose && !editing {
					t.closeReword()
					return nil
				}
			case tcell.KeyTab:
				app.SetFocus(t.nextFocus(1))
				return nil
			case tcell.KeyBacktab:
				app.SetFocus(t.nextFocus(-1))
				return nil
			}
		}

		if t.commitVisible {
			switch event.Key() {
			case tcell.KeyEscape:
				t.closeCommit()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose || event.Rune() == keymap.commitDetail {
					t.closeCommit()
					return nil
				}
			case tcell.KeyTab, tcell.KeyBacktab:
				return nil
			}
		}

		if t.historyVisible {
			switch event.Key() {
			case tcell.KeyEscape:
				t.closeHistory()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose {
					t.closeHistory()
					return nil
				}
			case tcell.KeyTab:
				app.SetFocus(t.nextFocus(1))
				return nil
			case tcell.KeyBacktab:
				app.SetFocus(t.nextFocus(-1))
				return nil
			}
		}

		// 命令面板中 q 是过滤输入，只处理 Esc 关闭和焦点循环。
		if t.paletteVisible {
			switch event.Key() {
			case tcell.KeyEscape:
				t.closePalette()
				return nil
			case tcell.KeyTab:
				app.SetFocus(t.nextFocus(1))
				return nil
			case tcell.KeyBacktab:
				app.SetFocus(t.nextFocus(-1))
				return nil
			}
		}

		if t.consoleVisible {
			switch event.Key() {
			case tcell.KeyEscape, tcell.KeyF12:
				t.closeConsole()
				return nil
			case tcell.KeyRune:
				if event.Rune() == keymap.dialogClose {
					t.closeConsole()
					return nil
				}
			case tcell.KeyTab, tcell.KeyBacktab:
				return nil
			}
		}

		filtering := t.refFilter != nil && t.refFilter.HasFocus()
		committing := (t.commitSubject != nil && t.commitSubject.HasFocus()) || (t.commitDescription != nil && t.commitDescription.HasFocus())
		paletteTyping := t.paletteVisible && t.paletteView != nil && t.paletteView.input.HasFocus()
		// filter、commit 和命令面板输入框里要能正常输入字母；Ctrl+C 仍然随时可退出。
		typing := filtering || committing || paletteTyping
		switch {
		case event.Key() == tcell.KeyCtrlC || (event.Key() == tcell.KeyRune && event.Rune() == keymap.quit && !typing && !t.popupVisible()):
			t.quit()
			return nil
		// Ctrl+Z 像 vim 一样退到后台；输入框里留给文本撤销。
		case event.Key() == tcell.KeyCtrlZ && !typing:
			t.suspend()
			return nil
		// Ctrl+A 在 Local Changes 标签页切换 Amend；a 留给 diff 的完整文件视图。
		case event.Key() == tcell.KeyCtrlA && !typing && !t.popupVisible() && t.activeTab == tabChange:
			t.toggleAmend()
			return nil
		case event.Key() == tcell.KeyCtrlP && !t.popupVisible():
			t.openPalette()
			return nil
		case event.Key() == tcell.KeyF12 && t.Debug && !t.popupVisible():
			t.openConsole()
			return nil
		case event.Key() == tcell.KeyEscape && filtering:
			t.setRefFilter("")
			t.refreshRefs(t.currentRef())
			app.SetFocus(t.refList)
			return nil
		// commit 输入框里 Esc 回到 local changes 列表。
		case event.Key() == tcell.KeyEscape && committing:
			app.SetFocus(t.changeList)
			return nil
		case event.Key() == tcell.KeyTab && !t.promptVisible:
			app.SetFocus(t.nextFocus(1))
			return nil
		case event.Key() == tcell.KeyBacktab && !t.promptVisible:
			app.SetFocus(t.nextFocus(-1))
			return nil
		// p / P / f 全局触发当前分支的 pull / push / fetch；
		// B / T 全局从当前 HEAD 创建并检出分支 / 创建标签；输入框输入时不拦截。
		case event.Key() == tcell.KeyRune && !typing && !t.popupVisible():
			switch event.Rune() {
			case keymap.help:
				t.openHelp()
				return nil
			case keymap.globalPull:
				t.syncBranch(opPull)
				return nil
			case keymap.globalPush:
				t.syncBranch(opPush)
				return nil
			case keymap.globalFetch:
				t.syncBranch(opFetch)
				return nil
			case keymap.globalCreateWorktree:
				t.createWorktree(nil)
				return nil
			case keymap.globalCreateBranch:
				t.createRef(opCreateBranch, nil)
				return nil
			case keymap.globalCreateTag:
				t.createRef(opCreateTag, nil)
				return nil
			case keymap.globalStash:
				if t.activeTab == tabChange {
					t.pushStash()
					return nil
				}
			case keymap.globalContinue:
				if _, _, continueFunc, _ := t.inProgressActions(); continueFunc != nil {
					continueFunc()
				}
				return nil
			case keymap.globalAbort:
				if _, _, _, abortFunc := t.inProgressActions(); abortFunc != nil {
					abortFunc()
				}
				return nil
			}
		}
		return event
	})

	app.SetAfterDrawFunc(func(screen tcell.Screen) {
		// 只有弹窗会压住宽字符，没有弹窗时省掉整屏扫描；最后给当前活跃列表画右边缘渐隐。
		if t.popupVisible() {
			t.fixWideOverlaps(screen)
		}
		t.drawMarqueeFading(screen)
	})

	t.app = app

	t.setupAnim()
	t.setupTasks()
	defer t.tasks.close()
	t.setupNotify(screen)
	defer t.notify.stop()
	t.setupClipboard(screen)

	t.refreshTabStyles()
	t.refreshRefs(t.HeadRef)
	t.refreshCommit(t.HeadHash)
	t.refreshWorktrees("")
	t.refreshHeadLabel()

	err = app.Run()
	if t.quitReason != "" {
		// tview 已恢复终端，自动退出的原因在这里补上，避免看起来像闪退。
		fmt.Fprintln(os.Stderr, "lanegraph: "+t.quitReason)
	}
	return err
}

// MARK: event

// quit 先停止 Task，再等后台 goroutine 退出，最后停止事件循环。
// 不能在事件循环里同步等待，否则 Post 无法被消费。
func (t *TUI) quit() {
	if t.quitting {
		return
	}
	t.quitting = true

	// 先停掉动画，避免 ticker 在 app.Stop 之后继续投递更新。
	t.stopSyncSpinner()
	t.stopMarquee()

	// Close 是非阻塞的，先阻止新的请求并取消在途 Run。
	t.tasks.close()

	go func() {
		t.tasks.wait()
		t.app.Stop()
	}()
}

// quitForReason 记录自动退出的原因后调用 quit，原因会在终端恢复后输出。
// 退出只保留第一个原因：已经进入退出流程时不再覆盖 quitReason。
func (t *TUI) quitForReason(reason string) {
	if !t.quitting {
		t.quitReason = reason
	}
	t.quit()
}

// suspend 让 tview 暂时释放终端，再把自己停到后台。
// 先恢复终端再发 SIGTSTP，shell 才能正常显示提示符；fg 回来后
// Application.Suspend 会重新进入终端界面并触发整屏重绘。
func (t *TUI) suspend() {
	t.app.Suspend(suspendProcess)
}

// nextFocus 在当前 tab 的循环顺序里前进 step（±1）。
func (t *TUI) nextFocus(step int) tview.Primitive {
	chain := t.focusChain()
	for i, p := range chain {
		if p.HasFocus() {
			return chain[(i+step+len(chain))%len(chain)]
		}
	}
	// 焦点不在链上（例如刚点到面板空白处）时的兜底。
	if step < 0 {
		return chain[len(chain)-1]
	}
	return chain[0]
}

// focusChain 返回当前 Tab/Backtab 的循环顺序；弹窗显示时只在弹窗内部切换。
func (t *TUI) focusChain() []tview.Primitive {
	if t.rebaseVisible {
		return t.rebaseForm.focusables()
	}
	if t.rewordVisible {
		return t.rewordForm.focusables()
	}
	if t.historyVisible {
		return t.historyView.focusables()
	}
	if t.paletteVisible {
		return t.paletteView.focusables()
	}
	if t.consoleVisible {
		return t.consoleView.focusables()
	}

	chain := []tview.Primitive{t.commitTab, t.changeTab}
	if t.worktreeList != nil && t.worktreeVisible() {
		chain = append(chain, t.worktreeList)
	}
	chain = append(chain, t.refFilter, t.refList)

	if t.activeTab == tabCommit {
		chain = append(chain, t.commitList, t.commitInfo, t.fileList, t.fileDiff)
	} else {
		chain = append(chain, t.changeList, t.changeDiff, t.commitSubject, t.commitDescription, t.amendCheck, t.commitButton)
	}
	// 有未完成操作时，状态栏的 Continue/Abort 接在焦点链末尾；平时按钮宽度为 0，不进入焦点链。
	if _, _, continueFunc, _ := t.inProgressActions(); continueFunc != nil {
		chain = append(chain, t.continueButton, t.abortButton)
	}
	return chain
}

// refreshIfNeeded 在仓库可能被外部修改时刷新当前 tab；
// notifyLocal 只刷新 change tab 的本地变更，对应 lazygit 的 files 定时刷新。
// 跳过时不更新基准指纹，变化会在下一轮轮询重新发现。
func (t *TUI) refreshIfNeeded(ev notifyEvent) {
	// 写操作结束后本来就会刷新。
	if t.tasks.busy() {
		return
	}
	// 目录被外部删除后所有 git 命令都会失败，直接退出；文件监听、兜底轮询和
	// 终端重新聚焦都会走到这里，统一在入口检查。
	if t.RepoGone() {
		t.quitForReason("repository directory no longer exists: " + t.Path)
		return
	}
	if ev.kind == notifyLocal {
		if t.activeTab == tabChange {
			t.reload(scopeLocal)
		}
		return
	}
	if ev.kind == notifyRefs {
		if t.Snapshot == "" || ev.snapshot == t.Snapshot {
			return
		}
		// refs 加载超过一个轮询间隔时，避免被反复取消重来。
		if t.tasks.refs.Running() {
			return
		}
	}
	t.refreshTab(t.activeTab)
}

// scope 是一次重新加载覆盖的数据范围，可以组合。
type scope uint8

const (
	scopeRefs scope = 1 << iota
	scopeCommits
	scopeLocal
)

// tabScopes 是每个主面板依赖的数据范围：仓库级 refs 之外，各自加载自己的列表。
var tabScopes = map[string]scope{
	tabChange: scopeRefs | scopeLocal,
	tabCommit: scopeRefs | scopeCommits,
}

// reload 按范围重新加载数据。
func (t *TUI) reload(scopes scope) {
	if scopes&scopeRefs != 0 {
		t.reloadRefs()
	}
	if scopes&scopeCommits != 0 {
		t.reloadCommits()
	}
	if scopes&scopeLocal != 0 {
		t.reloadLocal()
	}
}

func (t *TUI) switchTab(tag string) {
	if tag == t.activeTab {
		// 再点一次当前 tab 也刷新，方便在外部 git 操作后重新读取数据。
		t.refreshTab(tag)
		return
	}

	// 记下焦点是否在即将隐藏的那一页里；
	// SwitchToPage 之后子控件的 hasFocus 标记不会清掉，事后判断不可靠。
	var hiddenFocused bool
	if tag == tabChange {
		hiddenFocused = t.commitPanel.HasFocus()
	} else {
		hiddenFocused = t.changePanel.HasFocus()
	}

	t.activeTab = tag
	t.mainPanels.SwitchToPage(tag)
	t.refreshTabStyles()
	t.refreshTab(tag)

	// 焦点原本在内容区时，切页后交给新页的列表，避免焦点留在被隐藏的页面上；
	// 焦点在左侧引用列表时 hiddenFocused 为 false，保持不动。
	if hiddenFocused {
		if tag == tabChange {
			t.app.SetFocus(t.changeList)
		} else {
			t.app.SetFocus(t.commitList)
		}
	}
}

// refreshTab 刷新仓库级 refs 和指定 tab 的数据。
func (t *TUI) refreshTab(tag string) {
	scopes, ok := tabScopes[tag]
	if !ok {
		// 未知 tab 按提交页处理，与旧行为保持一致。
		scopes = scopeRefs | scopeCommits
	}
	t.reload(scopes)
}

func (t *TUI) refreshTabStyles() {
	t.setTabStyle(t.changeTab, t.activeTab == tabChange)
	t.setTabStyle(t.commitTab, t.activeTab == tabCommit)
}

func (t *TUI) setTabStyle(button *tview.Button, active bool) {
	if active {
		// 激活 tab 常态用克制的控件底色 + 强调色文字，聚焦时再填满强调色。
		button.SetStyle(t.tabActiveStyle).SetActivatedStyle(t.tabActiveFocusStyle)
		return
	}
	// 未激活 tab 获得焦点时用选中底色，和列表的选中态一致。
	button.SetStyle(t.tabStyle).SetActivatedStyle(t.selectedStyle)
}

// MARK: copy

// copyWorktree 复制选中 worktree 的完整路径。
func (t *TUI) copyWorktree(node *tview.TreeNode) {
	if node == nil {
		return
	}
	worktree, ok := node.GetReference().(core.Worktree)
	if !ok || !t.clipboard.copy(worktree.Path) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied "+worktree.Path)
}

// copyRef 复制选中引用的完整名字。
func (t *TUI) copyRef(node *tview.TreeNode) {
	if node == nil {
		return
	}
	name := refName(node)
	if !t.clipboard.copy(name) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied "+name)
}

// copyCommit 复制选中 commit 的短 hash 和提交信息。
func (t *TUI) copyCommit() {
	row := t.commitList.CurrentItem()
	if row < 0 || row >= len(t.Commits) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	commit := t.Commits[row]
	if !t.clipboard.copy(commit.ShortHash() + " " + commit.Subject) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied "+commit.ShortHash())
}

// copyFilePath 复制 commit 文件列表中选中的文件或目录路径。
func (t *TUI) copyFilePath(node *tview.TreeNode) {
	if t.fileList == nil || node == nil {
		return
	}
	var path string
	switch ref := node.GetReference().(type) {
	case core.FileChange:
		path = ref.Path
	case folder:
		path = folderPath(t.fileList.GetPath(node))
	}
	if !t.clipboard.copy(path) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied "+path)
}

// copyChangePath 复制本地变更列表中选中的文件或目录路径。
func (t *TUI) copyChangePath(node *tview.TreeNode) {
	if t.changeList == nil || node == nil {
		return
	}
	var path string
	switch ref := node.GetReference().(type) {
	case core.FileChange:
		path = ref.Path
	case folder:
		path = folderPath(t.changeList.GetPath(node))
	}
	if !t.clipboard.copy(path) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied "+path)
}

// copyDiff 复制 diff 面板中鼠标选中的连续行，整理成新旧两个版本。
func (t *TUI) copyDiff(view *diffView) {
	if view == nil {
		return
	}
	text := view.SelectedText()
	if text == "" {
		t.statusDone("copy", "no lines selected")
		return
	}
	if !t.clipboard.copy(text) {
		t.statusDone("copy", "nothing to copy")
		return
	}
	t.statusDone("copy", "copied diff")
}

// MARK: status

// statusStart 标记一个槽位正在执行；同一槽位重复调用只更新文案。
func (t *TUI) statusStart(slot, message string) {
	if t.statusBar == nil {
		return
	}
	if t.statusBusy == nil {
		t.statusBusy = make(map[string]string)
	}
	t.statusBusy[slot] = message
	t.recordStatus(slot, message)
	t.renderStatus()
}

// statusDone 结束槽位的进行中状态；message 非空时同时更新最近完成信息。
func (t *TUI) statusDone(slot, message string) {
	if t.statusBar == nil {
		return
	}
	delete(t.statusBusy, slot)
	if message != "" {
		t.statusMsg = message
		t.recordStatus(slot, message)
	} else if slot != "" {
		t.recordStatus(slot, "done")
	}
	t.renderStatus()
}

// statusCancel 清除被取消任务的进行中状态；确实在跑时才记录取消信息。
func (t *TUI) statusCancel(slot string) {
	if t.statusBar == nil {
		return
	}
	if _, ok := t.statusBusy[slot]; !ok {
		return
	}
	delete(t.statusBusy, slot)
	t.recordStatus(slot, "cancelled")
	t.renderStatus()
}

// recordStatus 写入 Debug 状态日志。
func (t *TUI) recordStatus(slot, message string) {
	if message == "" {
		return
	}
	message = tview.Escape(message)
	if slot != "" {
		message = colorAccent.markup(tview.Escape("["+slot+"]")) + " " + message
	}
	t.AppendDebugLog(message)
}

func (t *TUI) renderStatus() {
	if len(t.statusBusy) == 0 {
		if t.statusMsg == "" {
			t.statusBar.SetText("")
			return
		}
		t.statusBar.SetText(colorMuted.markup(tview.Escape(t.statusMsg)))
		return
	}

	messages := make([]string, 0, len(t.statusBusy))
	for _, message := range t.statusBusy {
		messages = append(messages, tview.Escape(message))
	}
	sort.Strings(messages)
	t.statusBar.SetText(colorMuted.markup(strings.Join(messages, ", ") + "…"))
}

// inProgressActions 返回当前未完成操作的 Continue / Abort 文案和动作。
// 这些操作不会同时进行；同时处于未完成状态时按 rebase、merge、squash、revert、cherry-pick 的顺序优先。
func (t *TUI) inProgressActions() (continueLabel, abortLabel string, continueFunc, abortFunc func()) {
	switch {
	case t.Rebasing:
		return "Continue rebase", "Abort rebase", t.continueRebase, t.abortRebase
	case t.Merging:
		return "Continue merge", "Abort merge", t.continueMerge, t.abortMerge
	case t.Squashing:
		return "Continue squash", "Abort squash", t.continueSquash, t.abortSquash
	case t.Reverting:
		return "Continue revert", "Abort revert", t.continueRevert, t.abortRevert
	case t.CherryPicking:
		return "Continue cherry-pick", "Abort cherry-pick", t.continueCherryPick, t.abortCherryPick
	}
	return "", "", nil, nil
}

// renderInProgressActions 按 rebase / merge / squash / revert / cherry-pick 状态切换 statusBar 右侧 Continue / Abort 的文案和动作。
func (t *TUI) renderInProgressActions() {
	if t.statusRow == nil || t.keybindHint == nil || t.continueButton == nil || t.abortButton == nil {
		return
	}

	continueLabel, abortLabel, continueFunc, abortFunc := t.inProgressActions()
	t.continueButton.SetLabel(continueLabel).SetSelectedFunc(continueFunc)
	t.abortButton.SetLabel(abortLabel).SetSelectedFunc(abortFunc)

	continueWidth, abortWidth := 0, 0
	if continueLabel != "" {
		continueWidth = tview.TaggedStringWidth(continueLabel) + 2
		abortWidth = tview.TaggedStringWidth(abortLabel) + 2
	}
	t.statusRow.ResizeItem(t.continueButton, continueWidth, 0)
	t.statusRow.ResizeItem(t.abortButton, abortWidth, 0)

	// 没有未完成操作时在同样的位置显示快捷键提示。
	hintWidth := 0
	if continueLabel == "" {
		hintWidth = tview.TaggedStringWidth(t.keybindHint.GetText(true)) + 2
		// 操作结束后按钮宽度归零，焦点若还停在按钮上要移回列表。
		if t.app != nil {
			if focus := t.app.GetFocus(); focus == t.continueButton || focus == t.abortButton {
				if t.activeTab == tabChange {
					t.app.SetFocus(t.changeList)
				} else {
					t.app.SetFocus(t.commitList)
				}
			}
		}
	}
	t.statusRow.ResizeItem(t.keybindHint, hintWidth, 0)
}
