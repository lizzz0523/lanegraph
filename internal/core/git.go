package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/lizzz0523/lanegraph/internal/diff"
)

// MARK: repo info

// shortHash 返回 7 位短 hash。
func shortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

// GitRoot 返回仓库根目录；repo 不在 git 仓库内时返回原路径。
// 路径类 git 命令都以仓库根目录为基准，从子目录启动时也要统一到根目录。
func GitRoot(ctx context.Context, repo string) string {
	root, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--show-toplevel")
	if err != nil || root == "" {
		return repo
	}
	return root
}

// GitHead 返回 HEAD 的显示名、当前检出的本地分支名和 hash。
// HEAD 在分支上时显示名和分支名都是分支名；detached 时分支名为空，
// 显示名优先用指向该提交的 tag，没有 tag 则用短 hash。
func GitHead(ctx context.Context, repo string) (string, string, string) {
	hash, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "HEAD")

	// HEAD 指向分支时直接显示分支名。
	// 不能用 symbolic-ref --short：分支和 tag 同名时它返回 heads/v1 这种歧义名。
	if ref, err := gitOutputTrimmed(ctx, repo, "symbolic-ref", "-q", "HEAD"); err == nil && ref != "" {
		if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok && branch != "" {
			return branch, branch, hash
		}
	}
	// detached HEAD：优先显示指向该提交的 tag。
	// for-each-ref --points-at 不会解引用 annotated tag，改用 git tag 才能匹配。
	// 这里不能回退到指向同一提交的本地分支，否则 UI 会把它当成已检出的分支。
	if tags, err := gitOutputTrimmed(ctx, repo, "tag", "--points-at", "HEAD"); err == nil && tags != "" {
		if ref, _, _ := strings.Cut(tags, "\n"); ref != "" {
			return ref, "", hash
		}
	}
	// 没有 tag 可显示时回退到 7 位短 hash
	if hash != "" {
		return shortHash(hash), "", hash
	}
	return "HEAD", "", ""
}

// User 是一个提交作者或当前用户的身份。
type User struct {
	Name  string
	Email string
}

// GitUser 返回 git config 中生效的 user.name 和 user.email；未设置的项为空。
func GitUser(ctx context.Context, repo string) User {
	name, _ := gitOutputTrimmed(ctx, repo, "config", "--get", "user.name")
	email, _ := gitOutputTrimmed(ctx, repo, "config", "--get", "user.email")
	return User{Name: name, Email: email}
}

// GitDir 返回仓库的 git 元数据目录；linked worktree、submodule 下也能正确定位。
func GitDir(ctx context.Context, repo string) (string, error) {
	dir, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", fmt.Errorf("git rev-parse git-dir error: %w", gitStderr(err))
	}
	if dir == "" {
		return "", fmt.Errorf("git rev-parse git-dir error: empty output")
	}
	return filepath.Clean(dir), nil
}

// GitTrackedDirs 返回需要监听的目录（绝对路径，含仓库根目录）：
// 已跟踪文件所在的目录及其所有祖先目录，用于及时发现新建的未跟踪文件；
// 不含 ignored 目录，避免监听 node_modules 这类大目录。
func GitTrackedDirs(ctx context.Context, repo string) ([]string, error) {
	output, err := gitOutput(ctx, repo, nil, "ls-files", "-z")
	if err != nil {
		return nil, fmt.Errorf("git ls-files error: %w", gitStderr(err))
	}

	dirs := map[string]struct{}{filepath.Clean(repo): {}}
	for _, path := range strings.Split(output, "\x00") {
		if path == "" {
			continue
		}
		// 同时加入所有祖先目录，才能及时发现这些目录里新建的未跟踪文件。
		dir := filepath.Dir(filepath.FromSlash(path))
		for {
			abs := repo
			if dir != "." {
				abs = filepath.Join(repo, dir)
			}
			dirs[filepath.Clean(abs)] = struct{}{}
			if dir == "." {
				break
			}
			dir = filepath.Dir(dir)
		}
	}

	result := make([]string, 0, len(dirs))
	for dir := range dirs {
		result = append(result, dir)
	}
	sort.Strings(result)
	return result, nil
}

// GitIgnoredDirs 返回被 gitignore 规则完整忽略的目录（绝对路径）。
// FSEvents 会递归监听整个工作区，用它过滤 ignored 目录里的事件；
// 只返回目录，tracked 目录里被忽略的文件仍按现有行为触发事件。
func GitIgnoredDirs(ctx context.Context, repo string) ([]string, error) {
	output, err := gitOutput(ctx, repo, nil, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return nil, fmt.Errorf("git ls-files error: %w", gitStderr(err))
	}

	dirs := make([]string, 0)
	for _, path := range strings.Split(output, "\x00") {
		// --directory 会把“整个目录都被忽略”折叠成 dir/，文件条目不带斜杠。
		if path == "" || !strings.HasSuffix(path, "/") {
			continue
		}
		dirs = append(dirs, filepath.Clean(filepath.Join(repo, filepath.FromSlash(path))))
	}
	sort.Strings(dirs)
	return dirs, nil
}

// MARK: worktree

// Worktree 是 git worktree list 中的一条工作区记录。
type Worktree struct {
	// Path 是工作区根目录的绝对路径。
	Path string
	// Current 表示这是当前进程所在的工作区。
	Current bool
	// Locked 表示工作区被 git worktree lock 锁定，防止被 prune 或 remove。
	Locked bool
	// Branch 是工作区检出的本地分支名；detached HEAD 或 bare 时为空。
	Branch string
}

// GitWorktrees 返回仓库的全部工作区，主工作区排在最前面。
// porcelain 里每个工作区以 worktree 行给出路径，branch 行给出检出的本地分支，
// locked 行表示锁定；其余行与展示无关，跳过。
func GitWorktrees(ctx context.Context, repo string) ([]Worktree, error) {
	output, err := gitOutput(ctx, repo, nil, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("git worktree list error: %w", gitStderr(err))
	}

	// 路径可能带符号链接（macOS 的 /var 与 /private/var）或在大小写不敏感文件系统上
	// 大小写不同，优先用 os.SameFile 比较，目录不存在时退回规范路径字符串比较。
	current := filepath.Clean(resolveSymlinks(repo))
	currentInfo, currentErr := os.Stat(repo)

	var worktrees []Worktree
	for line := range strings.Lines(output) {
		line = strings.TrimRight(line, "\r\n")
		if path, ok := strings.CutPrefix(line, "worktree "); ok {
			if path == "" {
				continue
			}
			isCurrent := filepath.Clean(resolveSymlinks(path)) == current
			if currentErr == nil {
				if info, err := os.Stat(path); err == nil {
					isCurrent = os.SameFile(currentInfo, info)
				}
			}
			worktrees = append(worktrees, Worktree{
				Path:    path,
				Current: isCurrent,
			})
			continue
		}
		if len(worktrees) == 0 {
			continue
		}
		// branch 行形如 branch refs/heads/foo，记录的是工作区检出的本地分支。
		if branch, ok := strings.CutPrefix(line, "branch "); ok {
			worktrees[len(worktrees)-1].Branch = strings.TrimPrefix(branch, "refs/heads/")
			continue
		}
		// locked 行可能带原因（locked <reason>），标记到上一条工作区。
		if line == "locked" || strings.HasPrefix(line, "locked ") {
			worktrees[len(worktrees)-1].Locked = true
		}
	}
	return worktrees, nil
}

// GitCreateWorktree 在 path 创建 linked worktree；newBranch 为 true 时从 HEAD
// 新建 branch，否则检出已有的 branch。返回分支名。
func GitCreateWorktree(ctx context.Context, repo, path, branch string, newBranch bool) (string, error) {
	args := []string{"worktree", "add"}
	if newBranch {
		args = append(args, "-b", branch)
	}
	args = append(args, path)
	if !newBranch {
		args = append(args, branch)
	}
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return "", fmt.Errorf("git worktree add error: %w", gitStderr(err))
	}
	return branch, nil
}

// ErrWorktreeDirty 表示 worktree 有未提交改动或未跟踪文件，需要用户确认强制删除。
var ErrWorktreeDirty = errors.New("worktree has local changes")

// GitDeleteWorktree 删除 linked worktree；主工作区由调用方拦截。
// 内部使用 git worktree remove；force 为 true 时连同本地改动一起删除。
func GitDeleteWorktree(ctx context.Context, repo, path string, force bool) error {
	if !force {
		dirty, err := gitWorktreeDirty(ctx, path)
		if err != nil {
			return err
		}
		if dirty {
			return ErrWorktreeDirty
		}
	}

	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, path)
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return fmt.Errorf("git worktree remove error: %w", gitStderr(err))
	}
	return nil
}

// GitSetWorktreeLock 锁定或解锁 linked worktree；主工作区由调用方拦截。
// locked 为 true 时执行 git worktree lock，否则执行 unlock。
func GitSetWorktreeLock(ctx context.Context, repo, path string, locked bool) error {
	action := "lock"
	if !locked {
		action = "unlock"
	}
	if _, err := gitOutput(ctx, repo, nil, "worktree", action, path); err != nil {
		return fmt.Errorf("git worktree %s error: %w", action, gitStderr(err))
	}
	return nil
}

// gitWorktreeDirty 判断 worktree 是否有未提交改动或未跟踪文件。
func gitWorktreeDirty(ctx context.Context, path string) (bool, error) {
	output, err := gitOutput(ctx, path, nil, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return false, fmt.Errorf("git status error: %w", gitStderr(err))
	}
	return strings.TrimSpace(output) != "", nil
}

// MARK: branch

type Branch struct {
	Name   string
	Hash   string
	Remote bool
	// RemoteName 是远端分支所属的 remote（如 origin）；本地分支为空。
	// 用于把 origin/foo 这类远端分支映射到同名本地分支 foo。
	RemoteName string
}

// LocalName 返回分支对应的本地分支名：本地分支返回自身，
// 远端分支去掉 remote 前缀（如 origin/foo → foo）。
func (b Branch) LocalName() string {
	if !b.Remote {
		return b.Name
	}
	if b.RemoteName != "" && strings.HasPrefix(b.Name, b.RemoteName+"/") {
		return strings.TrimPrefix(b.Name, b.RemoteName+"/")
	}
	// RemoteName 缺失时退化为去掉第一段。
	if _, rest, ok := strings.Cut(b.Name, "/"); ok {
		return rest
	}
	return b.Name
}

