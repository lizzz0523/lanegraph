package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testRepo 是一个临时 git 仓库，只用于集成测试。
type testRepo struct {
	t   *testing.T
	dir string
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	// 隔离全局配置，避免 commit.gpgsign 等影响结果。
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	repo := &testRepo{t: t, dir: t.TempDir()}
	repo.git("init", "-q", "-b", "main")
	repo.git("config", "commit.gpgsign", "false")
	repo.git("config", "tag.gpgsign", "false")
	return repo
}

func (r *testRepo) tryGit(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return string(out), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return string(out), err
	}
	return string(out), nil
}

func (r *testRepo) git(args ...string) string {
	r.t.Helper()
	out, err := r.tryGit(args...)
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *testRepo) write(path, content string) {
	r.t.Helper()
	abs := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) read(path string) string {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.dir, path))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(data)
}

func (r *testRepo) head() string {
	r.t.Helper()
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

func (r *testRepo) commit(subject string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", subject)
	return r.head()
}

func (r *testRepo) checkout(ref string) {
	r.t.Helper()
	r.git("checkout", "-q", ref)
}

// findBranch 按名字查找分支。
func findBranch(branches []Branch, name string) (Branch, bool) {
	for _, branch := range branches {
		if branch.Name == name {
			return branch, true
		}
	}
	return Branch{}, false
}

// changeFor 按 scope 和路径查找文件变更。
func changeFor(t *testing.T, changes []FileChange, scope ChangeScope, path string) FileChange {
	t.Helper()
	for _, change := range changes {
		if change.Scope == scope && change.Path == path {
			return change
		}
	}
	t.Fatalf("no change with scope %d and path %q in %+v", scope, path, changes)
	return FileChange{}
}

// diffRowWithNew 返回新侧内容为 text 的渲染行号。
func diffRowWithNew(t *testing.T, doc Diff, text string) int {
	t.Helper()
	for i, row := range doc.Rows {
		if row.HasNew && row.New == text {
			return i
		}
	}
	t.Fatalf("no row with new content %q", text)
	return -1
}

// selectedLines 在 change 的本地 diff 里选中新侧内容从 lines 首项到末项的连续行；
// lines 为空时选中整份 diff。diff 和界面默认一样忽略空白。
func selectedLines(t *testing.T, repo *testRepo, change FileChange, lines ...string) []LineRef {
	t.Helper()
	options := DiffOptions{IgnoreWhitespace: true, Width: 80}
	diff, err := GitLocalFileDiff(context.Background(), repo.dir, change, options)
	if err != nil {
		t.Fatal(err)
	}
	start, end := 0, len(diff.Rows)-1
	if len(lines) > 0 {
		start = diffRowWithNew(t, diff, lines[0])
		end = diffRowWithNew(t, diff, lines[len(lines)-1])
	}
	return diff.LinesForRows(start, end)
}

// applyLocalLines 选中 lines 对应的行并暂存；change 已暂存时取消暂存，与 diff 面板按空格一致。
func applyLocalLines(t *testing.T, repo *testRepo, change FileChange, lines ...string) error {
	t.Helper()
	return GitApplyLines(context.Background(), repo.dir, change, selectedLines(t, repo, change, lines...))
}

// discardLocalLines 选中 lines 对应的行并丢弃，与 diff 面板按 d 一致。
func discardLocalLines(t *testing.T, repo *testRepo, change FileChange, lines ...string) error {
	t.Helper()
	return GitDiscardLines(context.Background(), repo.dir, change, selectedLines(t, repo, change, lines...))
}

// conflictingRepo 构造两个分支修改同一文件的仓库，返回 main 和 feature 的最新提交。
func conflictingRepo(t *testing.T) (*testRepo, string, string) {
	t.Helper()
	repo := newTestRepo(t)
	repo.write("a.txt", "base\n")
	repo.commit("base")

	repo.git("checkout", "-q", "-b", "feature")
	repo.write("a.txt", "feature\n")
	feature := repo.commit("feature change")

	repo.checkout("main")
	repo.write("a.txt", "main\n")
	mainHead := repo.commit("main change")
	return repo, mainHead, feature
}

func TestGitRoot(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("sub/file.txt", "x\n")
	repo.commit("first")

	got, err := filepath.EvalSymlinks(GitRoot(ctx, filepath.Join(repo.dir, "sub")))
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("GitRoot(sub) = %q, want %q", got, want)
	}

	// 不在仓库内时原样返回。
	outside := t.TempDir()
	if got := GitRoot(ctx, outside); got != outside {
		t.Errorf("GitRoot(outside) = %q, want %q", got, outside)
	}
}

func TestGitHead(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")
	if _, err := GitCreateTag(ctx, repo.dir, "v1", first); err != nil {
		t.Fatal(err)
	}

	ref, branch, hash := GitHead(ctx, repo.dir)
	if ref != "main" || branch != "main" || hash != second {
		t.Errorf("on branch = (%q, %q, %q), want (main, main, %s)", ref, branch, hash, second)
	}

	// detached 时优先显示指向该提交的 tag，且没有检出分支。
	if _, err := GitCheckoutTag(ctx, repo.dir, Tag{Name: "v1"}); err != nil {
		t.Fatal(err)
	}
	ref, branch, hash = GitHead(ctx, repo.dir)
	if ref != "v1" || branch != "" || hash != first {
		t.Errorf("detached at tag = (%q, %q, %q), want (v1, \"\", %s)", ref, branch, hash, first)
	}

	// 存在与 tag 同名的本地分支时，detached HEAD 仍不能把它当成已检出的分支。
	repo.git("branch", "v1", second)
	ref, branch, hash = GitHead(ctx, repo.dir)
	if ref != "v1" || branch != "" || hash != first {
		t.Errorf("detached at tag with same-name branch = (%q, %q, %q), want (v1, \"\", %s)", ref, branch, hash, first)
	}

	// checkout 同名分支后 HEAD 才真正指向它。
	repo.checkout("v1")
	ref, branch, hash = GitHead(ctx, repo.dir)
	if ref != "v1" || branch != "v1" || hash != second {
		t.Errorf("on same-name branch = (%q, %q, %q), want (v1, v1, %s)", ref, branch, hash, second)
	}

	// 没有 tag 时回退到 7 位短 hash。
	repo.checkout(second)
	ref, branch, hash = GitHead(ctx, repo.dir)
	if want := shortHash(second); ref != want || branch != "" || hash != second {
		t.Errorf("detached at commit = (%q, %q, %q), want (%s, \"\", %s)", ref, branch, hash, want, second)
	}
}

func TestGitUser(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	// 全局配置已隔离，未设置时两项都为空。
	if got := GitUser(ctx, repo.dir); got != (User{}) {
		t.Errorf("GitUser = %+v, want empty", got)
	}

	repo.git("config", "user.name", "John Doe")
	repo.git("config", "user.email", "John.Doe@Example.com")
	want := User{Name: "John Doe", Email: "John.Doe@Example.com"}
	if got := GitUser(ctx, repo.dir); got != want {
		t.Errorf("GitUser = %+v, want %+v", got, want)
	}
}

