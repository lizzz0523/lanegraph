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

func TestIsWithinDir(t *testing.T) {
	dir := filepath.Join(os.TempDir(), "repo", ".git")
	tests := []struct {
		path string
		want bool
	}{
		{dir, true},
		{filepath.Join(dir, "objects"), true},
		{filepath.Join(dir, "..", "other"), false},
		{dir + "2", false},
	}
	for _, tt := range tests {
		if got := isWithinDir(dir, tt.path); got != tt.want {
			t.Errorf("isWithinDir(%q, %q) = %v, want %v", dir, tt.path, got, tt.want)
		}
	}
}
