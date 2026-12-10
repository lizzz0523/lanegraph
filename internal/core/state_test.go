package core

import (
	"os"
	"path/filepath"
	"reflect"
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
		LocalChanges:     []FileChange{{Path: "main.go"}},
		CurrentChange:    FileChange{Path: "main.go"},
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
		next.CompareCommit != nil ||
		next.LocalChanges != nil ||
		!reflect.DeepEqual(next.CurrentChange, FileChange{}) {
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
		old.CompareCommit == nil ||
		old.LocalChanges == nil || old.CurrentChange.Path == "" {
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
