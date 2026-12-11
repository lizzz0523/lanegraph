package tui

import (
	"path/filepath"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"
)

// 每个请求都带上调度时的仓库上下文（按值复制）：后台执行时只使用快照里的仓库路径，
// 不读取会随 worktree 切换变化的 t.State。
type refsRequest struct{ repo core.Repo }

type commitsRequest struct{ repo core.Repo }

type filesRequest struct {
	repo    core.Repo
	commit  core.Commit
	compare *core.Commit
}

type diffRequest struct {
	repo    core.Repo
	commit  core.Commit
	change  core.FileChange
	compare *core.Commit
	options core.DiffOptions
}

type localFilesRequest struct{ repo core.Repo }

type localDiffRequest struct {
	repo    core.Repo
	change  core.FileChange
	options core.DiffOptions
}

type historyRequest struct {
	repo core.Repo
	path string
}

type historyDiffRequest struct {
	repo    core.Repo
	commit  core.Commit
	change  core.FileChange
	options core.DiffOptions
}

type checkoutRequest struct {
	repo   core.Repo
	branch core.Branch
	tag    core.Tag
}

// name 返回 task key 和进行中文案使用的名字。
func (r checkoutRequest) name() string {
	if r.tag.Name != "" {
		return r.tag.Name
	}
	return r.branch.Name
}

// createOp 是新建引用或工作区操作类型。
type createOp uint8

const (
	opCreateWorktree createOp = iota
	opCreateBranch
	opCreateTag
)

type createRequest struct {
	repo      core.Repo
	op        createOp
	name      string
	commit    *core.Commit // nil 表示从 HEAD 创建
	path      string       // 仅 worktree 使用
	newBranch bool         // 仅 worktree 使用
}

// deleteRequest 是一次删除引用操作；force 仅对本地分支生效。
type deleteRequest struct {
	repo     core.Repo
	worktree core.Worktree
	branch   core.Branch
	tag      core.Tag
	stash    core.Stash
	force    bool
}

// name 返回 task key 和状态栏文案使用的名字。
func (r deleteRequest) name() string {
	switch {
	case r.worktree.Path != "":
		return filepath.Base(r.worktree.Path)
	case r.tag.Name != "":
		return r.tag.Name
	case r.stash.Name != "":
		return r.stash.Name
	default:
		return r.branch.Name
	}
}

// renameRequest 是一次重命名引用操作，支持本地分支和标签。
type renameRequest struct {
	repo    core.Repo
	branch  core.Branch
	tag     core.Tag
	newName string
}

// name 返回 task key 和状态栏文案使用的原引用名。
func (r renameRequest) name() string {
	if r.tag.Name != "" {
		return r.tag.Name
	}
	return r.branch.Name
}

// stashRequest 是一次创建 stash 操作；subject 留空时使用 git 默认说明。
type stashRequest struct {
	repo             core.Repo
	subject          string
	includeUntracked bool
	files            int // 状态栏提示用：本次 stash 的文件数
}

// applyRequest 是一次应用 stash 操作；stash 应用后仍保留。
type applyRequest struct {
	repo  core.Repo
	stash core.Stash
}

// name 返回 task key 和状态栏文案使用的名字。
func (r applyRequest) name() string {
	return r.stash.Name
}

// syncOp 是远程同步操作类型。
type syncOp uint8

const (
	opPull syncOp = iota
	opPush
	opPushForce
	opFetch
	opFastForward
)

type syncOpRequest struct {
	repo   core.Repo
	op     syncOp
	track  bool        // 仅 push 使用：同时把远端分支设为 upstream
	branch core.Branch // 仅 fast-forward 使用：要快进的本地分支
}

// commitOp 是 commit 列表上的操作类型。
type commitOp uint8

const (
	opReset commitOp = iota
	opRebase
	opRebaseInteractive
	opReword
	opRebaseContinue
	opRebaseAbort
	opMerge
	opMergeContinue
	opMergeAbort
	opSquashContinue
	opSquashAbort
	opRevert
	opRevertContinue
	opRevertAbort
	opCherryPick
	opCherryPickContinue
	opCherryPickAbort
	opCommit
)

type commitOpRequest struct {
	repo          core.Repo
	op            commitOp
	commit        core.Commit
	resetMode     core.ResetMode               // 仅 reset 使用
	mergeMode     core.MergeMode               // 仅 merge 使用
	rebaseActions map[string]core.RebaseAction // 仅 interactive rebase 使用
	rebaseOrder   []string                     // 仅 interactive rebase 使用，按 todo 顺序排列
	subject       string                       // 仅 commit / reword 使用
	description   string                       // 仅 commit / reword 使用
	amend         bool                         // 仅 commit 使用
}

