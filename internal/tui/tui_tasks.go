package tui

import (
	"context"
	"fmt"
	"slices"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"
)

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
			diff, err := core.GitFileDiff(ctx, req.repo.Path, req.commit, req.compare, req.change, req.options)
			return renderDiff(ctx, t.images, diff, err)
		},
		Valid: func(diff core.Diff) bool {
			return t.images == nil || !t.images.Enabled() || t.images.ReadyOrFailed(diff.Image)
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
			diff, err := core.GitLocalFileDiff(ctx, req.repo.Path, req.change, req.options)
			return renderDiff(ctx, t.images, diff, err)
		},
		Valid: func(diff core.Diff) bool {
			return t.images == nil || !t.images.Enabled() || t.images.ReadyOrFailed(diff.Image)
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
			diff, err := core.GitFileDiff(ctx, req.repo.Path, req.commit, nil, req.change, req.options)
			return renderDiff(ctx, t.images, diff, err)
		},
		Valid: func(diff core.Diff) bool {
			return t.images == nil || !t.images.Enabled() || t.images.ReadyOrFailed(diff.Image)
		},
		Post:      post,
		OnRunning: t.showHistoryDiffRunning,
		OnResult:  t.showHistoryDiff,
	})

	t.tasks.checkout = async.New(async.Config[string, checkoutRequest]{
		Key: func(req checkoutRequest) string { return req.name() },
		Run: func(ctx context.Context, req checkoutRequest) (string, error) {
			if req.tag.Name != "" {
				return core.GitCheckoutTag(ctx, req.repo.Path, req.tag)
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
