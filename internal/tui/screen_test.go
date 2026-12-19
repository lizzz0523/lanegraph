package tui

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

type stubTty struct {
	tcell.Tty
	buf             bytes.Buffer
	closed          bool
	writeAfterClose bool
	writeErr        error
}

func (t *stubTty) Write(p []byte) (int, error) {
	if t.closed {
		t.writeAfterClose = true
		return 0, errors.New("write after tty closed")
	}
	if t.writeErr != nil {
		return 0, t.writeErr
	}
	return t.buf.Write(p)
}

type stubScreen struct {
	tcell.SimulationScreen
	colors       int
	tty          *stubTty
	hasTty       bool
	initErr      error
	resumeErr    error
	focusEnabled bool
	showCount    int
	onShow       func()
	events       []tcell.Event
	finiOnce     sync.Once
}

func (s *stubScreen) Init() error {
	if s.initErr != nil {
		return s.initErr
	}
	if err := s.SimulationScreen.Init(); err != nil {
		return err
	}
	s.SimulationScreen.SetSize(10, 4)
	return nil
}

func (s *stubScreen) EnableFocus() {
	s.focusEnabled = true
}

func (s *stubScreen) Colors() int {
	return s.colors
}

func (s *stubScreen) Tty() (tcell.Tty, bool) {
	if !s.hasTty {
		return nil, false
	}
	return s.tty, true
}

func (s *stubScreen) Suspend() error {
	s.tty.closed = true
	return s.SimulationScreen.Suspend()
}

func (s *stubScreen) Resume() error {
	if s.resumeErr != nil {
		return s.resumeErr
	}
	s.tty.closed = false
	return s.SimulationScreen.Resume()
}

func (s *stubScreen) Fini() {
	s.tty.closed = true
	s.finiOnce.Do(s.SimulationScreen.Fini)
}

func (s *stubScreen) Show() {
	if s.onShow != nil {
		s.onShow()
	}
	s.showCount++
	s.SimulationScreen.Show()
}

func (s *stubScreen) PollEvent() tcell.Event {
	if len(s.events) == 0 {
		return nil
	}
	ev := s.events[0]
	s.events = s.events[1:]
	return ev
}

func newStubScreen(t *testing.T, colors int) (*stubScreen, *stubTty) {
	t.Helper()
	sim := tcell.NewSimulationScreen("UTF-8")
	if err := sim.Init(); err != nil {
		t.Fatalf("SimulationScreen.Init: %v", err)
	}
	sim.SetSize(10, 4)

	tty := &stubTty{}
	stub := &stubScreen{
		SimulationScreen: sim,
		colors:           colors,
		tty:              tty,
		hasTty:           true,
	}
	t.Cleanup(stub.Fini)
	return stub, tty
}

func saveAndSetEastAsianWidth(t *testing.T, val bool) {
	t.Helper()
	origCond := runewidth.DefaultCondition.EastAsianWidth
	origPkg := runewidth.EastAsianWidth
	runewidth.DefaultCondition.EastAsianWidth = val
	runewidth.EastAsianWidth = val
	t.Cleanup(func() {
		runewidth.DefaultCondition.EastAsianWidth = origCond
		runewidth.EastAsianWidth = origPkg
	})
}

