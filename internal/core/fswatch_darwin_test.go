//go:build darwin && cgo

package core

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestIgnoreSetMatches(t *testing.T) {
	root := filepath.FromSlash("/repo")
	set := ignoreSet{
		filepath.Join(root, "node_modules"):     {},
		filepath.Join(root, "src", "generated"): {},
	}

	tests := []struct {
		name string
		path string
		want bool
	}{
		{"inside ignored dir", filepath.Join(root, "node_modules", "a.js"), true},
		{"nested inside ignored dir", filepath.Join(root, "node_modules", "pkg", "a.js"), true},
		{"ignored dir itself", filepath.Join(root, "node_modules"), false},
		{"prefix collision", filepath.Join(root, "node_modules2", "a.js"), false},
		{"inside nested ignored dir", filepath.Join(root, "src", "generated", "a.go"), true},
		{"unrelated", filepath.Join(root, "src", "keep", "a.go"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := set.matches(tt.path); got != tt.want {
				t.Errorf("matches(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestFSWatcherIgnoresIgnoredDirs(t *testing.T) {
	repo := newTestRepo(t)
	repo.write(".gitignore", "ignored/\n")
	repo.write("tracked.txt", "tracked\n")
	// ignored 目录在启动前就存在，避免目录创建本身产生一次事件。
	repo.write("ignored/a.txt", "ignored\n")
	repo.commit("init")

	watch, err := NewFSWatcher(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watch.Close)

	repo.write("ignored/b.txt", "ignored\n")
	select {
	case <-watch.Events():
		t.Fatal("got event for ignored dir")
	case <-time.After(time.Second):
	}

	repo.write("tracked.txt", "changed\n")
	select {
	case <-watch.Events():
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for tracked file event")
	}
}
