package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStateWithWorktree(t *testing.T) {
	old := &State{
		Repo: Repo{
			Path: "/old",
			Name: "old",
			User: User{Name: "Test", Email: "test@example.com"},
		},
		Refs: Refs{
			Snapshot: "snapshot",
			Worktrees: []Worktree{
				{Path: "/old", Current: true},
				{Path: "/linked"},
			},
			Branches:      []Branch{{Name: "main"}},
			Tags:          []Tag{{Name: "v1"}},
			Stashes:       []Stash{{Name: "stash"}},
			HeadRef:       "main",
			HeadHash:      "abc",
			HeadBranch:    "main",
			Rebasing:      true,
			Merging:       true,
			Squashing:     true,
			Reverting:     true,
			CherryPicking: true,
		},
		Commits:       []Commit{{Hash: "abc"}},
		AllCommits:    []Commit{{Hash: "abc"}},
		CurrentCommit: Commit{Hash: "abc"},
		CompareCommit: &Commit{Hash: "abc"},
		LocalChanges:  []FileChange{{Path: "main.go"}},
		CurrentChange: FileChange{Path: "main.go"},
	}

	next := old.WithWorktree("/linked")

	if next == old {
		t.Fatal("WithWorktree returned the old State pointer")
	}
	if next.Path != "/linked" || next.Name != "linked" {
		t.Errorf("WithWorktree Path/Name = %q/%q, want /linked/linked", next.Path, next.Name)
	}
	if next.User != old.User {
		t.Errorf("WithWorktree did not preserve the user")
	}
	if next.Snapshot != "" || next.HeadRef != "" || next.HeadHash != "" || next.HeadBranch != "" ||
		next.Rebasing || next.Merging || next.Squashing || next.Reverting || next.CherryPicking {
		t.Errorf("WithWorktree did not reset refs: %+v", next.Refs)
	}
	if next.Worktrees != nil || next.Branches != nil || next.Tags != nil || next.Stashes != nil {
		t.Errorf("WithWorktree did not reset ref lists: %+v", next.Refs)
	}
	if next.Commits != nil || next.AllCommits != nil || next.CurrentCommit.Hash != "" ||
		next.CompareCommit != nil || next.LocalChanges != nil || next.CurrentChange.Path != "" {
		t.Errorf("WithWorktree did not reset repository data: %+v", next)
	}

	if old.Path != "/old" || old.Name != "old" || old.Snapshot != "snapshot" ||
		len(old.Commits) != 1 || len(old.LocalChanges) != 1 || old.CompareCommit == nil {
		t.Errorf("WithWorktree modified the old State: %+v", old)
	}
}

func TestStateRepoGone(t *testing.T) {
	dir := t.TempDir()
	state := &State{Repo: Repo{Path: dir}}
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
	state = &State{Repo: Repo{Path: file}}
	if !state.RepoGone() {
		t.Errorf("RepoGone() = false when repository path is a regular file")
	}
}

func TestLoadRefs(t *testing.T) {
	repo := newTestRepo(t)
	repo.write("a.go", "package a\n")
	repo.commit("first")
	repo.git("tag", "v1")

	refs, err := LoadRefs(context.Background(), Repo{Path: repo.dir})
	if err != nil {
		t.Fatalf("LoadRefs: %v", err)
	}
	if refs.Snapshot == "" {
		t.Error("Snapshot is empty")
	}
	if refs.HeadRef != "main" || refs.HeadBranch != "main" || refs.HeadHash == "" {
		t.Errorf("HEAD = %q/%q/%q, want main/main/<hash>", refs.HeadRef, refs.HeadBranch, refs.HeadHash)
	}
	if len(refs.Branches) != 1 || refs.Branches[0].Name != "main" {
		t.Errorf("Branches = %+v, want one main branch", refs.Branches)
	}
	if len(refs.Tags) != 1 || refs.Tags[0].Name != "v1" {
		t.Errorf("Tags = %+v, want tag v1", refs.Tags)
	}
	if len(refs.Worktrees) != 1 || !refs.Worktrees[0].Current {
		t.Errorf("Worktrees = %+v, want the current worktree", refs.Worktrees)
	}
	if refs.Rebasing || refs.Merging || refs.Squashing || refs.Reverting || refs.CherryPicking {
		t.Errorf("unexpected in-progress operation: %+v", refs)
	}
}