func TestTUIScreenLifecycleAndBackgroundSync(t *testing.T) {
	const wantOSC11 = "\x1b]11;rgb:0d/0e/12\x1b\\"
	const wantOSC111 = "\x1b]111\x1b\\"

	t.Run("truecolor_full_lifecycle", func(t *testing.T) {
		stub, tty := newStubScreen(t, 1<<24)
		ts := &tuiScreen{Screen: stub}

		if err := ts.Init(); err != nil {
			t.Fatalf("Init: %v", err)
		}
		if !stub.focusEnabled || !ts.bgSynced.Load() {
			t.Fatalf("after Init: focusEnabled=%v bgSynced=%v, want true, true", stub.focusEnabled, ts.bgSynced.Load())
		}
		if got := tty.buf.String(); got != wantOSC11 {
			t.Errorf("after Init tty = %q, want %q", got, wantOSC11)
		}

		// Suspend 必须在底层关闭 tty 之前发 OSC 111。
		tty.buf.Reset()
		if err := ts.Suspend(); err != nil {
			t.Fatalf("Suspend: %v", err)
		}
		if tty.writeAfterClose || ts.bgSynced.Load() {
			t.Errorf("after Suspend: writeAfterClose=%v bgSynced=%v, want false, false", tty.writeAfterClose, ts.bgSynced.Load())
		}
		if got := tty.buf.String(); got != wantOSC111 {
			t.Errorf("after Suspend tty = %q, want %q", got, wantOSC111)
		}

		// Resume 后重新同步 OSC 11。
		tty.buf.Reset()
		if err := ts.Resume(); err != nil {
			t.Fatalf("Resume: %v", err)
		}
		if !ts.bgSynced.Load() || tty.buf.String() != wantOSC11 {
			t.Errorf("after Resume: bgSynced=%v tty=%q, want true, %q", ts.bgSynced.Load(), tty.buf.String(), wantOSC11)
		}

		// Fini 必须在关闭 tty 前发 OSC 111；重复调用 Fini 幂等且不向已关闭 tty 写入。
		tty.buf.Reset()
		ts.Fini()
		ts.Fini()
		if tty.writeAfterClose || ts.bgSynced.Load() {
			t.Errorf("after Fini: writeAfterClose=%v bgSynced=%v, want false, false", tty.writeAfterClose, ts.bgSynced.Load())
		}
		if got := tty.buf.String(); got != wantOSC111 {
			t.Errorf("after Fini tty = %q, want %q", got, wantOSC111)
		}
	})

	t.Run("errors_and_fallbacks", func(t *testing.T) {
		initErr := errors.New("init failed")
		stubErr, ttyErr := newStubScreen(t, 1<<24)
		stubErr.initErr = initErr
		tsErr := &tuiScreen{Screen: stubErr}
		if err := tsErr.Init(); !errors.Is(err, initErr) || stubErr.focusEnabled || ttyErr.buf.Len() != 0 {
			t.Errorf("Init error state: err=%v focus=%v tty=%q", err, stubErr.focusEnabled, ttyErr.buf.String())
		}

		resumeErr := errors.New("resume failed")
		stubRes, ttyRes := newStubScreen(t, 1<<24)
		tsRes := &tuiScreen{Screen: stubRes}
		_ = tsRes.Init()
		_ = tsRes.Suspend()
		ttyRes.buf.Reset()
		stubRes.resumeErr = resumeErr
		if err := tsRes.Resume(); !errors.Is(err, resumeErr) || tsRes.bgSynced.Load() || ttyRes.buf.Len() != 0 {
			t.Errorf("Resume error state: err=%v bgSynced=%v tty=%q", err, tsRes.bgSynced.Load(), ttyRes.buf.String())
		}

		// 256 色终端、无 tty、写错误均跳过 OSC 11 同步且 Fini 不发 OSC 111。
		cases := []struct {
			name   string
			colors int
			hasTty bool
			wErr   error
		}{
			{"256_colors", 256, true, nil},
			{"no_tty", 1 << 24, false, nil},
			{"write_err", 1 << 24, true, errors.New("broken pipe")},
		}
		for _, tc := range cases {
			stub, tty := newStubScreen(t, tc.colors)
			stub.hasTty = tc.hasTty
			tty.writeErr = tc.wErr
			ts := &tuiScreen{Screen: stub}
			if err := ts.Init(); err != nil {
				t.Fatalf("%s Init: %v", tc.name, err)
			}
			ts.Fini()
			if ts.bgSynced.Load() || tty.buf.Len() != 0 {
				t.Errorf("%s unexpectedly wrote OSC: bgSynced=%v tty=%q", tc.name, ts.bgSynced.Load(), tty.buf.String())
			}
		}
	})
}

func TestTUIScreenSetContentCanvasRewrite(t *testing.T) {
	stub, _ := newStubScreen(t, 1<<24)
	ts := &tuiScreen{Screen: stub}

	canvasStyle := tcell.StyleDefault.Foreground(colorText.cell).Background(colorCanvas.cell).Bold(true)
	panelStyle := tcell.StyleDefault.Foreground(colorAccent.cell).Background(colorPanel.cell)

	// 尚未同步背景色时，colorCanvas 原样写入。
	ts.SetContent(0, 0, 'A', nil, canvasStyle)
	if got := cellBG(stub, 0, 0); got != colorCanvas.cell {
		t.Fatalf("pre-Init canvas bg = %v, want colorCanvas", got)
	}

	// Init 同步背景后，colorCanvas 背景改为 tcell.ColorDefault（保留前景和粗体），colorPanel 不受影响。
	if err := ts.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	ts.SetContent(1, 0, 'B', nil, canvasStyle)
	ts.SetContent(2, 0, 'C', nil, panelStyle)

	_, styleB := cellAt(stub, 1, 0)
	fgB, bgB, attrB := styleB.Decompose()
	if fgB != colorText.cell || bgB != tcell.ColorDefault || attrB&tcell.AttrBold == 0 {
		t.Errorf("synced canvas cell = (fg=%v, bg=%v, attr=%v), want (text, Default, Bold)", fgB, bgB, attrB)
	}
	if bgC := cellBG(stub, 2, 0); bgC != colorPanel.cell {
		t.Errorf("non-canvas cell bg = %v, want colorPanel", bgC)
	}
	// 经 tuiScreen 读回时还原为写入的样式。
	if _, got := cellAt(ts, 1, 0); got != canvasStyle {
		t.Errorf("synced canvas cell read back = %v, want %v", got, canvasStyle)
	}

	// Suspend 恢复背景色后停止改写。
	_ = ts.Suspend()
	ts.SetContent(3, 0, 'D', nil, canvasStyle)
	if bgD := cellBG(stub, 3, 0); bgD != colorCanvas.cell {
		t.Errorf("post-Suspend canvas bg = %v, want colorCanvas", bgD)
	}
}

