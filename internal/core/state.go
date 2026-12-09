package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MARK: state struct

// State 是 TUI 和后续 GUI 共用的数据与会话状态。
type State struct {
	// User 是 git config 中的当前用户。
	User User

	Repo     string
	RepoName string
	// HeadRef 是 HEAD 的展示名；detached 时可能是 tag 名或短 hash，不能用来判断分支是否已检出。
	HeadRef  string
	HeadHash string
	// HeadBranch 是 HEAD 指向的本地分支名；detached HEAD 时为空。
	HeadBranch string
	// Rebasing 表示仓库有未完成的 rebase（冲突解决中）。
	Rebasing bool
	// Merging 表示仓库有未完成的 merge（冲突解决中）。
	Merging bool
	// Squashing 表示 squash merge 已应用但尚未提交，通常是有冲突或自动提交失败。
	Squashing bool
	// Reverting 表示仓库有未完成的 revert（冲突解决中）。
	Reverting bool
	// CherryPicking 表示仓库有未完成的 cherry-pick（冲突解决中）。
	CherryPicking bool
	// Snapshot 是最近一次加载 refs 时的指纹，用于判断外部是否修改了 refs。
	Snapshot string

	// Worktrees 是仓库的全部工作区，主工作区排在最前面。
	Worktrees []Worktree
	Branches  []Branch
	Tags      []Tag
	Stashes   []Stash
	// RefSelection 记录各分支参与提交过滤的方式，key 为分支名；未出现表示不过滤。
	RefSelection map[string]RefSelectMode
	// OnlyMine 表示提交列表是否只显示当前用户的提交。
	OnlyMine bool

	Commits       []Commit
	AllCommits    []Commit // 未经过滤的完整提交列表
	CurrentCommit Commit
	CompareCommit *Commit

	// IgnoreWhitespace 表示 diff 是否忽略纯空白改动。
	IgnoreWhitespace bool
	// SideBySide 表示 diff 是否使用左右对照布局。
	SideBySide bool
	// ContextSize 是 diff 的 hunk 上下文行数。
	ContextSize int

	// Debug 表示启动时是否通过 --debug / -D 开启了调试模式。
	Debug bool
	// DebugLog 记录最近的调试信息；未开启调试时为 nil。
	DebugLog *DebugLog
	// Repaint 记录 Debug 模式下的重绘统计；未开启调试时为 nil。
	Repaint *RepaintStats
}

func NewState(ctx context.Context, args Args) (State, error) {
	s := State{
		IgnoreWhitespace: true,
		ContextSize:      DefaultDiffContextSize,
		Debug:            args.Debug,
	}
	if s.Debug {
		s.DebugLog = &DebugLog{}
		s.Repaint = &RepaintStats{}
	}

	path := GitRoot(ctx, args.Path)
	s.User = GitUser(ctx, path)
	s.Repo = path
	s.RepoName = filepath.Base(path)

	refs, err := s.Refs(ctx)
	if err != nil {
		return State{}, err
	}

	commits, err := s.History(ctx)
	if err != nil {
		return State{}, err
	}

	s.Worktrees = refs.Worktrees
	s.Branches = refs.Branches
	s.Tags = refs.Tags
	s.Stashes = refs.Stashes
	s.HeadRef = refs.HeadRef
	s.HeadHash = refs.HeadHash
	s.HeadBranch = refs.HeadBranch
	s.Rebasing = refs.Rebasing
	s.Merging = refs.Merging
	s.Squashing = refs.Squashing
	s.Reverting = refs.Reverting
	s.CherryPicking = refs.CherryPicking
	s.Snapshot = refs.Snapshot
	s.Commits = commits
	s.AllCommits = commits
	if args.HeadOnly {
		// 等同于在当前分支上按 y；detached HEAD 时没有对应的本地分支，不过滤。
		for _, branch := range s.Branches {
			if !branch.Remote && branch.Name == s.HeadBranch {
				s.RefSelection = map[string]RefSelectMode{branch.Name: RefSelectInclude}
				break
			}
		}
	}
	return s, nil
}