func GitBranches(ctx context.Context, repo string) ([]Branch, error) {
	// 本地 + 远端分支；按提交时间倒序，最新改动的排在前面
	refs, err := gitOutputTrimmed(ctx, repo, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname)%00%(refname:short)%00%(objectname)%00%(symref)",
		"refs/heads", "refs/remotes")
	if err != nil {
		return nil, fmt.Errorf("git for-each-ref error: %w", err)
	}

	var branches []Branch
	for line := range strings.Lines(refs) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\x00")
		// %(symref) 非空表示符号引用（如 origin/HEAD）；
		// 它的 short name 是 origin，不跳过会多出一条假分支
		if len(parts) != 4 || parts[3] != "" {
			continue
		}

		branch := Branch{
			Name:   parts[1],
			Hash:   parts[2],
			Remote: strings.HasPrefix(parts[0], "refs/remotes/"),
		}
		if branch.Remote {
			// 用完整 refname 解析 remote，分支名里带 / 时也能正确去掉前缀
			if remote, _, ok := strings.Cut(strings.TrimPrefix(parts[0], "refs/remotes/"), "/"); ok {
				branch.RemoteName = remote
			}
		}
		branches = append(branches, branch)
	}
	return branches, nil
}

// GitCreateBranch 从 startPoint 创建并检出分支；startPoint 为空时从 HEAD 创建。
// 返回新建的分支名。
func GitCreateBranch(ctx context.Context, repo, name, startPoint string) (string, error) {
	args := []string{"checkout", "-b", name}
	if startPoint != "" {
		args = append(args, startPoint)
	}
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return "", fmt.Errorf("git checkout error: %w", gitStderr(err))
	}
	return name, nil
}

// GitDeleteBranch 删除本地分支；force 为 true 时用 -D 删除未合并的分支。
func GitDeleteBranch(ctx context.Context, repo string, branch Branch, force bool) error {
	flag := "-d"
	if force {
		flag = "-D"
	}
	if _, err := gitOutput(ctx, repo, nil, "branch", flag, branch.Name); err != nil {
		return fmt.Errorf("git branch delete error: %w", gitStderr(err))
	}
	return nil
}

// GitDeleteRemoteBranch 在远端删除 branch 对应的分支。
func GitDeleteRemoteBranch(ctx context.Context, repo string, branch Branch) error {
	if branch.RemoteName == "" {
		return fmt.Errorf("unknown remote for branch: %s", branch.Name)
	}
	if _, err := gitOutput(ctx, repo, gitRemoteEnv(), "push", branch.RemoteName, "--delete", branch.LocalName()); err != nil {
		return fmt.Errorf("git push error: %w", gitStderr(err))
	}
	return nil
}

// GitRenameBranch 重命名本地分支；目标分支已存在时报错而不覆盖。返回新分支名。
func GitRenameBranch(ctx context.Context, repo string, branch Branch, newName string) (string, error) {
	if branch.Remote {
		return "", fmt.Errorf("cannot rename remote branch: %s", branch.Name)
	}
	if branch.Name == newName {
		return newName, nil
	}
	flag := "-m"
	// 大小写不敏感文件系统上，仅大小写不同的旧/新松散引用共用同一路径，
	// git branch -m 会误判目标已存在；先精确确认无同名分支，再使用 -M 完成重命名。
	if strings.EqualFold(branch.Name, newName) {
		exists, err := gitRefExists(ctx, repo, "refs/heads/"+newName)
		if err != nil {
			return "", fmt.Errorf("git branch rename error: %w", err)
		}
		if exists {
			return "", fmt.Errorf("git branch rename error: a branch named %q already exists", newName)
		}
		flag = "-M"
	}
	if _, err := gitOutput(ctx, repo, nil, "branch", flag, "--", branch.Name, newName); err != nil {
		return "", fmt.Errorf("git branch rename error: %w", gitStderr(err))
	}

	// 大小写不敏感文件系统上，已有仅大小写不同的目录（如 feat/ 之于 Feat/x）时，
	// 新松散引用会落进该目录，读回的分支名与 newName 不一致；此时改回原名并报错。
	// 校验与回滚不随 ctx 取消，避免停在半完成状态。
	cleanupCtx := context.WithoutCancel(ctx)
	exists, err := gitRefExists(cleanupCtx, repo, "refs/heads/"+newName)
	if err != nil {
		return "", fmt.Errorf("git branch rename error: %w", err)
	}
	if !exists {
		err := fmt.Errorf("git branch rename error: %q conflicts with an existing directory that differs only in case", newName)
		if _, rbErr := gitOutput(cleanupCtx, repo, nil, "branch", "-M", "--", newName, branch.Name); rbErr != nil {
			return "", fmt.Errorf("%w; restore branch %s failed: %w", err, branch.Name, gitStderr(rbErr))
		}
		return "", err
	}
	return newName, nil
}

// GitCheckoutBranch 切换到 branch 对应的本地分支。
// 本地分支直接 checkout；远端分支切换到同名本地分支，
// 本地分支不存在时从该远端分支创建跟踪分支。返回实际检出的本地分支名。
func GitCheckoutBranch(ctx context.Context, repo string, branch Branch) (string, error) {
	local := branch.LocalName()

	// 远端分支对应的本地分支已存在时直接切换，不重置、不改 upstream。
	if branch.Remote {
		exists, err := gitRefExists(ctx, repo, "refs/heads/"+local)
		if err != nil {
			return "", fmt.Errorf("git checkout error: %w", err)
		}
		if !exists {
			if _, err := gitOutput(ctx, repo, nil, "checkout", "-b", local, "--track", branch.Name); err != nil {
				return "", fmt.Errorf("git checkout error: %w", gitStderr(err))
			}
			return local, nil
		}
	}

	if _, err := gitOutput(ctx, repo, nil, "checkout", local); err != nil {
		return "", fmt.Errorf("git checkout error: %w", gitStderr(err))
	}
	return local, nil
}

// MARK: tag

// Tag 是仓库中的一个标签，Hash 是它指向的对象（通常是提交）。
type Tag struct {
	Name string
	Hash string
}

func GitTags(ctx context.Context, repo string) ([]Tag, error) {
	// 按 creatordate 倒序，新打的标签排在前面；
	// annotated tag 用 tag 创建时间，轻量标签回退到提交时间。
	refs, err := gitOutputTrimmed(ctx, repo, "for-each-ref", "--sort=-creatordate",
		"--format=%(refname:short)%00%(objectname)%00%(*objectname)",
		"refs/tags")
	if err != nil {
		return nil, fmt.Errorf("git for-each-ref error: %w", err)
	}

	var tags []Tag
	for line := range strings.Lines(refs) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\x00")
		if len(parts) != 3 {
			continue
		}
		// annotated tag 的 objectname 是 tag 对象本身，*objectname 才是它指向的对象；
		// 轻量标签没有 tag 对象，*objectname 为空。
		hash := parts[1]
		if parts[2] != "" {
			hash = parts[2]
		}
		tags = append(tags, Tag{Name: parts[0], Hash: hash})
	}
	return tags, nil
}

// GitCreateTag 在 startPoint 创建轻量标签；startPoint 为空时从 HEAD 创建。
// 返回新建的标签名。
func GitCreateTag(ctx context.Context, repo, name, startPoint string) (string, error) {
	args := []string{"tag", name}
	if startPoint != "" {
		args = append(args, startPoint)
	}
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return "", fmt.Errorf("git tag error: %w", gitStderr(err))
	}
	return name, nil
}

// GitDeleteTag 删除标签。
func GitDeleteTag(ctx context.Context, repo string, tag Tag) error {
	if _, err := gitOutput(ctx, repo, nil, "tag", "-d", tag.Name); err != nil {
		return fmt.Errorf("git tag delete error: %w", gitStderr(err))
	}
	return nil
}

// GitRenameTag 本地重命名标签：轻量标签保持轻量标签，附注标签重建并保留原 message 与 tagger 信息。
// 目标标签已存在时报错而不覆盖；返回新标签名。
func GitRenameTag(ctx context.Context, repo string, tag Tag, newName string) (string, error) {
	if tag.Name == newName {
		return newName, nil
	}

	info, err := gitOutput(ctx, repo, nil, "for-each-ref",
		"--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objectname)%00%(taggername)%00%(taggeremail:trim)%00%(taggerdate:raw)%00%(contents)%00%(contents:signature)",
		"refs/tags/"+tag.Name)
	if err != nil {
		return "", fmt.Errorf("git tag rename error: %w", gitStderr(err))
	}
	info = strings.TrimSuffix(strings.TrimSuffix(info, "\n"), "\r")
	parts := strings.Split(info, "\x00")
	if len(parts) != 9 || parts[0] != "refs/tags/"+tag.Name {
		return "", fmt.Errorf("git tag rename error: tag %q not found", tag.Name)
	}

	objectType, objectName, deref := parts[1], parts[2], parts[3]
	taggerName, taggerEmail, taggerDate := parts[4], parts[5], parts[6]
	message := strings.TrimSuffix(parts[7], parts[8])

	// 校验与回滚不随 ctx 取消，避免旧标签已删、新标签未建时无法恢复。
	cleanupCtx := context.WithoutCancel(ctx)

	// 大小写不敏感文件系统上，已有仅大小写不同的目录（如 rel/ 之于 Rel/x）时，
	// 新松散引用会落进该目录，读回的标签名与 newName 不一致；此时删除新引用并报错。
	verifyTag := func() error {
		exists, err := gitRefExists(cleanupCtx, repo, "refs/tags/"+newName)
		if err != nil {
			return fmt.Errorf("git tag rename error: %w", err)
		}
		if exists {
			return nil
		}
		err = fmt.Errorf("git tag rename error: %q conflicts with an existing directory that differs only in case", newName)
		if _, delErr := gitOutput(cleanupCtx, repo, nil, "tag", "-d", "--", newName); delErr != nil {
			return fmt.Errorf("%w; delete tag %s failed: %w", err, newName, gitStderr(delErr))
		}
		return err
	}

	// 禁用自动 GPG 签名：tag.gpgSign 会让轻量标签也变成需要 message 的签名标签，
	// 附注标签则会在 TUI 独占终端时触发交互式 pinentry 阻塞。
	createTag := func() error {
		if objectType != "tag" {
			if _, err := gitOutput(ctx, repo, nil, "-c", "tag.gpgSign=false", "tag", "--", newName, objectName); err != nil {
				return fmt.Errorf("git tag rename error: %w", gitStderr(err))
			}
			return verifyTag()
		}

		target := deref
		if target == "" {
			target = objectName
		}
		var env []string
		if taggerName != "" || taggerEmail != "" || taggerDate != "" {
			env = append([]string(nil), os.Environ()...)
			if taggerName != "" {
				env = append(env, "GIT_COMMITTER_NAME="+taggerName)
			}
			if taggerEmail != "" {
				env = append(env, "GIT_COMMITTER_EMAIL="+taggerEmail)
			}
			if taggerDate != "" {
				env = append(env, "GIT_COMMITTER_DATE="+taggerDate)
			}
		}
		if _, err := gitOutput(ctx, repo, env, "-c", "tag.gpgSign=false", "tag", "-a", "--cleanup=verbatim", "-m", message, "--", newName, target); err != nil {
			return fmt.Errorf("git tag rename error: %w", gitStderr(err))
		}
		return verifyTag()
	}

	// 大小写不敏感文件系统上，仅大小写不同的旧/新松散引用共用同一路径，
	// 需先校验合法性与冲突，再删除旧引用并创建新引用；失败时用原对象 hash 回滚恢复。
	if strings.EqualFold(tag.Name, newName) {
		targetRef := "refs/tags/" + newName
		exists, err := gitRefExists(ctx, repo, targetRef)
		if err != nil {
			return "", fmt.Errorf("git tag rename error: %w", err)
		}
		if exists {
			return "", fmt.Errorf("git tag rename error: tag %q already exists", newName)
		}
		if _, err := gitOutput(ctx, repo, nil, "check-ref-format", targetRef); err != nil {
			return "", fmt.Errorf("git tag rename error: invalid tag name %q", newName)
		}
		if _, err := gitOutput(ctx, repo, nil, "tag", "-d", "--", tag.Name); err != nil {
			return "", fmt.Errorf("git tag rename error: %w", gitStderr(err))
		}
		if err := createTag(); err != nil {
			if _, rbErr := gitOutput(cleanupCtx, repo, nil, "update-ref", "refs/tags/"+tag.Name, objectName); rbErr != nil {
				return "", fmt.Errorf("%w; restore tag %s to %s failed: %w", err, tag.Name, objectName, gitStderr(rbErr))
			}
			return "", err
		}
		return newName, nil
	}

	if err := createTag(); err != nil {
		return "", err
	}
	if _, err := gitOutput(ctx, repo, nil, "tag", "-d", "--", tag.Name); err != nil {
		return "", fmt.Errorf("git tag rename error: %w", gitStderr(err))
	}
	return newName, nil
}