func TestGitDir(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	got, err := GitDir(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := filepath.EvalSymlinks(filepath.Join(repo.dir, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	got, err = filepath.EvalSymlinks(got)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("GitDir = %q, want %q", got, want)
	}
}

func TestGitTrackedDirs(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	root, err := filepath.EvalSymlinks(repo.dir)
	if err != nil {
		t.Fatal(err)
	}

	dirs, err := GitTrackedDirs(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 1 {
		t.Fatalf("GitTrackedDirs empty repo = %v, want only root", dirs)
	}
	gotRoot, err := filepath.EvalSymlinks(dirs[0])
	if err != nil {
		t.Fatal(err)
	}
	if gotRoot != root {
		t.Errorf("GitTrackedDirs empty repo root = %q, want %q", gotRoot, root)
	}

	repo.write("root.txt", "root\n")
	repo.write("src/a.go", "a\n")
	repo.write("src/deep/b.go", "b\n")
	repo.write("lib/deep/c.go", "c\n")
	repo.commit("init")

	dirs, err = GitTrackedDirs(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		dir, err = filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, dir)
	}
	slices.Sort(got)
	want := []string{
		root,
		filepath.Join(root, "src"),
		filepath.Join(root, "src", "deep"),
		filepath.Join(root, "lib"),
		filepath.Join(root, "lib", "deep"),
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("GitTrackedDirs = %v, want %v", got, want)
	}
}

func TestGitIgnoredDirs(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write(".gitignore", "node_modules/\ndist/\nsrc/generated/\n*.log\n")
	repo.write("node_modules/pkg/a.js", "a\n")
	repo.write("dist/a.js", "a\n")
	repo.write("src/generated/a.go", "a\n")
	repo.write("src/keep/a.go", "keep\n")
	repo.write("src/keep/ignored.log", "log\n")
	repo.commit("init")

	dirs, err := GitIgnoredDirs(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		filepath.Join(repo.dir, "dist"),
		filepath.Join(repo.dir, "node_modules"),
		filepath.Join(repo.dir, "src", "generated"),
	}
	slices.Sort(want)
	if !slices.Equal(dirs, want) {
		t.Errorf("GitIgnoredDirs = %v, want %v", dirs, want)
	}
}

func TestGitWorktrees(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "base\n")
	repo.commit("base")

	linked := filepath.Join(t.TempDir(), "linked")
	if _, err := GitCreateWorktree(ctx, repo.dir, linked, "linked", true); err != nil {
		t.Fatal(err)
	}

	mainRoot, err := filepath.EvalSymlinks(repo.dir)
	if err != nil {
		t.Fatal(err)
	}

	check := func(dir, current string) {
		t.Helper()
		worktrees, err := GitWorktrees(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(worktrees) != 2 {
			t.Fatalf("GitWorktrees(%q) = %+v, want 2 entries", dir, worktrees)
		}

		resolvedCurrent, err := filepath.EvalSymlinks(current)
		if err != nil {
			t.Fatal(err)
		}
		for i, worktree := range worktrees {
			path, err := filepath.EvalSymlinks(worktree.Path)
			if err != nil {
				t.Fatal(err)
			}
			// 主工作区排在最前面。
			if i == 0 && path != mainRoot {
				t.Errorf("GitWorktrees(%q)[0] = %q, want %q", dir, worktree.Path, repo.dir)
			}
			if want := path == resolvedCurrent; worktree.Current != want {
				t.Errorf("GitWorktrees(%q): %q Current = %t, want %t", dir, worktree.Path, worktree.Current, want)
			}
		}
	}

	check(repo.dir, repo.dir)
	check(linked, linked)

	// 大小写不敏感文件系统上，传入大小写不同的路径仍能识别当前工作区。
	altLinked := filepath.Join(filepath.Dir(linked), "LINKED")
	if info1, err1 := os.Stat(linked); err1 == nil {
		if info2, err2 := os.Stat(altLinked); err2 == nil && os.SameFile(info1, info2) {
			check(altLinked, linked)
		}
	}

	// branch 行用于判断分支是否已在某个工作区检出。
	worktrees, err := GitWorktrees(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(worktrees) != 2 {
		t.Fatalf("GitWorktrees = %+v, want 2 entries", worktrees)
	}
	if worktrees[0].Branch != "main" || worktrees[1].Branch != "linked" {
		t.Errorf("worktree branches = %q/%q, want main/linked", worktrees[0].Branch, worktrees[1].Branch)
	}

	// locked 状态从 porcelain 的 locked 行读出，unlock 后恢复。
	lockedState := func() bool {
		t.Helper()
		worktrees, err := GitWorktrees(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		target, err := filepath.EvalSymlinks(linked)
		if err != nil {
			t.Fatal(err)
		}
		for _, worktree := range worktrees {
			path, err := filepath.EvalSymlinks(worktree.Path)
			if err != nil {
				t.Fatal(err)
			}
			if path == target {
				return worktree.Locked
			}
		}
		t.Fatalf("worktree %q not found in %+v", linked, worktrees)
		return false
	}

	if err := GitSetWorktreeLock(ctx, repo.dir, linked, true); err != nil {
		t.Fatal(err)
	}
	if !lockedState() {
		t.Errorf("locked worktree Locked = false, want true")
	}
	if err := GitSetWorktreeLock(ctx, repo.dir, linked, false); err != nil {
		t.Fatal(err)
	}
	if lockedState() {
		t.Errorf("unlocked worktree Locked = true, want false")
	}

	// 主工作区不能锁定，git 会直接报错。
	if err := GitSetWorktreeLock(ctx, repo.dir, repo.dir, true); err == nil {
		t.Errorf("GitSetWorktreeLock(main worktree) = nil, want error")
	}
}

func TestGitCreateDeleteWorktree(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "base\n")
	repo.commit("base")

	hasWorktree := func(path string) bool {
		t.Helper()
		worktrees, err := GitWorktrees(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, worktree := range worktrees {
			if resolved, err := filepath.EvalSymlinks(worktree.Path); err == nil && resolved == target {
				return true
			}
		}
		return false
	}

	// newBranch 为 true 时从 HEAD 新建分支。
	created := filepath.Join(t.TempDir(), "created")
	name, err := GitCreateWorktree(ctx, repo.dir, created, "feature", true)
	if err != nil || name != "feature" {
		t.Fatalf("GitCreateWorktree = %q, %v", name, err)
	}
	if !hasWorktree(created) {
		t.Errorf("worktree %q not found after GitCreateWorktree", created)
	}
	if out := strings.TrimSpace(repo.git("branch", "--list", "feature")); out == "" {
		t.Errorf("branch feature was not created")
	}

	// newBranch 为 false 时检出已有分支。
	repo.git("branch", "existing")
	checkedOut := filepath.Join(t.TempDir(), "existing")
	name, err = GitCreateWorktree(ctx, repo.dir, checkedOut, "existing", false)
	if err != nil || name != "existing" {
		t.Fatalf("GitCreateWorktree(existing branch) = %q, %v", name, err)
	}
	if !hasWorktree(checkedOut) {
		t.Errorf("worktree %q not found after checking out existing branch", checkedOut)
	}

	// 干净的 worktree 可以直接删除，不需要 force。
	for _, path := range []string{created, checkedOut} {
		if err := GitDeleteWorktree(ctx, repo.dir, path, false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("clean worktree %q still exists after delete: err = %v", path, err)
		}
	}

	// 有本地改动时普通删除会返回 ErrWorktreeDirty，目录保留。
	dirty := filepath.Join(t.TempDir(), "dirty")
	if _, err := GitCreateWorktree(ctx, repo.dir, dirty, "dirty", true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirty, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := GitDeleteWorktree(ctx, repo.dir, dirty, false); !errors.Is(err, ErrWorktreeDirty) {
		t.Errorf("GitDeleteWorktree(dirty) = %v, want ErrWorktreeDirty", err)
	}
	if _, err := os.Stat(dirty); err != nil {
		t.Errorf("dirty worktree removed without force: %v", err)
	}

	if err := GitDeleteWorktree(ctx, repo.dir, dirty, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dirty); !os.IsNotExist(err) {
		t.Errorf("dirty worktree still exists after force delete: err = %v", err)
	}
}

func TestGitBranches(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	head := repo.commit("first")
	repo.git("branch", "feature")
	repo.git("update-ref", "refs/remotes/origin/main", head)
	repo.git("update-ref", "refs/remotes/origin/feature", head)
	repo.git("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	branches, err := GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 4 {
		t.Fatalf("len(branches) = %d (%+v), want 4", len(branches), branches)
	}

	main, ok := findBranch(branches, "main")
	if !ok || main.Remote || main.Hash != head {
		t.Errorf("main = %+v, ok = %v, want local branch at %s", main, ok, head)
	}
	if feature, ok := findBranch(branches, "feature"); !ok || feature.Remote {
		t.Errorf("feature = %+v, ok = %v, want local branch", feature, ok)
	}
	remote, ok := findBranch(branches, "origin/feature")
	if !ok {
		t.Fatalf("origin/feature not found in %+v", branches)
	}
	if !remote.Remote || remote.RemoteName != "origin" || remote.Hash != head {
		t.Errorf("origin/feature = %+v, want remote origin at %s", remote, head)
	}
	if remote.LocalName() != "feature" {
		t.Errorf("origin/feature LocalName() = %q, want %q", remote.LocalName(), "feature")
	}
	// origin/HEAD 是符号引用，不能作为分支展示。
	if _, ok := findBranch(branches, "origin/HEAD"); ok {
		t.Error("origin/HEAD should be skipped")
	}
}

func TestGitCreateDeleteBranch(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")

	name, err := GitCreateBranch(ctx, repo.dir, "feature", first)
	if err != nil || name != "feature" {
		t.Fatalf("GitCreateBranch = %q, %v", name, err)
	}
	if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "feature" {
		t.Errorf("current branch = %q, want feature", current)
	}

	// startPoint 为空时从 HEAD 创建。
	if name, err := GitCreateBranch(ctx, repo.dir, "from-head", ""); err != nil || name != "from-head" {
		t.Fatalf("GitCreateBranch(from head) = %q, %v", name, err)
	}

	repo.checkout("main")
	if err := GitDeleteBranch(ctx, repo.dir, Branch{Name: "feature"}, false); err != nil {
		t.Fatal(err)
	}
	branches, err := GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findBranch(branches, "feature"); ok {
		t.Error("feature still exists after delete")
	}
	if err := GitDeleteBranch(ctx, repo.dir, Branch{Name: "feature"}, false); err == nil {
		t.Error("want error deleting a missing branch")
	}
}

func TestGitRenameBranch(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	repo.git("branch", "feature")

	// 重命名非当前分支。
	got, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "feature"}, "feat/renamed")
	if err != nil || got != "feat/renamed" {
		t.Fatalf("GitRenameBranch = %q, %v", got, err)
	}
	branches, err := GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findBranch(branches, "feature"); ok {
		t.Error("old branch feature still exists")
	}
	renamed, ok := findBranch(branches, "feat/renamed")
	if !ok || renamed.Hash != first {
		t.Fatalf("renamed branch = %+v, ok=%v, want hash %s", renamed, ok, first)
	}

	// 纯大小写重命名（兼容大小写不敏感文件系统），含叶子名和目录前缀大小写变更。
	if got, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "feat/renamed"}, "feat/Renamed"); err != nil || got != "feat/Renamed" {
		t.Fatalf("case-only GitRenameBranch = %q, %v", got, err)
	}
	branches, err = GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findBranch(branches, "feat/Renamed"); !ok {
		t.Errorf("feat/Renamed not found in %+v", branches)
	}
	if got, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "feat/Renamed"}, "Feat/Renamed"); err != nil || got != "Feat/Renamed" {
		t.Fatalf("dir-prefix case-only GitRenameBranch = %q, %v", got, err)
	}
	branches, err = GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := findBranch(branches, "Feat/Renamed"); !ok {
		t.Errorf("Feat/Renamed not found in %+v", branches)
	}

	// 重命名当前检出的 HEAD 分支。
	if got, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "main"}, "trunk"); err != nil || got != "trunk" {
		t.Fatalf("GitRenameBranch(HEAD) = %q, %v", got, err)
	}
	if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "trunk" {
		t.Errorf("current branch = %q, want trunk", current)
	}

	// 重命名为同名直接返回，不做修改。
	if got, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "trunk"}, "trunk"); err != nil || got != "trunk" {
		t.Fatalf("same-name GitRenameBranch = %q, %v", got, err)
	}

	// 目标分支已存在时报错且不覆盖。
	if _, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "trunk"}, "Feat/Renamed"); err == nil {
		t.Error("want error renaming to existing branch")
	}

	// 远端分支拒绝重命名。
	if _, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "origin/main", Remote: true, RemoteName: "origin"}, "origin/other"); err == nil {
		t.Error("want error renaming remote branch")
	}
}

func TestGitCheckoutBranch(t *testing.T) {
	ctx := context.Background()

	t.Run("local branch", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "1\n")
		repo.commit("first")
		repo.git("branch", "feature")

		local, err := GitCheckoutBranch(ctx, repo.dir, Branch{Name: "feature"})
		if err != nil {
			t.Fatal(err)
		}
		if local != "feature" {
			t.Errorf("checkout returned %q, want feature", local)
		}
		if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "feature" {
			t.Errorf("current branch = %q, want feature", current)
		}
	})

	t.Run("remote creates tracking branch", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "1\n")
		head := repo.commit("first")
		// checkout --track 要求 origin 已配置，这里用一个空的裸仓库充当远端。
		remoteDir := t.TempDir()
		repo.git("init", "--bare", "-q", filepath.Join(remoteDir, "remote.git"))
		repo.git("remote", "add", "origin", filepath.Join(remoteDir, "remote.git"))
		repo.git("update-ref", "refs/remotes/origin/feature", head)

		local, err := GitCheckoutBranch(ctx, repo.dir, Branch{Name: "origin/feature", Remote: true, RemoteName: "origin"})
		if err != nil {
			t.Fatal(err)
		}
		if local != "feature" {
			t.Errorf("checkout returned %q, want feature", local)
		}
		if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "feature" {
			t.Errorf("current branch = %q, want feature", current)
		}
		if upstream := strings.TrimSpace(repo.git("rev-parse", "--abbrev-ref", "@{u}")); upstream != "origin/feature" {
			t.Errorf("upstream = %q, want origin/feature", upstream)
		}
	})

	t.Run("remote with existing local branch", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "1\n")
		head := repo.commit("first")
		remoteDir := t.TempDir()
		repo.git("init", "--bare", "-q", filepath.Join(remoteDir, "remote.git"))
		repo.git("remote", "add", "origin", filepath.Join(remoteDir, "remote.git"))
		repo.git("update-ref", "refs/remotes/origin/feature", head)

		// 本地已有同名分支，直接切过去，不应重建分支或重置它指向的提交。
		repo.git("checkout", "-q", "-b", "feature")
		repo.write("local.txt", "local\n")
		localHead := repo.commit("local feature")
		repo.checkout("main")

		local, err := GitCheckoutBranch(ctx, repo.dir, Branch{Name: "origin/feature", Remote: true, RemoteName: "origin"})
		if err != nil {
			t.Fatal(err)
		}
		if local != "feature" {
			t.Errorf("checkout returned %q, want feature", local)
		}
		if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "feature" {
			t.Errorf("current branch = %q, want feature", current)
		}
		if got := strings.TrimSpace(repo.git("rev-parse", "feature")); got != localHead {
			t.Errorf("feature = %s, want unchanged %s", got, localHead)
		}
	})
}