// WithWorktree 返回切换到 path 对应 worktree 的新 State，保留跨 worktree 的会话设置。
// 仓库相关的数据全部重置；旧 State 保持不变，因为后台任务可能仍持有它。
func (s *State) WithWorktree(path string) *State {
	worktrees := append([]Worktree(nil), s.Worktrees...)
	current := filepath.Clean(resolveSymlinks(path))
	for i := range worktrees {
		worktrees[i].Current = filepath.Clean(resolveSymlinks(worktrees[i].Path)) == current
	}

	return &State{
		User:             s.User,
		Repo:             path,
		RepoName:         filepath.Base(path),
		Worktrees:        worktrees,
		OnlyMine:         s.OnlyMine,
		IgnoreWhitespace: s.IgnoreWhitespace,
		SideBySide:       s.SideBySide,
		ContextSize:      s.ContextSize,
		Debug:            s.Debug,
		DebugLog:         s.DebugLog,
		Repaint:          s.Repaint,
	}
}

// RepoGone 报告仓库工作区目录是否已经不存在。
// 只检查目录本身；主仓库的 .git 被删除但工作区目录仍在时不算消失。
func (s *State) RepoGone() bool {
	info, err := os.Stat(s.Repo)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return !info.IsDir()
}

// MARK: refs

// RefSelectMode 表示分支参与提交过滤的方式；map 里没有的 key 视为不过滤。
type RefSelectMode int

const (
	RefSelectNone RefSelectMode = iota
	RefSelectInclude
	RefSelectExclude
)

// Refs 是仓库的分支、标签、stash 与 HEAD 快照。
type Refs struct {
	// Snapshot 是读取这组 refs 前的指纹，与 RefsSnapshot 比较可判断 refs 是否又被修改；
	// 读取失败时为空。
	Snapshot  string
	Worktrees []Worktree
	Branches  []Branch
	Tags      []Tag
	Stashes   []Stash
	// HeadRef 是 HEAD 的展示名；detached 时可能是 tag 名或短 hash，不能用来判断分支是否已检出。
	HeadRef  string
	HeadHash string
	// HeadBranch 是 HEAD 指向的本地分支名；detached HEAD 时为空。
	HeadBranch    string
	Rebasing      bool
	Merging       bool
	Squashing     bool
	Reverting     bool
	CherryPicking bool
}

// Refs 返回仓库的分支、标签、stash 与 HEAD 快照。
func (s *State) Refs(ctx context.Context) (Refs, error) {
	// 指纹先于数据读取：期间 refs 有变化时指纹偏旧，下次比较会再刷新一次，不会漏掉。
	snapshot, _ := GitRefsSnapshot(ctx, s.Repo)
	worktrees, err := GitWorktrees(ctx, s.Repo)
	if err != nil {
		return Refs{}, err
	}
	branches, err := GitBranches(ctx, s.Repo)
	if err != nil {
		return Refs{}, err
	}
	tags, err := GitTags(ctx, s.Repo)
	if err != nil {
		return Refs{}, err
	}
	stashes, err := GitStashes(ctx, s.Repo)
	if err != nil {
		return Refs{}, err
	}
	headRef, headBranch, headHash := GitHead(ctx, s.Repo)
	return Refs{
		Snapshot:      snapshot,
		Worktrees:     worktrees,
		Branches:      branches,
		Tags:          tags,
		Stashes:       stashes,
		HeadRef:       headRef,
		HeadHash:      headHash,
		HeadBranch:    headBranch,
		Rebasing:      GitRebaseInProgress(ctx, s.Repo),
		Merging:       GitMergeInProgress(ctx, s.Repo),
		Squashing:     GitSquashInProgress(ctx, s.Repo),
		Reverting:     GitRevertInProgress(ctx, s.Repo),
		CherryPicking: GitCherryPickInProgress(ctx, s.Repo),
	}, nil
}