// GitCheckoutTag 检出标签，使 HEAD 进入 detached 状态；返回标签名。
// 使用完整的 refs/tags/<name>，避免命中同名或在大小写不敏感文件系统上仅大小写不同的本地分支。
func GitCheckoutTag(ctx context.Context, repo string, tag Tag) (string, error) {
	if _, err := gitOutput(ctx, repo, nil, "checkout", "refs/tags/"+tag.Name); err != nil {
		return "", fmt.Errorf("git checkout error: %w", gitStderr(err))
	}
	return tag.Name, nil
}

// MARK: stash

// Stash 是仓库中的一条 stash 记录，Subject 是它的说明信息。
// 其余字段来自 stash 对应的提交，用于在提交列表中作为一个提交行展示。
type Stash struct {
	Name    string
	Hash    string
	Parents []string
	Author  string
	Date    time.Time
	Subject string
}

func GitStashes(ctx context.Context, repo string) ([]Stash, error) {
	// 按 git stash list 的顺序返回，最新的 stash 排在前面。
	// 和 GitCommits 一样把提交的 parents、作者和时间一起取出，避免为展示 stash 再查一次 git。
	output, err := gitOutput(ctx, repo, nil, "stash", "list", "--format=%gd%x00%H%x00%P%x00%an%x00%cI%x00%gs")
	if err != nil {
		return nil, fmt.Errorf("git stash list error: %w", gitStderr(err))
	}

	var stashes []Stash
	for line := range strings.Lines(output) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\x00")
		if len(parts) != 6 {
			continue
		}
		date := time.Unix(0, 0)
		if parsed, err := time.Parse(time.RFC3339, parts[4]); err == nil {
			date = parsed
		}
		stashes = append(stashes, Stash{
			Name:    parts[0],
			Hash:    parts[1],
			Parents: strings.Fields(parts[2]),
			Author:  parts[3],
			Date:    date,
			Subject: parts[5],
		})
	}
	return stashes, nil
}

// GitStashPush 把工作区改动保存为 stash 并返回 stash 名；没有可保存的改动时返回空串。
// subject 留空时由 git 生成默认说明；includeUntracked 为 true 时连同未跟踪文件一起保存。
func GitStashPush(ctx context.Context, repo, subject string, includeUntracked bool) (string, error) {
	// push 前后的 refs/stash 一样，说明没有产生新的 stash 条目。
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")

	args := []string{"stash", "push"}
	if subject != "" {
		args = append(args, "-m", subject)
	}
	if includeUntracked {
		args = append(args, "--include-untracked")
	}
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return "", fmt.Errorf("git stash push error: %w", gitStderr(err))
	}

	after, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	if after == "" || after == before {
		return "", nil
	}
	return "stash@{0}", nil
}

// GitDeleteStash 删除 stash。
func GitDeleteStash(ctx context.Context, repo string, stash Stash) error {
	if _, err := gitOutput(ctx, repo, nil, "stash", "drop", stash.Name); err != nil {
		return fmt.Errorf("git stash drop error: %w", gitStderr(err))
	}
	return nil
}

// GitApplyStash 应用 stash 到工作区；stash 本身保留，需要删除时另外执行 drop。
func GitApplyStash(ctx context.Context, repo string, stash Stash) (string, error) {
	if _, err := gitOutput(ctx, repo, nil, "stash", "apply", stash.Name); err != nil {
		return "", fmt.Errorf("git stash apply error: %w", gitStderr(err))
	}
	return stash.Name, nil
}

// MARK: snapshot

// GitRefsSnapshot 返回分支、标签、stash 和 HEAD 的指纹，用于低成本判断 refs 是否被外部修改。
// HEAD 取文件原文，"ref: refs/heads/foo" 和裸 hash 能区分 attached 与 detached；
// reftable 后端的 HEAD 只是固定占位内容，读不到有效内容时退回 git 命令。
func GitRefsSnapshot(ctx context.Context, repo string) (string, error) {
	refs, err := gitOutput(ctx, repo, nil, "for-each-ref", "--format=%(objectname) %(refname)",
		"refs/heads", "refs/remotes", "refs/tags")
	if err != nil {
		return "", fmt.Errorf("git for-each-ref error: %w", err)
	}

	// stash 列表来自 refs/stash 的 reflog，for-each-ref 只能看到栈顶，
	// 这里读取全部 hash，删除中间某条 stash 时指纹也会变化。
	stashRefs, err := gitOutput(ctx, repo, nil, "stash", "list", "--format=%H")
	if err != nil {
		return "", fmt.Errorf("git stash list error: %w", gitStderr(err))
	}

	if path, ok := gitPath(ctx, repo, "HEAD"); ok {
		if content, err := os.ReadFile(path); err == nil {
			head := strings.TrimSpace(string(content))
			if head != "" && head != "ref: refs/heads/.invalid" {
				return refs + stashRefs + head, nil
			}
		}
	}
	if ref, err := gitOutputTrimmed(ctx, repo, "symbolic-ref", "-q", "HEAD"); err == nil && ref != "" {
		return refs + stashRefs + ref, nil
	}
	hash, err := gitOutputTrimmed(ctx, repo, "rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse error: %w", err)
	}
	return refs + stashRefs + hash, nil
}

// MARK: sync

// GitPull 拉取当前分支的上游变更，返回 git 的输出。
func GitPull(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, gitRemoteEnv(), "pull")
	if err != nil {
		return "", fmt.Errorf("git pull error: %w", gitStderr(err))
	}
	return output, nil
}

// ErrNonFastForward 表示 push 因非快进被拒绝：远端含有本地缺失的提交，
// 常见于 rebase / amend 之后，需要 force push。
var ErrNonFastForward = errors.New("push rejected: non-fast-forward")

// ErrNoUpstream 表示 push 因当前分支没有 upstream 被拒绝，
// 常见于纯本地分支，需要先指定远端并设置 upstream。
var ErrNoUpstream = errors.New("push rejected: no upstream branch")

// GitPush 推送当前分支到它的上游远端，返回 git 的输出。
// force 为 true 时使用 --force-with-lease，避免覆盖别人刚推上去的提交。
// track 为 true 时显式指定远端和分支，并把远端分支设为当前分支的 upstream。
func GitPush(ctx context.Context, repo string, force, track bool) (string, error) {
	// --porcelain 把拒绝原因按固定英文写到 stdout，不受 locale 影响，便于区分失败类型。
	args := []string{"push", "--porcelain"}
	if force {
		args = append(args, "--force-with-lease")
	}
	if track {
		remote, err := gitRemote(ctx, repo)
		if err != nil {
			return "", err
		}
		branch, err := gitOutputTrimmed(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
		if err != nil || branch == "" {
			return "", errors.New("git push error: HEAD is not on a branch")
		}
		args = append(args, "--set-upstream", remote, branch)
	}
	output, err := gitOutput(ctx, repo, gitRemoteEnv(), args...)
	if err != nil {
		// 只有非快进才提示 force push；本地落后（fetch first）时强制推送会丢掉远端提交。
		if strings.Contains(output, "(non-fast-forward)") {
			return "", ErrNonFastForward
		}
		// 没有 upstream 时 push 在本地就失败，用 rev-parse 结构化确认，避免匹配本地化文案。
		if !track && gitHasNoUpstream(ctx, repo) {
			return "", ErrNoUpstream
		}
		return "", fmt.Errorf("git push error: %w", gitStderr(err))
	}
	return output, nil
}

// gitHasNoUpstream 判断当前分支是否没有配置 upstream。
// HEAD 游离时返回 false，保留 push 原始错误，避免误报成需要设置 upstream。
func gitHasNoUpstream(ctx context.Context, repo string) bool {
	if _, err := gitOutputTrimmed(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD"); err != nil {
		return false
	}
	_, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	return err != nil
}

// GitFetch 拉取远端引用，返回 git 的输出。
func GitFetch(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, gitRemoteEnv(), "fetch")
	if err != nil {
		return "", fmt.Errorf("git fetch error: %w", gitStderr(err))
	}
	return output, nil
}

