package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/lizzz0523/lanegraph/internal/async"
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
	root         *tview.Pages
	sidebar      *tview.Flex
	mainTabs     *tview.Flex
	mainPanels   *tview.Pages
	changeTab    *tview.Button
	commitTab    *tview.Button
	worktreeList *refTree
	refFilter    *tview.TextArea
	refList      *refTree
	statusBar    *tview.TextView
	statusRow    *tview.Flex
	// keybindHint 是状态栏右侧的 “Keybindings: ?” 提示，和 Continue/Abort 互斥显示。
	keybindHint *tview.TextView
	// continueButton / abortButton 按当前未完成的操作（rebase / merge / squash / revert / cherry-pick）显示对应文案和动作；
	// 没有未完成操作时宽度为 0。
	continueButton *tview.Button
	abortButton    *tview.Button

	commitPanel *tview.Flex
	commitList  *listView
	commitInfo  *tview.TextView
	fileList    *treeView
	fileDiff    *diffView

	changePanel       *tview.Flex
	changeList        *treeView
	changeDiff        *diffView
	commitSubject     *tview.TextArea
	commitDescription *tview.TextArea
	commitButton      *tview.Button
	amendCheck        *tview.Checkbox
	headLabel         *tview.TextView // 提交栏左侧显示的 仓库路径:HEAD

	rebaseForm  *rebaseForm     // interactive rebase 弹窗
	rewordForm  *rewordForm     // 单条 commit reword 弹窗
	historyView *historyView    // 文件历史弹窗
	consoleView *consoleView    // Debug 控制台弹窗
	returnFocus tview.Primitive // 打开弹窗前聚焦的控件，关闭弹窗后恢复

	tabStyle            tcell.Style
	tabActiveStyle      tcell.Style
	selectedStyle       tcell.Style
	headerStyle         tcell.Style
	headerSelectedStyle tcell.Style
	borderColor         tcell.Color
	borderFocusColor    tcell.Color

	activeTab            string            // 当前显示的主面板 tab
	infoWidth            int               // 当前 commit 信息渲染使用的面板内宽
	diffWidth            int               // 主面板 diff 的内宽缓存，用于检测宽度变化
	pendingRef           pending           // 下次 refs 刷新后要恢复的引用选中项
	pendingCommit        pending           // 下次 commits 刷新后要恢复的提交选中项
	refFilterText        string            // 引用过滤条件的真实状态；refFilter 控件只负责输入和展示
	refFolderExpanded    map[string]bool   // 用户手动展开过的引用树目录，按目录 key 记录
	changeFolderExpanded map[string]bool   // 用户手动展开过的本地变更目录，按分组名和完整路径记录
	hoverMarquee         *hoverMarquee     // 树列表当前的跑马灯状态；nil 表示没有
	hover                *hover            // 鼠标停稳后待启动的跑马灯；nil 表示没有
	syncSpinner          syncSpinner       // 分支同步动画状态；未播放时 frame 返回空串
	syncRef              string            // 当前播放同步动画的分支名
	statusMsg            string            // 最近一次操作结果，进行中项清空后保留
	statusBusy           map[string]string // statusBar 当前展示的进行中项，key 为槽位

	rebasePopup    *rebasePopup  // interactive rebase 的业务状态
	rewordPopup    *rewordPopup  // 单条 commit reword 的业务状态
	historyPopup   *historyPopup // 文件历史弹窗的业务状态
	helpVisible    bool          // 快捷键帮助弹窗是否正在显示
	promptVisible  bool          // 确认弹窗是否正在显示
	rebaseVisible  bool          // interactive rebase 弹窗是否正在显示
	rewordVisible  bool          // 单条 commit reword 弹窗是否正在显示
	commitVisible  bool          // commit 详情弹窗是否正在显示
	historyVisible bool          // 文件历史弹窗是否正在显示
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

