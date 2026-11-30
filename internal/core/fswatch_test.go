package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFSWatcherEvents(t *testing.T) {
	repo := newTestRepo(t)
	repo.write("a.txt", "a\n")
	repo.commit("init")

	watch, err := NewFSWatcher(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watch.Close)

	repo.write("a.txt", "changed\n")

	select {
	case <-watch.Events():
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for file event")
	}
}

func TestIsWithinGitDir(t *testing.T) {
	gitDir := filepath.Join(os.TempDir(), "repo", ".git")
	w := &FSWatcher{gitDir: gitDir}
	tests := []struct {
		path string
		want bool
	}{
		{gitDir, true},
		{filepath.Join(gitDir, "objects"), true},
		{filepath.Join(gitDir, "..", "other"), false},
		{gitDir + "2", false},
	}
	for _, tt := range tests {
		if got := w.isWithinGitDir(tt.path); got != tt.want {
			t.Errorf("isWithinGitDir(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}