// GitFastForwardBranch 把本地分支快进到它的 upstream。
// 当前分支会同时更新工作区；其他分支只移动引用，不切换。
func GitFastForwardBranch(ctx context.Context, repo string, branch Branch) error {
	// 一次取出 upstream 的本地跟踪引用和远端侧信息，分支名带 / 时也能正确对应。
	line, err := gitOutputTrimmed(ctx, repo, "for-each-ref",
		"--format=%(upstream)%00%(upstream:remotename)%00%(upstream:remoteref)",
		"refs/heads/"+branch.Name)
	if err != nil {
		return fmt.Errorf("git for-each-ref error: %w", err)
	}
	parts := strings.Split(line, "\x00")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return fmt.Errorf("branch %s has no upstream", branch.Name)
	}
	upstream, remote, remoteRef := parts[0], parts[1], parts[2]

	// 先从远端更新本地跟踪引用。远端被 force push 时用 + 覆盖跟踪引用；
	// 本地分支的更新仍然不带 +，只允许快进。
	if remote != "" && remote != "." {
		if _, err := gitOutput(ctx, repo, gitRemoteEnv(), "fetch", remote, "+"+remoteRef+":"+upstream); err != nil {
			return fmt.Errorf("git fetch error: %w", gitStderr(err))
		}
	}

	current, _ := gitOutputTrimmed(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	if current == branch.Name {
		if _, err := gitOutput(ctx, repo, nil, "merge", "--ff-only", upstream); err != nil {
			return fmt.Errorf("git merge error: %w", gitStderr(err))
		}
		return nil
	}

	// 非当前分支不能直接 merge，用本地 fetch 更新引用，git 同样会拒绝非快进。
	if _, err := gitOutput(ctx, repo, nil, "fetch", ".", upstream+":refs/heads/"+branch.Name); err != nil {
		return fmt.Errorf("git fetch error: %w", gitStderr(err))
	}
	return nil
}

// gitRemote 返回 push --set-upstream 使用的远端：优先 origin，
// 没有 origin 时只在恰好一个远端的情况下使用它，避免把分支推到错误的远端。
func gitRemote(ctx context.Context, repo string) (string, error) {
	remotes, err := gitOutputTrimmed(ctx, repo, "remote")
	if err != nil {
		return "", fmt.Errorf("git remote error: %w", err)
	}
	names := strings.Fields(remotes)
	if len(names) == 0 {
		return "", errors.New("git push error: no remote configured")
	}
	for _, name := range names {
		if name == "origin" {
			return name, nil
		}
	}
	if len(names) == 1 {
		return names[0], nil
	}
	return "", fmt.Errorf("git push error: multiple remotes configured, cannot determine upstream: %s",
		strings.Join(names, ", "))
}

// gitRemoteEnv 返回访问远端时使用的非交互环境：
// TUI 独占终端，禁止 git 弹出凭据和编辑器提示。
func gitRemoteEnv() []string {
	return append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true")
}

// MARK: commits

type Commit struct {
	Hash    string
	Parents []string
	Refs    []CommitRef // %D（--decorate=full）解析出的引用
	Author  string
	Email   string // 作者邮箱
	Date    time.Time
	Subject string
	Body    string
	// Links 是 graph 中实际要画的 parent 连线，只在按作者过滤后的提交上设置；为 nil 时按 Parents 画。
	Links []CommitLink
}

// CommitRef 是 commit 装饰里的一条引用，只保留显示需要的信息。
type CommitRef struct {
	Label  string // 显示文本：分支名、远端分支名、"tag: v1" 或 stash 名
	Local  string // 本地分支名；非本地分支为空
	Remote string // 远端分支去掉 remote 前缀后的分支名；非远端分支为空
	Head   bool   // 是 HEAD 指向的本地分支
	Stash  bool   // 是 stash 引用，Label 为 stash 名
}

// CommitLink 是 graph 中提交连向 parent 的一条边；Dotted 表示中间隔着被过滤掉的提交。
type CommitLink struct {
	Parent string
	Dotted bool
}

// links 返回提交在 graph 中的 parent 边；没有 Links 时按 Parents 连实线，返回的切片只读。
func (c Commit) links() []CommitLink {
	if c.Links != nil {
		return c.Links
	}
	links := make([]CommitLink, len(c.Parents))
	for i, parent := range c.Parents {
		links[i] = CommitLink{Parent: parent}
	}
	return links
}

// author 返回提交作者的归一化身份：名字原样、邮箱小写。
func (c Commit) author() User {
	return User{Name: c.Author, Email: strings.ToLower(c.Email)}
}

// diffBase 返回 diff 的基准提交：优先使用显式 compare，其次第一个 parent。
// 根提交没有 parent 且没有 compare 时返回空，由调用方退回 git show。
func (c Commit) diffBase(compare *Commit) string {
	if compare != nil {
		return compare.Hash
	}
	if len(c.Parents) > 0 {
		return c.Parents[0]
	}
	return ""
}

// IsStash 返回 commit 是否是提交列表中的 stash 行。
func (c Commit) IsStash() bool {
	for _, ref := range c.Refs {
		if ref.Stash {
			return true
		}
	}
	return false
}

// ShortHash 返回提交的 7 位短 hash。
func (c Commit) ShortHash() string {
	return shortHash(c.Hash)
}

// LinkedParent 返回提交在当前视图第一条连线上的 parent，即 links 的第一条，不分配切片。
// 按作者过滤后的提交可能带虚线段，此时是跳过隐藏提交后的最近可见祖先；没有连线时返回空。
func (c Commit) LinkedParent() string {
	if c.Links == nil {
		if len(c.Parents) == 0 {
			return ""
		}
		return c.Parents[0]
	}
	if len(c.Links) == 0 {
		return ""
	}
	return c.Links[0].Parent
}

func GitCommits(ctx context.Context, repo string) ([]Commit, error) {
	// 起点为 HEAD + 本地分支 + 远端分支 + 标签，未合并的分支也会被画出来
	// topo-order 让同一分支的提交连续输出，减少 lane 交错；它和 date-order 一样保证父提交在子提交之后
	// -z 用 NUL 分隔记录，body 里的换行才不会把一条记录拆成多行
	// 远端 HEAD 是指向默认分支的符号引用（如 origin/HEAD），和对应远端分支重复，装饰里排除。
	// --decorate=full 让 %D 输出完整 refname，便于区分本地分支和远端分支。
	log, err := gitOutputTrimmed(ctx, repo, "log", "-z", "--topo-order", "--branches",
		"--remotes", "--tags", "--decorate=full", "--decorate-refs-exclude=refs/remotes/*/HEAD",
		"HEAD", "--format=%H%x00%P%x00%D%x00%an%x00%ae%x00%cI%x00%s%x00%b")
	if err != nil {
		return nil, fmt.Errorf("git log error: %w", err)
	}

	// 字段和记录都以 NUL 分隔，每 8 段是一个 commit；末尾终止符会多出一个空段
	parts := strings.Split(log, "\x00")
	var commits []Commit
	for i := 0; i+8 <= len(parts); i += 8 {
		if parts[i] == "" {
			continue
		}
		date := time.Unix(0, 0)
		if parsed, err := time.Parse(time.RFC3339, parts[i+5]); err == nil {
			date = parsed
		}
		commits = append(commits, Commit{
			Hash:    parts[i],
			Parents: strings.Fields(parts[i+1]),
			Refs:    parseCommitRefs(parts[i+2]),
			Author:  parts[i+3],
			Email:   parts[i+4],
			Date:    date,
			Subject: strings.TrimRight(parts[i+6], "\r\n"),
			Body:    strings.ReplaceAll(strings.TrimRight(parts[i+7], "\r\n"), "\r\n", "\n"),
		})
	}
	return commits, nil
}

// parseCommitRefs 把 --decorate=full 的 %D 拆成引用列表。
func parseCommitRefs(refs string) []CommitRef {
	if refs == "" {
		return nil
	}
	parts := strings.Split(refs, ", ")
	entries := make([]CommitRef, 0, len(parts))
	for _, part := range parts {
		switch {
		case strings.HasPrefix(part, "HEAD -> refs/heads/"):
			name := strings.TrimPrefix(part, "HEAD -> refs/heads/")
			entries = append(entries, CommitRef{Label: name, Local: name, Head: true})
		case strings.HasPrefix(part, "refs/heads/"):
			name := strings.TrimPrefix(part, "refs/heads/")
			entries = append(entries, CommitRef{Label: name, Local: name})
		case strings.HasPrefix(part, "refs/remotes/"):
			name := strings.TrimPrefix(part, "refs/remotes/")
			_, branch, _ := strings.Cut(name, "/")
			entries = append(entries, CommitRef{Label: name, Remote: branch})
		case strings.HasPrefix(part, "tag: refs/tags/"):
			entries = append(entries, CommitRef{Label: "tag: " + strings.TrimPrefix(part, "tag: refs/tags/")})
		default:
			entries = append(entries, CommitRef{Label: part})
		}
	}
	return entries
}

// GitFileHistory 返回 path 涉及的提交历史，按 git log 默认顺序（新到旧）。
func GitFileHistory(ctx context.Context, repo, path string) ([]Commit, error) {
	log, err := gitOutputTrimmed(ctx, repo, "log", "-z", "--format=%H%x00%P%x00%an%x00%cI%x00%s", "--", path)
	if err != nil {
		return nil, fmt.Errorf("git file history error: %w", err)
	}

	// 字段和记录都以 NUL 分隔，每 5 段是一个 commit。
	parts := strings.Split(log, "\x00")
	var commits []Commit
	for i := 0; i+5 <= len(parts); i += 5 {
		if parts[i] == "" {
			continue
		}
		date := time.Unix(0, 0)
		if parsed, err := time.Parse(time.RFC3339, parts[i+3]); err == nil {
			date = parsed
		}
		commits = append(commits, Commit{
			Hash:    parts[i],
			Parents: strings.Fields(parts[i+1]),
			Author:  parts[i+2],
			Date:    date,
			Subject: strings.TrimRight(parts[i+4], "\r\n"),
		})
	}
	return commits, nil
}

// commit op

// MARK: reset

// ResetMode 是 git reset 的重置模式。
type ResetMode uint8

const (
	ResetSoft ResetMode = iota
	ResetMixed
	ResetHard
)

// String 返回 git reset 对应的模式名。
func (m ResetMode) String() string {
	switch m {
	case ResetSoft:
		return "soft"
	case ResetMixed:
		return "mixed"
	case ResetHard:
		return "hard"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(m))
	}
}

// GitReset 把当前分支重置到 commit；soft/mixed 保留工作区，hard 同时重置工作区。
func GitReset(ctx context.Context, repo string, commit Commit, mode ResetMode) (string, error) {
	if mode != ResetSoft && mode != ResetMixed && mode != ResetHard {
		return "", fmt.Errorf("unknown reset mode: %d", mode)
	}
	output, err := gitOutput(ctx, repo, nil, "reset", "--"+mode.String(), commit.Hash)
	if err != nil {
		return "", fmt.Errorf("git reset error: %w", gitStderr(err))
	}
	return output, nil
}

// MARK: rebase

// GitRebase 把当前分支 rebase 到 commit，并自动暂存和恢复本地改动。
func GitRebase(ctx context.Context, repo string, commit Commit) (string, error) {
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, nil, "rebase", "--autostash", commit.Hash)
	if err != nil {
		return "", fmt.Errorf("git rebase error: %w", gitStderr(err))
	}
	return output, autostashWarning(ctx, repo, before)
}