func TestGitCheckoutTag(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")

	// 本地分支 foo 指向 second；标签 Foo（仅大小写不同）和 foo（同名）指向 first。
	repo.git("branch", "foo", second)
	repo.git("tag", "Foo", first)

	got, err := GitCheckoutTag(ctx, repo.dir, Tag{Name: "Foo"})
	if err != nil || got != "Foo" {
		t.Fatalf("GitCheckoutTag(Foo) = %q, %v", got, err)
	}
	_, headBranch, headHash := GitHead(ctx, repo.dir)
	if headBranch != "" || headHash != first {
		t.Errorf("after checkout Foo: headBranch=%q headHash=%q, want detached at %q", headBranch, headHash, first)
	}

	// 与本地分支同名时同样检出 tag（detached），不切到分支。
	repo.git("tag", "-d", "Foo")
	repo.git("tag", "foo", first)
	repo.checkout("main")
	got, err = GitCheckoutTag(ctx, repo.dir, Tag{Name: "foo"})
	if err != nil || got != "foo" {
		t.Fatalf("GitCheckoutTag(foo) = %q, %v", got, err)
	}
	_, headBranch, headHash = GitHead(ctx, repo.dir)
	if headBranch != "" || headHash != first {
		t.Errorf("after checkout foo: headBranch=%q headHash=%q, want detached at %q", headBranch, headHash, first)
	}
}

func TestGitTags(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")

	if name, err := GitCreateTag(ctx, repo.dir, "light", first); err != nil || name != "light" {
		t.Fatalf("GitCreateTag(light) = %q, %v", name, err)
	}
	if name, err := GitCreateTag(ctx, repo.dir, "latest", ""); err != nil || name != "latest" {
		t.Fatalf("GitCreateTag(latest) = %q, %v", name, err)
	}
	repo.git("tag", "-a", "annotated", "-m", "annotated tag")

	tags, err := GitTags(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"light": first, "latest": second, "annotated": second}
	if len(tags) != len(want) {
		t.Fatalf("len(tags) = %d (%+v), want %d", len(tags), tags, len(want))
	}
	for _, tag := range tags {
		if tag.Hash != want[tag.Name] {
			t.Errorf("tag %q hash = %q, want %q", tag.Name, tag.Hash, want[tag.Name])
		}
	}

	if err := GitDeleteTag(ctx, repo.dir, Tag{Name: "light"}); err != nil {
		t.Fatal(err)
	}
	tags, err = GitTags(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 2 {
		t.Errorf("after delete len(tags) = %d (%+v), want 2", len(tags), tags)
	}

	// annotated tag 也能删除。
	if err := GitDeleteTag(ctx, repo.dir, Tag{Name: "annotated"}); err != nil {
		t.Fatal(err)
	}
	tags, err = GitTags(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 1 || tags[0].Name != "latest" {
		t.Errorf("after annotated delete tags = %+v, want [latest]", tags)
	}

	if err := GitDeleteTag(ctx, repo.dir, Tag{Name: "missing"}); err == nil {
		t.Error("want error deleting a missing tag")
	}
}

func TestGitRenameTag(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")

	repo.git("tag", "light", first)

	// 创建带有自定义 tagger 与多行消息的附注标签。
	annotatedMsg := "Release v1.0\n\nSecond paragraph line 1\nSecond paragraph line 2\n"
	cmd := exec.Command("git", "tag", "-a", "annotated", "-m", annotatedMsg, second)
	cmd.Dir = repo.dir
	cmd.Env = append(os.Environ(),
		"GIT_COMMITTER_NAME=Alice",
		"GIT_COMMITTER_EMAIL=alice@example.com",
		"GIT_COMMITTER_DATE=1700000000 +0800",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create annotated tag: %v: %s", err, out)
	}

	// 重命名轻量标签：保持轻量标签并指向原提交。
	got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "light"}, "v0.1")
	if err != nil || got != "v0.1" {
		t.Fatalf("GitRenameTag(light) = %q, %v", got, err)
	}
	if objType := strings.TrimSpace(repo.git("cat-file", "-t", "refs/tags/v0.1")); objType != "commit" {
		t.Errorf("lightweight tag object type = %q, want commit", objType)
	}
	if hash := strings.TrimSpace(repo.git("rev-parse", "refs/tags/v0.1^{}")); hash != first {
		t.Errorf("v0.1 hash = %q, want %q", hash, first)
	}
	if _, err := repo.tryGit("show-ref", "--verify", "--quiet", "refs/tags/light"); err == nil {
		t.Error("old lightweight tag still exists")
	}

	// 轻量标签纯大小写重命名。
	if got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "v0.1"}, "V0.1"); err != nil || got != "V0.1" {
		t.Fatalf("case-only GitRenameTag(light) = %q, %v", got, err)
	}
	tags, err := GitTags(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	foundUpper := false
	for _, tag := range tags {
		if tag.Name == "V0.1" && tag.Hash == first {
			foundUpper = true
		}
	}
	if !foundUpper {
		t.Fatalf("V0.1 not found in tags %+v", tags)
	}

	// 重命名附注标签：保持附注标签，保留原 message 和 tagger 信息。
	if got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "annotated"}, "v1.0"); err != nil || got != "v1.0" {
		t.Fatalf("GitRenameTag(annotated) = %q, %v", got, err)
	}
	checkAnnotated := func(name string) {
		t.Helper()
		meta := repo.git("for-each-ref",
			"--format=%(objecttype)%00%(*objectname)%00%(taggername)%00%(taggeremail:trim)%00%(taggerdate:raw)%00%(contents)",
			"refs/tags/"+name)
		meta = strings.TrimSuffix(strings.TrimSuffix(meta, "\n"), "\r")
		parts := strings.Split(meta, "\x00")
		if len(parts) != 6 {
			t.Fatalf("unexpected tag meta for %q: %q", name, meta)
		}
		if parts[0] != "tag" {
			t.Errorf("%s objecttype = %q, want tag", name, parts[0])
		}
		if parts[1] != second {
			t.Errorf("%s target = %q, want %q", name, parts[1], second)
		}
		if parts[2] != "Alice" || parts[3] != "alice@example.com" || parts[4] != "1700000000 +0800" {
			t.Errorf("%s tagger = (%q, %q, %q), want (Alice, alice@example.com, 1700000000 +0800)", name, parts[2], parts[3], parts[4])
		}
		if parts[5] != annotatedMsg {
			t.Errorf("%s contents = %q, want %q", name, parts[5], annotatedMsg)
		}
	}
	checkAnnotated("v1.0")
	if _, err := repo.tryGit("show-ref", "--verify", "--quiet", "refs/tags/annotated"); err == nil {
		t.Error("old annotated tag still exists")
	}

	// 附注标签纯大小写重命名，依然保留全部附注信息。
	if got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "v1.0"}, "V1.0"); err != nil || got != "V1.0" {
		t.Fatalf("case-only GitRenameTag(annotated) = %q, %v", got, err)
	}
	checkAnnotated("V1.0")

	// 重命名为同名直接返回。
	if got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "V1.0"}, "V1.0"); err != nil || got != "V1.0" {
		t.Fatalf("same-name GitRenameTag = %q, %v", got, err)
	}

	// 重命名为已存在标签、非法名称、以及不存在的原标签均报错且不破坏现有标签。
	if _, err := GitRenameTag(ctx, repo.dir, Tag{Name: "V1.0"}, "V0.1"); err == nil {
		t.Error("want error renaming to existing tag")
	}
	if _, err := GitRenameTag(ctx, repo.dir, Tag{Name: "V1.0"}, "bad name"); err == nil {
		t.Error("want error renaming to invalid tag name")
	}
	if _, err := GitRenameTag(ctx, repo.dir, Tag{Name: "missing"}, "newtag"); err == nil {
		t.Error("want error renaming missing tag")
	}
	checkAnnotated("V1.0")

	// tag.gpgSign 开启时，轻量标签重命名后仍是轻量标签，不触发签名。
	repo.git("config", "tag.gpgSign", "true")
	if got, err := GitRenameTag(ctx, repo.dir, Tag{Name: "V0.1"}, "v0.2"); err != nil || got != "v0.2" {
		t.Fatalf("GitRenameTag with tag.gpgSign = %q, %v", got, err)
	}
	if objType := strings.TrimSpace(repo.git("cat-file", "-t", "refs/tags/v0.2")); objType != "commit" {
		t.Errorf("lightweight tag object type with tag.gpgSign = %q, want commit", objType)
	}
}

