package tui

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/async"
	"github.com/lizzz0523/lanegraph/internal/core"
)

func noopTask[T, K any](exclusive bool) *async.Task[T, K] {
	return async.New(async.Config[T, K]{
		Key:       func(K) string { return "k" },
		Run:       func(context.Context, K) (T, error) { var zero T; return zero, nil },
		Exclusive: exclusive,
	})
}

func newTestTasks(
	t *testing.T,
	refsRun func(context.Context, refsRequest) (core.Refs, error),
	checkoutRun func(context.Context, checkoutRequest) (string, error),
) *tasks {
	t.Helper()
	if refsRun == nil {
		refsRun = func(context.Context, refsRequest) (core.Refs, error) { return core.Refs{}, nil }
	}
	if checkoutRun == nil {
		checkoutRun = func(context.Context, checkoutRequest) (string, error) { return "", nil }
	}
	ts := &tasks{
		refs:            async.New(async.Config[core.Refs, refsRequest]{Key: func(refsRequest) string { return "refs" }, Run: refsRun, NoCache: true}),
		commits:         noopTask[[]core.Commit, commitsRequest](false),
		diff:            noopTask[core.Diff, diffRequest](false),
		files:           noopTask[[]core.FileChange, filesRequest](false),
		localDiff:       noopTask[core.Diff, localDiffRequest](false),
		localFiles:      noopTask[[]core.FileChange, localFilesRequest](false),
		fileHistory:     noopTask[[]core.Commit, historyRequest](false),
		fileHistoryDiff: noopTask[core.Diff, historyDiffRequest](false),
		checkout:        async.New(async.Config[string, checkoutRequest]{Key: func(r checkoutRequest) string { return r.name() }, Run: checkoutRun, Exclusive: true, NoCache: true}),
		create:          noopTask[string, createRequest](true),
		delete:          noopTask[string, deleteRequest](true),
		rename:          noopTask[string, renameRequest](true),
		stash:           noopTask[string, stashRequest](true),
		apply:           noopTask[string, applyRequest](true),
		sync:            noopTask[string, syncOpRequest](true),
		commit:          noopTask[string, commitOpRequest](true),
		change:          noopTask[string, changeOpRequest](true),
		worktreeLock:    noopTask[string, worktreeLockRequest](true),
		worktreeSwitch:  noopTask[worktreeSwitchResult, worktreeSwitchRequest](true),
	}
	t.Cleanup(func() {
		ts.close()
		ts.wait()
	})
	return ts
}

func TestTaskRequestNames(t *testing.T) {
	t.Run("checkout", func(t *testing.T) {
		if got := (checkoutRequest{branch: core.Branch{Name: "main"}}).name(); got != "main" {
			t.Errorf("branch checkout name = %q, want main", got)
		}
		if got := (checkoutRequest{branch: core.Branch{Name: "main"}, tag: core.Tag{Name: "v1.0"}}).name(); got != "v1.0" {
			t.Errorf("tag checkout name = %q, want v1.0", got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		cases := []struct {
			name string
			req  deleteRequest
			want string
		}{
			{"worktree", deleteRequest{worktree: core.Worktree{Path: "/tmp/wt-feat"}, tag: core.Tag{Name: "v1"}, stash: core.Stash{Name: "stash@{0}"}, branch: core.Branch{Name: "feat"}}, "wt-feat"},
			{"tag", deleteRequest{tag: core.Tag{Name: "v1"}, stash: core.Stash{Name: "stash@{0}"}, branch: core.Branch{Name: "feat"}}, "v1"},
			{"stash", deleteRequest{stash: core.Stash{Name: "stash@{0}"}, branch: core.Branch{Name: "feat"}}, "stash@{0}"},
			{"branch", deleteRequest{branch: core.Branch{Name: "feat"}}, "feat"},
		}
		for _, tc := range cases {
			if got := tc.req.name(); got != tc.want {
				t.Errorf("%s delete name = %q, want %q", tc.name, got, tc.want)
			}
		}
	})

	t.Run("rename_apply_worktreeLock", func(t *testing.T) {
		if got := (renameRequest{branch: core.Branch{Name: "old"}}).name(); got != "old" {
			t.Errorf("branch rename name = %q, want old", got)
		}
		if got := (renameRequest{branch: core.Branch{Name: "old"}, tag: core.Tag{Name: "v1"}}).name(); got != "v1" {
			t.Errorf("tag rename name = %q, want v1", got)
		}
		if got := (applyRequest{stash: core.Stash{Name: "stash@{2}"}}).name(); got != "stash@{2}" {
			t.Errorf("apply name = %q, want stash@{2}", got)
		}
		if got := (worktreeLockRequest{worktree: core.Worktree{Path: "/repo/.worktrees/hotfix"}}).name(); got != "hotfix" {
			t.Errorf("worktreeLock name = %q, want hotfix", got)
		}
	})
}

func TestTasksAllCoversAllFields(t *testing.T) {
	ts := newTestTasks(t, nil, nil)
	handles := ts.all()
	wantCount := reflect.TypeOf(tasks{}).NumField()
	if len(handles) != wantCount {
		t.Fatalf("all() len = %d, tasks struct fields = %d", len(handles), wantCount)
	}

	seen := make(map[async.TaskHandle]bool, len(handles))
	for i, h := range handles {
		if h == nil {
			t.Fatalf("all()[%d] is nil", i)
		}
		if seen[h] {
			t.Errorf("all()[%d] is duplicated", i)
		}
		seen[h] = true
	}
}

func TestTasksBusyAndLifecycle(t *testing.T) {
	refsStarted := make(chan struct{})
	refsRelease := make(chan struct{})
	refsDone := make(chan struct{})
	checkoutStarted := make(chan struct{})
	checkoutDone := make(chan struct{})

	ts := newTestTasks(t,
		func(ctx context.Context, _ refsRequest) (core.Refs, error) {
			close(refsStarted)
			select {
			case <-refsRelease:
			case <-ctx.Done():
			}
			close(refsDone)
			return core.Refs{}, nil
		},
		func(ctx context.Context, _ checkoutRequest) (string, error) {
			close(checkoutStarted)
			<-ctx.Done()
			close(checkoutDone)
			return "", ctx.Err()
		},
	)

	// 只读任务（Non-Exclusive）执行期间，busy() 应仍为 false。
	ts.refs.Execute(refsRequest{})
	select {
	case <-refsStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for refs task")
	}
	if ts.busy() {
		t.Error("busy() = true while only non-exclusive refs task is running")
	}
	close(refsRelease)
	select {
	case <-refsDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for refs task finish")
	}

	// Exclusive 操作任务执行期间，busy() 应返回 true。
	ts.checkout.Execute(checkoutRequest{branch: core.Branch{Name: "feat"}})
	select {
	case <-checkoutStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for checkout task")
	}
	if !ts.busy() {
		t.Error("busy() = false while exclusive checkout task is running")
	}

	// reset() 应取消在途任务，使任务退出且 busy() 归 false。
	ts.reset()
	select {
	case <-checkoutDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for checkout cancellation on reset")
	}
	if ts.busy() {
		t.Error("busy() = true after reset")
	}

	// close() + wait() 应安全停止全部后台 loop。
	ts.close()
	done := make(chan struct{})
	go func() {
		ts.wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for tasks.wait() after close()")
	}
}
