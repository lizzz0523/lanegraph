package async

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var _ TaskHandle = (*Task[string, string])(nil)

var errBoom = errors.New("boom")

type resultCall[T, K any] struct {
	arg   K
	value T
	err   error
}

// recorder 记录 OnRunning / OnResult 回调。
// queuePosts 为 true 时 Post 只把闭包入队，由测试手动 flush，模拟 UI 线程。
type recorder[T, K any] struct {
	mu         sync.Mutex
	queuePosts bool
	running    []K
	results    []resultCall[T, K]
	posts      []func()

	resultCh chan resultCall[T, K]
	postedCh chan struct{}
}

func newRecorder[T, K any](queuePosts bool) *recorder[T, K] {
	return &recorder[T, K]{
		queuePosts: queuePosts,
		resultCh:   make(chan resultCall[T, K], 16),
		postedCh:   make(chan struct{}, 16),
	}
}

func (r *recorder[T, K]) onRunning(arg K) {
	r.mu.Lock()
	r.running = append(r.running, arg)
	r.mu.Unlock()
}

func (r *recorder[T, K]) onResult(arg K, value T, err error) {
	ev := resultCall[T, K]{arg: arg, value: value, err: err}
	r.mu.Lock()
	r.results = append(r.results, ev)
	r.mu.Unlock()
	r.resultCh <- ev
}

func (r *recorder[T, K]) post(fn func()) {
	if !r.queuePosts {
		fn()
		return
	}
	r.mu.Lock()
	r.posts = append(r.posts, fn)
	r.mu.Unlock()
	r.postedCh <- struct{}{}
}

func (r *recorder[T, K]) flushPosts() {
	r.mu.Lock()
	posts := r.posts
	r.posts = nil
	r.mu.Unlock()
	for _, fn := range posts {
		fn()
	}
}

func (r *recorder[T, K]) runningList() []K {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]K(nil), r.running...)
}

func (r *recorder[T, K]) runningCount() int {
	return len(r.runningList())
}

func (r *recorder[T, K]) resultList() []resultCall[T, K] {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]resultCall[T, K](nil), r.results...)
}

func (r *recorder[T, K]) resultCount() int {
	return len(r.resultList())
}

func waitResult[T, K any](t *testing.T, rec *recorder[T, K]) resultCall[T, K] {
	t.Helper()
	select {
	case ev := <-rec.resultCh:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for result")
	}
	var zero resultCall[T, K]
	return zero
}

func waitPosted[T, K any](t *testing.T, rec *recorder[T, K]) {
	t.Helper()
	select {
	case <-rec.postedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for post")
	}
}

func waitSignal[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for signal")
	}
	var zero T
	return zero
}

func waitClosed(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for close")
	}
}

func waitTask[T, K any](t *testing.T, task *Task[T, K]) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		task.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for Wait")
	}
}

func cleanupTask[T, K any](t *testing.T, task *Task[T, K]) {
	t.Helper()
	t.Cleanup(func() {
		task.Close()
		task.Wait()
	})
}

func stringKey(key string) string {
	return key
}

// gatedRun 让 Run 先发出 arg，再等待 release 或 ctx 取消。
func gatedRun[T any](started chan<- string, release <-chan struct{}, value T) func(context.Context, string) (T, error) {
	return func(ctx context.Context, arg string) (T, error) {
		started <- arg
		select {
		case <-release:
			return value, nil
		case <-ctx.Done():
			return value, ctx.Err()
		}
	}
}

func TestTaskExclusive(t *testing.T) {
	run := func(context.Context, string) (string, error) { return "", nil }
	plain := New(Config[string, string]{Key: stringKey, Run: run})
	exclusive := New(Config[string, string]{Key: stringKey, Run: run, Exclusive: true})
	cleanupTask(t, plain)
	cleanupTask(t, exclusive)

	if plain.Exclusive() {
		t.Error("plain task reported exclusive")
	}
	if !exclusive.Exclusive() {
		t.Error("exclusive task reported non-exclusive")
	}
}