// changeOp 是本地变更列表上的操作类型。
type changeOp uint8

const (
	opStage changeOp = iota
	opUnstage
	opStageLines
	opUnstageLines
	opDiscard
	opDiscardLines
)

// changeOpRequest 是一次本地变更操作；stage/unstage 可针对目录下的多个文件，
// stageLines/unstageLines/discardLines 只处理单个文件，lines 是选中的改动行，
// discard 只对单个文件生效（changes 长度为 1）。
type changeOpRequest struct {
	repo    core.Repo
	op      changeOp
	changes []core.FileChange
	path    string         // 状态栏文案：单文件为文件路径，目录为目录路径
	lines   []core.LineRef // stageLines/unstageLines 选中的改动行
}

// worktreeLockRequest 是一次锁定/解锁 worktree 操作。
type worktreeLockRequest struct {
	repo     core.Repo
	worktree core.Worktree
	locked   bool
}

// name 返回 task key 和状态栏文案使用的名字。
func (r worktreeLockRequest) name() string {
	return filepath.Base(r.worktree.Path)
}

// worktreeSwitchRequest 是一次 worktree 切换：用 repo 在后台读取新 worktree 的数据。
// deleteWorktree.Path 非空时表示数据就绪后先删除该 worktree，再一次性上屏。
type worktreeSwitchRequest struct {
	repo           core.Repo
	deleteWorktree core.Worktree
}

// worktreeSwitchResult 是切换 worktree 时要一次性应用到界面的数据。
type worktreeSwitchResult struct {
	refs       core.Refs
	commits    []core.Commit
	commitsErr error
	changes    []core.FileChange
	changesErr error
	// deleteErr 是删除 worktree 的结果；ErrWorktreeDirty 由调用方弹窗确认强制删除。
	deleteErr error
}

// tasks 汇总 TUI 使用的全部异步任务。
type tasks struct {
	refs    *async.Task[core.Refs, refsRequest]
	commits *async.Task[[]core.Commit, commitsRequest]

	diff  *async.Task[core.Diff, diffRequest]
	files *async.Task[[]core.FileChange, filesRequest]

	localDiff  *async.Task[core.Diff, localDiffRequest]
	localFiles *async.Task[[]core.FileChange, localFilesRequest]

	fileHistory     *async.Task[[]core.Commit, historyRequest]
	fileHistoryDiff *async.Task[core.Diff, historyDiffRequest]

	// 操作任务不缓存，每次 Execute 都会真正执行；它们都标记为 Exclusive，
	// 由 busy 统一判断，避免多个 git 写命令并发。
	checkout *async.Task[string, checkoutRequest]
	create   *async.Task[string, createRequest]
	delete   *async.Task[string, deleteRequest]
	rename   *async.Task[string, renameRequest]
	stash    *async.Task[string, stashRequest]
	apply    *async.Task[string, applyRequest]
	sync     *async.Task[string, syncOpRequest]
	commit   *async.Task[string, commitOpRequest]
	change   *async.Task[string, changeOpRequest]

	// worktreeLock 和 worktreeSwitch 都围绕 worktree：前者锁定/解锁，
	// 后者预加载新 worktree 的数据，成功后再一次性切换 State 和界面。
	worktreeLock   *async.Task[string, worktreeLockRequest]
	worktreeSwitch *async.Task[worktreeSwitchResult, worktreeSwitchRequest]
}

func (ts *tasks) all() []async.TaskHandle {
	return []async.TaskHandle{
		ts.refs,
		ts.commits,
		ts.diff,
		ts.files,
		ts.localDiff,
		ts.localFiles,
		ts.fileHistory,
		ts.fileHistoryDiff,
		ts.checkout,
		ts.create,
		ts.delete,
		ts.rename,
		ts.stash,
		ts.apply,
		ts.sync,
		ts.commit,
		ts.change,
		ts.worktreeLock,
		ts.worktreeSwitch,
	}
}

// busy 表示是否有参与全局互斥的操作正在执行。
func (ts *tasks) busy() bool {
	for _, task := range ts.all() {
		if task.Exclusive() && task.Running() {
			return true
		}
	}
	return false
}

func (ts *tasks) wait() {
	for _, task := range ts.all() {
		task.Wait()
	}
}

// reset 丢弃全部缓存并取消在途请求，用于仓库整体切换后重新加载。
func (ts *tasks) reset() {
	for _, task := range ts.all() {
		task.Reset()
	}
}

func (ts *tasks) close() {
	for _, task := range ts.all() {
		task.Close()
	}
}
