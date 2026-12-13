package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func startTestApp(t *testing.T) *tview.Application {
	t.Helper()
	screen := tcell.NewSimulationScreen("UTF-8")
	app := tview.NewApplication().SetScreen(screen).SetRoot(tview.NewBox(), false)

	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run()
	}()

	// QueueUpdate 会阻塞直到 Run 进入事件循环并处理该回调。
	app.QueueUpdate(func() {})

	t.Cleanup(func() {
		app.Stop()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("app.Run exited with error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("timeout waiting for tview.Application.Run to stop")
		}
	})
	return app
}

func initTestGitRepo(t *testing.T, marker string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)

	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(dir, marker), []byte(marker+"\n"), 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init "+marker)
	return dir
}

func waitNotifyEvent(t *testing.T, ch <-chan notifyEvent, pred func(notifyEvent) bool) notifyEvent {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if pred(ev) {
				return ev
			}
		case <-deadline:
			t.Fatal("timeout waiting for matching notifyEvent")
			return notifyEvent{}
		}
	}
}

func TestNotifyStartStopAndLocalFallback(t *testing.T) {
	app := startTestApp(t)
	events := make(chan notifyEvent, 32)
	var received atomic.Int32

	n := &notify{
		app:           app,
		repo:          core.Repo{Path: filepath.Join(t.TempDir(), "nonexistent")},
		refsInterval:  10 * time.Millisecond,
		localInterval: 10 * time.Millisecond,
		focused:       true,
		onEvent: func(ev notifyEvent) {
			received.Add(1)
			select {
			case events <- ev:
			default:
			}
		},
	}
	t.Cleanup(func() {
		n.stop()
		app.QueueUpdate(func() {})
	})

	// 未启动时 stop 与运行中重复 start 均应安全幂等。
	n.stop()
	n.start()
	n.start()

	// 目录不存在导致 watchLocal 失败且 pollRefs 跳过错误，但 pollLocal 仍能按周期兜底投递。
	ev := waitNotifyEvent(t, events, func(e notifyEvent) bool {
		return e.kind == notifyLocal
	})
	if ev.kind != notifyLocal {
		t.Fatalf("got event %+v, want notifyLocal", ev)
	}

	// stop() 可重复调用；排空与 stop 竞态的最后一次在途投递后，不再产生新事件。
	n.stop()
	n.stop()
	time.Sleep(15 * time.Millisecond)
	app.QueueUpdate(func() {})
	baseline := received.Load()

	time.Sleep(50 * time.Millisecond)
	app.QueueUpdate(func() {})
	if got := received.Load(); got != baseline {
		t.Errorf("received %d events after stop (baseline=%d)", got-baseline, baseline)
	}
}

func TestNotifySetRepoSwitchesRefsPolling(t *testing.T) {
	app := startTestApp(t)
	repoA := initTestGitRepo(t, "a.txt")
	repoB := initTestGitRepo(t, "b.txt")

	snapA, err := core.GitRefsSnapshot(context.Background(), repoA)
	if err != nil || snapA == "" {
		t.Fatalf("GitRefsSnapshot(repoA) = (%q, %v), want non-empty", snapA, err)
	}
	snapB, err := core.GitRefsSnapshot(context.Background(), repoB)
	if err != nil || snapB == "" || snapB == snapA {
		t.Fatalf("GitRefsSnapshot(repoB) = (%q, %v), want distinct from %q", snapB, err, snapA)
	}

	events := make(chan notifyEvent, 32)
	n := &notify{
		app:           app,
		repo:          core.Repo{Path: repoA},
		refsInterval:  20 * time.Millisecond,
		localInterval: time.Hour,
		focused:       true,
		onEvent: func(ev notifyEvent) {
			select {
			case events <- ev:
			default:
			}
		},
	}
	t.Cleanup(func() {
		n.stop()
		app.QueueUpdate(func() {})
	})
	n.start()

	waitNotifyEvent(t, events, func(ev notifyEvent) bool {
		return ev.kind == notifyRefs && ev.snapshot == snapA
	})

	// 切换仓库上下文后，pollRefs 应使用新仓库路径并投递 repoB 的指纹。
	n.setRepo(core.Repo{Path: repoB})
	waitNotifyEvent(t, events, func(ev notifyEvent) bool {
		return ev.kind == notifyRefs && ev.snapshot == snapB
	})
}

func TestNotifyFocusTransition(t *testing.T) {
	app := startTestApp(t)
	events := make(chan notifyEvent, 8)

	n := &notify{
		app:     app,
		focused: true,
		onEvent: func(ev notifyEvent) {
			select {
			case events <- ev:
			default:
			}
		},
	}

	// 初始为聚焦态，重复上报 true 或切为 false 不应触发 notifyFocus；
	// 仅从失焦恢复聚焦时投递一次。
	n.focus(true)
	n.focus(false)
	n.focus(false)
	app.QueueUpdate(func() {})
	if len(events) != 0 {
		t.Fatalf("unexpected focus events before regaining focus: %d", len(events))
	}

	n.focus(true)
	n.focus(true) // 重复 true 必须去重
	ev := waitNotifyEvent(t, events, func(e notifyEvent) bool {
		return e.kind == notifyFocus
	})
	if ev.kind != notifyFocus {
		t.Fatalf("got %+v, want notifyFocus", ev)
	}
	app.QueueUpdate(func() {})
	if len(events) != 0 {
		t.Errorf("duplicate focus(true) emitted %d extra events", len(events))
	}
}

func TestNotifyWatchLocalFileEvent(t *testing.T) {
	app := startTestApp(t)
	repo := initTestGitRepo(t, "a.txt")
	events := make(chan notifyEvent, 32)

	n := &notify{
		app:           app,
		repo:          core.Repo{Path: repo},
		refsInterval:  time.Hour,
		localInterval: time.Hour,
		focused:       true,
		onEvent: func(ev notifyEvent) {
			select {
			case events <- ev:
			default:
			}
		},
	}
	t.Cleanup(func() {
		n.stop()
		app.QueueUpdate(func() {})
	})
	n.start()

	// 定时修改工作区文件直至 watchLocal 就绪并投递 notifyLocal（轮询间隔均为 1 小时，不会误触发）。
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.After(5 * time.Second)
	target := filepath.Join(repo, "a.txt")

	for seq := 1; ; seq++ {
		select {
		case ev := <-events:
			if ev.kind == notifyLocal {
				return
			}
		case <-ticker.C:
			if err := os.WriteFile(target, []byte(fmt.Sprintf("v%d\n", seq)), 0o600); err != nil {
				t.Fatalf("write %s: %v", target, err)
			}
		case <-deadline:
			t.Fatal("timeout waiting for watchLocal notifyLocal event")
		}
	}
}