// RebaseAction 是 interactive rebase todo 中每个提交的动作。
type RebaseAction string

const (
	RebasePick   RebaseAction = "pick"
	RebaseSquash RebaseAction = "squash"
	RebaseFixup  RebaseAction = "fixup"
	RebaseDrop   RebaseAction = "drop"
)

// rebaseSequenceEditor 先按 order 重排 git 生成的 todo 行，再把行首动作替换成 actions 里记录的动作。
// todo 使用缩写 hash，按完整 hash 的前缀匹配；找不到对应动作的行保持原样，未匹配的行追加在末尾。
const rebaseSequenceEditor = `#!/bin/sh
set -e
todo="$1"
tmp="$todo.lanegraph"
awk -v map="$LANEGRAPH_REBASE_ACTIONS" -v order="$LANEGRAPH_REBASE_ORDER" '
BEGIN {
    while ((getline line < order) > 0) {
        if (line != "") ordered[++count] = line
    }
    while ((getline line < map) > 0) {
        split(line, fields, " ")
        if (fields[1] != "") actions[fields[1]] = fields[2]
    }
}
{
    if (NF < 2) {
        extras[++extra] = $0
        next
    }
    matched = 0
    for (i = 1; i <= count; i++) {
        if (substr(ordered[i], 1, length($2)) == $2) {
            lines[ordered[i]] = $0
            matched = 1
            break
        }
    }
    if (!matched) {
        extras[++extra] = $0
    }
}
END {
    for (i = 1; i <= count; i++) {
        hash = ordered[i]
        if (!(hash in lines)) continue
        line = lines[hash]
        split(line, fields, " ")
        for (actionHash in actions) {
            if (substr(actionHash, 1, length(fields[2])) == fields[2]) {
                sub(/^[^ \t]+/, actions[actionHash], line)
                break
            }
        }
        print line
    }
    for (i = 1; i <= extra; i++) print extras[i]
}' "$todo" > "$tmp"
mv "$tmp" "$todo"
`

// GitRebaseInteractive 以 commit 为基点执行 interactive rebase，并自动暂存和恢复本地改动。
// actions 按完整 hash 指定每个提交的动作，order 按完整 hash 指定 todo 顺序；未在 actions 中指定的提交保留 git 默认的 pick；
// 动作和顺序通过临时 sequence editor 写回 todo，GIT_EDITOR=true 让 squash 直接接受合并后的提交信息。
func GitRebaseInteractive(ctx context.Context, repo string, commit Commit, actions map[string]RebaseAction, order []string) (string, error) {
	dir, err := os.MkdirTemp("", "lanegraph-rebase-")
	if err != nil {
		return "", fmt.Errorf("interactive rebase error: %w", err)
	}
	defer os.RemoveAll(dir)

	var todo strings.Builder
	for hash, action := range actions {
		fmt.Fprintf(&todo, "%s %s\n", hash, action)
	}
	actionsPath := filepath.Join(dir, "actions")
	if err := os.WriteFile(actionsPath, []byte(todo.String()), 0o600); err != nil {
		return "", fmt.Errorf("interactive rebase error: %w", err)
	}

	orderPath := filepath.Join(dir, "order")
	if err := os.WriteFile(orderPath, []byte(strings.Join(order, "\n")+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("interactive rebase error: %w", err)
	}

	editorPath := filepath.Join(dir, "sequence-editor")
	if err := os.WriteFile(editorPath, []byte(rebaseSequenceEditor), 0o700); err != nil {
		return "", fmt.Errorf("interactive rebase error: %w", err)
	}
	// GIT_SEQUENCE_EDITOR 由 git 通过 shell 执行，路径用单引号包裹。
	editorPath = "'" + strings.ReplaceAll(editorPath, "'", "'\\''") + "'"

	env := append(gitContinueEnv(),
		"GIT_SEQUENCE_EDITOR="+editorPath,
		"LANEGRAPH_REBASE_ACTIONS="+actionsPath,
		"LANEGRAPH_REBASE_ORDER="+orderPath,
	)
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, env, "rebase", "-i", "--autostash", commit.Hash)
	if err != nil {
		return "", fmt.Errorf("git rebase error: %w", gitStderr(err))
	}
	return output, autostashWarning(ctx, repo, before)
}

// rewordSequenceEditor 在 todo 的目标提交后插入 exec，用新消息 amend 该提交。
// 冲突恢复后 git rebase --continue 会继续执行这条 exec，新消息不会丢失。
const rewordSequenceEditor = `#!/bin/sh
set -e
todo="$1"
tmp="$todo.lanegraph"
awk -v hash="$LANEGRAPH_REWORD_HASH" -v cmd="$LANEGRAPH_REWORD_CMD" '
{
    print
    if (NF >= 2 && substr(hash, 1, length($2)) == $2) {
        print "exec " cmd
    }
}' "$todo" > "$tmp"
mv "$tmp" "$todo"
`

// GitReword 改写 commit 的提交信息；commit 必须是当前分支上的非 merge 提交。
// 新消息写入 git 目录，冲突后 continue 仍能通过 todo 里的 exec 读取。
func GitReword(ctx context.Context, repo string, commit Commit, subject, description string) (string, error) {
	if len(commit.Parents) > 1 {
		return "", fmt.Errorf("cannot reword a merge commit")
	}

	dir, err := os.MkdirTemp("", "lanegraph-reword-")
	if err != nil {
		return "", fmt.Errorf("reword error: %w", err)
	}
	defer os.RemoveAll(dir)

	messagePath, ok := gitPath(ctx, repo, "lanegraph-reword-message")
	if !ok {
		return "", fmt.Errorf("reword error: cannot resolve git directory")
	}
	message := subject + "\n"
	if description != "" {
		message += "\n" + description + "\n"
	}
	if err := os.WriteFile(messagePath, []byte(message), 0o600); err != nil {
		return "", fmt.Errorf("reword error: %w", err)
	}

	editorPath := filepath.Join(dir, "sequence-editor")
	if err := os.WriteFile(editorPath, []byte(rewordSequenceEditor), 0o700); err != nil {
		return "", fmt.Errorf("reword error: %w", err)
	}
	// GIT_SEQUENCE_EDITOR 和 exec 都由 git 通过 shell 执行，路径用单引号包裹。
	editorPath = "'" + strings.ReplaceAll(editorPath, "'", "'\\''") + "'"
	messagePath = "'" + strings.ReplaceAll(messagePath, "'", "'\\''") + "'"
	env := append(os.Environ(),
		"GIT_SEQUENCE_EDITOR="+editorPath,
		"LANEGRAPH_REWORD_HASH="+commit.Hash,
		"LANEGRAPH_REWORD_CMD=git commit --amend --no-verify -F "+messagePath,
	)

	args := []string{"rebase", "-i", "--autostash", "--empty=keep"}
	if len(commit.Parents) == 0 {
		args = append(args, "--root")
	} else {
		args = append(args, commit.Parents[0])
	}

	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, env, args...)
	if err != nil {
		if !GitRebaseInProgress(ctx, repo) {
			removeRewordMessage(ctx, repo)
		}
		return "", fmt.Errorf("git rebase error: %w", gitStderr(err))
	}
	removeRewordMessage(ctx, repo)
	return output, autostashWarning(ctx, repo, before)
}

// GitRebaseInProgress 返回仓库是否停在未完成的 rebase 中。
// rebase-merge 和 rebase-apply 是两种后端；rebase-apply 下的 applying 表示 git am，不算 rebase。
func GitRebaseInProgress(ctx context.Context, repo string) bool {
	if gitPathExists(ctx, repo, "rebase-merge") {
		return true
	}
	return gitPathExists(ctx, repo, "rebase-apply") && !gitPathExists(ctx, repo, "rebase-apply/applying")
}

// GitRebaseContinue 在冲突解决并暂存后继续 rebase，返回 git 的输出。
func GitRebaseContinue(ctx context.Context, repo string) (string, error) {
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, gitContinueEnv(), "rebase", "--continue")
	if err != nil {
		return "", fmt.Errorf("git rebase continue error: %w", gitStderr(err))
	}
	if !GitRebaseInProgress(ctx, repo) {
		removeRewordMessage(ctx, repo)
	}
	return output, autostashWarning(ctx, repo, before)
}

// GitRebaseAbort 取消未完成的 rebase，恢复到 rebase 之前的状态。
func GitRebaseAbort(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, nil, "rebase", "--abort")
	if err != nil {
		return "", fmt.Errorf("git rebase abort error: %w", gitStderr(err))
	}
	removeRewordMessage(ctx, repo)
	return output, nil
}

// removeRewordMessage 清理 reword 使用的临时消息文件。
func removeRewordMessage(ctx context.Context, repo string) {
	if path, ok := gitPath(ctx, repo, "lanegraph-reword-message"); ok {
		os.Remove(path)
	}
}

// MARK: merge

// MergeMode 是 git merge 的合并方式。
type MergeMode uint8

const (
	MergeFF MergeMode = iota
	MergeNoFF
	MergeSquash
)

// String 返回 git merge 对应的模式名。
func (m MergeMode) String() string {
	switch m {
	case MergeFF:
		return "ff"
	case MergeNoFF:
		return "no-ff"
	case MergeSquash:
		return "squash"
	default:
		return fmt.Sprintf("unknown(%d)", uint8(m))
	}
}

// GitMerge 按 mode 把 commit 合入当前分支，并自动暂存和恢复本地改动。
// squash 成功后立即提交，不留待提交状态；冲突时保留 SQUASH_MSG，由 Continue / Abort 处理。
func GitMerge(ctx context.Context, repo string, commit Commit, mode MergeMode) (string, error) {
	if mode != MergeFF && mode != MergeNoFF && mode != MergeSquash {
		return "", fmt.Errorf("unknown merge mode: %d", mode)
	}
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, nil, "merge", "--"+mode.String(), "--no-edit", "--autostash", commit.Hash)
	if err != nil {
		return "", fmt.Errorf("git merge error: %w", gitStderr(err))
	}
	if mode != MergeSquash || !GitSquashInProgress(ctx, repo) {
		return output, autostashWarning(ctx, repo, before)
	}
	committed, err := GitSquashContinue(ctx, repo)
	if err != nil {
		return "", err
	}
	return output + committed, nil
}

// GitMergeInProgress 返回仓库是否停在未完成的 merge 中。
func GitMergeInProgress(ctx context.Context, repo string) bool {
	return gitPathExists(ctx, repo, "MERGE_HEAD")
}

// GitMergeContinue 在冲突解决并暂存后继续 merge，返回 git 的输出。
func GitMergeContinue(ctx context.Context, repo string) (string, error) {
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, gitContinueEnv(), "merge", "--continue")
	if err != nil {
		return "", fmt.Errorf("git merge continue error: %w", gitStderr(err))
	}
	return output, autostashWarning(ctx, repo, before)
}