// RefsSnapshot 返回分支、标签和 HEAD 的指纹。
func (s *State) RefsSnapshot(ctx context.Context) (string, error) {
	return GitRefsSnapshot(ctx, s.Repo)
}

// MARK: worktree

// CreateWorktree 在 path 创建 linked worktree；newBranch 为 true 时从 HEAD
// 新建 branch，否则检出已有的 branch。返回分支名。
func (s *State) CreateWorktree(ctx context.Context, path, branch string, newBranch bool) (string, error) {
	return GitCreateWorktree(ctx, s.Repo, path, branch, newBranch)
}

// DeleteWorktree 删除 linked worktree；主工作区由调用方拦截，force 为 true 时连同本地改动一起删除。
func (s *State) DeleteWorktree(ctx context.Context, worktree Worktree, force bool) error {
	return GitDeleteWorktree(ctx, s.Repo, worktree.Path, force)
}

// SetWorktreeLock 锁定或解锁 linked worktree；主工作区由调用方拦截。
func (s *State) SetWorktreeLock(ctx context.Context, worktree Worktree, locked bool) error {
	return GitSetWorktreeLock(ctx, s.Repo, worktree.Path, locked)
}

// MARK: branch

// CheckoutBranch 切换分支并返回实际检出的本地分支名。
func (s *State) CheckoutBranch(ctx context.Context, branch Branch) (string, error) {
	return GitCheckoutBranch(ctx, s.Repo, branch)
}

// CreateBranch 从 commit 创建并检出分支；commit 为 nil 时从 HEAD 创建。
func (s *State) CreateBranch(ctx context.Context, name string, commit *Commit) (string, error) {
	startPoint := ""
	if commit != nil {
		startPoint = commit.Hash
	}
	return GitCreateBranch(ctx, s.Repo, name, startPoint)
}

// DeleteBranch 删除本地分支；force 为 true 时删除未合并的分支。
func (s *State) DeleteBranch(ctx context.Context, branch Branch, force bool) error {
	return GitDeleteBranch(ctx, s.Repo, branch, force)
}

// DeleteRemoteBranch 在远端删除分支。
func (s *State) DeleteRemoteBranch(ctx context.Context, branch Branch) error {
	return GitDeleteRemoteBranch(ctx, s.Repo, branch)
}

// MARK: tag

// CheckoutTag 检出标签，HEAD 进入 detached 状态。
func (s *State) CheckoutTag(ctx context.Context, tag Tag) (string, error) {
	return GitCheckout(ctx, s.Repo, tag.Name)
}

// CreateTag 从 commit 创建轻量标签；commit 为 nil 时从 HEAD 创建。
func (s *State) CreateTag(ctx context.Context, name string, commit *Commit) (string, error) {
	startPoint := ""
	if commit != nil {
		startPoint = commit.Hash
	}
	return GitCreateTag(ctx, s.Repo, name, startPoint)
}

// DeleteTag 删除标签。
func (s *State) DeleteTag(ctx context.Context, tag Tag) error {
	return GitDeleteTag(ctx, s.Repo, tag)
}

// MARK: stash

// Stash 把本地改动保存为 stash 并返回 stash 名；没有可保存的改动时返回空串。
func (s *State) Stash(ctx context.Context, subject string, includeUntracked bool) (string, error) {
	return GitStashPush(ctx, s.Repo, subject, includeUntracked)
}

// DeleteStash 删除 stash。
func (s *State) DeleteStash(ctx context.Context, stash Stash) error {
	return GitDeleteStash(ctx, s.Repo, stash)
}

// ApplyStash 把 stash 应用到工作区并返回 stash 名；stash 本身保留。
func (s *State) ApplyStash(ctx context.Context, stash Stash) (string, error) {
	return GitApplyStash(ctx, s.Repo, stash)
}

// MARK: sync

// Pull 拉取当前分支的上游变更。
func (s *State) Pull(ctx context.Context) (string, error) {
	return GitPull(ctx, s.Repo)
}