func TestGitRenameCaseDirConflict(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	first := repo.commit("first")

	// 仅在大小写不敏感文件系统上，新引用会落进已有的仅大小写不同的目录。
	info1, err1 := os.Stat(filepath.Join(repo.dir, ".git"))
	info2, err2 := os.Stat(filepath.Join(repo.dir, ".GIT"))
	if err1 != nil || err2 != nil || !os.SameFile(info1, info2) {
		t.Skip("case-sensitive filesystem")
	}

	// 当前分支 feat/a 改名为 Feat/a，而 feat/ 下还有 feat/b：报错并恢复分支名和 HEAD。
	repo.git("branch", "feat/b")
	repo.git("checkout", "-q", "-b", "feat/a")
	if _, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "feat/a"}, "Feat/a"); err == nil {
		t.Error("want error renaming into case-conflicting directory")
	}
	branches, err := GitBranches(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if branch, ok := findBranch(branches, "feat/a"); !ok || branch.Hash != first {
		t.Errorf("feat/a = %+v, ok=%v, want hash %s", branch, ok, first)
	}
	if current := strings.TrimSpace(repo.git("symbolic-ref", "HEAD")); current != "refs/heads/feat/a" {
		t.Errorf("HEAD = %q, want refs/heads/feat/a", current)
	}

	// 非纯大小写重命名落进冲突目录同样报错，原分支保留。
	repo.git("branch", "other")
	if _, err := GitRenameBranch(ctx, repo.dir, Branch{Name: "other"}, "Feat/c"); err == nil {
		t.Error("want error renaming other into case-conflicting directory")
	}
	if exists, err := gitRefExists(ctx, repo.dir, "refs/heads/other"); err != nil || !exists {
		t.Errorf("refs/heads/other exists = %v, %v, want true, nil", exists, err)
	}
	if _, err := repo.tryGit("show-ref", "--verify", "--quiet", "refs/heads/feat/c"); err == nil {
		t.Error("misplaced branch feat/c still exists")
	}

	// 附注标签纯大小写重命名落进冲突目录：报错并恢复原标签对象。
	repo.git("tag", "-a", "rel/a", "-m", "release a")
	repo.git("tag", "rel/b")
	tagObject := strings.TrimSpace(repo.git("rev-parse", "refs/tags/rel/a"))
	if _, err := GitRenameTag(ctx, repo.dir, Tag{Name: "rel/a"}, "Rel/a"); err == nil {
		t.Error("want error renaming tag into case-conflicting directory")
	}
	if exists, err := gitRefExists(ctx, repo.dir, "refs/tags/rel/a"); err != nil || !exists {
		t.Fatalf("refs/tags/rel/a exists = %v, %v, want true, nil", exists, err)
	}
	if got := strings.TrimSpace(repo.git("rev-parse", "refs/tags/rel/a")); got != tagObject {
		t.Errorf("rel/a object = %q, want %q", got, tagObject)
	}

	// 非纯大小写重命名落进冲突目录：报错，原标签保留且不残留新标签。
	repo.git("tag", "light")
	if _, err := GitRenameTag(ctx, repo.dir, Tag{Name: "light"}, "Rel/c"); err == nil {
		t.Error("want error renaming light into case-conflicting directory")
	}
	if exists, err := gitRefExists(ctx, repo.dir, "refs/tags/light"); err != nil || !exists {
		t.Errorf("refs/tags/light exists = %v, %v, want true, nil", exists, err)
	}
	if _, err := repo.tryGit("show-ref", "--verify", "--quiet", "refs/tags/rel/c"); err == nil {
		t.Error("misplaced tag rel/c still exists")
	}
}

func TestGitRefExists(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	// 空仓库还没有 HEAD。
	if exists, err := gitRefExists(ctx, repo.dir, "HEAD"); err != nil || exists {
		t.Fatalf("empty repo HEAD exists = %v, %v, want false, nil", exists, err)
	}

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.git("branch", "feature")

	if exists, err := gitRefExists(ctx, repo.dir, "HEAD"); err != nil || !exists {
		t.Fatalf("HEAD exists = %v, %v, want true, nil", exists, err)
	}
	if exists, err := gitRefExists(ctx, repo.dir, "refs/heads/feature"); err != nil || !exists {
		t.Fatalf("refs/heads/feature exists = %v, %v, want true, nil", exists, err)
	}
	// 大小写敏感：即使在大小写不敏感文件系统上也不能把 feature 误判成 Feature。
	if exists, err := gitRefExists(ctx, repo.dir, "refs/heads/Feature"); err != nil || exists {
		t.Fatalf("refs/heads/Feature exists = %v, %v, want false, nil", exists, err)
	}
}

func TestGitStashes(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "base\n")
	repo.commit("base")
	base := strings.TrimSpace(repo.git("rev-parse", "HEAD"))

	repo.write("a.txt", "one\n")
	if name, err := GitStashPush(ctx, repo.dir, "first stash", false); err != nil {
		t.Fatal(err)
	} else if name != "stash@{0}" {
		t.Errorf("GitStashPush first name = %q, want stash@{0}", name)
	}
	first := strings.TrimSpace(repo.git("rev-parse", "stash@{0}"))

	repo.write("a.txt", "two\n")
	if name, err := GitStashPush(ctx, repo.dir, "second stash", false); err != nil {
		t.Fatal(err)
	} else if name != "stash@{0}" {
		t.Errorf("GitStashPush second name = %q, want stash@{0}", name)
	}
	second := strings.TrimSpace(repo.git("rev-parse", "stash@{0}"))

	stashes, err := GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 2 {
		t.Fatalf("len(stashes) = %d (%+v), want 2", len(stashes), stashes)
	}
	if stashes[0].Name != "stash@{0}" || stashes[0].Hash != second || !strings.Contains(stashes[0].Subject, "second stash") {
		t.Errorf("stashes[0] = %+v, want stash@{0} %s containing %q", stashes[0], second, "second stash")
	}
	if len(stashes[0].Parents) == 0 || stashes[0].Parents[0] != base {
		t.Errorf("stashes[0].Parents = %v, want first parent %s", stashes[0].Parents, base)
	}
	if stashes[0].Author != "Test" || stashes[0].Date.IsZero() {
		t.Errorf("stashes[0] author/date = %q %v, want Test and non-zero time", stashes[0].Author, stashes[0].Date)
	}
	if stashes[1].Name != "stash@{1}" || stashes[1].Hash != first || !strings.Contains(stashes[1].Subject, "first stash") {
		t.Errorf("stashes[1] = %+v, want stash@{1} %s containing %q", stashes[1], first, "first stash")
	}

	if err := GitDeleteStash(ctx, repo.dir, stashes[0]); err != nil {
		t.Fatal(err)
	}
	stashes, err = GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 1 || stashes[0].Hash != first {
		t.Errorf("after drop stashes = %+v, want [%s]", stashes, first)
	}

	// 删除非栈顶 stash。
	repo.write("a.txt", "three\n")
	repo.git("stash", "push", "-q", "-m", "third stash")
	repo.write("a.txt", "four\n")
	repo.git("stash", "push", "-q", "-m", "fourth stash")
	stashes, err = GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 3 {
		t.Fatalf("before non-top drop len(stashes) = %d (%+v), want 3", len(stashes), stashes)
	}
	if err := GitDeleteStash(ctx, repo.dir, stashes[1]); err != nil {
		t.Fatal(err)
	}
	stashes, err = GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 2 || !strings.Contains(stashes[0].Subject, "fourth stash") || !strings.Contains(stashes[1].Subject, "first stash") {
		t.Errorf("after non-top drop stashes = %+v, want [fourth stash, first stash]", stashes)
	}

	if err := GitDeleteStash(ctx, repo.dir, Stash{Name: "stash@{9}"}); err == nil {
		t.Error("want error deleting a missing stash")
	}
}

func TestGitStashPush(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "base\n")
	repo.commit("base")

	// 没有本地改动时不会生成 stash。
	name, err := GitStashPush(ctx, repo.dir, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if name != "" {
		t.Errorf("GitStashPush with no changes = %q, want empty", name)
	}

	// 默认不保存 untracked 文件。
	repo.write("new.txt", "untracked\n")
	if name, err = GitStashPush(ctx, repo.dir, "", false); err != nil {
		t.Fatal(err)
	} else if name != "" {
		t.Errorf("GitStashPush without untracked = %q, want empty", name)
	}
	if got := repo.read("new.txt"); got != "untracked\n" {
		t.Errorf("new.txt = %q, want kept", got)
	}

	// includeUntracked 会把 untracked 文件一并保存。
	if name, err = GitStashPush(ctx, repo.dir, "", true); err != nil {
		t.Fatal(err)
	} else if name != "stash@{0}" {
		t.Errorf("GitStashPush with untracked = %q, want stash@{0}", name)
	}
	if _, err := os.Stat(filepath.Join(repo.dir, "new.txt")); !os.IsNotExist(err) {
		t.Errorf("new.txt still exists after stashing untracked, err = %v", err)
	}
}

func TestGitApplyStash(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "base\n")
	repo.commit("base")

	repo.write("a.txt", "stashed\n")
	repo.git("stash", "push", "-q", "-m", "apply me")

	stashes, err := GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 1 {
		t.Fatalf("len(stashes) = %d (%+v), want 1", len(stashes), stashes)
	}

	name, err := GitApplyStash(ctx, repo.dir, stashes[0])
	if err != nil {
		t.Fatal(err)
	}
	if name != stashes[0].Name {
		t.Errorf("GitApplyStash name = %q, want %q", name, stashes[0].Name)
	}
	if got := repo.read("a.txt"); got != "stashed\n" {
		t.Errorf("a.txt = %q, want %q", got, "stashed\n")
	}

	// apply 只恢复工作区，stash 本身仍然保留。
	stashes, err = GitStashes(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(stashes) != 1 {
		t.Errorf("after apply len(stashes) = %d (%+v), want 1", len(stashes), stashes)
	}
}