// GitMergeAbort 取消未完成的 merge，恢复到 merge 之前的状态。
func GitMergeAbort(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, nil, "merge", "--abort")
	if err != nil {
		return "", fmt.Errorf("git merge abort error: %w", gitStderr(err))
	}
	return output, nil
}

// MARK: squash

// GitSquashInProgress 返回是否有待提交的 squash merge。
// squash 用 SQUASH_MSG 记录状态，不会生成 MERGE_HEAD。
func GitSquashInProgress(ctx context.Context, repo string) bool {
	return gitPathExists(ctx, repo, "SQUASH_MSG")
}

// GitSquashContinue 提交 squash 结果，使用 git 生成的 squash 提交信息；
// squash merge 成功时由 GitMerge 自动调用，冲突或自动提交失败时由用户 Continue；
// 有 autostash 时 git commit 会自动恢复本地改动。
func GitSquashContinue(ctx context.Context, repo string) (string, error) {
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	output, err := gitOutput(ctx, repo, gitContinueEnv(), "commit", "--no-edit")
	if err != nil {
		return "", fmt.Errorf("git commit error: %w", gitStderr(err))
	}
	return output, autostashWarning(ctx, repo, before)
}

// GitSquashAbort 取消待提交的 squash，恢复到 merge 之前的状态。
// squash 没有 MERGE_HEAD，git merge --abort 不可用；reset --merge 会保留未暂存的本地改动，
// autostash 则会被重新放进 stash，需要再 pop 出来。
func GitSquashAbort(ctx context.Context, repo string) (string, error) {
	autostash := ""
	if path, ok := gitPath(ctx, repo, "MERGE_AUTOSTASH"); ok {
		if data, err := os.ReadFile(path); err == nil {
			autostash = strings.TrimSpace(string(data))
		}
	}

	output, err := gitOutput(ctx, repo, nil, "reset", "--merge", "ORIG_HEAD")
	if err != nil {
		return "", fmt.Errorf("git reset error: %w", gitStderr(err))
	}
	if autostash == "" {
		return output, nil
	}

	// reset 会把 autostash 重新存成一个新的 stash 条目；确认栈顶就是它再 pop，
	// 避免误动用户自己的 stash。
	if stash, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash"); err == nil && stash == autostash {
		popped, err := gitOutput(ctx, repo, nil, "stash", "pop")
		if err != nil {
			return output, fmt.Errorf("git stash pop error: %w", gitStderr(err))
		}
		output += popped
	}
	return output, nil
}

// MARK: revert

// revertAutostash 是 revert 自动暂存使用的标记，作用类似 git 的 MERGE_AUTOSTASH。
const revertAutostash = "LANEGRAPH_REVERT_AUTOSTASH"

// GitRevert 生成一条撤销 commit 的新提交，并自动暂存和恢复本地改动。
func GitRevert(ctx context.Context, repo string, commit Commit) (string, error) {
	if err := gitAutostash(ctx, repo, revertAutostash); err != nil {
		return "", err
	}

	output, err := gitOutput(ctx, repo, nil, "revert", "--no-edit", commit.Hash)
	if err != nil {
		err = fmt.Errorf("git revert error: %w", gitStderr(err))
		// 只有停在冲突态时才把 stash 留给 Continue / Abort 恢复。
		if !GitRevertInProgress(ctx, repo) {
			restored, restoreErr := gitUnstash(ctx, repo, revertAutostash)
			output += restored
			err = errors.Join(err, unwrapAutostash(restoreErr))
		}
		return output, err
	}

	restored, err := gitUnstash(ctx, repo, revertAutostash)
	return output + restored, err
}

// GitRevertInProgress 返回仓库是否停在未完成的 revert 中。
func GitRevertInProgress(ctx context.Context, repo string) bool {
	return gitPathExists(ctx, repo, "REVERT_HEAD")
}

// GitRevertContinue 在冲突解决并暂存后继续 revert，返回 git 的输出；完成后恢复之前暂存的本地改动。
func GitRevertContinue(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, gitContinueEnv(), "revert", "--continue")
	if err != nil {
		return "", fmt.Errorf("git revert continue error: %w", gitStderr(err))
	}
	restored, err := gitUnstash(ctx, repo, revertAutostash)
	return output + restored, err
}

// GitRevertAbort 取消未完成的 revert，恢复到 revert 之前的状态；完成后恢复之前暂存的本地改动。
func GitRevertAbort(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, nil, "revert", "--abort")
	if err != nil {
		return "", fmt.Errorf("git revert abort error: %w", gitStderr(err))
	}
	restored, err := gitUnstash(ctx, repo, revertAutostash)
	return output + restored, err
}

// MARK: cherry-pick

// cherryPickAutostash 是 cherry-pick 自动暂存使用的标记，作用类似 git 的 MERGE_AUTOSTASH。
const cherryPickAutostash = "LANEGRAPH_CHERRY_PICK_AUTOSTASH"

// GitCherryPick 把 commit 应用到当前分支，并自动暂存和恢复本地改动。
func GitCherryPick(ctx context.Context, repo string, commit Commit) (string, error) {
	if err := gitAutostash(ctx, repo, cherryPickAutostash); err != nil {
		return "", err
	}

	output, err := gitOutput(ctx, repo, nil, "cherry-pick", commit.Hash)
	if err != nil {
		err = fmt.Errorf("git cherry-pick error: %w", gitStderr(err))
		// 只有停在冲突态时才把 stash 留给 Continue / Abort 恢复。
		if !GitCherryPickInProgress(ctx, repo) {
			restored, restoreErr := gitUnstash(ctx, repo, cherryPickAutostash)
			output += restored
			err = errors.Join(err, unwrapAutostash(restoreErr))
		}
		return output, err
	}

	restored, err := gitUnstash(ctx, repo, cherryPickAutostash)
	return output + restored, err
}

// GitCherryPickInProgress 返回仓库是否停在未完成的 cherry-pick 中。
func GitCherryPickInProgress(ctx context.Context, repo string) bool {
	return gitPathExists(ctx, repo, "CHERRY_PICK_HEAD")
}

// GitCherryPickContinue 在冲突解决并暂存后继续 cherry-pick，返回 git 的输出；完成后恢复之前暂存的本地改动。
func GitCherryPickContinue(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, gitContinueEnv(), "cherry-pick", "--continue")
	if err != nil {
		return "", fmt.Errorf("git cherry-pick continue error: %w", gitStderr(err))
	}
	restored, err := gitUnstash(ctx, repo, cherryPickAutostash)
	return output + restored, err
}

// GitCherryPickAbort 取消未完成的 cherry-pick，恢复到 cherry-pick 之前的状态；完成后恢复之前暂存的本地改动。
func GitCherryPickAbort(ctx context.Context, repo string) (string, error) {
	output, err := gitOutput(ctx, repo, nil, "cherry-pick", "--abort")
	if err != nil {
		return "", fmt.Errorf("git cherry-pick abort error: %w", gitStderr(err))
	}
	restored, err := gitUnstash(ctx, repo, cherryPickAutostash)
	return output + restored, err
}

// MARK: auto-stash

// gitAutostash 暂存本地改动，并把 stash hash 记录到 name 指定的 git 路径。
// 没有本地改动时不写记录；name 同时用作 stash 列表里的标记。
func gitAutostash(ctx context.Context, repo, name string) error {
	before, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	if _, err := gitOutput(ctx, repo, nil, "stash", "push", "-m", name); err != nil {
		return fmt.Errorf("git stash push error: %w", gitStderr(err))
	}
	hash, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash")
	if err != nil || hash == "" || hash == before {
		return nil
	}

	path, ok := gitPath(ctx, repo, name)
	if !ok {
		_, _ = gitOutput(ctx, repo, nil, "stash", "pop")
		return errors.New("git path not found: " + name)
	}
	if err := os.WriteFile(path, []byte(hash+"\n"), 0o600); err != nil {
		// 记录失败时立即恢复改动，避免它滞留在 stash 里。
		_, _ = gitOutput(ctx, repo, nil, "stash", "pop")
		return fmt.Errorf("write autostash error: %w", err)
	}
	return nil
}

// AutostashError 表示 git 操作本身已完成，但自动暂存的本地改动没有恢复成功。
// stash 条目会保留，用户需要按 name 标记在 stash 列表里找回。
type AutostashError struct {
	Name string
	Err  error
}

func (e *AutostashError) Error() string {
	return "local changes were not fully restored; stash entry " + e.Name + " kept: " + e.Err.Error()
}

func (e *AutostashError) Unwrap() error { return e.Err }

// autostashError 把恢复本地改动的错误包装成 AutostashError；err 为 nil 时返回 nil。
func autostashError(name string, err error) error {
	if err == nil {
		return nil
	}
	return &AutostashError{Name: name, Err: err}
}

// autostashWarning 判断 git 原生 --autostash 是否把本地改动留在了 stash 里。
// git 应用 autostash 冲突时只在 stderr 里警告并以 0 退出，只能靠 refs/stash 是否残留判断。
func autostashWarning(ctx context.Context, repo, before string) error {
	if after, _ := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash"); after != "" && after != before {
		return &AutostashError{Name: "autostash", Err: errors.New("applying autostash resulted in conflicts")}
	}
	return nil
}

// unwrapAutostash 去掉 AutostashError 的类型，只保留带 stash 名称的文案，
// 供操作本身已失败时合并错误使用，避免调用方把整个操作当成“已完成但有警告”。
func unwrapAutostash(err error) error {
	var autostashErr *AutostashError
	if errors.As(err, &autostashErr) {
		return errors.New(autostashErr.Error())
	}
	return err
}

// gitUnstash 恢复 name 记录的本地改动并删除记录。
// 恢复冲突时保留 stash 条目，和 git --autostash 的行为一致，由用户自行处理；
// 失败返回 *AutostashError，表示改动仍然留在 stash 里。
func gitUnstash(ctx context.Context, repo, name string) (string, error) {
	path, ok := gitPath(ctx, repo, name)
	if !ok {
		return "", nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", autostashError(name, fmt.Errorf("read autostash error: %w", err))
	}
	// 先清掉记录：即使恢复失败，也不能影响之后的操作。
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", autostashError(name, fmt.Errorf("remove autostash error: %w", err))
	}

	hash := strings.TrimSpace(string(data))
	if hash == "" {
		return "", nil
	}

	var output string
	if top, topErr := gitOutputTrimmed(ctx, repo, "rev-parse", "--verify", "refs/stash"); topErr == nil && top == hash {
		output, err = gitOutput(ctx, repo, nil, "stash", "pop")
	} else {
		output, err = gitOutput(ctx, repo, nil, "stash", "apply", hash)
	}
	if err != nil {
		return output, autostashError(name, fmt.Errorf("git stash restore error: %w", gitStderr(err)))
	}
	return output, nil
}

