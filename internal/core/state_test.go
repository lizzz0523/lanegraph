package core

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

func TestStateWithWorktree(t *testing.T) {
	debugLog := &DebugLog{}
	repaint := &RepaintStats{}
	old := &State{
		Repo:          "/old",
		RepoName:      "old",
		HeadRef:       "main",
		HeadHash:      "abc",
		Rebasing:      true,
		Merging:       true,
		Squashing:     true,
		Reverting:     true,
		CherryPicking: true,
		Snapshot:      "snapshot",
		Worktrees: []Worktree{
			{Path: "/old", Current: true},
			{Path: "/linked"},
		},
		Branches:         []Branch{{Name: "main"}},
		Tags:             []Tag{{Name: "v1"}},
		Stashes:          []Stash{{Name: "stash"}},
		RefSelection:     map[string]RefSelectMode{"main": RefSelectInclude},
		Commits:          []Commit{{Hash: "abc"}},
		AllCommits:       []Commit{{Hash: "abc"}},
		CurrentCommit:    Commit{Hash: "abc"},
		CompareCommit:    &Commit{Hash: "abc"},
		IgnoreWhitespace: false,
		SideBySide:       true,
		ContextSize:      7,
		Debug:            true,
		DebugLog:         debugLog,
		Repaint:          repaint,
	}

	next := old.WithWorktree("/linked")

	if next == old {
		t.Fatal("WithWorktree returned the old State pointer")
	}
	if next.Repo != "/linked" || next.RepoName != "linked" {
		t.Errorf("WithWorktree Repo/RepoName = %q/%q, want /linked/linked", next.Repo, next.RepoName)
	}
	if next.IgnoreWhitespace != old.IgnoreWhitespace ||
		next.SideBySide != old.SideBySide ||
		next.ContextSize != old.ContextSize ||
		next.Debug != old.Debug ||
		next.DebugLog != debugLog ||
		next.Repaint != repaint {
		t.Errorf("WithWorktree did not preserve session settings")
	}

	if next.HeadRef != "" || next.HeadHash != "" ||
		next.Rebasing || next.Merging || next.Squashing || next.Reverting || next.CherryPicking ||
		next.Snapshot != "" ||
		next.Branches != nil || next.Tags != nil || next.Stashes != nil ||
		next.RefSelection != nil ||
		next.Commits != nil || next.AllCommits != nil ||
		!reflect.DeepEqual(next.CurrentCommit, Commit{}) ||
		next.CompareCommit != nil {
		t.Errorf("WithWorktree did not reset repo-specific state: %+v", next)
	}

	if len(next.Worktrees) != 2 {
		t.Fatalf("WithWorktree Worktrees = %+v, want 2 entries", next.Worktrees)
	}
	if next.Worktrees[0].Current || !next.Worktrees[1].Current {
		t.Errorf("WithWorktree Worktrees Current = %t/%t, want false/true",
			next.Worktrees[0].Current, next.Worktrees[1].Current)
	}
	if &next.Worktrees[0] == &old.Worktrees[0] {
		t.Error("WithWorktree Worktrees shares the old backing array")
	}

	if old.Repo != "/old" || old.RepoName != "old" ||
		old.HeadRef != "main" || old.HeadHash != "abc" ||
		!old.Rebasing || old.Snapshot != "snapshot" ||
		old.Branches == nil || old.Tags == nil || old.Stashes == nil ||
		old.RefSelection == nil || old.Commits == nil || old.AllCommits == nil ||
		old.CompareCommit == nil {
		t.Errorf("WithWorktree modified the old State: %+v", old)
	}
	if !old.Worktrees[0].Current || old.Worktrees[1].Current {
		t.Errorf("WithWorktree modified old Worktrees: %+v", old.Worktrees)
	}
}

func TestStateRepoGone(t *testing.T) {
	dir := t.TempDir()
	state := &State{Repo: dir}
	if state.RepoGone() {
		t.Fatalf("RepoGone() = true for existing directory %q", dir)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove repository directory: %v", err)
	}
	if !state.RepoGone() {
		t.Errorf("RepoGone() = false after directory removed")
	}

	file := filepath.Join(t.TempDir(), "repo")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatalf("write repository placeholder: %v", err)
	}
	state = &State{Repo: file}
	if !state.RepoGone() {
		t.Errorf("RepoGone() = false when repository path is a regular file")
	}
}

// mineHashes 返回 markMine 标记为 Mine 的提交 hash。
func mineHashes(commits []Commit, user User) []string {
	markMine(commits, user)
	var hashes []string
	for _, commit := range commits {
		if commit.Mine {
			hashes = append(hashes, commit.Hash)
		}
	}
	return hashes
}

func TestMarkMine(t *testing.T) {
	commits := []Commit{
		{Hash: "a", Author: "John Doe", Email: "jd@corp.com"},
		{Hash: "b", Author: "jdoe", Email: "John.Doe@Corp.com"}, // 邮箱 @ 前部分归一化后是 john doe
		{Hash: "c", Author: "Johnny", Email: "jd@corp.com"},     // 和 user.email 同前缀，且邮箱已出现过
		{Hash: "d", Author: "Jane", Email: "jd@other.com"},      // 同前缀但邮箱没出现过
		{Hash: "e", Author: "Other", Email: "x@corp.com"},
	}
	got := mineHashes(commits, User{Name: "John Doe", Email: "jd@corp.com"})
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("mine = %v, want %v", got, want)
	}
}

func TestMarkMineByNameOnly(t *testing.T) {
	// 没有名字对得上的作者时，邮箱完全相同也不算。
	commits := []Commit{{Hash: "a", Author: "zhangsan", Email: "zs@corp.com"}}
	if got := mineHashes(commits, User{Name: "张三", Email: "zs@corp.com"}); len(got) != 0 {
		t.Errorf("mine = %v, want empty", got)
	}

	// 非 ASCII 名字按原样比较；名字对上后，同邮箱的其他名字也算。
	commits = append(commits,
		Commit{Hash: "b", Author: "张三", Email: "zs@corp.com"},
		Commit{Hash: "c", Author: "Zhang San", Email: "san@corp.com"},
	)
	got := mineHashes(commits, User{Name: "张三", Email: "zs@corp.com"})
	if want := []string{"a", "b"}; !slices.Equal(got, want) {
		t.Errorf("mine = %v, want %v", got, want)
	}

	// 重新标记时会清掉旧结果。
	if got := mineHashes(commits, User{}); len(got) != 0 {
		t.Errorf("empty user mine = %v, want empty", got)
	}
}

func TestUserKey(t *testing.T) {
	tests := []struct{ name, want string }{
		{"John Doe", "john doe"},
		{"john.doe", "john doe"},
		{"john_doe", "john doe"},
		{"JDoe", "jdoe"},
		{"John Q Doe", "john q doe"},
		{"张三", "张三"},
	}
	for _, tt := range tests {
		if got := userKey(tt.name); got != tt.want {
			t.Errorf("userKey(%q) = %q, want %q", tt.name, got, tt.want)
		}
	}
}