// MARK: run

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

	// 鼠标移动只用来驱动树列表的跑马灯，其它鼠标事件原样放行。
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
			if tree, _, _ := t.marqueeTreeAt(x, y); tree != nil {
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
		committing := (t.commitSubject != nil && t.commitSubject.HasFocus()) ||
			(t.commitDescription != nil && t.commitDescription.HasFocus())
		// filter 和 commit 输入框里要能正常输入字母；Ctrl+C 仍然随时可退出。
		typing := filtering || committing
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
		t.drawDiffBadges(screen)
		t.drawCommitBadges(screen)
		// 只有弹窗会压住宽字符，没有弹窗时省掉整屏扫描。
		if t.popupVisible() {
			t.fixWideOverlaps(screen)
		}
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

// drawInterval 是两次整屏绘制之间的最短间隔，约一帧。
const drawInterval = 16 * time.Millisecond

// tuiScreen 限制整屏绘制的频率。tview 每处理一个鼠标事件都会同步整屏重绘，
// 快速滚轮时事件产生得比绘制快，在队列里积压，反向滚动要等旧事件处理完才有反应。
// 合并成每帧最多绘制一次后，积压的事件只改滚动位置，队列很快就能排空。
type tuiScreen struct {
	tcell.Screen

	app     *tview.Application
	pending bool      // 已安排补画，期间不再重复排队
	skipped bool      // 本次绘制被跳过，紧接着的 Show 也要跳过
	last    time.Time // 上次整屏绘制的时间，同时作为本帧耗时起点

	// 重绘统计回调；tuiScreen 只上报原始时间，不做聚合，非 Debug 模式下由 Session 直接返回。
	onRequest func(at time.Time, skipped bool)
	onFrame   func(start, drawn, flushed time.Time)
	// onFocus 接收终端窗口的焦点变化，在 tview 的事件 goroutine 调用。
	onFocus func(focused bool)
}

// Init 在初始化后开启焦点上报：tview 对预设的 screen 只会补开鼠标和粘贴。
func (s *tuiScreen) Init() error {
	if err := s.Screen.Init(); err != nil {
		return err
	}
	s.Screen.EnableFocus()
	return nil
}

// PollEvent 把焦点事件转给 onFocus；事件照常返回，tview 会忽略它。
func (s *tuiScreen) PollEvent() tcell.Event {
	event := s.Screen.PollEvent()
	if focus, ok := event.(*tcell.EventFocus); ok && s.onFocus != nil {
		s.onFocus(focus.Focused)
	}
	return event
}

// beforeDraw 作为 BeforeDrawFunc：距上次绘制不足一帧时跳过本次绘制，并安排到期后补画。
// 它和 Show 都只在主循环里调用，字段无需加锁。
func (s *tuiScreen) beforeDraw(tcell.Screen) bool {
	if wait := drawInterval - time.Since(s.last); wait > 0 {
		s.skipped = true
		if s.onRequest != nil {
			s.onRequest(time.Now(), true)
		}
		if !s.pending {
			s.pending = true
			time.AfterFunc(wait, func() {
				s.app.QueueUpdateDraw(func() { s.pending = false })
			})
		}
		return true
	}
	s.last = time.Now()
	if s.onRequest != nil {
		s.onRequest(s.last, false)
	}
	return false
}

// Show 在跳过绘制时不刷新：tview 绘制前已清空缓冲，此时刷新会闪出空白。
func (s *tuiScreen) Show() {
	if s.skipped {
		s.skipped = false
		return
	}
	if s.onFrame == nil {
		s.Screen.Show()
		return
	}
	drawn := time.Now()
	s.Screen.Show()
	s.onFrame(s.last, drawn, time.Now())
}

// MARK: setup

func (t *TUI) setupUI() tview.Primitive {
	tview.Borders.TopLeft, tview.Borders.TopRight = '╭', '╮'
	tview.Borders.BottomLeft, tview.Borders.BottomRight = '╰', '╯'
	tview.Borders.TopLeftFocus, tview.Borders.TopRightFocus = '╭', '╮'
	tview.Borders.BottomLeftFocus, tview.Borders.BottomRightFocus = '╰', '╯'
	tview.Borders.HorizontalFocus = tview.Borders.Horizontal
	tview.Borders.VerticalFocus = tview.Borders.Vertical

	// 背景跟随终端的默认背景色，而不是 ANSI 黑：
	// 终端窗口在字符网格外可能露出自己的底色（例如底部圆角的留白），
	// 用默认色能让 UI 和窗口边缘保持一致。
	tview.Styles.PrimitiveBackgroundColor = colorBackground.cell

	// 应用没有双击语义；tview 默认按 500ms 判定双击，
	// 快速点击两个不同的 commit 时第二次点击会被当成双击吞掉。
	tview.DoubleClickInterval = 0

	defaultStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorBackground.cell)

	// 选中态用灰底代替 tview 默认的白底反色；前景色与未选中行一致
	selectedStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorSelection.cell)

	// 对比基准行用深青色背景，和当前选中行的灰色区分。
	highlightStyle := tcell.StyleDefault.
		Foreground(colorText.cell).
		Background(colorHighlight.cell)

	// 强调色用和边框高亮一致的 aqua 背景，配黑字保证对比度；
	// 激活 tab 和 statusBar 上的主操作按钮共用。
	accentStyle := tcell.StyleDefault.
		Foreground(colorOnAccent.cell).
		Background(colorAccent.cell)

	// 危险操作用红字，配终端默认背景。
	dangerStyle := tcell.StyleDefault.
		Foreground(colorDanger.cell).
		Background(colorBackground.cell)

	headerStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorTransparent.cell).
		Bold(true)

	headerSelectedStyle := tcell.StyleDefault.
		Foreground(colorMuted.cell).
		Background(colorTransparent.cell).
		Bold(true)

	commitList := newListView(selectedStyle, highlightStyle)

	commitList.SetTitle(" all commits ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(commitList.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(commitList.Box, false) })

	// R 把当前分支 reset 到选中的 commit；
	// r 把当前分支 rebase 到选中的 commit；
	// i 执行 interactive rebase；
	// w 改写选中的 commit 的提交信息；
	// m 把选中的 commit merge 到当前分支；
	// v 生成一条撤销选中 commit 的新提交；
	// c 把选中的 commit cherry-pick 到当前分支；
	// b / t 从选中的 commit 创建分支 / 标签；
	// s 切换是否只显示当前用户的提交。
	commitList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune {
			switch event.Rune() {
			case keymap.commitParent:
				t.jumpToParent()
				return nil
			case keymap.commitChild:
				t.jumpToChild()
				return nil
			case keymap.commitOnlyMine:
				t.toggleOnlyMine()
				return nil
			case keymap.commitReset:
				t.resetCommit()
				return nil
			case keymap.commitRebase:
				t.rebaseCommit()
				return nil
			case keymap.commitInteractiveRebase:
				t.rebaseCommitInteractive()
				return nil
			case keymap.commitReword:
				t.rewordCommit()
				return nil
			case keymap.commitMerge:
				t.mergeCommit()
				return nil
			case keymap.commitRevert:
				t.revertCommit()
				return nil
			case keymap.commitCherryPick:
				t.cherryPickCommit()
				return nil
			case keymap.commitBranch:
				t.createRefFromCommit(opCreateBranch)
				return nil
			case keymap.commitTag:
				t.createRefFromCommit(opCreateTag)
				return nil
			case keymap.copy:
				t.copyCommit()
				return nil
			}
		}
		return event
	})

	// tasks 尚未就绪，初始化时直接填充列表，不走 setCommits。
	t.Commits = t.displayCommits()
	commitList.SetLines(renderGraph(t.Commits, core.ComputeGraph(t.Commits), true))

	commitList.SetSelectedFunc(func() {
		t.refreshCommit("")
	})
	commitList.SetHighlightFunc(func(row int) {
		t.compareCommit(row)
	})

	commitInfo := tview.NewTextView().
		SetWrap(false).
		SetDynamicColors(true)

	commitInfo.SetTitle(" commit ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(commitInfo.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(commitInfo.Box, false) }).
		SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
			t.syncCommitInfoWidth(commitInfo)
			return commitInfo.GetInnerRect()
		})

	// 空格弹窗查看完整的 commit 信息。
	commitInfo.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == keymap.commitDetail {
			t.openCommit()
			return nil
		}
		return event
	})

	fileList := newTreeView()
	fileList.SetRoot(buildFileTree(nil, "", selectedStyle))

	fileList.SetTitle(" commit files ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(fileList.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(fileList.Box, false) })

	// 本次事件开始前的当前节点：只有已经是选中项的目录再次被选中时才展开/收起。
	var filePrevCurrent *tview.TreeNode

	// o 用系统默认应用打开选中的文件，h 查看文件历史，y 复制文件或目录路径。
	fileList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		filePrevCurrent = fileList.GetCurrentNode()
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
		case keymap.fileOpen:
			t.openFile(fileList.GetCurrentNode())
			return nil
		case keymap.fileHistory:
			t.openHistory(fileList.GetCurrentNode())
			return nil
		case keymap.copy:
			t.copyFilePath(fileList.GetCurrentNode())
			return nil
		}
		return event
	})

	t.focusOnScrollTree(fileList, func() { filePrevCurrent = fileList.GetCurrentNode() })

	// 文件预览由 changed 负责，这里只处理目录展开/收起；
	// 鼠标第一次点中目录只移动光标，再次点击已选中的目录才切换。
	fileList.SetSelectedFunc(func(node *tview.TreeNode) {
		if t.tasks.files.Running() || len(node.GetChildren()) == 0 || node != filePrevCurrent {
			return
		}
		setFolderExpanded(node, !node.IsExpanded())
	})

	fileList.SetChangedFunc(func(node *tview.TreeNode) {
		t.selectFile(node)
	})

	fileDiff := newDiffView()
	fileDiff.SetText(colorMuted.markup("select a file"))

	fileDiff.SetTitle(" file diff ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(fileDiff.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(fileDiff.Box, false) })

	fileDiff.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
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

	commitDetail := tview.NewFlex().
		AddItem(fileList, 40, 1, false).
		AddItem(fileDiff, 0, 1, false)

	commitPanel := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(commitList, 0, 1, true).
		AddItem(commitInfo, 4, 0, false).
		AddItem(commitDetail, 0, 2, false)

	changeList := newTreeView()
	changeList.SetRoot(buildLocalTree(nil, nil, selectedStyle, headerStyle))

	changeList.SetTitle(" local changes ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(changeList.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(changeList.Box, false) })

	// 本次事件开始前的当前节点：只有已经是选中项的目录再次被选中时才展开/收起。
	var changePrevCurrent *tview.TreeNode

	// 空格 stage/unstage 当前文件或目录内的全部变更，d 丢弃文件改动，o 打开文件，h 查看文件历史，
	// y 复制文件或目录路径；目录的展开/收起用 Enter。
	changeList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		changePrevCurrent = changeList.GetCurrentNode()
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
		case keymap.changeStage:
			t.toggleLocalChange()
			return nil
		case keymap.changeDiscard:
			t.discardLocalChange()
			return nil
		case keymap.fileOpen:
			t.openFile(changeList.GetCurrentNode())
			return nil
		case keymap.fileHistory:
			t.openHistory(changeList.GetCurrentNode())
			return nil
		case keymap.copy:
			t.copyChangePath(changeList.GetCurrentNode())
			return nil
		}
		return event
	})

	t.focusOnScrollTree(changeList, func() { changePrevCurrent = changeList.GetCurrentNode() })

	// 文件预览由 changed 负责，这里只处理目录展开/收起；
	// 鼠标第一次点中目录只移动光标，再次点击已选中的目录才切换。
	changeList.SetSelectedFunc(func(node *tview.TreeNode) {
		if t.tasks.localFiles.Running() || len(node.GetChildren()) == 0 || node != changePrevCurrent {
			return
		}
		t.toggleLocalFolder(node)
	})

	changeList.SetChangedFunc(func(node *tview.TreeNode) {
		t.selectLocalFile(node)
	})

	changeDiff := newDiffView()
	changeDiff.SetText(colorMuted.markup("select a file"))

	changeDiff.SetTitle(" file diff ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(changeDiff.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(changeDiff.Box, false) })

	changeDiff.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		switch event.Rune() {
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

	commitSubject := tview.NewTextArea()

	commitSubject.SetTitle(" commit subject ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(commitSubject.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(commitSubject.Box, false) })

	commitDescription := tview.NewTextArea()

	commitDescription.SetTitle(" description ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(commitDescription.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(commitDescription.Box, false) })

	commitButton := tview.NewButton("Commit").
		SetStyle(selectedStyle).
		SetActivatedStyle(accentStyle).
		SetSelectedFunc(func() { t.commitChanges() })

	amendCheck := tview.NewCheckbox().
		SetUncheckedStyle(selectedStyle).
		SetCheckedStyle(selectedStyle).
		SetActivatedStyle(selectedStyle)

	amendLabel := tview.NewTextView().
		SetText("Amend")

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

	changeInfo := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(changeDiff, 0, 1, false).
		AddItem(commitSubject, 3, 0, false).
		AddItem(commitDescription, 5, 0, false).
		AddItem(commitAction, 1, 0, false).
		AddItem(nil, 1, 0, false)

	changePanel := tview.NewFlex().
		AddItem(changeList, 40, 1, true).
		AddItem(changeInfo, 0, 1, false)

	refFilter := tview.NewTextArea()

	refFilter.SetTitle(" filter ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(refFilter.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(refFilter.Box, false) })

	refFilter.SetChangedFunc(func() {
		text := refFilter.GetText()
		// 程序化同步（setRefFilter）时文本已经写入状态，不在这里重复重建。
		if text == t.refFilterText {
			return
		}
		t.refFilterText = text
		t.refreshRefs(t.currentRef())
	})

	refList := newRefTree()

	refList.SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(refList.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(refList.Box, false) })

	// 空格 checkout 分支或标签、应用 stash，d 删除引用，r 重命名本地分支或标签，目录切换展开状态。
	// TreeView 默认把空格当选中，必须在这里先截获。
	refList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		node := refList.GetCurrentNode()
		if node == nil {
			return event
		}
		switch event.Rune() {
		case keymap.refPrimary:
			switch ref := node.GetReference().(type) {
			case folder:
				t.toggleRefFolder(node)
			case core.Stash:
				t.applyStash(ref)
			default:
				t.checkoutRef(node)
			}
			return nil
		case keymap.refFastForward:
			t.fastForwardBranch(node)
			return nil
		case keymap.refDelete:
			t.deleteRef(node)
			return nil
		case keymap.refRename:
			t.renameRef(node)
			return nil
		case keymap.refInclude:
			t.toggleRefInclude(node)
			return nil
		case keymap.refExclude:
			t.toggleRefExclude(node)
			return nil
		case keymap.refWorktree:
			t.createWorktreeFromBranch(node)
			return nil
		case keymap.copy:
			t.copyRef(node)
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

	t.focusOnScrollTree(refList, nil)

	// worktree 面板：主工作区是父节点，linked worktree 缩进挂在下面。
	worktreeList := newRefTree()

	worktreeList.SetTitle(" worktrees ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(worktreeList.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(worktreeList.Box, false) })

	// 空格把仓库上下文切到选中的 worktree；d 删除非主工作区；l 切换锁定状态。
	worktreeList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() != tcell.KeyRune {
			return event
		}
		node := worktreeList.GetCurrentNode()
		if node == nil {
			return event
		}
		switch event.Rune() {
		case keymap.worktreeSwitch:
			t.switchWorktree(node)
			return nil
		case keymap.worktreeDelete:
			t.deleteWorktree(node)
			return nil
		case keymap.worktreeLock:
			t.toggleWorktreeLock(node)
			return nil
		case keymap.copy:
			t.copyWorktree(node)
			return nil
		}
		return event
	})

	t.focusOnScrollTree(worktreeList, nil)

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

	mainTabs := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(commitTab, 1, 0, false).
		AddItem(changeTab, 1, 0, false)

	mainTabs.SetTitle(" "+t.Name+" ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1)

	// Pages 会先把整块区域刷成背景色再画当前页，
	// 所以切换时不会残留上一个面板的像素。
	mainPanels := tview.NewPages().
		AddPage(tabChange, changePanel, true, false).
		AddPage(tabCommit, commitPanel, true, true)

	sidebar := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(mainTabs, 4, 0, false).
		AddItem(worktreeList, 0, 0, false).
		AddItem(refFilter, 3, 0, false).
		AddItem(refList, 0, 1, false)

	content := tview.NewFlex().
		AddItem(sidebar, 36, 0, false).
		AddItem(mainPanels, 0, 1, true)

	statusBar := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false)

	statusBar.SetBorderPadding(0, 0, 1, 1)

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
	continueButton := tview.NewButton("")
	continueButton.SetStyle(accentStyle).SetActivatedStyle(accentStyle)
	bindStatusButton(continueButton)

	abortButton := tview.NewButton("")
	abortButton.SetStyle(dangerStyle).SetActivatedStyle(dangerStyle)
	bindStatusButton(abortButton)

	// 右侧平时显示快捷键入口，有未完成操作时让位给 Continue/Abort。
	hintText := "Keybindings: ?"
	hintWidth := tview.TaggedStringWidth(hintText) + 2

	keybindHint := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignRight).
		SetText(colorAccent.markup(hintText))
	keybindHint.SetBorderPadding(0, 0, 1, 1)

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
	// 弹窗的挡板放行了鼠标移动，这里不让它触发下面控件的悬停。
	mainPage.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseMove && t.popupVisible() {
			return action, nil
		}
		return action, event
	})

	root := tview.NewPages().
		AddPage("main", mainPage, true, true)

	t.root = root
	t.sidebar = sidebar
	t.mainTabs = mainTabs
	t.mainPanels = mainPanels
	t.changeTab = changeTab
	t.commitTab = commitTab
	t.worktreeList = worktreeList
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
	t.fileList = fileList
	t.fileDiff = fileDiff

	t.changePanel = changePanel
	t.changeList = changeList
	t.changeDiff = changeDiff
	t.commitSubject = commitSubject
	t.commitDescription = commitDescription
	t.commitButton = commitButton
	t.amendCheck = amendCheck
	t.headLabel = headLabel

	t.tabStyle = defaultStyle
	t.tabActiveStyle = accentStyle
	t.selectedStyle = selectedStyle
	t.headerStyle = headerStyle
	t.headerSelectedStyle = headerSelectedStyle
	// 边框和标题在未聚焦/聚焦时分别使用这两种颜色。
	t.borderColor = colorBorder.cell
	t.borderFocusColor = colorAccent.cell

	t.activeTab = tabCommit
	t.statusBusy = make(map[string]string)

	// SetRoot 只会对 commitList 触发 focus 回调，其余需手动初始化为未聚焦
	t.setFocusBorder(worktreeList.Box, false)
	t.setFocusBorder(refFilter.Box, false)
	t.setFocusBorder(refList.Box, false)
	t.setFocusBorder(commitList.Box, true)
	t.setFocusBorder(commitInfo.Box, false)
	t.setFocusBorder(fileList.Box, false)
	t.setFocusBorder(fileDiff.Box, false)
	t.setFocusBorder(changeList.Box, false)
	t.setFocusBorder(changeDiff.Box, false)
	t.setFocusBorder(commitSubject.Box, false)
	t.setFocusBorder(commitDescription.Box, false)

	return root
}

