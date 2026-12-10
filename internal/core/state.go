package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// MARK: repo

// State 是 TUI/GUI 共用的仓库模型：仓库上下文加最近一次加载的仓库数据。
// 它不访问 git；读取由 GitXxx / LoadRefs 完成，写入由前端负责。
type State struct {
	// Repo 是本 State 对应的仓库上下文。
	Repo
	// Refs 是最近一次加载的仓库引用快照。
	Refs

	Commits       []Commit
	AllCommits    []Commit // 未经过滤的完整提交列表
	CurrentCommit Commit
	CompareCommit *Commit

	// LocalChanges 是最近一次成功加载的本地变更；nil 表示尚未加载或加载失败。
	LocalChanges []FileChange
	// CurrentChange 是本地变更列表当前选中的文件；目录、分组或无选中时为零值。
	CurrentChange FileChange
}

// NewState 打开 path 对应的仓库并加载初始 refs 与提交历史。
func NewState(ctx context.Context, path string) (State, error) {
	path = GitRoot(ctx, path)
	s := State{
		Repo: Repo{
			Path: path,
			Name: filepath.Base(path),
			User: GitUser(ctx, path),
		},
	}

	refs, err := LoadRefs(ctx, s.Repo)
	if err != nil {
		return State{}, err
	}

	commits, err := GitCommits(ctx, path)
	if err != nil {
		return State{}, err
	}

	s.Refs = refs
	s.Commits = commits
	s.AllCommits = commits
	return s, nil
}

// Repo 是一次仓库访问的固定上下文：工作区路径、展示名和当前用户。
// 后台任务按值复制它，等价于调度时的快照。
type Repo struct {
	Path string
	Name string
	User User
}

// WithWorktree 返回切换到 path 对应 worktree 的新 State，保留当前用户，仓库数据全部重置。
func (s *State) WithWorktree(path string) *State {
	return &State{
		Repo: Repo{
			Path: path,
			Name: filepath.Base(path),
			User: s.User,
		},
	}
}

// RepoGone 报告仓库工作区目录是否已经不存在。
// 只检查目录本身；主仓库的 .git 被删除但工作区目录仍在时不算消失。
func (s *State) RepoGone() bool {
	info, err := os.Stat(s.Path)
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

// LoadRefs 读取仓库的分支、标签、stash、工作区、HEAD 和未完成操作状态。
func LoadRefs(ctx context.Context, repo Repo) (Refs, error) {
	// 指纹先于数据读取：期间 refs 有变化时指纹偏旧，下次比较会再刷新一次，不会漏掉。
	snapshot, _ := GitRefsSnapshot(ctx, repo.Path)
	worktrees, err := GitWorktrees(ctx, repo.Path)
	if err != nil {
		return Refs{}, err
	}
	branches, err := GitBranches(ctx, repo.Path)
	if err != nil {
		return Refs{}, err
	}
	tags, err := GitTags(ctx, repo.Path)
	if err != nil {
		return Refs{}, err
	}
	stashes, err := GitStashes(ctx, repo.Path)
	if err != nil {
		return Refs{}, err
	}
	headRef, headBranch, headHash := GitHead(ctx, repo.Path)
	return Refs{
		Snapshot:      snapshot,
		Worktrees:     worktrees,
		Branches:      branches,
		Tags:          tags,
		Stashes:       stashes,
		HeadRef:       headRef,
		HeadHash:      headHash,
		HeadBranch:    headBranch,
		Rebasing:      GitRebaseInProgress(ctx, repo.Path),
		Merging:       GitMergeInProgress(ctx, repo.Path),
		Squashing:     GitSquashInProgress(ctx, repo.Path),
		Reverting:     GitRevertInProgress(ctx, repo.Path),
		CherryPicking: GitCherryPickInProgress(ctx, repo.Path),
	}, nil
}