// gitPathExists 判断 git 路径是否存在。
func gitPathExists(ctx context.Context, repo, name string) bool {
	path, ok := gitPath(ctx, repo, name)
	if !ok {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

// gitPath 返回 git 路径；路径由 git 解析，兼容 worktree 的独立 gitdir。
func gitPath(ctx context.Context, repo, name string) (string, bool) {
	path, err := gitOutputTrimmed(ctx, repo, "rev-parse", "--git-path", name)
	if err != nil || path == "" {
		return "", false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(repo, path)
	}
	return path, true
}

// gitContinueEnv 返回继续 rebase / merge 时使用的环境：
// 解决冲突后 --continue 会打开提交信息编辑器，TUI 独占终端，直接接受默认信息。
func gitContinueEnv() []string {
	return append(os.Environ(), "GIT_EDITOR=true")
}

// MARK: commit

// GitCommit 用 subject 和可选的 description 提交暂存区改动；amend 为 true 时改写 HEAD 提交。
func GitCommit(ctx context.Context, repo, subject, description string, amend bool) (string, error) {
	args := []string{"commit", "-m", subject}
	if description != "" {
		args = append(args, "-m", description)
	}
	if amend {
		args = append(args, "--amend")
	}
	output, err := gitOutput(ctx, repo, nil, args...)
	if err != nil {
		return "", fmt.Errorf("git commit error: %w", gitStderr(err))
	}
	return output, nil
}

// MARK: changes

// ChangeScope 标记变更的来源；同一文件可能同时出现在暂存区和未暂存区。
type ChangeScope uint8

const (
	ScopeCommit ChangeScope = iota // commit diff 用零值，保持原有行为
	ScopeStaged
	ScopeUnstaged
	ScopeUntracked
)

type FileChange struct {
	Status  string // git name-status，如 A、M、D、R100；未跟踪文件为 ?
	Path    string
	OldPath string
	Scope   ChangeScope
}

// paths 返回需要传给 git 的路径；重命名/复制同时包含旧路径和新路径。
func (c FileChange) paths() []string {
	if c.OldPath != "" {
		return []string{c.OldPath, c.Path}
	}
	return []string{c.Path}
}

// GitCommitFiles 相对 compare 计算文件变更；compare 为 nil 时相对第一个 parent。
// 根提交没有 parent 且没有 compare，只能把全部文件视为新增。
func GitCommitFiles(ctx context.Context, repo string, commit Commit, compare *Commit) ([]FileChange, error) {
	var args []string
	if base := commit.diffBase(compare); base != "" {
		args = []string{"diff", "--name-status", "-z", "-M", base, commit.Hash}
	} else {
		args = []string{"show", "--format=", "--name-status", "-z", "-M", commit.Hash}
	}
	diff, err := gitOutput(ctx, repo, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("git commit files error: %w", err)
	}
	return parseNameStatus(diff, ScopeCommit), nil
}

// GitLocalChanges 返回本地工作区的全部变更：
// 暂存区（index vs HEAD）、未暂存（worktree vs index）和未跟踪文件。
func GitLocalChanges(ctx context.Context, repo string) ([]FileChange, error) {
	staged, err := gitOutput(ctx, repo, gitReadOnlyEnv(), "diff", "--cached", "--name-status", "-z", "-M")
	if err != nil {
		return nil, fmt.Errorf("git staged changes error: %w", err)
	}

	unstaged, err := gitOutput(ctx, repo, gitReadOnlyEnv(), "diff", "--name-status", "-z", "-M")
	if err != nil {
		return nil, fmt.Errorf("git unstaged changes error: %w", err)
	}

	untracked, err := gitOutput(ctx, repo, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("git untracked files error: %w", err)
	}

	changes := parseNameStatus(staged, ScopeStaged)
	changes = append(changes, parseNameStatus(unstaged, ScopeUnstaged)...)
	for _, path := range strings.Split(untracked, "\x00") {
		if path == "" {
			continue
		}
		changes = append(changes, FileChange{Status: "?", Path: path, Scope: ScopeUntracked})
	}
	return changes, nil
}

// parseNameStatus 解析 git --name-status -z 的输出：
// 每项为 status\0path\0，R/C 状态后跟 oldPath\0newPath\0。
func parseNameStatus(output string, scope ChangeScope) []FileChange {
	fields := strings.Split(output, "\x00")
	var changes []FileChange
	for i := 0; i < len(fields); {
		status := fields[i]
		i++
		if status == "" || i >= len(fields) {
			continue
		}

		change := FileChange{Status: status, Path: fields[i], Scope: scope}
		i++
		if status[0] == 'R' || status[0] == 'C' {
			if i >= len(fields) {
				break
			}
			change.OldPath = change.Path
			change.Path = fields[i]
			i++
		}

		changes = append(changes, change)
	}
	return changes
}

// gitReadOnlyEnv 禁止只读查询顺手刷新 index：含 submodule 时 git diff 会在
// .git/modules/*/index.lock 上加锁，触发文件监听后又回到这里，形成刷新死循环。
func gitReadOnlyEnv() []string {
	return append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
}

// change op

// MARK: stage

// GitStage 把 changes 对应的改动加入暂存区；删除和重命名也会一并在索引中更新。
func GitStage(ctx context.Context, repo string, changes []FileChange) error {
	paths := changePaths(changes)
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"add", "-A", "--"}, paths...)
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return fmt.Errorf("git stage error: %w", gitStderr(err))
	}
	return nil
}

// GitUnstage 把 changes 从暂存区移回工作区。
func GitUnstage(ctx context.Context, repo string, changes []FileChange) error {
	paths := changePaths(changes)
	if len(paths) == 0 {
		return nil
	}

	// 空仓库还没有 HEAD，reset 无法执行，只能把文件从索引里移除。
	hasHead, err := gitRefExists(ctx, repo, "HEAD")
	if err != nil {
		return fmt.Errorf("git unstage error: %w", err)
	}
	if !hasHead {
		args := append([]string{"rm", "-r", "--cached", "-q", "--"}, paths...)
		if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
			return fmt.Errorf("git unstage error: %w", gitStderr(err))
		}
		return nil
	}

	args := append([]string{"reset", "-q", "HEAD", "--"}, paths...)
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return fmt.Errorf("git unstage error: %w", gitStderr(err))
	}
	return nil
}

// changePaths 汇总多个变更需要传给 git 的路径，跳过没有路径的占位项。
func changePaths(changes []FileChange) []string {
	var paths []string
	for _, change := range changes {
		if change.Path == "" {
			continue
		}
		paths = append(paths, change.paths()...)
	}
	return paths
}

// GitDiscard 丢弃 change 对应的改动：
// 未跟踪文件直接删除，未暂存改动恢复成索引版本，已暂存改动重置回 HEAD。
func GitDiscard(ctx context.Context, repo string, change FileChange) error {
	if change.Path == "" {
		return nil
	}
	switch change.Scope {
	case ScopeUntracked:
		return removeWorktree(repo, change.Path)
	case ScopeUnstaged:
		return discardWorktree(ctx, repo, change)
	case ScopeStaged:
		return discardStaged(ctx, repo, change)
	default:
		return fmt.Errorf("unknown change scope: %d", change.Scope)
	}
}

// discardWorktree 丢弃工作区改动；重命名需要恢复旧路径并删除新路径。
// 纯大小写重命名在大小写不敏感文件系统上新旧路径指向同一文件，
// 需先删除新路径及可能变空的旧大小写父目录再恢复旧路径，避免删掉刚恢复的文件。
func discardWorktree(ctx context.Context, repo string, change FileChange) error {
	if change.OldPath != "" {
		if strings.EqualFold(change.OldPath, change.Path) {
			if err := removeWorktree(repo, change.Path); err != nil {
				return err
			}
			newDir := filepath.Dir(filepath.FromSlash(change.Path))
			oldDir := filepath.Dir(filepath.FromSlash(change.OldPath))
			for newDir != "." && newDir != oldDir {
				if err := os.Remove(filepath.Join(repo, newDir)); err != nil {
					break
				}
				newDir = filepath.Dir(newDir)
				oldDir = filepath.Dir(oldDir)
			}
			return restoreWorktree(ctx, repo, change.OldPath)
		}
		if err := restoreWorktree(ctx, repo, change.OldPath); err != nil {
			return err
		}
		return removeWorktree(repo, change.Path)
	}
	return restoreWorktree(ctx, repo, change.Path)
}

// discardStaged 把文件重置回 HEAD：先重置索引，再按状态恢复或删除工作区文件。
func discardStaged(ctx context.Context, repo string, change FileChange) error {
	hasHead, err := gitRefExists(ctx, repo, "HEAD")
	if err != nil {
		return fmt.Errorf("git discard error: %w", err)
	}
	if !hasHead {
		args := append([]string{"rm", "-r", "--cached", "-q", "--"}, change.paths()...)
		if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
			return fmt.Errorf("git discard error: %w", gitStderr(err))
		}
		return removeWorktree(repo, change.Path)
	}

	args := append([]string{"reset", "-q", "HEAD", "--"}, change.paths()...)
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return fmt.Errorf("git discard error: %w", gitStderr(err))
	}

	if change.Status != "" && change.Status[0] == 'A' {
		// 已暂存的新文件在 HEAD 里不存在，重置索引后还要删掉工作区文件。
		return removeWorktree(repo, change.Path)
	}
	return discardWorktree(ctx, repo, change)
}

// restoreWorktree 用索引里的版本覆盖工作区文件。
func restoreWorktree(ctx context.Context, repo string, paths ...string) error {
	args := append([]string{"restore", "--worktree", "--"}, paths...)
	if _, err := gitOutput(ctx, repo, nil, args...); err != nil {
		return fmt.Errorf("git restore error: %w", gitStderr(err))
	}
	return nil
}