func TestGitRefsSnapshot(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	snapshot := func() string {
		t.Helper()
		s, err := GitRefsSnapshot(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}

	repo.write("a.txt", "1\n")
	first := repo.commit("first")
	base := snapshot()
	if again := snapshot(); again != base {
		t.Errorf("snapshot changed without ref changes: %q -> %q", base, again)
	}

	// 只改工作区不影响指纹。
	repo.write("a.txt", "2\n")
	if got := snapshot(); got != base {
		t.Errorf("snapshot changed after editing worktree: %q -> %q", base, got)
	}

	repo.commit("second")
	afterCommit := snapshot()
	if afterCommit == base {
		t.Error("snapshot unchanged after commit")
	}

	repo.git("branch", "feature")
	afterBranch := snapshot()
	if afterBranch == afterCommit {
		t.Error("snapshot unchanged after creating branch")
	}

	if _, err := GitCreateTag(ctx, repo.dir, "v1", first); err != nil {
		t.Fatal(err)
	}
	afterTag := snapshot()
	if afterTag == afterBranch {
		t.Error("snapshot unchanged after creating tag")
	}

	repo.write("a.txt", "3\n")
	repo.git("stash", "push", "-q", "-m", "snapshot stash")
	afterStash := snapshot()
	if afterStash == afterTag {
		t.Error("snapshot unchanged after creating stash")
	}

	// 分支指向同一提交，只有 HEAD 的指向变化。
	repo.checkout("feature")
	if got := snapshot(); got == afterStash {
		t.Error("snapshot unchanged after switching branch")
	}
}

func TestGitFastForwardBranch(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	// 用裸仓库模拟远端，让快进真正从远端取最新提交。
	remoteDir := t.TempDir()
	repo.git("init", "--bare", "-q", filepath.Join(remoteDir, "remote.git"))
	repo.git("remote", "add", "origin", filepath.Join(remoteDir, "remote.git"))

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.git("push", "-q", "-u", "origin", "main")

	repo.git("checkout", "-q", "-b", "feature")
	repo.git("branch", "--set-upstream-to=origin/main", "feature")
	repo.checkout("main")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")
	repo.git("push", "-q", "origin", "main")

	// 非当前分支只移动引用，不切换 HEAD。
	if err := GitFastForwardBranch(ctx, repo.dir, Branch{Name: "feature"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(repo.git("rev-parse", "feature")); got != second {
		t.Errorf("feature = %s, want %s", got, second)
	}
	if current := strings.TrimSpace(repo.git("symbolic-ref", "--short", "HEAD")); current != "main" {
		t.Errorf("current branch = %q, want main", current)
	}

	// 当前分支快进时同时更新工作区。
	repo.write("a.txt", "3\n")
	third := repo.commit("third")
	repo.git("push", "-q", "origin", "main")
	repo.checkout("feature")
	if err := GitFastForwardBranch(ctx, repo.dir, Branch{Name: "feature"}); err != nil {
		t.Fatal(err)
	}
	if got := repo.head(); got != third {
		t.Errorf("HEAD = %s, want %s", got, third)
	}
	if got := repo.read("a.txt"); got != "3\n" {
		t.Errorf("a.txt = %q, want 3", got)
	}

	repo.git("branch", "local-only")
	if err := GitFastForwardBranch(ctx, repo.dir, Branch{Name: "local-only"}); err == nil || !strings.Contains(err.Error(), "no upstream") {
		t.Errorf("no upstream error = %v", err)
	}

	// 本地有提交、上游也前进时已分叉，快进应被拒绝且分支保持不变。
	repo.write("feature.txt", "local\n")
	featureHead := repo.commit("feature local")
	repo.checkout("main")
	repo.write("a.txt", "4\n")
	repo.commit("fourth")
	repo.git("push", "-q", "origin", "main")
	if err := GitFastForwardBranch(ctx, repo.dir, Branch{Name: "feature"}); err == nil {
		t.Error("want non-fast-forward error")
	}
	if got := strings.TrimSpace(repo.git("rev-parse", "feature")); got != featureHead {
		t.Errorf("feature = %s, want unchanged %s", got, featureHead)
	}
}

func TestGitCommits(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.git("add", "-A")
	if _, err := GitCommit(ctx, repo.dir, "first", "", false); err != nil {
		t.Fatal(err)
	}
	first := repo.head()

	repo.write("a.txt", "2\n")
	repo.git("add", "-A")
	if _, err := GitCommit(ctx, repo.dir, "second", "body line one\nbody line two", false); err != nil {
		t.Fatal(err)
	}
	second := repo.head()

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 {
		t.Fatalf("len(commits) = %d, want 2", len(commits))
	}

	head := commits[0]
	if head.Hash != second {
		t.Errorf("head.Hash = %q, want %q", head.Hash, second)
	}
	if head.Subject != "second" {
		t.Errorf("head.Subject = %q, want %q", head.Subject, "second")
	}
	if head.Body != "body line one\nbody line two" {
		t.Errorf("head.Body = %q, want two lines", head.Body)
	}
	if !slices.Equal(head.Parents, []string{first}) {
		t.Errorf("head.Parents = %v, want [%s]", head.Parents, first)
	}
	if head.Author != "Test" {
		t.Errorf("head.Author = %q, want %q", head.Author, "Test")
	}
	if head.Email != "test@example.com" {
		t.Errorf("head.Email = %q, want %q", head.Email, "test@example.com")
	}
	if head.Date.IsZero() {
		t.Error("head.Date is zero")
	}
	wantRef := CommitRef{Label: "main", Local: "main", Head: true}
	if !slices.Contains(head.Refs, wantRef) {
		t.Errorf("head.Refs = %+v, want to contain %+v", head.Refs, wantRef)
	}
	if len(commits[1].Parents) != 0 {
		t.Errorf("root Parents = %v, want empty", commits[1].Parents)
	}

	// amend 只改写 HEAD，不增加提交数。
	repo.write("a.txt", "3\n")
	repo.git("add", "-A")
	if _, err := GitCommit(ctx, repo.dir, "second amended", "", true); err != nil {
		t.Fatal(err)
	}
	commits, err = GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 2 {
		t.Fatalf("after amend len(commits) = %d, want 2", len(commits))
	}
	if commits[0].Subject != "second amended" {
		t.Errorf("after amend Subject = %q, want %q", commits[0].Subject, "second amended")
	}
}

func TestGitFileHistory(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("a1")
	repo.write("b.txt", "1\n")
	repo.commit("b1")
	repo.write("a.txt", "2\n")
	repo.commit("a2")

	history, err := GitFileHistory(ctx, repo.dir, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("len(history) = %d (%+v), want 2", len(history), history)
	}
	if history[0].Subject != "a2" || history[1].Subject != "a1" {
		t.Errorf("subjects = [%q, %q], want [a2, a1]", history[0].Subject, history[1].Subject)
	}
}

func TestGitResetModes(t *testing.T) {
	ctx := context.Background()

	setup := func(t *testing.T) (*testRepo, Commit) {
		t.Helper()
		repo := newTestRepo(t)
		repo.write("a.txt", "1\n")
		repo.commit("first")
		first := Commit{Hash: repo.head()}
		repo.write("a.txt", "2\n")
		repo.commit("second")
		return repo, first
	}

	t.Run("soft keeps staged changes", func(t *testing.T) {
		repo, first := setup(t)
		if _, err := GitReset(ctx, repo.dir, first, ResetSoft); err != nil {
			t.Fatal(err)
		}
		if head := repo.head(); head != first.Hash {
			t.Errorf("HEAD = %q, want %q", head, first.Hash)
		}
		changes, err := GitLocalChanges(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := changeFor(t, changes, ScopeStaged, "a.txt").Status; got != "M" {
			t.Errorf("a.txt staged status = %q, want M", got)
		}
	})

	t.Run("mixed keeps worktree changes", func(t *testing.T) {
		repo, first := setup(t)
		if _, err := GitReset(ctx, repo.dir, first, ResetMixed); err != nil {
			t.Fatal(err)
		}
		if head := repo.head(); head != first.Hash {
			t.Errorf("HEAD = %q, want %q", head, first.Hash)
		}
		changes, err := GitLocalChanges(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		changeFor(t, changes, ScopeUnstaged, "a.txt")
	})

	t.Run("hard resets worktree", func(t *testing.T) {
		repo, first := setup(t)
		if _, err := GitReset(ctx, repo.dir, first, ResetHard); err != nil {
			t.Fatal(err)
		}
		if head := repo.head(); head != first.Hash {
			t.Errorf("HEAD = %q, want %q", head, first.Hash)
		}
		if got := repo.read("a.txt"); got != "1\n" {
			t.Errorf("a.txt = %q, want %q", got, "1\n")
		}
		changes, err := GitLocalChanges(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(changes) != 0 {
			t.Errorf("changes = %+v, want none", changes)
		}
	})

	t.Run("unknown mode", func(t *testing.T) {
		repo, first := setup(t)
		if _, err := GitReset(ctx, repo.dir, first, ResetMode(9)); err == nil {
			t.Fatal("want error for unknown reset mode")
		}
	})
}

func TestGitRebase(t *testing.T) {
	ctx := context.Background()

	t.Run("clean rebase", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "base\n")
		repo.commit("base")
		repo.git("checkout", "-q", "-b", "feature")
		repo.write("f.txt", "feature\n")
		feature := repo.commit("feature")
		repo.checkout("main")
		repo.write("m.txt", "main\n")
		repo.commit("main")

		if _, err := GitRebase(ctx, repo.dir, Commit{Hash: feature}); err != nil {
			t.Fatal(err)
		}
		if GitRebaseInProgress(ctx, repo.dir) {
			t.Error("rebase still in progress")
		}
		if got := repo.read("f.txt"); got != "feature\n" {
			t.Errorf("f.txt = %q, want feature content", got)
		}
	})

	t.Run("conflict continue", func(t *testing.T) {
		repo, _, feature := conflictingRepo(t)
		if _, err := GitRebase(ctx, repo.dir, Commit{Hash: feature}); err == nil {
			t.Fatal("want conflict error")
		}
		if !GitRebaseInProgress(ctx, repo.dir) {
			t.Fatal("want rebase in progress")
		}

		repo.write("a.txt", "resolved\n")
		repo.git("add", "a.txt")
		if _, err := GitRebaseContinue(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitRebaseInProgress(ctx, repo.dir) {
			t.Error("rebase still in progress")
		}
		commits, err := GitCommits(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits) != 3 {
			t.Errorf("len(commits) = %d, want 3", len(commits))
		}
	})

	t.Run("conflict abort", func(t *testing.T) {
		repo, mainHead, feature := conflictingRepo(t)
		if _, err := GitRebase(ctx, repo.dir, Commit{Hash: feature}); err == nil {
			t.Fatal("want conflict error")
		}
		if _, err := GitRebaseAbort(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitRebaseInProgress(ctx, repo.dir) {
			t.Error("rebase still in progress")
		}
		if head := repo.head(); head != mainHead {
			t.Errorf("HEAD = %q, want %q", head, mainHead)
		}
	})
}

func TestGitMerge(t *testing.T) {
	ctx := context.Background()

	t.Run("conflict continue", func(t *testing.T) {
		repo, _, feature := conflictingRepo(t)
		if _, err := GitMerge(ctx, repo.dir, Commit{Hash: feature}, MergeNoFF); err == nil {
			t.Fatal("want conflict error")
		}
		if !GitMergeInProgress(ctx, repo.dir) {
			t.Fatal("want merge in progress")
		}

		repo.write("a.txt", "resolved\n")
		repo.git("add", "a.txt")
		if _, err := GitMergeContinue(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitMergeInProgress(ctx, repo.dir) {
			t.Error("merge still in progress")
		}
		if got := repo.read("a.txt"); got != "resolved\n" {
			t.Errorf("a.txt = %q, want resolved", got)
		}
		commits, err := GitCommits(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits[0].Parents) != 2 {
			t.Errorf("merge commit parents = %v, want 2", commits[0].Parents)
		}
	})

	t.Run("conflict abort", func(t *testing.T) {
		repo, mainHead, feature := conflictingRepo(t)
		if _, err := GitMerge(ctx, repo.dir, Commit{Hash: feature}, MergeNoFF); err == nil {
			t.Fatal("want conflict error")
		}
		if _, err := GitMergeAbort(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitMergeInProgress(ctx, repo.dir) {
			t.Error("merge still in progress")
		}
		if head := repo.head(); head != mainHead {
			t.Errorf("HEAD = %q, want %q", head, mainHead)
		}
	})

	t.Run("squash commits immediately", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "base\n")
		repo.commit("base")
		repo.git("checkout", "-q", "-b", "feature")
		repo.write("f.txt", "feature\n")
		feature := repo.commit("feature")
		repo.checkout("main")

		if _, err := GitMerge(ctx, repo.dir, Commit{Hash: feature}, MergeSquash); err != nil {
			t.Fatal(err)
		}
		if GitSquashInProgress(ctx, repo.dir) {
			t.Error("squash still in progress")
		}
		if got := repo.read("f.txt"); got != "feature\n" {
			t.Errorf("f.txt = %q, want feature content", got)
		}
		commits, err := GitCommits(ctx, repo.dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(commits[0].Parents) != 1 {
			t.Errorf("squash commit parents = %v, want 1", commits[0].Parents)
		}
	})

	t.Run("squash conflict abort", func(t *testing.T) {
		repo, mainHead, feature := conflictingRepo(t)
		if _, err := GitMerge(ctx, repo.dir, Commit{Hash: feature}, MergeSquash); err == nil {
			t.Fatal("want conflict error")
		}
		if !GitSquashInProgress(ctx, repo.dir) {
			t.Fatal("want squash in progress")
		}
		if _, err := GitSquashAbort(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitSquashInProgress(ctx, repo.dir) {
			t.Error("squash still in progress")
		}
		if head := repo.head(); head != mainHead {
			t.Errorf("HEAD = %q, want %q", head, mainHead)
		}
		if got := repo.read("a.txt"); got != "main\n" {
			t.Errorf("a.txt = %q, want restored content", got)
		}
	})
}

func TestGitRevert(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")

	if _, err := GitRevert(ctx, repo.dir, Commit{Hash: second}); err != nil {
		t.Fatal(err)
	}
	if GitRevertInProgress(ctx, repo.dir) {
		t.Error("revert still in progress")
	}
	if got := repo.read("a.txt"); got != "1\n" {
		t.Errorf("a.txt = %q, want reverted content", got)
	}
	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(commits[0].Subject, `Revert "second"`) {
		t.Errorf("subject = %q, want revert commit", commits[0].Subject)
	}
	if !slices.Equal(commits[0].Parents, []string{second}) {
		t.Errorf("parents = %v, want [%s]", commits[0].Parents, second)
	}
}

func TestGitRevertConflictAbort(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.write("a.txt", "2\n")
	second := repo.commit("second")
	repo.write("a.txt", "3\n")
	head := repo.commit("third")

	// third 已经改过同一行，撤销 second 会产生冲突。
	if _, err := GitRevert(ctx, repo.dir, Commit{Hash: second}); err == nil {
		t.Fatal("want conflict error")
	}
	if !GitRevertInProgress(ctx, repo.dir) {
		t.Fatal("want revert in progress")
	}
	if _, err := GitRevertAbort(ctx, repo.dir); err != nil {
		t.Fatal(err)
	}
	if GitRevertInProgress(ctx, repo.dir) {
		t.Error("revert still in progress")
	}
	if got := repo.head(); got != head {
		t.Errorf("HEAD = %q, want %q", got, head)
	}
	if got := repo.read("a.txt"); got != "3\n" {
		t.Errorf("a.txt = %q, want restored content", got)
	}
}

func TestGitCherryPick(t *testing.T) {
	ctx := context.Background()

	t.Run("conflict continue", func(t *testing.T) {
		repo, _, feature := conflictingRepo(t)
		if _, err := GitCherryPick(ctx, repo.dir, Commit{Hash: feature}); err == nil {
			t.Fatal("want conflict error")
		}
		if !GitCherryPickInProgress(ctx, repo.dir) {
			t.Fatal("want cherry-pick in progress")
		}

		repo.write("a.txt", "resolved\n")
		repo.git("add", "a.txt")
		if _, err := GitCherryPickContinue(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitCherryPickInProgress(ctx, repo.dir) {
			t.Error("cherry-pick still in progress")
		}
	})

	t.Run("conflict abort", func(t *testing.T) {
		repo, mainHead, feature := conflictingRepo(t)
		if _, err := GitCherryPick(ctx, repo.dir, Commit{Hash: feature}); err == nil {
			t.Fatal("want conflict error")
		}
		if _, err := GitCherryPickAbort(ctx, repo.dir); err != nil {
			t.Fatal(err)
		}
		if GitCherryPickInProgress(ctx, repo.dir) {
			t.Error("cherry-pick still in progress")
		}
		if head := repo.head(); head != mainHead {
			t.Errorf("HEAD = %q, want %q", head, mainHead)
		}
	})
}

func TestGitCommitFiles(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.write("b.txt", "2\n")
	first := repo.commit("first")
	repo.write("a.txt", "1 changed\n")
	repo.git("mv", "b.txt", "c.txt")
	repo.write("d.txt", "4\n")
	repo.commit("second")

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	second := commits[0]

	files, err := GitCommitFiles(ctx, repo.dir, second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("len(files) = %d (%+v), want 3", len(files), files)
	}
	if got := changeFor(t, files, ScopeCommit, "a.txt").Status; got != "M" {
		t.Errorf("a.txt status = %q, want M", got)
	}
	rename := changeFor(t, files, ScopeCommit, "c.txt")
	if rename.Status != "R100" || rename.OldPath != "b.txt" {
		t.Errorf("c.txt = %+v, want R100 from b.txt", rename)
	}
	if got := changeFor(t, files, ScopeCommit, "d.txt").Status; got != "A" {
		t.Errorf("d.txt status = %q, want A", got)
	}

	// 显式 compare 与默认第一个 parent 结果一致。
	compared, err := GitCommitFiles(ctx, repo.dir, second, &Commit{Hash: first})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(files, compared) {
		t.Errorf("compare files = %+v, want %+v", compared, files)
	}

	// 根提交没有 parent，全部文件视为新增。
	root, err := GitCommitFiles(ctx, repo.dir, commits[1], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(root) != 2 {
		t.Fatalf("len(root files) = %d (%+v), want 2", len(root), root)
	}
	for _, change := range root {
		if change.Status != "A" {
			t.Errorf("root change %+v status = %q, want A", change, change.Status)
		}
	}
}

func TestGitLocalChanges(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.write("a.txt", "2\n")
	repo.write("b.txt", "new\n")
	repo.git("add", "b.txt")
	repo.write("c.txt", "untracked\n")

	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 {
		t.Fatalf("len(changes) = %d (%+v), want 3", len(changes), changes)
	}

	staged := changeFor(t, changes, ScopeStaged, "b.txt")
	if staged.Status != "A" {
		t.Errorf("staged b.txt status = %q, want A", staged.Status)
	}
	unstaged := changeFor(t, changes, ScopeUnstaged, "a.txt")
	if unstaged.Status != "M" {
		t.Errorf("unstaged a.txt status = %q, want M", unstaged.Status)
	}
	untracked := changeFor(t, changes, ScopeUntracked, "c.txt")
	if untracked.Status != "?" {
		t.Errorf("untracked c.txt status = %q, want ?", untracked.Status)
	}
}

func TestGitLocalChangesRename(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "same content\n")
	repo.commit("first")
	repo.git("mv", "a.txt", "b.txt")

	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 {
		t.Fatalf("len(changes) = %d (%+v), want 1", len(changes), changes)
	}
	rename := changes[0]
	if rename.Status != "R100" || rename.OldPath != "a.txt" || rename.Path != "b.txt" {
		t.Errorf("rename = %+v, want R100 a.txt -> b.txt", rename)
	}
	if rename.Scope != ScopeStaged {
		t.Errorf("rename scope = %d, want staged", rename.Scope)
	}
}

func TestGitStageUnstageDiscard(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("base")

	// 暂存修改和新增文件。
	repo.write("a.txt", "2\n")
	repo.write("new.txt", "new\n")
	files := []FileChange{{Path: "a.txt"}, {Path: "new.txt"}}
	if err := GitStage(ctx, repo.dir, files); err != nil {
		t.Fatal(err)
	}
	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 2 {
		t.Fatalf("after stage len(changes) = %d (%+v), want 2", len(changes), changes)
	}
	if got := changeFor(t, changes, ScopeStaged, "a.txt").Status; got != "M" {
		t.Errorf("staged a.txt status = %q, want M", got)
	}
	if got := changeFor(t, changes, ScopeStaged, "new.txt").Status; got != "A" {
		t.Errorf("staged new.txt status = %q, want A", got)
	}

	// 移回工作区。
	if err := GitUnstage(ctx, repo.dir, files); err != nil {
		t.Fatal(err)
	}
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	changeFor(t, changes, ScopeUnstaged, "a.txt")
	changeFor(t, changes, ScopeUntracked, "new.txt")

	// 丢弃未暂存改动和未跟踪文件。
	if err := GitDiscard(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if got := repo.read("a.txt"); got != "1\n" {
		t.Errorf("a.txt = %q, want %q", got, "1\n")
	}
	if err := GitDiscard(ctx, repo.dir, changeFor(t, changes, ScopeUntracked, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo.dir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new.txt still exists, err = %v", err)
	}

	// 丢弃已暂存的修改，回到 HEAD。
	repo.write("a.txt", "3\n")
	repo.git("add", "a.txt")
	if err := GitDiscard(ctx, repo.dir, FileChange{Status: "M", Path: "a.txt", Scope: ScopeStaged}); err != nil {
		t.Fatal(err)
	}
	if got := repo.read("a.txt"); got != "1\n" {
		t.Errorf("after staged discard a.txt = %q, want %q", got, "1\n")
	}

	// 丢弃已暂存的新文件，工作区文件也要删除。
	repo.write("new.txt", "new\n")
	repo.git("add", "new.txt")
	if err := GitDiscard(ctx, repo.dir, FileChange{Status: "A", Path: "new.txt", Scope: ScopeStaged}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo.dir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new.txt still exists after staged discard, err = %v", err)
	}

	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Errorf("final changes = %+v, want none", changes)
	}
}

func TestGitDiscardCaseOnlyRename(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("foo.txt", "hello\n")
	repo.write("dir/a.txt", "nested\n")
	repo.commit("base")

	hasEntry := func(dir, name string) bool {
		t.Helper()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			if entry.Name() == name {
				return true
			}
		}
		return false
	}

	// 同目录纯大小写重命名后丢弃，不能把文件删掉，且文件名恢复为原大小写。
	repo.git("mv", "foo.txt", "Foo.txt")
	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	change := changeFor(t, changes, ScopeStaged, "Foo.txt")
	if change.OldPath != "foo.txt" {
		t.Fatalf("staged rename = %+v, want OldPath foo.txt", change)
	}
	if err := GitDiscard(ctx, repo.dir, change); err != nil {
		t.Fatal(err)
	}
	if !hasEntry(repo.dir, "foo.txt") {
		t.Error("foo.txt missing or wrong case after discard")
	}
	if got := repo.read("foo.txt"); got != "hello\n" {
		t.Errorf("foo.txt = %q, want %q", got, "hello\n")
	}

	// 目录前缀纯大小写重命名后丢弃，目录名与文件均恢复为原大小写。
	repo.git("mv", "dir/a.txt", "Dir/a.txt")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	change = changeFor(t, changes, ScopeStaged, "Dir/a.txt")
	if change.OldPath != "dir/a.txt" {
		t.Fatalf("staged dir rename = %+v, want OldPath dir/a.txt", change)
	}
	if err := GitDiscard(ctx, repo.dir, change); err != nil {
		t.Fatal(err)
	}
	if !hasEntry(repo.dir, "dir") || !hasEntry(filepath.Join(repo.dir, "dir"), "a.txt") {
		t.Error("dir/a.txt missing or wrong case after discard")
	}

	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Errorf("final changes = %+v, want none", changes)
	}
}

func TestGitApplyLines(t *testing.T) {
	t.Run("stage and unstage selected lines", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nx\nb\ny\nc\n")

		// 只暂存 x：未选中的 y 不进入索引，工作区保持不变。
		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		if err := applyLocalLines(t, repo, change, "x"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\nx\nb\nc\n" {
			t.Errorf("index after stage = %q, want %q", got, "a\nx\nb\nc\n")
		}
		if got := repo.read("a.txt"); got != "a\nx\nb\ny\nc\n" {
			t.Errorf("worktree after stage = %q, want untouched", got)
		}

		// 整个文件暂存后，再从已暂存 diff 里只取消 x；未选中的 y 留在索引里。
		repo.git("add", "a.txt")
		change.Scope = ScopeStaged
		if err := applyLocalLines(t, repo, change, "x"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\ny\nc\n" {
			t.Errorf("index after unstage = %q, want %q", got, "a\nb\ny\nc\n")
		}
	})

	t.Run("ignore whitespace", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\n  b\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nb\nc\nd\n")

		// -w 的 diff 里 b 只是上下文；暂存 d 时补丁要用索引里的 "  b"，空白改动不跟着暂存。
		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		if err := applyLocalLines(t, repo, change, "d"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\n  b\nc\nd\n" {
			t.Errorf("index after stage = %q, want %q", got, "a\n  b\nc\nd\n")
		}

		// 整个文件暂存后只取消 d，空白改动留在索引里。
		repo.git("add", "a.txt")
		change.Scope = ScopeStaged
		if err := applyLocalLines(t, repo, change, "d"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\nc\n" {
			t.Errorf("index after unstage = %q, want %q", got, "a\nb\nc\n")
		}
	})

	t.Run("changed since display", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nx\nb\nc\n")

		// 选中 x 之后文件又被改过，x 换了行号：不能按旧选区猜测，要报错且不改索引。
		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		lines := selectedLines(t, repo, change, "x")
		repo.write("a.txt", "a\nb\nc\nx\n")
		if err := GitApplyLines(context.Background(), repo.dir, change, lines); err == nil {
			t.Fatal("GitApplyLines should fail after the diff changed")
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\nc\n" {
			t.Errorf("index after failed apply = %q, want unchanged", got)
		}
	})

	t.Run("no newline at end of file", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("n.txt", "a\nb")
		repo.commit("base")
		repo.write("n.txt", "a\nB")

		// 补丁要带上 "No newline" 标记才能应用。
		if err := applyLocalLines(t, repo, FileChange{Status: "M", Path: "n.txt", Scope: ScopeUnstaged}); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":n.txt"); got != "a\nB" {
			t.Errorf("index = %q, want %q", got, "a\nB")
		}
	})

	t.Run("tabs", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.go", "package a\n\nfunc f() {\n\tprintln(\"a\")\n}\n")
		repo.commit("base")
		want := "package a\n\nfunc f() {\n\tprintln(\"a\")\n\tprintln(\"b\")\n}\n"
		repo.write("a.go", want)

		// Go 源码用 tab 缩进，补丁里的上下文必须保留原始 tab。
		if err := applyLocalLines(t, repo, FileChange{Status: "M", Path: "a.go", Scope: ScopeUnstaged}, "\tprintln(\"b\")"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.go"); got != want {
			t.Errorf("index = %q, want %q", got, want)
		}
	})

	t.Run("new file", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("keep.txt", "k\n")
		repo.commit("base")
		repo.write("u.sh", "L1\nL2\nL3\n")
		if err := os.Chmod(filepath.Join(repo.dir, "u.sh"), 0o755); err != nil {
			t.Fatal(err)
		}

		// 未跟踪文件只暂存前两行，索引里的权限要和工作区一致。
		if err := applyLocalLines(t, repo, FileChange{Status: "?", Path: "u.sh", Scope: ScopeUntracked}, "L1", "L2"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":u.sh"); got != "L1\nL2\n" {
			t.Errorf("index after stage = %q, want %q", got, "L1\nL2\n")
		}
		if got := repo.git("ls-files", "--stage", "u.sh"); !strings.HasPrefix(got, "100755 ") {
			t.Errorf("index mode = %q, want 100755", got)
		}

		// 已暂存的新文件取消一行后，其余内容留在索引里。
		staged := FileChange{Status: "A", Path: "u.sh", Scope: ScopeStaged}
		if err := applyLocalLines(t, repo, staged, "L2"); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":u.sh"); got != "L1\n" {
			t.Errorf("index after unstage = %q, want %q", got, "L1\n")
		}

		// 取消剩余全部行后，文件回到未跟踪状态。
		if err := applyLocalLines(t, repo, staged); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("status", "--short", "u.sh"); got != "?? u.sh\n" {
			t.Errorf("status after unstaging all = %q, want %q", got, "?? u.sh\n")
		}
	})

	t.Run("empty file", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("emptied.txt", "a\nb\n")
		repo.write("filled.txt", "")
		repo.commit("base")

		// 清空已跟踪文件后暂存全部行：索引里应是空文件，而不是删除文件。
		repo.write("emptied.txt", "")
		emptied := FileChange{Status: "M", Path: "emptied.txt", Scope: ScopeUnstaged}
		if err := applyLocalLines(t, repo, emptied); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("status", "--short", "emptied.txt"); got != "M  emptied.txt\n" {
			t.Errorf("status after staging emptied file = %q, want %q", got, "M  emptied.txt\n")
		}

		// 再从已暂存 diff 取消全部行：索引恢复原内容，文件仍被跟踪。
		emptied.Scope = ScopeStaged
		if err := applyLocalLines(t, repo, emptied); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":emptied.txt"); got != "a\nb\n" {
			t.Errorf("index after unstaging emptied file = %q, want %q", got, "a\nb\n")
		}

		// 原本为空的已跟踪文件加内容后暂存全部行：不能当成新建文件。
		repo.write("filled.txt", "x\ny\n")
		if err := applyLocalLines(t, repo, FileChange{Status: "M", Path: "filled.txt", Scope: ScopeUnstaged}); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":filled.txt"); got != "x\ny\n" {
			t.Errorf("index after staging filled file = %q, want %q", got, "x\ny\n")
		}
	})
}