// Push 推送当前分支到它的上游远端；force 为 true 时使用 --force-with-lease，
// track 为 true 时把远端分支设为当前分支的 upstream。
func (s *State) Push(ctx context.Context, force, track bool) (string, error) {
	return GitPush(ctx, s.Repo, force, track)
}

// Fetch 拉取远端引用。
func (s *State) Fetch(ctx context.Context) (string, error) {
	return GitFetch(ctx, s.Repo)
}

// FastForwardBranch 把本地分支快进到它的 upstream。
func (s *State) FastForwardBranch(ctx context.Context, branch Branch) error {
	return GitFastForwardBranch(ctx, s.Repo, branch)
}

// MARK: commits

// History 返回仓库的提交历史，并按 User 标记当前用户的提交。
func (s *State) History(ctx context.Context) ([]Commit, error) {
	commits, err := GitCommits(ctx, s.Repo)
	if err != nil {
		return nil, err
	}
	markMine(commits, s.User)
	return commits, nil
}

// userNamePattern 和 printablePattern 与 IntelliJ VcsUserUtil 一致：
// 两段式名字（John Doe、john.doe 等）统一成 "john doe"，其余可打印 ASCII 名字只转小写。
var (
	userNamePattern  = regexp.MustCompile(`^(\w+)[[:punct:]\s](\w+)$`)
	printablePattern = regexp.MustCompile(`^[ -~]*$`)
)

// userKey 按 IntelliJ VcsUserUtil.getNameInStandardForm 归一化名字。
func userKey(name string) string {
	if m := userNamePattern.FindStringSubmatch(name); m != nil {
		return strings.ToLower(m[1]) + " " + strings.ToLower(m[2])
	}
	if printablePattern.MatchString(name) {
		return strings.ToLower(name)
	}
	return name
}

// emailName 返回邮箱 @ 前的部分；没有 @ 或 @ 在开头时返回 false。
func emailName(email string) (string, bool) {
	at := strings.Index(email, "@")
	if at <= 0 {
		return "", false
	}
	return email[:at], true
}

// markMine 标记 commits 中作者是 user 本人的提交，规则同 Android Studio 的 User: me：
// 名字或邮箱 @ 前部分归一化后与 user.Name 相同的作者；
// 以及邮箱 @ 前部分与 user.Email 的相同、且邮箱已在前一组作者中出现过的作者。
// 作者按名字和小写邮箱区分。
func markMine(commits []Commit, user User) {
	seen := make(map[User]bool)
	var authors []User
	for _, commit := range commits {
		author := User{Name: commit.Author, Email: strings.ToLower(commit.Email)}
		if !seen[author] {
			seen[author] = true
			authors = append(authors, author)
		}
	}

	resolve := func(name string) []User {
		key := userKey(name)
		var users []User
		for _, author := range authors {
			local, ok := emailName(author.Email)
			if (author.Name != "" && userKey(author.Name) == key) || (ok && userKey(local) == key) {
				users = append(users, author)
			}
		}
		return users
	}

	me := make(map[User]bool)
	emails := make(map[string]bool)
	for _, author := range resolve(user.Name) {
		me[author] = true
		emails[author.Email] = true
	}
	// 只按邮箱 @ 前部分会把 ivan@a.com 和 ivan@b.com 当成同一个人，所以要求邮箱已经出现过。
	if local, ok := emailName(user.Email); ok {
		for _, author := range resolve(local) {
			if emails[author.Email] {
				me[author] = true
			}
		}
	}
	for i, commit := range commits {
		commits[i].Mine = me[User{Name: commit.Author, Email: strings.ToLower(commit.Email)}]
	}
}

// FileHistory 返回某个文件的提交历史。
func (s *State) FileHistory(ctx context.Context, path string) ([]Commit, error) {
	return GitFileHistory(ctx, s.Repo, path)
}

// commit op

// MARK: reset

