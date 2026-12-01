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

// .git 内的非 index 事件（objects、refs、lock 文件等）也应触发脉冲。
func TestFSWatcherGitDirEvent(t *testing.T) {
	repo := newTestRepo(t)
	repo.write("a.txt", "a\n")
	repo.commit("init")

	watch, err := NewFSWatcher(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watch.Close)

	gitDir, err := GitDir(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "COMMIT_EDITMSG"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case <-watch.Events():
	case <-time.After(5 * time.Second):
		t.Fatal("timeout waiting for git dir event")
	}
}

// 被监听的目录删除后内核会自动移除 watch；目录重建后必须能重新监听，
// 否则该目录下的事件会永久丢失（fsnotify 后端 watched 缓存过期的问题）。
func TestFSWatcherRewatchesRecreatedDir(t *testing.T) {
	repo := newTestRepo(t)
	repo.write("sub/a.txt", "a\n")
	repo.commit("init")

	watch, err := NewFSWatcher(context.Background(), repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(watch.Close)

	waitEvent := func(what string) {
		t.Helper()
		select {
		case <-watch.Events():
		case <-time.After(5 * time.Second):
			t.Fatalf("timeout waiting for %s", what)
		}
	}
	// 排空积压的脉冲，避免把此前事件的脉冲误当作后面操作产生的。
	drain := func() {
		for {
			select {
			case <-watch.Events():
			case <-time.After(time.Second):
				return
			}
		}
	}

	// 删除被监听目录，等删除事件的脉冲，保证后端已处理完删除事件。
	if err := os.RemoveAll(filepath.Join(repo.dir, "sub")); err != nil {
		t.Fatal(err)
	}
	waitEvent("delete event")

	// 重建目录；此脉冲来自父目录的 watch（目录项增删），与 sub 自身的 watch 无关。
	repo.write("sub/a.txt", "recreated\n")
	waitEvent("recreate event")

	// 强制同步一次 watch 集合（模拟 index 事件触发的同步）；
	// watched 残留过期条目时 sub 不会被重新监听。
	// 直接调后端，不碰只归 run goroutine 读写的 lastSync。
	if err := watch.backend.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	drain()

	// 修改已重建目录里的文件内容；这不会触发父目录的 watch，
	// 只有 sub 被重新监听才能收到事件。
	repo.write("sub/a.txt", "changed\n")
	waitEvent("event after dir recreation")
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