func TestTaskRunningLifecycle(t *testing.T) {
	rec := newRecorder[string, string](false)
	started := make(chan string, 1)
	release := make(chan struct{})
	task := New(Config[string, string]{
		Key:       stringKey,
		Run:       gatedRun(started, release, "v:a"),
		OnRunning: rec.onRunning,
		OnResult:  rec.onResult,
	})
	cleanupTask(t, task)

	if task.Running() {
		t.Fatal("Running() = true initially, want false")
	}

	task.Execute("a")
	if got := waitSignal(t, started); got != "a" {
		t.Errorf("Run arg = %q, want a", got)
	}
	if !task.Running() {
		t.Error("Running() = false while executing")
	}
	if list := rec.runningList(); len(list) != 1 || list[0] != "a" {
		t.Errorf("OnRunning = %v, want [a]", list)
	}

	close(release)
	ev := waitResult(t, rec)
	if ev.arg != "a" || ev.value != "v:a" || ev.err != nil {
		t.Errorf("result = %+v, want {a v:a <nil>}", ev)
	}
	if task.Running() {
		t.Error("Running() = true after delivery")
	}
	if got := rec.resultCount(); got != 1 {
		t.Errorf("OnResult calls = %d, want 1", got)
	}
}

func TestTaskCacheHitBehavior(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](false)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			runs.Add(1)
			if arg == "b" {
				return "", errBoom
			}
			return "v:" + arg, nil
		},
		OnRunning: rec.onRunning,
		OnResult:  rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	if ev := waitResult(t, rec); ev.value != "v:a" {
		t.Fatalf("first result = %+v, want v:a", ev)
	}

	// 已展示后重复 Execute 同 key：不再回调，也不重新执行。
	task.Execute("a")
	if got := rec.resultCount(); got != 1 {
		t.Errorf("OnResult calls after repeated Execute = %d, want 1", got)
	}

	// 让槽位进入 failed，再 Execute 已缓存的 a：缓存命中应同步交付。
	task.Execute("b")
	if ev := waitResult(t, rec); ev.err != errBoom {
		t.Fatalf("b result = %+v, want errBoom", ev)
	}
	task.Execute("a")
	if got := rec.resultCount(); got != 3 {
		t.Fatalf("cache hit should deliver synchronously; OnResult calls = %d, want 3", got)
	}
	if ev := rec.resultList()[2]; ev.arg != "a" || ev.value != "v:a" {
		t.Errorf("cache hit result = %+v, want {a v:a <nil>}", ev)
	}
	if got := runs.Load(); got != 2 {
		t.Errorf("Run calls = %d, want 2", got)
	}
	if task.Running() {
		t.Error("Running() = true after cache delivery")
	}
}

func TestTaskSameKeyWhileRunningIgnored(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](false)
	started := make(chan string, 1)
	release := make(chan struct{})
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			runs.Add(1)
			started <- arg
			<-release
			return "v", nil
		},
		OnRunning: rec.onRunning,
		OnResult:  rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitSignal(t, started)
	task.Execute("a")

	if got := rec.runningCount(); got != 1 {
		t.Errorf("OnRunning calls = %d, want 1", got)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("Run calls = %d, want 1", got)
	}
	if got := rec.resultCount(); got != 0 {
		t.Errorf("unexpected result while executing, got %d", got)
	}
	if !task.Running() {
		t.Error("Running() = false while executing")
	}

	close(release)
	waitResult(t, rec)
	if got := rec.resultCount(); got != 1 {
		t.Errorf("OnResult calls = %d, want 1", got)
	}
}