func TestTUIScreenPollEventFocusForwarding(t *testing.T) {
	stub, _ := newStubScreen(t, 1<<24)
	evFocusIn := tcell.NewEventFocus(true)
	evKey := tcell.NewEventKey(tcell.KeyRune, 'j', tcell.ModNone)
	evFocusOut := tcell.NewEventFocus(false)
	stub.events = []tcell.Event{evFocusIn, evKey, evFocusOut}

	var focusCalls []bool
	ts := &tuiScreen{
		Screen:  stub,
		onFocus: func(focused bool) { focusCalls = append(focusCalls, focused) },
	}

	if got := ts.PollEvent(); got != evFocusIn {
		t.Errorf("PollEvent 1 = %T, want evFocusIn", got)
	}
	if got := ts.PollEvent(); got != evKey {
		t.Errorf("PollEvent 2 = %T, want evKey", got)
	}
	if got := ts.PollEvent(); got != evFocusOut {
		t.Errorf("PollEvent 3 = %T, want evFocusOut", got)
	}
	if !slices.Equal(focusCalls, []bool{true, false}) {
		t.Errorf("onFocus calls = %v, want [true false]", focusCalls)
	}

	// onFocus 为 nil 时收到焦点事件也应安全透传。
	stub.events = []tcell.Event{tcell.NewEventFocus(true)}
	tsNoCb := &tuiScreen{Screen: stub}
	if got := tsNoCb.PollEvent(); got == nil {
		t.Error("PollEvent with nil onFocus returned nil")
	}
}

type countingScreen struct {
	tcell.SimulationScreen
	shows    atomic.Int32
	finiOnce sync.Once
}

func (s *countingScreen) Show() {
	s.shows.Add(1)
	s.SimulationScreen.Show()
}

func (s *countingScreen) Fini() {
	s.finiOnce.Do(s.SimulationScreen.Fini)
}