// removeWorktree 删除工作区文件；文件已不存在时视为成功。
func removeWorktree(repo, path string) error {
	err := os.Remove(filepath.Join(repo, path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove file error: %w", err)
	}
	return nil
}

// gitRefExists 精确判断引用是否存在。
// refs/ 命名空间走 for-each-ref 做大小写敏感比对，避免大小写不敏感文件系统上
// show-ref 对松散引用忽略大小写；HEAD 等顶层引用走 show-ref --verify。
func gitRefExists(ctx context.Context, repo, ref string) (bool, error) {
	if rest, ok := strings.CutPrefix(ref, "refs/"); ok {
		// 取 refs/<namespace>（如 refs/heads、refs/tags）作为枚举根目录，
		// 避免多级目录前缀在大小写不敏感文件系统上失真。
		prefix := "refs"
		if ns, _, ok := strings.Cut(rest, "/"); ok && ns != "" {
			prefix = "refs/" + ns
		}
		refs, err := gitOutput(ctx, repo, nil, "for-each-ref", "--format=%(refname)", prefix)
		if err != nil {
			return false, gitStderr(err)
		}
		for line := range strings.Lines(refs) {
			if strings.TrimRight(line, "\r\n") == ref {
				return true, nil
			}
		}
		return false, nil
	}

	_, err := gitOutputTrimmed(ctx, repo, "show-ref", "--verify", "--quiet", ref)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, gitStderr(err)
}

// MARK: partial-stage

// GitApplyLines 把 lines 对应的改动暂存；change 已暂存时反向应用，把这些行移回工作区。
// lines 可以来自 -w 的 diff：这里会重新取一份不忽略空白的单栏 diff 生成补丁，
// 否则只改了空白的行在补丁里是工作区文本，和索引对不上。
// 选中的行在新 diff 里找不到时说明文件已经变化，直接报错，不改索引。
// 补丁通过 stdin 交给 git apply，失败时索引保持不变。
func GitApplyLines(ctx context.Context, repo string, change FileChange, lines []LineRef) error {
	diff, err := GitLocalFileDiff(ctx, repo, change, DiffOptions{})
	if err != nil {
		return err
	}
	reverse := change.Scope == ScopeStaged
	patch, ok := diff.PatchForLines(lines, change.Path, reverse)
	if !ok {
		return errors.New("diff changed, reload and retry")
	}
	return gitApplyPatch(ctx, repo, patch, true, reverse, false)
}

// GitDiscardLines 丢弃 change 中选中的行：未暂存和未跟踪文件只恢复工作区，
// 已暂存的文件把选中行从索引和工作区一起重置回 HEAD。
// 与 GitApplyLines 一样重新生成不带 -w 的补丁；选中的行找不到时报错，不改动任何内容。
func GitDiscardLines(ctx context.Context, repo string, change FileChange, lines []LineRef) error {
	diff, err := GitLocalFileDiff(ctx, repo, change, DiffOptions{})
	if err != nil {
		return err
	}
	patch, ok := diff.PatchForLines(lines, change.Path, true)
	if !ok {
		return errors.New("diff changed, reload and retry")
	}

	if change.Scope != ScopeStaged {
		return gitApplyPatch(ctx, repo, patch, false, true, false)
	}

	// 已暂存的文件要同时恢复索引和工作区。先检查两边都能应用，
	// 避免只改了一边就失败；工作区和其他未暂存改动冲突时整体放弃。
	if err := gitApplyPatch(ctx, repo, patch, true, true, true); err != nil {
		return err
	}
	if err := gitApplyPatch(ctx, repo, patch, false, true, true); err != nil {
		return err
	}
	if err := gitApplyPatch(ctx, repo, patch, false, true, false); err != nil {
		return err
	}
	return gitApplyPatch(ctx, repo, patch, true, true, false)
}

// gitApplyPatch 把 patch 通过 stdin 交给 git apply；cached 作用于索引，
// reverse 反向应用，check 只检查不落盘。
func gitApplyPatch(ctx context.Context, repo, patch string, cached, reverse, check bool) error {
	args := []string{"apply", "--recount", "--whitespace=nowarn"}
	if cached {
		args = append(args, "--cached")
	}
	if reverse {
		args = append(args, "--reverse")
	}
	if check {
		args = append(args, "--check")
	}
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	cmd.Stdin = strings.NewReader(patch)
	if _, err := cmd.Output(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("git apply patch error: %w", gitStderr(err))
	}
	return nil
}

// MARK: diff

// Diff 是渲染后的 diff：内嵌 diff.Document 供文本展示与选区操作，
// Image 非 nil 时表示该二进制文件至少一侧是可预览图片。
type Diff struct {
	diff.Document
	Image *ImageDiff
}

// Block 是一个 hunk 在渲染文本中的行范围。
type Block = diff.Block

// LineRef 按文件行号标识 diff 中的一行改动。
type LineRef = diff.LineRef

// DiffOptions 是渲染单个文件 diff 时的展示选项。
// 它只作为方法参数使用，由调用方按当前状态动态组装，不保存在 State 中。
type DiffOptions struct {
	IgnoreWhitespace bool
	SideBySide       bool
	// ContextSize 是 hunk 上下文的行数；<=0 时不传 --unified，沿用 git 的默认行为。
	ContextSize int
	// Width 是 diff 渲染的目标宽度（面板内宽）；<=0 时使用默认宽度。
	Width int
}

// DefaultDiffContextSize 是 hunk 上下文的默认行数，与 git 的默认值一致。
const DefaultDiffContextSize = 3

// FullDiffContextSize 大到足以覆盖任何文件，用来显示完整文件。
const FullDiffContextSize = 1000000

// String 把影响 diff 渲染结果的选项编码成稳定的缓存 key。
func (o DiffOptions) String() string {
	return fmt.Sprintf("%t\x00%t\x00%d\x00%d", o.IgnoreWhitespace, o.SideBySide, o.ContextSize, o.Width)
}

// GitFileDiff 相对 compare 计算单个文件的 diff，并交给内置渲染器处理。
// compare 为 nil 时相对第一个 parent；options.IgnoreWhitespace 为 true 时用 -w 忽略纯空白改动；
// options.ContextSize 控制 hunk 上下文行数，设成 FullDiffContextSize 可显示完整文件。
func GitFileDiff(ctx context.Context, repo string, commit Commit, compare *Commit, change FileChange, options DiffOptions) (Diff, error) {
	var args []string
	if base := commit.diffBase(compare); base != "" {
		args = diffArgs([]string{"diff", "-M", "--no-color", "--no-ext-diff"}, options, base, commit.Hash, "--")
	} else {
		args = diffArgs([]string{"show", "--format=", "-M", "--no-color", "--no-ext-diff"}, options, commit.Hash, "--")
	}
	// 重命名/复制需要同时限制新旧路径，否则 git 会把新路径识别成新增文件
	if change.OldPath != "" {
		args = append(args, change.OldPath)
	}
	args = append(args, change.Path)

	diff, err := gitOutput(ctx, repo, gitDiffEnv(), args...)
	if err != nil {
		return Diff{}, fmt.Errorf("git file diff error: %w", err)
	}
	if ctx.Err() != nil {
		return Diff{}, ctx.Err()
	}
	if isBinaryDiff(diff) {
		oldSide, newSide := commitBinarySides(commit, compare, change)
		return binaryDiff(ctx, repo, change, oldSide, newSide), nil
	}
	return colorizeDiff(diff, options)
}

// GitLocalFileDiff 计算本地单个文件的 diff：暂存区相对 HEAD、工作区相对暂存区，
// 未跟踪文件则与 /dev/null 对比，生成可直接展示的新增 diff。
// 已跟踪文件按 options.IgnoreWhitespace 决定是否用 -w 忽略纯空白改动；
// 未跟踪文件与 /dev/null 对比，无需该参数。
func GitLocalFileDiff(ctx context.Context, repo string, change FileChange, options DiffOptions) (Diff, error) {
	var diff string
	var err error

	switch change.Scope {
	case ScopeStaged:
		diff, err = gitWorkingDiff(ctx, repo, change, diffArgs([]string{"diff", "--cached", "-M"}, options)...)
	case ScopeUnstaged:
		diff, err = gitWorkingDiff(ctx, repo, change, diffArgs([]string{"diff", "-M"}, options)...)
	case ScopeUntracked:
		diff, err = gitDiffNoIndex(ctx, repo, change.Path)
	default:
		return Diff{}, fmt.Errorf("unknown change scope: %d", change.Scope)
	}
	if err != nil {
		return Diff{}, fmt.Errorf("git local diff error: %w", err)
	}
	if ctx.Err() != nil {
		return Diff{}, ctx.Err()
	}
	if isBinaryDiff(diff) {
		oldSide, newSide := localBinarySides(change)
		return binaryDiff(ctx, repo, change, oldSide, newSide), nil
	}
	return colorizeDiff(diff, options)
}

// diffArgs 生成 git diff 参数：按 options 插入 -w 和 --unified=<n>，其余参数保持调用方顺序。
func diffArgs(command []string, options DiffOptions, rest ...string) []string {
	args := make([]string, 0, len(command)+len(rest)+2)
	args = append(args, command...)
	if options.IgnoreWhitespace {
		args = append(args, "-w")
	}
	if options.ContextSize > 0 {
		args = append(args, fmt.Sprintf("--unified=%d", options.ContextSize))
	}
	return append(args, rest...)
}

// gitWorkingDiff 限制到单个文件；重命名/复制需要同时传入旧路径，否则会被识别成新增文件。
func gitWorkingDiff(ctx context.Context, repo string, change FileChange, base ...string) (string, error) {
	args := append(base, "--no-color", "--no-ext-diff", "--")
	if change.OldPath != "" {
		args = append(args, change.OldPath)
	}
	args = append(args, change.Path)
	return gitOutput(ctx, repo, gitDiffEnv(), args...)
}

// gitDiffNoIndex 生成未跟踪文件相对 /dev/null 的 diff。
// git diff --no-index 在文件有差异时退出码为 1，这属于正常结果。
func gitDiffNoIndex(ctx context.Context, repo, path string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--no-color", "/dev/null", "--", path)
	cmd.Dir = repo
	cmd.Env = gitDiffEnv()
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
			return string(output), nil
		}
		return "", err
	}
	return string(output), nil
}

// gitDiffEnv 强制 git 输出英文提示；isBinaryDiff 依赖 "Binary files ... differ" 文案。
// 只用于 diff 命令，不影响其它 git 操作的本地化输出。
func gitDiffEnv() []string {
	return append(os.Environ(), "LC_ALL=C")
}

// MARK: other

// gitStderr 取出 git 写进 stderr 的原文（如未提交改动冲突），
// 否则调用方只能看到 "exit status 1"。
func gitStderr(err error) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if message := strings.TrimSpace(string(exitErr.Stderr)); message != "" {
			return errors.New(message)
		}
	}
	return err
}

func gitOutputTrimmed(ctx context.Context, repo string, args ...string) (string, error) {
	output, err := gitOutput(ctx, repo, nil, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

// gitOutput 保留原始输出，供 -z 分隔的路径解析使用，避免 TrimSpace 破坏文件名。
// env 为 nil 时继承当前进程环境。
// 命令失败时仍返回已捕获的 stdout，供 push --porcelain 这类机器可读输出使用。
func gitOutput(ctx context.Context, repo string, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = repo
	cmd.Env = env
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return string(output), err
	}
	return string(output), nil
}