func TestGitDiscardLines(t *testing.T) {
	t.Run("unstaged insertion", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nx\nb\ny\nc\n")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		if err := discardLocalLines(t, repo, change, "x"); err != nil {
			t.Fatal(err)
		}
		if got := repo.read("a.txt"); got != "a\nb\ny\nc\n" {
			t.Errorf("worktree after discard = %q, want %q", got, "a\nb\ny\nc\n")
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\nc\n" {
			t.Errorf("index after discard = %q, want unchanged", got)
		}
	})

	t.Run("unstaged deletion", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nc\n")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if got := repo.read("a.txt"); got != "a\nb\nc\n" {
			t.Errorf("worktree after discard = %q, want %q", got, "a\nb\nc\n")
		}
	})

	t.Run("staged", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nx\nb\ny\nc\n")
		repo.git("add", "a.txt")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeStaged}
		if err := discardLocalLines(t, repo, change, "x"); err != nil {
			t.Fatal(err)
		}
		want := "a\nb\ny\nc\n"
		if got := repo.git("show", ":a.txt"); got != want {
			t.Errorf("index after discard = %q, want %q", got, want)
		}
		if got := repo.read("a.txt"); got != want {
			t.Errorf("worktree after discard = %q, want %q", got, want)
		}
	})

	t.Run("staged with other unstaged changes", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\nd\ne\nf\ng\nh\n")
		repo.commit("base")
		repo.write("a.txt", "a\nX\nc\nd\ne\nf\ng\nh\n")
		repo.git("add", "a.txt")
		repo.write("a.txt", "a\nX\nc\nd\ne\nf\ng\nH\n")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeStaged}
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\nc\nd\ne\nf\ng\nh\n" {
			t.Errorf("index after discard = %q, want HEAD content", got)
		}
		if got := repo.read("a.txt"); got != "a\nb\nc\nd\ne\nf\ng\nH\n" {
			t.Errorf("worktree after discard = %q, want other unstaged change kept", got)
		}
	})

	t.Run("staged conflicts with unstaged changes", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nX\nc\n")
		repo.git("add", "a.txt")
		repo.write("a.txt", "a\nY\nc\n")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeStaged}
		if err := discardLocalLines(t, repo, change, "X"); err == nil {
			t.Fatal("discard should fail when the worktree does not match the index")
		}
		if got := repo.git("show", ":a.txt"); got != "a\nX\nc\n" {
			t.Errorf("index after failed discard = %q, want unchanged", got)
		}
		if got := repo.read("a.txt"); got != "a\nY\nc\n" {
			t.Errorf("worktree after failed discard = %q, want unchanged", got)
		}
	})

	t.Run("untracked", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("keep.txt", "k\n")
		repo.commit("base")
		repo.write("u.txt", "L1\nL2\nL3\n")

		change := FileChange{Status: "?", Path: "u.txt", Scope: ScopeUntracked}
		if err := discardLocalLines(t, repo, change, "L2"); err != nil {
			t.Fatal(err)
		}
		if got := repo.read("u.txt"); got != "L1\nL3\n" {
			t.Errorf("file after partial discard = %q, want %q", got, "L1\nL3\n")
		}
		if got := repo.git("status", "--short", "u.txt"); got != "?? u.txt\n" {
			t.Errorf("status after partial discard = %q, want untracked", got)
		}

		// 选中剩余全部行后，未跟踪文件本身也会被删除。
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(repo.dir, "u.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("u.txt still exists, err = %v", err)
		}
	})

	t.Run("ignore whitespace", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\n  b\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nb\nc\nd\n")

		// 界面忽略空白，b 不在 diff 里；丢弃 d 时补丁要用索引里的 "  b" 作上下文，
		// 空白改动本身保持不动。
		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		if err := discardLocalLines(t, repo, change, "d"); err != nil {
			t.Fatal(err)
		}
		if got := repo.read("a.txt"); got != "a\nb\nc\n" {
			t.Errorf("worktree after discard = %q, want %q", got, "a\nb\nc\n")
		}
	})

	t.Run("staged new file", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("keep.txt", "k\n")
		repo.commit("base")
		repo.write("u.txt", "L1\nL2\nL3\n")
		repo.git("add", "u.txt")

		change := FileChange{Status: "A", Path: "u.txt", Scope: ScopeStaged}
		if err := discardLocalLines(t, repo, change, "L2"); err != nil {
			t.Fatal(err)
		}
		want := "L1\nL3\n"
		if got := repo.git("show", ":u.txt"); got != want {
			t.Errorf("index after partial discard = %q, want %q", got, want)
		}
		if got := repo.read("u.txt"); got != want {
			t.Errorf("worktree after partial discard = %q, want %q", got, want)
		}

		// 剩余内容也丢弃后，已暂存的新文件从索引和工作区一起删掉。
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(repo.dir, "u.txt")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("u.txt still exists, err = %v", err)
		}
		if got := repo.git("status", "--short", "u.txt"); got != "" {
			t.Errorf("status after full discard = %q, want none", got)
		}
	})

	t.Run("staged deletion", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\n")
		repo.commit("base")
		repo.git("rm", "-q", "a.txt")

		change := FileChange{Status: "D", Path: "a.txt", Scope: ScopeStaged}
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if got := repo.git("show", ":a.txt"); got != "a\nb\n" {
			t.Errorf("index after discard = %q, want restored", got)
		}
		if got := repo.read("a.txt"); got != "a\nb\n" {
			t.Errorf("worktree after discard = %q, want restored", got)
		}
	})

	t.Run("no newline at end of file", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("n.txt", "a\nb")
		repo.commit("base")
		repo.write("n.txt", "a\nB")

		change := FileChange{Status: "M", Path: "n.txt", Scope: ScopeUnstaged}
		if err := discardLocalLines(t, repo, change); err != nil {
			t.Fatal(err)
		}
		if got := repo.read("n.txt"); got != "a\nb" {
			t.Errorf("worktree after discard = %q, want %q", got, "a\nb")
		}
	})

	t.Run("changed since display", func(t *testing.T) {
		repo := newTestRepo(t)
		repo.write("a.txt", "a\nb\nc\n")
		repo.commit("base")
		repo.write("a.txt", "a\nx\nb\nc\n")

		change := FileChange{Status: "M", Path: "a.txt", Scope: ScopeUnstaged}
		lines := selectedLines(t, repo, change, "x")
		repo.write("a.txt", "a\nb\nc\nx\n")
		if err := GitDiscardLines(context.Background(), repo.dir, change, lines); err == nil {
			t.Fatal("GitDiscardLines should fail after the diff changed")
		}
		if got := repo.read("a.txt"); got != "a\nb\nc\nx\n" {
			t.Errorf("worktree after failed discard = %q, want unchanged", got)
		}
	})
}