// Reset 把当前分支重置到 commit。
func (s *State) Reset(ctx context.Context, commit Commit, mode ResetMode) (string, error) {
	return GitReset(ctx, s.Repo, commit, mode)
}

// MARK: rebase

// Rebase 把当前分支 rebase 到 commit。
func (s *State) Rebase(ctx context.Context, commit Commit) (string, error) {
	return GitRebase(ctx, s.Repo, commit)
}

// RebaseInteractive 以 commit 为基点执行 interactive rebase，actions 指定每个提交的动作，order 指定 todo 顺序。
func (s *State) RebaseInteractive(ctx context.Context, commit Commit, actions map[string]RebaseAction, order []string) (string, error) {
	return GitRebaseInteractive(ctx, s.Repo, commit, actions, order)
}

// Reword 改写 commit 的提交信息。
func (s *State) Reword(ctx context.Context, commit Commit, subject, description string) (string, error) {
	return GitReword(ctx, s.Repo, commit, subject, description)
}

// RebaseContinue 在冲突解决并暂存后继续 rebase。
func (s *State) RebaseContinue(ctx context.Context) (string, error) {
	return GitRebaseContinue(ctx, s.Repo)
}

// RebaseAbort 取消未完成的 rebase。
func (s *State) RebaseAbort(ctx context.Context) (string, error) {
	return GitRebaseAbort(ctx, s.Repo)
}

// MARK: merge

// Merge 把 commit 按 mode 合入当前分支。
func (s *State) Merge(ctx context.Context, commit Commit, mode MergeMode) (string, error) {
	return GitMerge(ctx, s.Repo, commit, mode)
}

// MergeContinue 在冲突解决并暂存后继续 merge。
func (s *State) MergeContinue(ctx context.Context) (string, error) {
	return GitMergeContinue(ctx, s.Repo)
}

// MergeAbort 取消未完成的 merge。
func (s *State) MergeAbort(ctx context.Context) (string, error) {
	return GitMergeAbort(ctx, s.Repo)
}

// MARK: squash

// SquashContinue 提交待完成的 squash。
func (s *State) SquashContinue(ctx context.Context) (string, error) {
	return GitSquashContinue(ctx, s.Repo)
}

// SquashAbort 取消待完成的 squash。
func (s *State) SquashAbort(ctx context.Context) (string, error) {
	return GitSquashAbort(ctx, s.Repo)
}

// MARK: revert

// Revert 生成一条撤销 commit 的新提交。
func (s *State) Revert(ctx context.Context, commit Commit) (string, error) {
	return GitRevert(ctx, s.Repo, commit)
}

// RevertContinue 在冲突解决并暂存后继续 revert。
func (s *State) RevertContinue(ctx context.Context) (string, error) {
	return GitRevertContinue(ctx, s.Repo)
}

// RevertAbort 取消未完成的 revert。
func (s *State) RevertAbort(ctx context.Context) (string, error) {
	return GitRevertAbort(ctx, s.Repo)
}

// MARK: cherry-pick

// CherryPick 把 commit 应用到当前分支。
func (s *State) CherryPick(ctx context.Context, commit Commit) (string, error) {
	return GitCherryPick(ctx, s.Repo, commit)
}

// CherryPickContinue 在冲突解决并暂存后继续 cherry-pick。
func (s *State) CherryPickContinue(ctx context.Context) (string, error) {
	return GitCherryPickContinue(ctx, s.Repo)
}

// CherryPickAbort 取消未完成的 cherry-pick。
func (s *State) CherryPickAbort(ctx context.Context) (string, error) {
	return GitCherryPickAbort(ctx, s.Repo)
}

// MARK: commit

// Commit 用 subject 和可选的 description 提交暂存区改动；amend 为 true 时改写 HEAD 提交。
func (s *State) Commit(ctx context.Context, subject, description string, amend bool) (string, error) {
	return GitCommit(ctx, s.Repo, subject, description, amend)
}

// MARK: changes