// setupAnim 在 app 就绪后绑定同步动画。
func (t *TUI) setupAnim() {
	t.syncSpinner.init(t)
}

func (t *TUI) setupTasks() {
	post := func(f func()) { t.app.QueueUpdateDraw(f) }

	// compareKey 返回 compare 在 Task 缓存 key 中的标识。
	compareKey := func(compare *core.Commit) string {
		if compare == nil {
			return ""
		}
		return compare.Hash
	}

	t.tasks.refs = async.New(async.Config[core.Refs, refsRequest]{
		Key: func(refsRequest) string { return "refs" },
		Run: func(ctx context.Context, req refsRequest) (core.Refs, error) {
			return core.LoadRefs(ctx, req.repo)
		},
		Post:      post,
		OnRunning: t.showRefsRunning,
		OnResult:  t.showRefs,
		NoCache:   true,
	})

	t.tasks.commits = async.New(async.Config[[]core.Commit, commitsRequest]{
		Key: func(commitsRequest) string { return "commits" },
		Run: func(ctx context.Context, req commitsRequest) ([]core.Commit, error) {
			return core.GitCommits(ctx, req.repo.Path)
		},
		Post:      post,
		OnRunning: t.showCommitsRunning,
		OnResult:  t.showCommits,
		NoCache:   true,
	})

	t.tasks.files = async.New(async.Config[[]core.FileChange, filesRequest]{
		Key: func(req filesRequest) string {
			return fmt.Sprintf("%s\x00%s", req.commit.Hash, compareKey(req.compare))
		},
		Run: func(ctx context.Context, req filesRequest) ([]core.FileChange, error) {
			return core.GitCommitFiles(ctx, req.repo.Path, req.commit, req.compare)
		},
		Post:      post,
		OnRunning: t.showFilesRunning,
		OnResult:  t.showFiles,
	})

	t.tasks.diff = async.New(async.Config[core.Diff, diffRequest]{
		Key: func(req diffRequest) string {
			return fmt.Sprintf("%s\x00%s\x00%s\x00%s", req.commit.Hash, compareKey(req.compare), req.change.Path, req.options)
		},
		Run: func(ctx context.Context, req diffRequest) (core.Diff, error) {
			return renderDiff(core.GitFileDiff(ctx, req.repo.Path, req.commit, req.compare, req.change, req.options))
		},
		Post:      post,
		OnRunning: t.showFileDiffRunning,
		OnResult:  t.showFileDiff,
	})

	t.tasks.localFiles = async.New(async.Config[[]core.FileChange, localFilesRequest]{
		Key: func(localFilesRequest) string { return "local" },
		Run: func(ctx context.Context, req localFilesRequest) ([]core.FileChange, error) {
			return core.GitLocalChanges(ctx, req.repo.Path)
		},
		Post:      post,
		OnRunning: t.showLocalRunning,
		OnResult:  t.showLocal,
		NoCache:   true,
	})

	t.tasks.localDiff = async.New(async.Config[core.Diff, localDiffRequest]{
		Key: func(req localDiffRequest) string {
			return fmt.Sprintf("%d\x00%s\x00%s", req.change.Scope, req.change.Path, req.options)
		},
		Run: func(ctx context.Context, req localDiffRequest) (core.Diff, error) {
			return renderDiff(core.GitLocalFileDiff(ctx, req.repo.Path, req.change, req.options))
		},
		Post:      post,
		OnRunning: t.showLocalDiffRunning,
		OnResult:  t.showLocalDiff,
	})

	t.tasks.fileHistory = async.New(async.Config[[]core.Commit, historyRequest]{
		Key: func(req historyRequest) string { return req.path },
		Run: func(ctx context.Context, req historyRequest) ([]core.Commit, error) {
			return core.GitFileHistory(ctx, req.repo.Path, req.path)
		},
		Post:      post,
		OnRunning: t.showHistoryRunning,
		OnResult:  t.showHistory,
	})

	t.tasks.fileHistoryDiff = async.New(async.Config[core.Diff, historyDiffRequest]{
		Key: func(req historyDiffRequest) string {
			return fmt.Sprintf("%s\x00%s\x00%s", req.commit.Hash, req.change.Path, req.options)
		},
		Run: func(ctx context.Context, req historyDiffRequest) (core.Diff, error) {
			return renderDiff(core.GitFileDiff(ctx, req.repo.Path, req.commit, nil, req.change, req.options))
		},
		Post:      post,
		OnRunning: t.showHistoryDiffRunning,
		OnResult:  t.showHistoryDiff,
	})

	t.tasks.checkout = async.New(async.Config[string, checkoutRequest]{
		Key: func(req checkoutRequest) string { return req.name() },
		Run: func(ctx context.Context, req checkoutRequest) (string, error) {
			if req.tag.Name != "" {
				return core.GitCheckout(ctx, req.repo.Path, req.tag.Name)
			}
			return core.GitCheckoutBranch(ctx, req.repo.Path, req.branch)
		},
		Post:      post,
		OnRunning: t.showCheckoutRunning,
		OnResult:  t.showCheckout,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.create = async.New(async.Config[string, createRequest]{
		Key: func(req createRequest) string {
			return fmt.Sprintf("%d\x00%s", req.op, req.name)
		},
		Run: func(ctx context.Context, req createRequest) (string, error) {
			switch req.op {
			case opCreateWorktree:
				return core.GitCreateWorktree(ctx, req.repo.Path, req.path, req.name, req.newBranch)
			case opCreateBranch:
				startPoint := ""
				if req.commit != nil {
					startPoint = req.commit.Hash
				}
				return core.GitCreateBranch(ctx, req.repo.Path, req.name, startPoint)
			case opCreateTag:
				startPoint := ""
				if req.commit != nil {
					startPoint = req.commit.Hash
				}
				return core.GitCreateTag(ctx, req.repo.Path, req.name, startPoint)
			default:
				return "", fmt.Errorf("unknown create operation")
			}
		},
		Post:      post,
		OnRunning: t.showCreateRunning,
		OnResult:  t.showCreate,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.delete = async.New(async.Config[string, deleteRequest]{
		Key: func(req deleteRequest) string {
			if req.worktree.Path != "" {
				return "worktree\x00" + req.worktree.Path
			}
			return fmt.Sprintf("%t\x00%s", req.force, req.name())
		},
		Run: func(ctx context.Context, req deleteRequest) (string, error) {
			switch {
			case req.worktree.Path != "":
				return req.name(), core.GitDeleteWorktree(ctx, req.repo.Path, req.worktree.Path, req.force)
			case req.tag.Name != "":
				return req.name(), core.GitDeleteTag(ctx, req.repo.Path, req.tag)
			case req.stash.Name != "":
				return req.name(), core.GitDeleteStash(ctx, req.repo.Path, req.stash)
			case req.branch.Remote:
				return req.name(), core.GitDeleteRemoteBranch(ctx, req.repo.Path, req.branch)
			default:
				return req.name(), core.GitDeleteBranch(ctx, req.repo.Path, req.branch, req.force)
			}
		},
		Post:      post,
		OnRunning: t.showDeleteRunning,
		OnResult:  t.showDelete,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.rename = async.New(async.Config[string, renameRequest]{
		Key: func(req renameRequest) string {
			kind := "branch"
			if req.tag.Name != "" {
				kind = "tag"
			}
			return kind + "\x00" + req.name() + "\x00" + req.newName
		},
		Run: func(ctx context.Context, req renameRequest) (string, error) {
			if req.tag.Name != "" {
				return core.GitRenameTag(ctx, req.repo.Path, req.tag, req.newName)
			}
			return core.GitRenameBranch(ctx, req.repo.Path, req.branch, req.newName)
		},
		Post:      post,
		OnRunning: t.showRenameRunning,
		OnResult:  t.showRename,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.stash = async.New(async.Config[string, stashRequest]{
		Key: func(req stashRequest) string {
			return fmt.Sprintf("%t\x00%s", req.includeUntracked, req.subject)
		},
		Run: func(ctx context.Context, req stashRequest) (string, error) {
			return core.GitStashPush(ctx, req.repo.Path, req.subject, req.includeUntracked)
		},
		Post:      post,
		OnRunning: t.showStashRunning,
		OnResult:  t.showStash,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.apply = async.New(async.Config[string, applyRequest]{
		Key: func(req applyRequest) string { return req.name() },
		Run: func(ctx context.Context, req applyRequest) (string, error) {
			return core.GitApplyStash(ctx, req.repo.Path, req.stash)
		},
		Post:      post,
		OnRunning: t.showApplyRunning,
		OnResult:  t.showApply,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.sync = async.New(async.Config[string, syncOpRequest]{
		Key: func(req syncOpRequest) string {
			return fmt.Sprintf("%d\x00%t\x00%s", req.op, req.track, req.branch.Name)
		},
		Run: func(ctx context.Context, req syncOpRequest) (string, error) {
			switch req.op {
			case opFastForward:
				return req.branch.Name, core.GitFastForwardBranch(ctx, req.repo.Path, req.branch)
			case opPull:
				return core.GitPull(ctx, req.repo.Path)
			case opPush:
				return core.GitPush(ctx, req.repo.Path, false, req.track)
			case opPushForce:
				return core.GitPush(ctx, req.repo.Path, true, req.track)
			default:
				return core.GitFetch(ctx, req.repo.Path)
			}
		},
		Post:      post,
		OnRunning: t.showSyncRunning,
		OnResult:  t.showSync,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.commit = async.New(async.Config[string, commitOpRequest]{
		Key: func(req commitOpRequest) string {
			return fmt.Sprintf("%d\x00%s\x00%d\x00%d", req.op, req.commit.Hash, req.resetMode, req.mergeMode)
		},
		Run: func(ctx context.Context, req commitOpRequest) (string, error) {
			path := req.repo.Path
			switch req.op {
			case opReset:
				return core.GitReset(ctx, path, req.commit, req.resetMode)
			case opRebase:
				return core.GitRebase(ctx, path, req.commit)
			case opRebaseInteractive:
				return core.GitRebaseInteractive(ctx, path, req.commit, req.rebaseActions, req.rebaseOrder)
			case opReword:
				return core.GitReword(ctx, path, req.commit, req.subject, req.description)
			case opRebaseContinue:
				return core.GitRebaseContinue(ctx, path)
			case opRebaseAbort:
				return core.GitRebaseAbort(ctx, path)
			case opMerge:
				return core.GitMerge(ctx, path, req.commit, req.mergeMode)
			case opMergeContinue:
				return core.GitMergeContinue(ctx, path)
			case opMergeAbort:
				return core.GitMergeAbort(ctx, path)
			case opSquashContinue:
				return core.GitSquashContinue(ctx, path)
			case opSquashAbort:
				return core.GitSquashAbort(ctx, path)
			case opRevert:
				return core.GitRevert(ctx, path, req.commit)
			case opRevertContinue:
				return core.GitRevertContinue(ctx, path)
			case opRevertAbort:
				return core.GitRevertAbort(ctx, path)
			case opCherryPick:
				return core.GitCherryPick(ctx, path, req.commit)
			case opCherryPickContinue:
				return core.GitCherryPickContinue(ctx, path)
			case opCherryPickAbort:
				return core.GitCherryPickAbort(ctx, path)
			default:
				return core.GitCommit(ctx, path, req.subject, req.description, req.amend)
			}
		},
		Post:      post,
		OnRunning: t.showCommitOpRunning,
		OnResult:  t.showCommitOp,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.change = async.New(async.Config[string, changeOpRequest]{
		Key: func(req changeOpRequest) string {
			return fmt.Sprintf("%d\x00%s", req.op, req.path)
		},
		Run: func(ctx context.Context, req changeOpRequest) (string, error) {
			path := req.repo.Path
			switch req.op {
			case opStage:
				return req.path, core.GitStage(ctx, path, req.changes)
			case opUnstage:
				return req.path, core.GitUnstage(ctx, path, req.changes)
			case opStageLines, opUnstageLines:
				if len(req.changes) == 0 {
					return req.path, nil
				}
				return req.path, core.GitApplyLines(ctx, path, req.changes[0], req.lines)
			case opDiscardLines:
				if len(req.changes) == 0 {
					return req.path, nil
				}
				return req.path, core.GitDiscardLines(ctx, path, req.changes[0], req.lines)
			default:
				if len(req.changes) == 0 {
					return req.path, nil
				}
				return req.path, core.GitDiscard(ctx, path, req.changes[0])
			}
		},
		Post:      post,
		OnRunning: t.showChangeOpRunning,
		OnResult:  t.showChangeOp,
		NoCache:   true,
		Exclusive: true,
	})

	t.tasks.worktreeLock = async.New(async.Config[string, worktreeLockRequest]{
		Key: func(req worktreeLockRequest) string {
			return fmt.Sprintf("%t\x00%s", req.locked, req.worktree.Path)
		},
		Run: func(ctx context.Context, req worktreeLockRequest) (string, error) {
			return req.name(), core.GitSetWorktreeLock(ctx, req.repo.Path, req.worktree.Path, req.locked)
		},
		Post:      post,
		OnRunning: t.showWorktreeLockRunning,
		OnResult:  t.showWorktreeLock,
		NoCache:   true,
		Exclusive: true,
	})

	// 切换 worktree 时先把新 worktree 的数据全部读出来，成功后再一次性替换界面，
	// 避免"清空旧数据 -> 分几次加载"造成闪烁。
	t.tasks.worktreeSwitch = async.New(async.Config[worktreeSwitchResult, worktreeSwitchRequest]{
		Key: func(worktreeSwitchRequest) string { return "worktree-switch" },
		Run: func(ctx context.Context, req worktreeSwitchRequest) (worktreeSwitchResult, error) {
			refs, err := core.LoadRefs(ctx, req.repo)
			if err != nil {
				return worktreeSwitchResult{}, err
			}
			// commits / changes 加载失败不影响切换本身，各自在对应面板提示。
			commits, commitsErr := core.GitCommits(ctx, req.repo.Path)
			changes, changesErr := core.GitLocalChanges(ctx, req.repo.Path)
			res := worktreeSwitchResult{
				refs:       refs,
				commits:    commits,
				commitsErr: commitsErr,
				changes:    changes,
				changesErr: changesErr,
			}
			// 删除放在上屏之前：删除只影响 worktree 列表，不重新读 refs/commits，
			// 这样 showWorktreeSwitch 只需要重绘一次，不会先画出“主工作区 + 待删 worktree”。
			if req.deleteWorktree.Path != "" {
				if err := core.GitDeleteWorktree(ctx, req.repo.Path, req.deleteWorktree.Path, false); err != nil {
					res.deleteErr = err
				} else {
					res.refs.Worktrees = slices.DeleteFunc(res.refs.Worktrees, func(worktree core.Worktree) bool {
						return worktree.Path == req.deleteWorktree.Path
					})
				}
			}
			return res, nil
		},
		Post:      post,
		OnRunning: t.showWorktreeSwitchRunning,
		OnResult:  t.showWorktreeSwitch,
		NoCache:   true,
		Exclusive: true,
	})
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

// setupClipboard 绑定终端 screen，后续按键复制时通过它写入系统剪贴板。
func (t *TUI) setupClipboard(screen tcell.Screen) {
	t.clipboard = &clipboard{screen: screen}
}

// setupPrompt 给确认弹窗铺上弹窗底色，并作为独立页面打开。
// Modal 默认用蓝色 ContrastBackgroundColor，而且 Box、按钮、边框都需要单独覆盖。
func (t *TUI) setupPrompt(name string, prompt *tview.Modal) {
	prompt.SetBackgroundColor(colorPopup.cell)
	prompt.Box.SetBackgroundColor(colorPopup.cell)
	prompt.Box.SetBorderStyle(tcell.StyleDefault.
		Foreground(tview.Styles.BorderColor).
		Background(colorPopup.cell))
	prompt.SetButtonBackgroundColor(colorPopup.cell)
	prompt.SetButtonActivatedStyle(tcell.StyleDefault.
		Background(colorText.cell).
		Foreground(colorOnAccent.cell))

	t.promptVisible = true
	t.openPopup(name, prompt, prompt)
}

// openPopup 记录打开前的焦点，并把弹窗页面覆盖到主界面上。
// page 是添加到 Pages 的容器，focus 是实际接收键盘的控件；两者相同时传同一个值。
// 弹窗下面先垫一层透明挡板：鼠标事件先交给弹窗，弹窗内部没消费的事件由挡板吞掉，
// 不会再落到主界面；否则 MouseLeftUp / MouseLeftClick 会穿透到下面的列表。
func (t *TUI) openPopup(name string, page, focus tview.Primitive) {
	if t.returnFocus == nil {
		t.returnFocus = t.app.GetFocus()
	}

	// 空 Flex 不清背景，挡板对绘制完全透明；Box 会铺满自己的背景色，不能用。
	blocker := tview.NewFlex()
	blocker.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		// MouseConsumed 会让 tview 整屏重绘，鼠标移动不能走这里，改由主界面忽略。
		if action == tview.MouseMove {
			return action, nil
		}
		return tview.MouseConsumed, nil
	})

	t.root.AddPage(name+"-blocker", blocker, true, true)
	t.root.AddPage(name, page, true, true)
	t.app.SetFocus(focus)
}

// closePopup 关闭弹窗页面，并把焦点还给打开前的控件。
// 打开时焦点为空时，回到当前 tab 的列表。
func (t *TUI) closePopup(name string) {
	t.root.RemovePage(name)
	t.root.RemovePage(name + "-blocker")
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
	return t.helpVisible || t.promptVisible || t.rebaseVisible || t.rewordVisible || t.historyVisible || t.commitVisible || t.consoleVisible
}

// worktreeVisible 表示仓库里有 linked worktree，需要在 sidebar 显示 worktree 面板。
func (t *TUI) worktreeVisible() bool {
	return len(t.Worktrees) > 1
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

// scrollFocusable 是内嵌 *tview.Box 的控件（TextView / TreeView / List 都满足）。
type scrollFocusable interface {
	tview.Primitive
	InRect(x, y int) bool
	SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse)) *tview.Box
}

// focusOnScrollTree 让滚轮滚动时同步聚焦，并跳过 MouseLeftDown 的默认处理：
// TreeView 按下鼠标后会重绘，并把视口外的选中项拉回可见范围，
// 导致随后的点击按新的 offsetY 命中错误的行。焦点只能在这里自己补。
// onClick 在默认的点击处理之前调用，可为 nil，用来区分“点击移动光标”和“再次点击当前节点”。
func (t *TUI) focusOnScrollTree(p scrollFocusable, onClick func()) {
	p.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if !p.InRect(event.Position()) {
			return action, event
		}
		if action == tview.MouseLeftDown {
			if !p.HasFocus() {
				t.app.SetFocus(p)
			}
			return tview.MouseMove, event
		}
		switch action {
		case tview.MouseScrollUp, tview.MouseScrollDown:
			if !p.HasFocus() {
				t.app.SetFocus(p)
			}
		case tview.MouseLeftClick:
			if onClick != nil {
				onClick()
			}
		}
		return action, event
	})
}

// setFocusBorder 按焦点状态切换边框和标题颜色。
func (t *TUI) setFocusBorder(box *tview.Box, focused bool) {
	color := t.borderColor
	if focused {
		color = t.borderFocusColor
	}
	box.SetBorderColor(color).SetTitleColor(color)
}

// setRefFilter 同步过滤框文字和状态；不触发重建，由调用方决定何时刷新。
func (t *TUI) setRefFilter(text string) {
	t.refFilterText = text
	if t.refFilter != nil {
		// ChangedFunc 会看到控件文本和状态相同而直接返回。
		t.refFilter.SetText(text, false)
	}
}

// drawBadge 在 box 标题行右侧画加粗的 badge，沿用边框原有的颜色。
func (t *TUI) drawBadge(screen tcell.Screen, box *tview.Box, badge string) {
	x, y, width, _ := box.GetRect()
	// 终端太窄时不画，避免覆盖左侧标题。
	if width-2 < tview.TaggedStringWidth(box.GetTitle())+len(badge)+1 {
		return
	}

	start := x + width - len(badge) - 1
	for i, r := range badge {
		_, _, style, _ := screen.GetContent(start+i, y)
		screen.SetContent(start+i, y, r, nil, style.Bold(true))
	}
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
		// 激活 tab 保持强调色，聚焦时加粗，提示 Tab 焦点停在这里。
		button.SetStyle(t.tabActiveStyle).SetActivatedStyle(t.tabActiveStyle.Bold(true))
		return
	}
	// 未激活 tab 获得焦点时用选中底色，和列表的选中态一致。
	button.SetStyle(t.tabStyle).SetActivatedStyle(t.selectedStyle)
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
		if node := t.worktreeList.GetCurrentNode(); node != nil {
			if worktree, ok := node.GetReference().(core.Worktree); ok {
				selected = worktree.Path
			}
		}
	}

	root := buildWorktreeTree(t.Worktrees, t.selectedStyle)
	t.worktreeList.SetRoot(root)
	if node := findWorktreeNode(root, selected); node != nil {
		t.worktreeList.SetCurrentNode(node)
	} else if children := root.GetChildren(); len(children) > 0 {
		t.worktreeList.SetCurrentNode(children[0])
	}

	height := 0
	if t.worktreeVisible() {
		height = min(len(t.Worktrees), 6) + 2
	} else if t.app != nil && t.worktreeList.HasFocus() {
		// 面板收起时焦点不能留在看不见的控件上。
		t.app.SetFocus(t.refList)
	}
	t.sidebar.ResizeItem(t.worktreeList, height, 0)
}

// switchWorktree 把仓库上下文切到选中的 linked worktree。
func (t *TUI) switchWorktree(node *tview.TreeNode) {
	worktree, ok := node.GetReference().(core.Worktree)
	if !ok {
		return
	}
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
func (t *TUI) deleteWorktree(node *tview.TreeNode) {
	if t.tasks.delete == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	worktree, ok := node.GetReference().(core.Worktree)
	if !ok {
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
			keyLabel(keymap.worktreeLock)+" to unlock first")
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
				t.executeDelete(node, false)
			}
		})

	t.setupPrompt(page, prompt)
}

// toggleWorktreeLock 锁定或解锁选中的 linked worktree；主工作区不能 lock。
func (t *TUI) toggleWorktreeLock(node *tview.TreeNode) {
	if t.tasks.worktreeLock == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	worktree, ok := node.GetReference().(core.Worktree)
	if !ok {
		return
	}
	if len(t.Worktrees) > 0 && worktree.Path == t.Worktrees[0].Path {
		t.statusDone("worktree", "cannot lock main worktree: "+worktree.Path)
		return
	}
	t.executeWorktreeLock(worktree, !worktree.Locked)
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

// toggleRefInclude 切换当前分支是否只看其提交；标签和目录不可选。
func (t *TUI) toggleRefInclude(node *tview.TreeNode) {
	t.toggleRefSelection(node, core.RefSelectInclude)
}

// toggleRefExclude 切换当前分支是否屏蔽其提交；标签和目录不可选。
func (t *TUI) toggleRefExclude(node *tview.TreeNode) {
	t.toggleRefSelection(node, core.RefSelectExclude)
}

// toggleRefSelection 把分支切换到 mode；已经是 mode 时取消选择。
func (t *TUI) toggleRefSelection(node *tview.TreeNode, mode core.RefSelectMode) {
	branch, ok := node.GetReference().(core.Branch)
	if !ok {
		return
	}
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

// checkoutRef 对选中的分支或标签执行 checkout：
// 本地分支直接切换；远端分支切换到同名本地分支，不存在时创建跟踪分支；标签进入 detached HEAD。
func (t *TUI) checkoutRef(node *tview.TreeNode) {
	if t.tasks.checkout == nil || t.tasks.busy() {
		return
	}
	t.executeCheckout(node)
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
func (t *TUI) applyStash(stash core.Stash) {
	if t.tasks.apply == nil || t.tasks.busy() {
		return
	}
	t.executeApply(stash)
}

// syncBranch 拉取当前分支、推送当前分支或拉取远端引用；写操作同一时间只允许一个。
func (t *TUI) syncBranch(op syncOp) {
	if t.tasks.sync == nil || t.tasks.busy() {
		return
	}
	t.executeSync(op, false)
}

// fastForwardBranch 把选中的本地分支快进到它的 upstream；远端分支和标签不处理。
func (t *TUI) fastForwardBranch(node *tview.TreeNode) {
	if t.tasks.sync == nil || t.tasks.busy() {
		return
	}
	branch, ok := node.GetReference().(core.Branch)
	if !ok || branch.Remote {
		return
	}
	t.executeFastForward(branch)
}

// createRefFromCommit 从选中的 commit 创建引用。
func (t *TUI) createRefFromCommit(op createOp) {
	if commit, ok := t.actionCommit(); ok {
		t.createRef(op, &commit)
	}
}

// createRef 弹出输入框，创建分支或标签。
// commit 为 nil 时从 HEAD 创建，否则从该 commit 创建。
func (t *TUI) createRef(op createOp, commit *core.Commit) {
	if t.tasks.create == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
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
func (t *TUI) createWorktreeFromBranch(node *tview.TreeNode) {
	if branch, ok := node.GetReference().(core.Branch); ok {
		t.createWorktree(&branch)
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
func (t *TUI) deleteRef(node *tview.TreeNode) {
	if t.tasks.delete == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	buttons := []string{"Cancel", "Delete"}
	var message string
	switch ref := node.GetReference().(type) {
	case core.Branch:
		// 当前分支无法删除，直接拒绝，不必弹窗后再让 git 报错。
		if isBranchHead(ref, t.HeadBranch) {
			t.statusDone("delete", "cannot delete current branch: "+ref.Name)
			return
		}
		if ref.Remote {
			message = fmt.Sprintf("Delete remote branch %s on %s?\n\n%s",
				tview.Escape(ref.LocalName()), tview.Escape(ref.RemoteName),
				colorDanger.markup("This cannot be undone."))
		} else {
			buttons = []string{"Cancel", "Delete", "Force"}
			message = fmt.Sprintf("Delete branch %s?\n\n%s\n\n", tview.Escape(ref.Name),
				colorDanger.markup("This cannot be undone."))
			message += colorMuted.markup("Force") + " deletes the branch even if it has unmerged commits"
		}
	case core.Tag:
		message = fmt.Sprintf("Delete tag %s?\n\n%s", tview.Escape(ref.Name),
			colorDanger.markup("This cannot be undone."))
	case core.Stash:
		message = fmt.Sprintf("Delete stash %s?\n\n%s\n\n%s", tview.Escape(ref.Name),
			tview.Escape(ref.Subject), colorDanger.markup("This cannot be undone."))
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
				t.executeDelete(node, false)
			case 2:
				t.executeDelete(node, true)
			}
		})

	t.setupPrompt(page, prompt)
}

// renameRef 弹出输入框，重命名选中的本地分支或标签。
func (t *TUI) renameRef(node *tview.TreeNode) {
	if t.tasks.rename == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}

	var label, message, oldName string
	switch ref := node.GetReference().(type) {
	case core.Branch:
		if ref.Remote {
			t.statusDone("rename", "cannot rename remote branch: "+ref.Name)
			return
		}
		label = "Branch name "
		message = "Rename branch " + ref.Name
		oldName = ref.Name
	case core.Tag:
		label = "Tag name "
		message = "Rename tag " + ref.Name
		oldName = ref.Name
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
			t.executeRename(node, name)
		}
	})

	t.promptVisible = true
	t.openPopup(page, prompt, prompt)
}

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

// resetCommit 先弹窗选择 reset 模式，确认后把当前分支重置到选中的 commit。
func (t *TUI) resetCommit() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	commit, ok := t.actionCommit()
	if !ok {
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
func (t *TUI) rebaseCommit() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	base, ok := t.actionCommit()
	if !ok {
		return
	}

	message := fmt.Sprintf("Rebase %s onto %s?\n\n%s\n\n",
		tview.Escape(t.HeadRef), tview.Escape(base.ShortHash()), tview.Escape(base.Subject))

	message += colorMuted.markup("Local changes will be stashed and restored automatically.")

	const page = "rebase"

	prompt := tview.NewModal().
		SetText(message).
		AddButtons([]string{"Cancel", "Rebase"}).
		SetDoneFunc(func(buttonIndex int, _ string) {
			t.promptVisible = false
			t.closePopup(page)
			if buttonIndex == 1 {
				t.executeRebase(base)
			}
		})

	t.setupPrompt(page, prompt)
}

// rebaseCommitInteractive 先弹窗选择每个 commit 的动作，确认后执行 interactive rebase。
func (t *TUI) rebaseCommitInteractive() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.rebaseVisible || t.tasks.busy() {
		return
	}
	base, ok := t.actionCommit()
	if !ok {
		return
	}

	commits := rebaseCommits(t.AllCommits, t.HeadHash, base.Hash)
	if len(commits) == 0 {
		t.statusDone("commit", "no commits to rebase")
		return
	}

	popup := &rebasePopup{
		base:    base,
		commits: commits,
		actions: make([]core.RebaseAction, len(commits)),
	}
	for i := range popup.actions {
		popup.actions[i] = core.RebasePick
	}

	message := fmt.Sprintf("Rebase %s onto %s?\n\n%s",
		tview.Escape(t.HeadRef), tview.Escape(base.ShortHash()), tview.Escape(base.Subject))

	rebase := newRebaseForm(
		message,
		renderRebaseGraph(commits),
		popup.actions,
		t.selectedStyle,
		t.borderColor,
		t.borderFocusColor,
		t.moveRebaseCommit,
		t.cycleRebaseAction,
		t.closeRebaseInteractive,
		t.confirmRebaseInteractive,
	)

	t.rebasePopup = popup
	t.rebaseForm = rebase
	t.rebaseVisible = true
	t.openPopup("interactive-rebase", rebase.view, rebase.list)
}

// cycleRebaseAction 切换当前选中 commit 的 rebase 动作并刷新列表。
func (t *TUI) cycleRebaseAction(delta int) {
	if !t.rebaseVisible {
		return
	}
	t.rebasePopup.cycleAction(t.rebaseForm.list.CurrentItem(), delta)
	t.rebaseForm.SetActions(t.rebasePopup.actions)
	t.rebaseForm.ResetHint()
}

// moveRebaseCommit 把当前选中的 commit 上移或下移，并让选中项跟随它。
func (t *TUI) moveRebaseCommit(delta int) {
	if !t.rebaseVisible {
		return
	}
	row := t.rebaseForm.list.CurrentItem()
	target := t.rebasePopup.move(row, delta)
	if target == row {
		return
	}
	lines := renderRebaseGraph(t.rebasePopup.commits)
	t.rebaseForm.SetCommits(lines, t.rebasePopup.actions)
	t.rebaseForm.list.SetCurrentItem(target)
	t.rebaseForm.ResetHint()
}

// closeRebaseInteractive 关闭 interactive rebase 弹窗，把焦点还给 commit 列表。
func (t *TUI) closeRebaseInteractive() {
	if !t.rebaseVisible {
		return
	}
	t.rebasePopup = nil
	t.rebaseForm = nil
	t.rebaseVisible = false
	t.closePopup("interactive-rebase")
}

// confirmRebaseInteractive 校验动作后关闭弹窗并执行 interactive rebase。
func (t *TUI) confirmRebaseInteractive() {
	if !t.rebaseVisible {
		return
	}
	popup, form := t.rebasePopup, t.rebaseForm
	actions, err := popup.validateActions()
	if err != nil {
		form.SetErrorHint(err.Error())
		return
	}
	base := popup.base
	order := popup.order()
	t.closeRebaseInteractive()
	t.executeRebaseInteractive(base, actions, order)
}

// rewordCommit 先弹窗编辑提交信息，确认后改写选中的 commit。
func (t *TUI) rewordCommit() {
	if t.tasks.commit == nil || t.root == nil || t.popupVisible() || t.tasks.busy() {
		return
	}
	commit, ok := t.actionCommit()
	if !ok {
		return
	}

	popup := &rewordPopup{commit: commit}

	if message := rewordValidation(t.AllCommits, t.HeadHash, commit); message != "" {
		t.statusDone("commit", message)
		return
	}

	reword := newRewordForm(
		commit,
		t.selectedStyle,
		t.borderColor,
		t.borderFocusColor,
		t.closeReword,
		t.confirmReword,
	)
	t.rewordPopup = popup
	t.rewordForm = reword
	t.rewordVisible = true
	t.openPopup("reword", reword.view, reword.subject)
}

// closeReword 关闭 reword 弹窗，把焦点还给 commit 列表。
func (t *TUI) closeReword() {
	if !t.rewordVisible {
		return
	}
	t.rewordPopup = nil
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
	commit := t.rewordPopup.commit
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
func (t *TUI) mergeCommit() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	commit, ok := t.actionCommit()
	if !ok {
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
func (t *TUI) revertCommit() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	commit, ok := t.actionCommit()
	if !ok {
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
func (t *TUI) cherryPickCommit() {
	if t.tasks.commit == nil || t.root == nil || t.promptVisible || t.tasks.busy() {
		return
	}
	commit, ok := t.actionCommit()
	if !ok {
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

// openCommit 弹窗显示当前 commit 的完整信息；j/k、PgUp/PgDn 可滚动。
func (t *TUI) openCommit() {
	if t.root == nil || t.promptVisible || t.historyVisible || t.commitVisible {
		return
	}
	commit := t.CurrentCommit
	if commit.Hash == "" {
		return
	}

	view := newTextView()
	view.SetDynamicColors(true).
		SetScrollable(true).
		SetWrap(true).
		SetText(renderCommitFull(commit))

	view.SetTitle(" commit ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetFocusFunc(func() { t.setFocusBorder(view.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(view.Box, false) })

	// TextView 会用自己的背景色重刷内容区，边框也要单独设底色。
	view.SetBackgroundColor(colorPopup.cell)
	view.SetBorderStyle(tcell.StyleDefault.
		Foreground(t.borderFocusColor).
		Background(colorPopup.cell))

	// 弹窗铺满 mainPage 所在区域，左右各留 42 列、上下各留 15 行。
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 15, 0, false).
		AddItem(view, 0, 1, true).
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
		t.borderColor,
		t.borderFocusColor,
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
	t.openPopup("history", view.view, view.list)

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
	help.SetBackgroundColor(colorPopup.cell)

	hint := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignCenter).
		SetText(colorMuted.markup("j/k or ↑/↓ scroll · esc/q close"))
	hint.SetBackgroundColor(colorPopup.cell)

	// 提示固定在顶部，只有下面的快捷键列表随内容滚动；提示上下各留一行空行。
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 1, 0, false).
		AddItem(hint, 1, 0, false).
		AddItem(nil, 1, 0, false).
		AddItem(help, 0, 1, true)

	// Flex 默认不清理自身区域，nil 占位行会露出下面的主界面；
	// 换成普通 Box 后先铺满弹窗底色再画子项。
	body.Box = tview.NewBox()

	body.SetTitle(" keybindings ").
		SetTitleAlign(tview.AlignLeft).
		SetBorder(true).
		SetBorderPadding(0, 0, 1, 1).
		SetBackgroundColor(colorPopup.cell)
	body.SetBorderStyle(tcell.StyleDefault.
		Foreground(t.borderFocusColor).
		Background(colorPopup.cell))

	// 焦点在下面滚动的列表上，边框跟着它切换高亮。
	help.SetFocusFunc(func() { t.setFocusBorder(body.Box, true) }).
		SetBlurFunc(func() { t.setFocusBorder(body.Box, false) })

	// 左右按比例留白，窄终端下也能保留足够的说明宽度。
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 10, 0, false).
		AddItem(body, 0, 1, true).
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

// openConsole 打开 Debug 控制台，展示最近记录的状态信息。
func (t *TUI) openConsole() {
	if !t.Debug || t.root == nil || t.popupVisible() {
		return
	}

	view := newConsoleView(t.DebugLog, t.Repaint, t.borderFocusColor)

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
func (t *TUI) toggleOnlyMine() {
	t.OnlyMine = !t.OnlyMine
	t.setCommits(t.displayCommits())
}

// filteredCommits 返回按 RefSelection 和 OnlyMine 过滤后的提交：
// 只看 Include 分支可达的提交，并排除 Exclude 分支可达的提交，再按需只保留当前用户的提交；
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
	if t.OnlyMine {
		commits = core.FilterCommitsByUser(commits, t.User)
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
	filtered := len(t.RefSelection) > 0 || t.OnlyMine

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

// actionCommit 返回提交列表当前选中的、可执行提交操作的 commit。
// stash 行只用于查看，不能执行 reset / rebase 等提交操作。
func (t *TUI) actionCommit() (core.Commit, bool) {
	row := t.commitList.CurrentItem()
	if row < 0 || row >= len(t.Commits) {
		return core.Commit{}, false
	}
	commit := t.Commits[row]
	if commit.IsStash() {
		return core.Commit{}, false
	}
	return commit, true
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
	t.commitList.SetLines(renderGraph(commits, core.ComputeGraph(commits), true))
	// 刷新后 compare 可能已不存在（rebase/切分支），按 hash 重新确认。
	t.syncCompare()

	if len(commits) == 0 {
		t.CurrentCommit = core.Commit{}
		t.tasks.files.Cancel()
		t.statusCancel("files")
		t.commitInfo.SetText("")
		t.fileList.SetTitle(" commit files ")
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

// drawCommitBadges 在提交列表标题右侧画加粗的 S，表示只显示当前用户的提交。
func (t *TUI) drawCommitBadges(screen tcell.Screen) {
	if !t.OnlyMine || t.activeTab != tabCommit || t.popupVisible() {
		return
	}
	t.drawBadge(screen, t.commitList.Box, " M ")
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
	title := " commit files "
	var fileRoot *tview.TreeNode
	switch {
	case err != nil:
		fileRoot = tview.NewTreeNode("")
		fileRoot.AddChild(tview.NewTreeNode(colorDanger.markup("error") + " " + tview.Escape(err.Error())))
	case len(changes) == 0:
		title = " commit files (0) "
		fileRoot = tview.NewTreeNode("")
		fileRoot.AddChild(tview.NewTreeNode(colorMuted.markup("(no changes)")))
	default:
		title = fmt.Sprintf(" commit files (%d) ", len(changes))
		fileRoot = buildFileTree(changes, "", t.selectedStyle)
	}
	t.fileList.SetTitle(title)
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
		t.setDiffText(t.fileDiff, "diff", req.change, text, "diff failed: "+req.change.Path)
	case diff.Text == "":
		text := colorMuted.markup("(no diff)")
		t.setDiffText(t.fileDiff, "diff", req.change, text, "no diff: "+req.change.Path)
	default:
		t.setDiff(t.fileDiff, "diff", req.change, diff, message)
	}
}

// clearFileDiff 清空 diff 并让在途请求失效；Task 会取消对应的 git 进程。
func (t *TUI) clearFileDiff(message string) {
	t.tasks.diff.Cancel()
	t.clearDiff(t.fileDiff, "diff", message)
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
	t.changeList.SetTitle(fmt.Sprintf(" local changes (%d) ", len(changes)))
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
	t.changeList.SetTitle(" local changes ")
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
		t.setDiffText(t.changeDiff, "local-diff", req.change, text, "diff failed: "+req.change.Path)
	case diff.Text == "":
		text := colorMuted.markup("(no diff)")
		t.setDiffText(t.changeDiff, "local-diff", req.change, text, "no diff: "+req.change.Path)
	default:
		t.setDiff(t.changeDiff, "local-diff", req.change, diff, message)
	}
}

// clearLocalDiff 清空 diff 并让在途请求失效；Task 会取消对应的 git 进程。
func (t *TUI) clearLocalDiff(message string) {
	t.tasks.localDiff.Cancel()
	t.clearDiff(t.changeDiff, "local-diff", message)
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
func (t *TUI) setDiff(view *diffView, slot string, change core.FileChange, diff core.Diff, message string) {
	t.statusDone(slot, message)
	t.setDiffTitle(view, change)
	view.SetReference(change)
	view.SetDiff(diff)
}

// setDiffText 显示错误、空 diff 等非结构化文本。
func (t *TUI) setDiffText(view *diffView, slot string, change core.FileChange, text, message string) {
	t.statusDone(slot, message)
	t.setDiffTitle(view, change)
	view.SetReference(change)
	view.SetText(text)
}

// setDiffTitle 更新 diff 面板标题；文件变化时回到顶部。
func (t *TUI) setDiffTitle(view *diffView, change core.FileChange) {
	title := " file diff: " + tview.Escape(change.Path) + " "
	if view.GetTitle() != title {
		view.ScrollToBeginning()
	}
	view.SetTitle(title)
}

func (t *TUI) clearDiff(view *diffView, slot, message string) {
	t.statusDone(slot, message)
	view.SetTitle(" file diff ")
	view.SetReference(nil)
	if message == "" {
		view.SetText("")
	} else {
		view.SetText(colorMuted.markup("(" + tview.Escape(message) + ")"))
	}
	view.ScrollToBeginning()
}

// diffView 返回当前显示的 diff 面板；history 弹窗打开时返回弹窗内的 diff。
func (t *TUI) diffView() *diffView {
	if t.historyVisible {
		return t.historyView.diff
	}
	if t.activeTab == tabChange {
		return t.changeDiff
	}
	return t.fileDiff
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

// drawDiffBadges 在当前 diff 面板标题右侧画加粗的 W / S / A 提示。
func (t *TUI) drawDiffBadges(screen tcell.Screen) {
	view := t.diffView()
	if view == nil {
		return
	}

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
	if len(parts) == 0 {
		return
	}
	t.drawBadge(screen, view.Box, " "+strings.Join(parts, "")+" ")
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

// MARK: checkout

// executeCheckout 通过节点引用取分支或标签并强制执行，保证每次按空格都真正执行 git checkout。
func (t *TUI) executeCheckout(node *tview.TreeNode) {
	switch ref := node.GetReference().(type) {
	case core.Branch:
		t.tasks.checkout.Execute(checkoutRequest{repo: t.Repo, branch: ref})
	case core.Tag:
		t.tasks.checkout.Execute(checkoutRequest{repo: t.Repo, tag: ref})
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

// executeDelete 通过节点引用取分支、标签、stash 或 worktree 并强制执行，保证每次删除都真正执行 git 命令。
func (t *TUI) executeDelete(node *tview.TreeNode, force bool) {
	switch ref := node.GetReference().(type) {
	case core.Worktree:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, worktree: ref, force: force})
	case core.Branch:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, branch: ref, force: force})
	case core.Tag:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, tag: ref})
	case core.Stash:
		t.tasks.delete.Execute(deleteRequest{repo: t.Repo, stash: ref})
	}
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

// executeRename 通过节点引用取分支或标签并强制执行，保证每次重命名都真正执行 git 命令。
func (t *TUI) executeRename(node *tview.TreeNode, newName string) {
	switch ref := node.GetReference().(type) {
	case core.Branch:
		t.tasks.rename.Execute(renameRequest{repo: t.Repo, branch: ref, newName: newName})
	case core.Tag:
		t.tasks.rename.Execute(renameRequest{repo: t.Repo, tag: ref, newName: newName})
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

// startSyncSpinner 启动 ref 前面的点阵动画；已有动画时不重复启动。
func (t *TUI) startSyncSpinner(ref string) {
	t.syncRef = ref
	t.syncSpinner.start()
}

// stopSyncSpinner 停止动画并把正在同步的分支标记恢复成静止状态。
func (t *TUI) stopSyncSpinner() {
	// restore 仍需要 syncRef 定位节点，先停止再清空。
	t.syncSpinner.stop()
	t.syncRef = ""
}

// renderSyncIndicator 按当前动画帧更新正在同步的分支节点标记。
func (t *TUI) renderSyncIndicator() {
	if t.syncRef == "" {
		return
	}
	node := t.refNode(t.syncRef)
	if node == nil {
		return
	}
	branch, ok := node.GetReference().(core.Branch)
	if !ok {
		return
	}
	if t.hoverMarquee != nil && t.hoverMarquee.node == node {
		t.stopMarquee()
	}
	node.SetText(branchLabel(branch, t.RefSelection[branch.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame()))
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
		t.mainTabs.SetTitle(" " + t.Name + " ")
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
			if buttonIndex != 1 || t.worktreeList == nil {
				return
			}
			if node := findWorktreeNode(t.worktreeList.GetRoot(), worktree.Path); node != nil {
				t.executeDelete(node, true)
			}
		})

	t.setupPrompt(page, prompt)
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

// MARK: hover

// trackHover 按鼠标位置更新树列表的跑马灯：同一行内移动不重启，换行或离开树时停止；
// 新行要停留 hoverDelay 后才开始滚动，避免鼠标扫过时每行都触发。
func (t *TUI) trackHover(x, y int) {
	tree, node, _ := t.marqueeTreeAt(x, y)

	if m := t.hoverMarquee; m != nil {
		if m.x == x && m.y == y {
			return
		}
		if m.tree == tree && m.node == node {
			m.x, m.y = x, y
			return
		}
	}

	// 同一行内移动时保留倒计时，从进入这一行开始计算停留时间。
	if h := t.hover; h != nil && node != nil && h.tree == tree && h.node == node {
		h.x, h.y = x, y
		return
	}
	t.cancelHover()

	// 鼠标移动不会让 tview 自动重绘，停止后要主动刷一次才能恢复未滚动的文本。
	stopped := t.hoverMarquee != nil
	t.stopMarquee()
	if stopped {
		t.app.ForceDraw()
	}

	if node == nil || t.popupVisible() {
		return
	}
	t.scheduleHover(tree, node, x, y)
}

// scheduleHover 在鼠标停留 hoverDelay 后启动跑马灯；期间换行或离开会取消。
func (t *TUI) scheduleHover(tree *refTree, node *tview.TreeNode, x, y int) {
	h := &hover{tree: tree, node: node, x: x, y: y}
	t.hover = h
	h.timer = time.AfterFunc(hoverDelay, func() {
		t.app.QueueUpdateDraw(func() {
			if t.hover != h {
				return
			}
			t.hover = nil
			// 滚轮可以让指针下的行变化但不产生 MouseMove，位置要重新解析一次。
			current, level := marqueeNodeAt(tree, h.x, h.y)
			if current != h.node || t.popupVisible() {
				return
			}
			t.startMarquee(tree, current, h.x, h.y, level)
		})
	})
}

// cancelHover 取消还没到时间的跑马灯启动。
func (t *TUI) cancelHover() {
	if t.hover == nil {
		return
	}
	t.hover.timer.Stop()
	t.hover = nil
}

// marqueeTreeAt 返回指针所在的树列表及对应节点和层级；不在任何树列表内时返回 nil。
func (t *TUI) marqueeTreeAt(x, y int) (*refTree, *tview.TreeNode, int) {
	for _, tree := range []*refTree{t.refList, t.worktreeList} {
		if tree == nil || !tree.InRect(x, y) {
			continue
		}
		node, level := marqueeNodeAt(tree, x, y)
		return tree, node, level
	}
	return nil, nil, 0
}

// marqueeLabel 返回节点固定不动的图标 markup 和需要滚动的纯文本名字；
// 按节点的 reference 类型取对应的显示文本，分组标题和目录没有可滚动的名字。
func (t *TUI) marqueeLabel(node *tview.TreeNode) (string, string, bool, bool) {
	switch ref := node.GetReference().(type) {
	case core.Worktree:
		return worktreePrefix(ref), filepath.Base(ref.Path), ref.Current, true
	case core.Branch:
		prefix := branchPrefix(ref, t.RefSelection[ref.Name], t.HeadBranch, t.syncRef, t.syncSpinner.frame())
		isHead := isBranchHead(ref, t.HeadBranch)
		return prefix, refLabel(ref.LocalName()), isHead, true
	case core.Tag:
		return "", refLabel(ref.Name), false, true
	case core.Stash:
		return "", ref.Subject, false, true
	}
	return "", "", false, false
}

// startMarquee 在节点上启动跑马灯；内容在宽度内放得下时不启动。
func (t *TUI) startMarquee(tree *refTree, node *tview.TreeNode, x, y, level int) {
	prefix, name, bold, ok := t.marqueeLabel(node)
	if !ok {
		return
	}
	m := &hoverMarquee{tree: tree, node: node, x: x, y: y}
	if !m.begin(t, prefix, name, bold, level) {
		return
	}
	t.hoverMarquee = m
}

// stopMarquee 停止跑马灯并把节点文本恢复成未滚动的样子；
// 尚未启动的待定项也一并取消。
func (t *TUI) stopMarquee() {
	t.cancelHover()
	m := t.hoverMarquee
	if m == nil {
		return
	}
	t.hoverMarquee = nil
	m.stop()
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