func TestGitFileDiff(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "one\ntwo\n")
	repo.commit("first")
	repo.write("a.txt", "one\ntwo changed\n")
	repo.commit("second")

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	change := FileChange{Path: "a.txt"}

	diff, err := GitFileDiff(ctx, repo.dir, commits[0], nil, change, DiffOptions{})
	if err != nil {
		t.Fatalf("diff error = %v, want nil", err)
	}
	plain := stripANSI(diff.Text)
	if !strings.Contains(plain, "- two") || !strings.Contains(plain, "+ two changed") {
		t.Errorf("diff = %q, want removed and added lines", plain)
	}
	if len(diff.Rows) == 0 || len(diff.Blocks) == 0 {
		t.Errorf("diff rows = %d, blocks = %d, want non-empty structure", len(diff.Rows), len(diff.Blocks))
	}

	// 纯空白改动：忽略空白时 diff 为空。
	repo.write("a.txt", "one \ntwo changed\n")
	repo.commit("whitespace")
	commits, err = GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	ws := commits[0]

	diff, err = GitFileDiff(ctx, repo.dir, ws, nil, change, DiffOptions{IgnoreWhitespace: true})
	if err != nil {
		t.Fatalf("ignored whitespace diff error = %v, want nil", err)
	}
	if strings.TrimSpace(diff.Text) != "" {
		t.Errorf("ignored whitespace diff = %q, want empty", diff.Text)
	}
	diff, err = GitFileDiff(ctx, repo.dir, ws, nil, change, DiffOptions{})
	if err != nil {
		t.Fatalf("whitespace diff error = %v, want nil", err)
	}
	if !strings.Contains(stripANSI(diff.Text), "+ one ") {
		t.Errorf("diff = %q, want whitespace change", stripANSI(diff.Text))
	}
}