// Files 返回某个 commit 相对 compare 的文件变更列表；compare 为 nil 时相对第一个 parent。
func (s *State) Files(ctx context.Context, commit Commit, compare *Commit) ([]FileChange, error) {
	return GitCommitFiles(ctx, s.Repo, commit, compare)
}

// LocalFiles 返回暂存区、未暂存和未跟踪的全部本地变更。
func (s *State) LocalFiles(ctx context.Context) ([]FileChange, error) {
	return GitLocalChanges(ctx, s.Repo)
}

// change op

// MARK: stage

// Stage 把变更加入暂存区。
func (s *State) Stage(ctx context.Context, changes []FileChange) error {
	return GitStage(ctx, s.Repo, changes)
}

// Unstage 把变更移回工作区。
func (s *State) Unstage(ctx context.Context, changes []FileChange) error {
	return GitUnstage(ctx, s.Repo, changes)
}

// Discard 丢弃单个文件的改动。
func (s *State) Discard(ctx context.Context, change FileChange) error {
	return GitDiscard(ctx, s.Repo, change)
}

// MARK: partial-stage

// ApplyLines 暂存 change 中选中的行；change 已暂存时把这些行移回工作区。
func (s *State) ApplyLines(ctx context.Context, change FileChange, lines []LineRef) error {
	return GitApplyLines(ctx, s.Repo, change, lines)
}

// DiscardLines 丢弃 change 中选中的行；已暂存的改动会同时从索引和工作区重置回 HEAD。
func (s *State) DiscardLines(ctx context.Context, change FileChange, lines []LineRef) error {
	return GitDiscardLines(ctx, s.Repo, change, lines)
}

// MARK: diff

// Diff 返回单个文件的 diff。
// compare 为 nil 时相对第一个 parent；options 控制空白忽略、布局和宽度。
func (s *State) Diff(ctx context.Context, commit Commit, compare *Commit, change FileChange, options DiffOptions) (Diff, error) {
	return GitFileDiff(ctx, s.Repo, commit, compare, change, options)
}

// LocalDiff 返回本地单个文件的 diff。
// options 控制空白忽略、布局和宽度。
func (s *State) LocalDiff(ctx context.Context, change FileChange, options DiffOptions) (Diff, error) {
	return GitLocalFileDiff(ctx, s.Repo, change, options)
}

// MARK: other

// OpenFile 使用系统默认应用打开仓库内的文件（仅支持 macOS）。
// 文件不存在或不是普通文件时直接返回错误，避免把目录交给 open。
func (s *State) OpenFile(path string) error {
	abs, err := filepath.Abs(filepath.Join(s.Repo, path))
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file: %s", path)
	}

	cmd := exec.Command("open", abs)
	if err := cmd.Start(); err != nil {
		return err
	}
	// open 会立即交给 LaunchServices；单独回收进程，避免阻塞事件循环或留下僵尸进程。
	go cmd.Wait()
	return nil
}

/** DEBUG */

// AppendDebugLog 记录一条调试信息；仅在 Debug 为 true 时保留最近 debugLogLimit 条。
func (s *State) AppendDebugLog(message string) {
	if !s.Debug {
		return
	}
	if s.DebugLog == nil {
		s.DebugLog = &DebugLog{}
	}
	s.DebugLog.Append(message)
}

// RecordRepaintRequest 记录一次绘制请求；仅在 Debug 为 true 时生效。
func (s *State) RecordRepaintRequest(at time.Time, skipped bool) {
	if !s.Debug {
		return
	}
	s.repaintStats().Request(at, skipped)
}

// RecordRepaintFrame 记录一帧实际绘制；仅在 Debug 为 true 时生效。
func (s *State) RecordRepaintFrame(start, drawn, flushed time.Time) {
	if !s.Debug {
		return
	}
	s.repaintStats().Frame(start, drawn, flushed)
}

// repaintStats 返回重绘统计，未初始化时补上。
func (s *State) repaintStats() *RepaintStats {
	if s.Repaint == nil {
		s.Repaint = &RepaintStats{}
	}
	return s.Repaint
}