func TestTaskFailureNotCachedAndRetries(t *testing.T) {
	var attempts atomic.Int64
	rec := newRecorder[string, string](false)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(context.Context, string) (string, error) {
			if attempts.Add(1) == 1 {
				return "", errBoom
			}
			return "ok", nil
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	if ev := waitResult(t, rec); ev.err != errBoom {
		t.Fatalf("first result err = %v, want errBoom", ev.err)
	}
	if task.Running() {
		t.Error("Running() = true after failure")
	}

	task.Execute("a")
	if ev := waitResult(t, rec); ev.err != nil || ev.value != "ok" {
		t.Fatalf("retry result = %+v, want ok", ev)
	}

	// 成功后已展示，重复 Execute 不再执行。
	task.Execute("a")
	if got := rec.resultCount(); got != 2 {
		t.Errorf("OnResult calls = %d, want 2", got)
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("Run calls = %d, want 2", got)
	}
}

func TestTaskNoCache(t *testing.T) {
	t.Run("reruns every time", func(t *testing.T) {
		var runs atomic.Int64
		rec := newRecorder[string, string](false)
		task := New(Config[string, string]{
			Key:     stringKey,
			NoCache: true,
			Run: func(_ context.Context, arg string) (string, error) {
				runs.Add(1)
				return "v:" + arg, nil
			},
			OnResult: rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		if ev := waitResult(t, rec); ev.value != "v:a" {
			t.Fatalf("first result = %+v, want v:a", ev)
		}
		task.Execute("a")
		if ev := waitResult(t, rec); ev.value != "v:a" {
			t.Fatalf("second result = %+v, want v:a", ev)
		}
		if got := runs.Load(); got != 2 {
			t.Errorf("Run calls = %d, want 2", got)
		}
	})

	t.Run("keeps only latest inflight request", func(t *testing.T) {
		var attempts atomic.Int64
		rec := newRecorder[string, string](false)
		started := make(chan int, 2)
		task := New(Config[string, string]{
			Key:     stringKey,
			NoCache: true,
			Run: func(ctx context.Context, _ string) (string, error) {
				n := int(attempts.Add(1))
				started <- n
				if n == 1 {
					<-ctx.Done()
					return "", ctx.Err()
				}
				return "v2", nil
			},
			OnResult: rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		if got := waitSignal(t, started); got != 1 {
			t.Fatalf("first Run attempt = %d, want 1", got)
		}
		task.Execute("a")
		if got := waitSignal(t, started); got != 2 {
			t.Fatalf("second Run attempt = %d, want 2", got)
		}
		if ev := waitResult(t, rec); ev.value != "v2" {
			t.Fatalf("result = %+v, want v2", ev)
		}
		if got := rec.resultCount(); got != 1 {
			t.Errorf("OnResult calls = %d, want 1", got)
		}
		if task.Running() {
			t.Error("Running() = true after delivery")
		}
	})
}

func TestTaskNewKeyCancelsInflight(t *testing.T) {
	rec := newRecorder[string, string](false)
	started := make(chan string, 1)
	canceled := make(chan struct{}, 1)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(ctx context.Context, arg string) (string, error) {
			if arg != "a" {
				return "v:" + arg, nil
			}
			started <- arg
			<-ctx.Done()
			canceled <- struct{}{}
			return "", ctx.Err()
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitSignal(t, started)
	task.Execute("b")
	waitSignal(t, canceled)

	if ev := waitResult(t, rec); ev.arg != "b" || ev.value != "v:b" {
		t.Fatalf("result = %+v, want {b v:b <nil>}", ev)
	}
	if got := rec.resultCount(); got != 1 {
		t.Errorf("OnResult calls = %d, want 1 (stale result should be dropped)", got)
	}
	if task.Running() {
		t.Error("Running() = true after delivery")
	}
}

func TestTaskDifferentKeyCacheHitSync(t *testing.T) {
	rec := newRecorder[string, string](false)
	started := make(chan string, 1)
	canceled := make(chan struct{}, 1)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(ctx context.Context, arg string) (string, error) {
			if arg == "a" {
				return "v:a", nil
			}
			started <- arg
			<-ctx.Done()
			canceled <- struct{}{}
			return "", ctx.Err()
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	if ev := waitResult(t, rec); ev.value != "v:a" {
		t.Fatalf("a result = %+v, want v:a", ev)
	}

	task.Execute("b")
	waitSignal(t, started)
	task.Execute("a")

	if got := rec.resultCount(); got != 2 {
		t.Fatalf("cache hit should deliver synchronously; OnResult calls = %d, want 2", got)
	}
	if ev := rec.resultList()[1]; ev.arg != "a" || ev.value != "v:a" {
		t.Errorf("result = %+v, want {a v:a <nil>}", ev)
	}
	waitSignal(t, canceled)
	if task.Running() {
		t.Error("Running() = true after cache delivery")
	}
}

func TestTaskCancel(t *testing.T) {
	var attempts atomic.Int64
	rec := newRecorder[string, string](false)
	started := make(chan int, 2)
	canceled := make(chan struct{}, 1)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(ctx context.Context, _ string) (string, error) {
			n := int(attempts.Add(1))
			started <- n
			if n == 1 {
				<-ctx.Done()
				canceled <- struct{}{}
				return "", ctx.Err()
			}
			return "v2", nil
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitSignal(t, started)
	task.Cancel()
	waitSignal(t, canceled)

	if task.Running() {
		t.Error("Running() = true after Cancel")
	}
	if got := rec.resultCount(); got != 0 {
		t.Errorf("canceled result should not be delivered; OnResult calls = %d", got)
	}

	task.Cancel() // 空闲时取消不应有问题

	task.Execute("a")
	if got := waitSignal(t, started); got != 2 {
		t.Fatalf("restart attempt = %d, want 2", got)
	}
	if ev := waitResult(t, rec); ev.value != "v2" {
		t.Fatalf("result = %+v, want v2", ev)
	}
	if got := attempts.Load(); got != 2 {
		t.Errorf("Run calls = %d, want 2", got)
	}
}

func TestTaskIdleWakeIgnored(t *testing.T) {
	rec := newRecorder[string, string](false)
	started := make(chan string, 2)
	canceled := make(chan struct{}, 1)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(ctx context.Context, arg string) (string, error) {
			started <- arg
			if arg == "a" {
				<-ctx.Done()
				canceled <- struct{}{}
				return "", ctx.Err()
			}
			return "v:" + arg, nil
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitSignal(t, started)

	// b 的唤醒信号会留在队列里，随后 Cancel 让槽位回到 idle。
	task.Execute("b")
	task.Cancel()
	waitSignal(t, canceled)

	// 槽位空闲时收到过期唤醒，loop 不应卡住或执行错误请求。
	task.Execute("c")
	if ev := waitResult(t, rec); ev.arg != "c" || ev.value != "v:c" {
		t.Fatalf("result = %+v, want {c v:c <nil>}", ev)
	}
	if task.Running() {
		t.Error("Running() = true after delivery")
	}
}

func TestTaskReset(t *testing.T) {
	t.Run("clears cache", func(t *testing.T) {
		var attempts atomic.Int64
		rec := newRecorder[string, string](false)
		task := New(Config[string, string]{
			Key: stringKey,
			Run: func(context.Context, string) (string, error) {
				return fmt.Sprintf("v%d", attempts.Add(1)), nil
			},
			OnResult: rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		if ev := waitResult(t, rec); ev.value != "v1" {
			t.Fatalf("first result = %+v, want v1", ev)
		}

		task.Reset()
		if task.Running() {
			t.Error("Running() = true after Reset")
		}

		task.Execute("a")
		if ev := waitResult(t, rec); ev.value != "v2" {
			t.Fatalf("result after Reset = %+v, want v2", ev)
		}
		if got := attempts.Load(); got != 2 {
			t.Errorf("Run calls = %d, want 2", got)
		}
	})

	t.Run("cancels inflight request", func(t *testing.T) {
		var attempts atomic.Int64
		rec := newRecorder[string, string](false)
		started := make(chan int, 2)
		canceled := make(chan struct{}, 1)
		task := New(Config[string, string]{
			Key: stringKey,
			Run: func(ctx context.Context, _ string) (string, error) {
				n := int(attempts.Add(1))
				started <- n
				if n == 1 {
					<-ctx.Done()
					canceled <- struct{}{}
					return "", ctx.Err()
				}
				return "v2", nil
			},
			OnResult: rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		waitSignal(t, started)
		task.Reset()
		waitSignal(t, canceled)

		if task.Running() {
			t.Error("Running() = true after Reset")
		}
		if got := rec.resultCount(); got != 0 {
			t.Errorf("Reset should drop the result; OnResult calls = %d", got)
		}

		task.Execute("a")
		if got := waitSignal(t, started); got != 2 {
			t.Fatalf("restart attempt = %d, want 2", got)
		}
		if ev := waitResult(t, rec); ev.value != "v2" {
			t.Fatalf("result = %+v, want v2", ev)
		}
	})
}

func TestTaskResetAfterClose(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](false)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(context.Context, string) (string, error) {
			runs.Add(1)
			return "", nil
		},
		OnRunning: rec.onRunning,
	})
	task.Close()
	waitTask(t, task)

	task.Reset()
	if task.Running() {
		t.Error("Reset after Close changed Running()")
	}
	task.Execute("a")
	if got := runs.Load(); got != 0 {
		t.Errorf("Run calls after Close = %d, want 0", got)
	}
	if got := rec.runningCount(); got != 0 {
		t.Errorf("OnRunning calls after Close = %d, want 0", got)
	}
}

func TestTaskClose(t *testing.T) {
	t.Run("close while running", func(t *testing.T) {
		var runs atomic.Int64
		rec := newRecorder[string, string](false)
		started := make(chan struct{}, 1)
		canceled := make(chan struct{}, 1)
		task := New(Config[string, string]{
			Key: stringKey,
			Run: func(ctx context.Context, _ string) (string, error) {
				runs.Add(1)
				started <- struct{}{}
				<-ctx.Done()
				close(canceled)
				return "", ctx.Err()
			},
			OnRunning: rec.onRunning,
			OnResult:  rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		waitSignal(t, started)
		task.Close()

		if task.Running() {
			t.Error("Running() = true after Close")
		}
		waitClosed(t, canceled)
		waitTask(t, task)

		task.Execute("a")
		task.Close() // 幂等
		if got := runs.Load(); got != 1 {
			t.Errorf("Run calls after Close = %d, want 1", got)
		}
		if got := rec.runningCount(); got != 1 {
			t.Errorf("OnRunning calls after Close = %d, want 1", got)
		}
		if got := rec.resultCount(); got != 0 {
			t.Errorf("unexpected result after Close, got %d", got)
		}
	})

	t.Run("drops queued delivery", func(t *testing.T) {
		rec := newRecorder[string, string](true)
		task := New(Config[string, string]{
			Key:      stringKey,
			Run:      func(context.Context, string) (string, error) { return "v", nil },
			Post:     rec.post,
			OnResult: rec.onResult,
		})
		cleanupTask(t, task)

		task.Execute("a")
		waitPosted(t, rec)
		if !task.Running() {
			t.Error("Running() = false while delivery is queued")
		}

		task.Close()
		if task.Running() {
			t.Error("Running() = true after Close")
		}
		rec.flushPosts()
		if got := rec.resultCount(); got != 0 {
			t.Errorf("queued delivery after Close should be dropped; OnResult calls = %d", got)
		}
		waitTask(t, task)
	})

	t.Run("close before execute", func(t *testing.T) {
		var runs atomic.Int64
		rec := newRecorder[string, string](false)
		task := New(Config[string, string]{
			Key: stringKey,
			Run: func(context.Context, string) (string, error) {
				runs.Add(1)
				return "", nil
			},
			OnRunning: rec.onRunning,
		})
		task.Close()
		waitTask(t, task)

		if task.Running() {
			t.Error("Running() = true after Close")
		}
		task.Execute("a")
		if got := runs.Load(); got != 0 {
			t.Errorf("Run calls after Close = %d, want 0", got)
		}
		if got := rec.runningCount(); got != 0 {
			t.Errorf("OnRunning calls after Close = %d, want 0", got)
		}
	})
}

func TestTaskPostDeliversThroughQueue(t *testing.T) {
	rec := newRecorder[string, string](true)
	task := New(Config[string, string]{
		Key:       stringKey,
		Run:       func(_ context.Context, arg string) (string, error) { return "v:" + arg, nil },
		Post:      rec.post,
		OnRunning: rec.onRunning,
		OnResult:  rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitPosted(t, rec)
	if !task.Running() {
		t.Error("Running() = false while waiting for delivery")
	}
	if got := rec.resultCount(); got != 0 {
		t.Errorf("unexpected result before Post runs, got %d", got)
	}

	rec.flushPosts()
	if got := rec.resultCount(); got != 1 {
		t.Fatalf("OnResult calls after flush = %d, want 1", got)
	}
	if ev := rec.resultList()[0]; ev.arg != "a" || ev.value != "v:a" {
		t.Errorf("result = %+v, want {a v:a <nil>}", ev)
	}
	if task.Running() {
		t.Error("Running() = true after delivery")
	}
}

func TestTaskStalePostDeliveryDropped(t *testing.T) {
	rec := newRecorder[string, string](true)
	started := make(chan string, 1)
	release := make(chan struct{})
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			if arg == "a" {
				return "v:a", nil
			}
			started <- arg
			<-release
			return "v:" + arg, nil
		},
		Post:     rec.post,
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitPosted(t, rec)
	task.Execute("b")
	if got := waitSignal(t, started); got != "b" {
		t.Fatalf("Run arg = %q, want b", got)
	}

	// a 的 apply 已过期，应被丢弃。
	rec.flushPosts()
	if got := rec.resultCount(); got != 0 {
		t.Errorf("stale result should not be delivered; OnResult calls = %d", got)
	}

	close(release)
	waitPosted(t, rec)
	rec.flushPosts()
	if got := rec.resultCount(); got != 1 {
		t.Fatalf("b OnResult calls = %d, want 1", got)
	}
	if ev := rec.resultList()[0]; ev.arg != "b" || ev.value != "v:b" {
		t.Errorf("result = %+v, want {b v:b <nil>}", ev)
	}

	// a 的成功结果已经写入缓存，再次请求应同步命中。
	task.Execute("a")
	if got := rec.resultCount(); got != 2 {
		t.Fatalf("cache hit should deliver synchronously; OnResult calls = %d, want 2", got)
	}
	if ev := rec.resultList()[1]; ev.arg != "a" || ev.value != "v:a" {
		t.Errorf("result = %+v, want {a v:a <nil>}", ev)
	}
}

func TestTaskCancelDropsQueuedDelivery(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](true)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			runs.Add(1)
			return "v:" + arg, nil
		},
		Post:     rec.post,
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitPosted(t, rec)
	task.Cancel()
	if task.Running() {
		t.Error("Running() = true after Cancel")
	}
	rec.flushPosts()
	if got := rec.resultCount(); got != 0 {
		t.Errorf("queued delivery after Cancel should be dropped; OnResult calls = %d", got)
	}

	// Cancel 只让在途结果失效，不清缓存；再次请求同步命中已写入的结果。
	task.Execute("a")
	if got := rec.resultCount(); got != 1 {
		t.Errorf("cache hit should deliver; OnResult calls = %d, want 1", got)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("Run calls = %d, want 1", got)
	}
}

func TestTaskCacheHitDuringPostWindow(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](true)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			runs.Add(1)
			return "v:" + arg, nil
		},
		Post:     rec.post,
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	waitPosted(t, rec)
	if !task.Running() {
		t.Error("Running() = false while waiting for delivery")
	}

	// 排队期间再次 Execute 同 key：缓存命中同步交付一次。
	task.Execute("a")
	if got := rec.resultCount(); got != 1 {
		t.Fatalf("OnResult calls = %d, want 1", got)
	}
	if task.Running() {
		t.Error("Running() = true after cache delivery")
	}

	// 队列里的 apply 应因 phaseShown 被丢弃，不会重复交付。
	rec.flushPosts()
	if got := rec.resultCount(); got != 1 {
		t.Errorf("duplicate delivery; OnResult calls = %d, want 1", got)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("Run calls = %d, want 1", got)
	}
}

func TestTaskEmptyKey(t *testing.T) {
	var runs atomic.Int64
	rec := newRecorder[string, string](false)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			runs.Add(1)
			return "v:" + arg, nil
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	// 空 key 是合法请求，不能因为 slot 零值而被吞掉。
	task.Execute("")
	if ev := waitResult(t, rec); ev.arg != "" || ev.value != "v:" {
		t.Fatalf("result = %+v, want {\"\" v: <nil>}", ev)
	}

	// 已展示后重复 Execute 同 key：不再回调，也不重新执行。
	task.Execute("")
	if got := rec.resultCount(); got != 1 {
		t.Errorf("OnResult calls after repeated Execute = %d, want 1", got)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("Run calls = %d, want 1", got)
	}
}

func TestTaskValidInvalidatesCache(t *testing.T) {
	var runs atomic.Int64
	var valid atomic.Bool
	valid.Store(true)
	rec := newRecorder[string, string](false)
	task := New(Config[string, string]{
		Key: stringKey,
		Run: func(_ context.Context, arg string) (string, error) {
			n := runs.Add(1)
			return arg + ":" + string(rune('0'+n)), nil
		},
		Valid: func(string) bool {
			return valid.Load()
		},
		OnResult: rec.onResult,
	})
	cleanupTask(t, task)

	task.Execute("a")
	if ev := waitResult(t, rec); ev.value != "a:1" {
		t.Fatalf("first result = %+v, want a:1", ev)
	}

	// 缓存有效时切换到 b 再切回 a，应直接命中缓存不重跑 Run。
	task.Execute("b")
	if ev := waitResult(t, rec); ev.value != "b:2" {
		t.Fatalf("b result = %+v, want b:2", ev)
	}
	task.Execute("a")
	if ev := waitResult(t, rec); ev.value != "a:1" {
		t.Fatalf("valid cache hit value = %+v, want a:1", ev)
	}
	if got := runs.Load(); got != 2 {
		t.Fatalf("valid cache hit should not rerun; runs = %d, want 2", got)
	}

	// 缓存失效时，无论切换回来还是重复 Execute 当前 key，都必须重新执行 Run。
	valid.Store(false)
	task.Execute("a")
	if ev := waitResult(t, rec); ev.value != "a:3" {
		t.Fatalf("invalidated same-key rerun = %+v, want a:3", ev)
	}
	task.Execute("b")
	if ev := waitResult(t, rec); ev.value != "b:4" {
		t.Fatalf("invalidated switch-back rerun = %+v, want b:4", ev)
	}
	if got := runs.Load(); got != 4 {
		t.Errorf("total Run calls = %d, want 4", got)
	}
}