func TestGitFileDiffContextSize(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	// 用唯一前缀的行号，避免 line-01 误匹配 line-010 之类。
	lines := make([]string, 20)
	for i := range lines {
		lines[i] = fmt.Sprintf("line-%02d", i+1)
	}
	repo.write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.commit("first")
	lines[10] = "line-11 changed"
	repo.write("a.txt", strings.Join(lines, "\n")+"\n")
	repo.commit("second")

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	change := FileChange{Path: "a.txt"}

	// 默认上下文只保留改动附近的几行。
	diff, _ := GitFileDiff(ctx, repo.dir, commits[0], nil, change, DiffOptions{})
	plain := stripANSI(diff.Text)
	if !strings.Contains(plain, "line-11 changed") {
		t.Fatalf("default diff = %q, want changed line", plain)
	}
	if strings.Contains(plain, "line-01") || strings.Contains(plain, "line-20") {
		t.Errorf("default diff = %q, want distant lines omitted", plain)
	}

	// 完整上下文把整个文件都带出来。
	diff, _ = GitFileDiff(ctx, repo.dir, commits[0], nil, change, DiffOptions{ContextSize: FullDiffContextSize})
	plain = stripANSI(diff.Text)
	for _, want := range []string{"line-01", "line-11 changed", "line-20"} {
		if !strings.Contains(plain, want) {
			t.Errorf("full diff = %q, want %q", plain, want)
		}
	}
}

func TestGitLocalFileDiff(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "1\n")
	repo.commit("first")
	repo.write("a.txt", "2\n")

	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	unstaged := changeFor(t, changes, ScopeUnstaged, "a.txt")
	diff, err := GitLocalFileDiff(ctx, repo.dir, unstaged, DiffOptions{})
	if err != nil {
		t.Fatalf("unstaged diff error = %v, want nil", err)
	}
	if !strings.Contains(stripANSI(diff.Text), "+ 2") {
		t.Errorf("unstaged diff = %q, want added line", stripANSI(diff.Text))
	}

	repo.write("new.txt", "hello\n")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	untracked := changeFor(t, changes, ScopeUntracked, "new.txt")
	diff, err = GitLocalFileDiff(ctx, repo.dir, untracked, DiffOptions{})
	if err != nil {
		t.Fatalf("untracked diff error = %v, want nil", err)
	}
	if !strings.Contains(stripANSI(diff.Text), "+ hello") {
		t.Errorf("untracked diff = %q, want added line", stripANSI(diff.Text))
	}

	repo.git("add", "a.txt")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	staged := changeFor(t, changes, ScopeStaged, "a.txt")
	diff, err = GitLocalFileDiff(ctx, repo.dir, staged, DiffOptions{})
	if err != nil {
		t.Fatalf("staged diff error = %v, want nil", err)
	}
	if !strings.Contains(stripANSI(diff.Text), "+ 2") {
		t.Errorf("staged diff = %q, want added line", stripANSI(diff.Text))
	}

	if _, err := GitLocalFileDiff(ctx, repo.dir, FileChange{Path: "a.txt"}, DiffOptions{}); err == nil {
		t.Error("want error for unknown change scope")
	}
}

func TestGitErrorPassthrough(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	repo.write("a.txt", "committed\n")
	repo.commit("first")
	repo.git("checkout", "-q", "-b", "feature")
	repo.write("a.txt", "feature\n")
	repo.commit("feature")
	repo.checkout("main")
	repo.write("a.txt", "dirty\n")

	// 本地改动阻塞 checkout 时，gitStderr 应把 git 的原文带出来，而不是只留 exit status。
	_, err := GitCheckoutBranch(ctx, repo.dir, Branch{Name: "feature"})
	if err == nil {
		t.Fatal("want checkout error")
	}
	if strings.Contains(err.Error(), "exit status") {
		t.Errorf("error = %v, want git stderr instead of exit status", err)
	}
	if !strings.Contains(err.Error(), "a.txt") {
		t.Errorf("error = %v, want it to mention the blocking path", err)
	}
}

func TestGitEmptyRepo(t *testing.T) {
	repo := newTestRepo(t)
	ctx := context.Background()

	if _, err := GitCommits(ctx, repo.dir); err == nil {
		t.Error("GitCommits on empty repo should fail")
	}
	// 还没有提交时 HEAD 仍指向分支，hash 为空。
	if ref, branch, hash := GitHead(ctx, repo.dir); ref != "main" || branch != "main" || hash != "" {
		t.Errorf("GitHead = (%q, %q, %q), want (main, main, \"\")", ref, branch, hash)
	}
	branches, err := GitBranches(ctx, repo.dir)
	if err != nil || len(branches) != 0 {
		t.Errorf("GitBranches = %+v, %v, want none", branches, err)
	}
	tags, err := GitTags(ctx, repo.dir)
	if err != nil || len(tags) != 0 {
		t.Errorf("GitTags = %+v, %v, want none", tags, err)
	}
	stashes, err := GitStashes(ctx, repo.dir)
	if err != nil || len(stashes) != 0 {
		t.Errorf("GitStashes = %+v, %v, want none", stashes, err)
	}
	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil || len(changes) != 0 {
		t.Errorf("GitLocalChanges = %+v, %v, want none", changes, err)
	}

	// 没有 HEAD 时 unstage 用 rm --cached 把文件移出索引。
	repo.write("new.txt", "new\n")
	repo.git("add", "new.txt")
	if err := GitUnstage(ctx, repo.dir, []FileChange{{Path: "new.txt"}}); err != nil {
		t.Fatal(err)
	}
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := changeFor(t, changes, ScopeUntracked, "new.txt").Status; got != "?" {
		t.Errorf("new.txt status = %q, want ?", got)
	}

	// 丢弃已暂存的新文件时同样要删掉工作区文件。
	repo.git("add", "new.txt")
	if err := GitDiscard(ctx, repo.dir, FileChange{Status: "A", Path: "new.txt", Scope: ScopeStaged}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo.dir, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("new.txt still exists, err = %v", err)
	}
}