func TestTUIScreenThrottleAndCatchupFrame(t *testing.T) {
	sim := tcell.NewSimulationScreen("UTF-8")
	cs := &countingScreen{SimulationScreen: sim}
	app := tview.NewApplication()

	var mu sync.Mutex
	var reqs []bool
	var frameCount int

	ts := &tuiScreen{
		Screen: cs,
		app:    app,
		onRequest: func(_ time.Time, skipped bool) {
			mu.Lock()
			reqs = append(reqs, skipped)
			mu.Unlock()
		},
		onFrame: func(start, drawn, flushed time.Time) {
			mu.Lock()
			frameCount++
			mu.Unlock()
			if drawn.Before(start) || flushed.Before(drawn) {
				t.Errorf("non-monotonic frame times: start=%v drawn=%v flushed=%v", start, drawn, flushed)
			}
		},
	}

	app.SetScreen(ts).
		SetBeforeDrawFunc(ts.beforeDraw).
		SetRoot(tview.NewBox(), false)

	runDone := make(chan error, 1)
	go func() {
		runDone <- app.Run()
	}()
	app.QueueUpdate(func() {})
	t.Cleanup(func() {
		app.Stop()
		select {
		case err := <-runDone:
			if err != nil {
				t.Errorf("app.Run exited with error: %v", err)
			}
		case <-time.After(2 * time.Second):
			t.Error("timeout waiting for app.Run to stop")
		}
	})

	// 等越过首次绘制的帧间隔后，重置观测基线，确保后续连发两帧落在同一个 drawInterval 内。
	time.Sleep(drawInterval + 5*time.Millisecond)
	var showsBefore, framesBefore int
	var reqsStart int
	app.QueueUpdateDraw(func() {})
	app.QueueUpdate(func() {
		showsBefore = int(cs.shows.Load())
		mu.Lock()
		framesBefore = frameCount
		reqsStart = len(reqs)
		mu.Unlock()

		// 在同一帧窗口内连续排队两次重绘，必须被节流跳过且只安排一次补画。
		go app.QueueUpdateDraw(func() {})
		go app.QueueUpdateDraw(func() {})
	})

	// 等待真实由 time.AfterFunc -> QueueUpdateDraw 触发的补画自动完成（不手工调 beforeDraw/Show）。
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		var pending bool
		app.QueueUpdate(func() { pending = ts.pending })
		mu.Lock()
		gotFrames := frameCount
		gotReqs := append([]bool(nil), reqs[reqsStart:]...)
		mu.Unlock()
		if !pending && gotFrames >= framesBefore+1 && len(gotReqs) >= 2 && !gotReqs[len(gotReqs)-1] {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	mu.Lock()
	gotReqs := append([]bool(nil), reqs[reqsStart:]...)
	gotFrames := frameCount
	mu.Unlock()
	if gotFrames != framesBefore+1 {
		t.Fatalf("catch-up onFrame count = %d, want %d", gotFrames, framesBefore+1)
	}
	if int(cs.shows.Load()) != showsBefore+1 {
		t.Fatalf("catch-up screen Show count = %d, want %d", cs.shows.Load(), showsBefore+1)
	}
	if len(gotReqs) < 2 || !gotReqs[0] || gotReqs[len(gotReqs)-1] {
		t.Errorf("throttled+catchup onRequest sequence = %v, want at least [true, ..., false]", gotReqs)
	}

	// onFrame 为 nil 时下一帧仍能正常刷新底层 Show。
	time.Sleep(drawInterval + 5*time.Millisecond)
	app.QueueUpdateDraw(func() {
		ts.onFrame = nil
	})
	app.QueueUpdate(func() {})
	if got := int(cs.shows.Load()); got != showsBefore+2 {
		t.Errorf("Show count with nil onFrame = %d, want %d", got, showsBefore+2)
	}
	mu.Lock()
	finalFrames := frameCount
	mu.Unlock()
	if finalFrames != framesBefore+1 {
		t.Errorf("onFrame called after cleared: got %d, want %d", finalFrames, framesBefore+1)
	}
}

func TestTUIScreenImageFlushAndReset(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "ghostty")
	t.Setenv("TMUX", "")
	t.Setenv("STY", "")
	saveAndSetEastAsianWidth(t, true)

	stub, tty := newStubScreen(t, 1<<24)
	store := newImageStore()
	ts := &tuiScreen{Screen: stub, images: store}

	if err := ts.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	if !store.Enabled() {
		t.Fatal("expected image store enabled under ghostty truecolor")
	}
	// Init 必须把 EastAsianWidth 置为 false，防止 U+10EEEE 被当成宽字符导致占位符跳列。
	if runewidth.DefaultCondition.EastAsianWidth || runewidth.EastAsianWidth {
		t.Errorf("EastAsianWidth not disabled by Init: cond=%v pkg=%v", runewidth.DefaultCondition.EastAsianWidth, runewidth.EastAsianWidth)
	}
	if w := runewidth.RuneWidth(imagePlaceholder); w != 1 {
		t.Errorf("RuneWidth(U+10EEEE) after Init = %d, want 1", w)
	}

	// 入队图片后，断言 KGP 序列是在 Screen.Show() 执行【之前】写入 tty 的。
	store.putPrepared(preparedImage{key: "k", png: []byte{1, 2, 3, 4}, width: 2, height: 2})
	if _, ok := store.EnsurePlacement("k", 2, 2); !ok {
		t.Fatal("EnsurePlacement failed")
	}
	tty.buf.Reset()
	var seenBeforeShow string
	stub.onShow = func() {
		seenBeforeShow = tty.buf.String()
	}
	ts.Show()
	stub.onShow = nil
	if stub.showCount != 1 {
		t.Fatalf("showCount = %d, want 1", stub.showCount)
	}
	if !strings.HasPrefix(seenBeforeShow, "\x1b_Ga=t,f=100,t=d,i=1,q=2,m=0;") || !strings.Contains(seenBeforeShow, "\x1b_Ga=p,U=1,i=1,p=1,c=2,r=2,q=2\x1b\\") {
		t.Fatalf("tty contents before Screen.Show() = %q, want upload+placement", seenBeforeShow)
	}

	// skipped == true 时 Show() 不得提前刷出 pending KGP 序列。
	if _, ok := store.EnsurePlacement("k", 4, 4); !ok {
		t.Fatal("resized EnsurePlacement failed")
	}
	tty.buf.Reset()
	ts.skipped = true
	ts.Show()
	if tty.buf.Len() != 0 {
		t.Errorf("skipped Show() flushed tty = %q, want empty", tty.buf.String())
	}

	// Suspend 发送 d=A + OSC 111；Resume 后重新 EnsurePlacement 从 prepared 缓存重传。
	tty.buf.Reset()
	if err := ts.Suspend(); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if got := tty.buf.String(); got != "\x1b_Ga=d,d=A,q=2\x1b\\\x1b]111\x1b\\" {
		t.Errorf("Suspend tty = %q, want delete-all + OSC 111", got)
	}
	if err := ts.Resume(); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if _, ok := store.EnsurePlacement("k", 3, 3); !ok {
		t.Fatal("EnsurePlacement after Resume failed (prepared cache lost?)")
	}
	tty.buf.Reset()
	ts.Show()
	if got := tty.buf.String(); !strings.Contains(got, "a=t,f=100,t=d,") {
		t.Errorf("after Resume Show did not re-upload PNG: %q", got)
	}

	// Fini 发送 d=A + OSC 111；重复调用 Fini 幂等且不再向已关闭 tty 写入。
	tty.buf.Reset()
	ts.Fini()
	if got := tty.buf.String(); got != "\x1b_Ga=d,d=A,q=2\x1b\\\x1b]111\x1b\\" {
		t.Errorf("first Fini tty = %q, want delete-all + OSC 111", got)
	}
	tty.buf.Reset()
	ts.Fini()
	if tty.writeAfterClose || tty.buf.Len() != 0 {
		t.Errorf("second Fini writeAfterClose=%v tty=%q, want false and empty", tty.writeAfterClose, tty.buf.String())
	}
}

func TestTUIScreenSetImagesAfterInit(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "ghostty")
	t.Setenv("TMUX", "")
	t.Setenv("STY", "")
	saveAndSetEastAsianWidth(t, true)

	stub, tty := newStubScreen(t, 1<<24)
	app := tview.NewApplication()
	ts := &tuiScreen{Screen: stub, app: app}
	state := core.State{}
	session := core.NewSession(false)
	tu := New(&state, &session)
	tu.app = app

	// 真实生产启动顺序：SetScreen（同步调用 Init）-> setupUI -> setupImages -> openHistory。
	app.SetScreen(ts)
	tu.root = tu.setupUI().(*tview.Pages)
	tu.setupTasks()
	t.Cleanup(tu.tasks.close)
	tu.setupImages(ts)

	if tu.images == nil || !tu.images.Enabled() {
		t.Fatal("expected tu.images enabled after real SetScreen -> setupUI -> setupImages sequence")
	}
	if tu.fileDiff.image.store != tu.images || tu.changeDiff.image.store != tu.images {
		t.Fatal("fileDiff and changeDiff must share tu.images")
	}
	node := tview.NewTreeNode("pic.png").SetReference(core.FileChange{Path: "pic.png"})
	tu.openHistory(node)
	t.Cleanup(tu.closeHistory)
	if tu.historyView == nil || tu.historyView.diff.image.store != tu.images {
		t.Fatal("historyView.diff must share tu.images")
	}

	tu.images.putPrepared(preparedImage{key: "late", png: []byte{1, 2, 3, 4}, width: 2, height: 2})
	if _, ok := tu.images.EnsurePlacement("late", 2, 2); !ok {
		t.Fatal("EnsurePlacement failed")
	}
	tty.buf.Reset()
	var seenBeforeShow string
	stub.onShow = func() { seenBeforeShow = tty.buf.String() }
	ts.Show()
	stub.onShow = nil
	if !strings.HasPrefix(seenBeforeShow, "\x1b_Ga=t,f=100,t=d,") {
		t.Errorf("Show did not flush KGP sequence before Screen.Show() after real setup: %q", seenBeforeShow)
	}
	tty.buf.Reset()
	if err := ts.Suspend(); err != nil {
		t.Fatalf("Suspend: %v", err)
	}
	if got := tty.buf.String(); got != "\x1b_Ga=d,d=A,q=2\x1b\\\x1b]111\x1b\\" {
		t.Errorf("Suspend tty = %q, want delete-all + OSC 111", got)
	}
}
