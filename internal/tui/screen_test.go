package tui

import (
	"bytes"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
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

func TestTUIScreenThrottleAndCatchupFrame(t *testing.T) {
	app := startTestApp(t)
	stub, _ := newStubScreen(t, 1<<24)

	type reqLog struct {
		skipped bool
	}
	var reqs []reqLog
	var frameCount int

	ts := &tuiScreen{
		Screen: stub,
		app:    app,
		onRequest: func(_ time.Time, skipped bool) {
			reqs = append(reqs, reqLog{skipped: skipped})
		},
		onFrame: func(start, drawn, flushed time.Time) {
			frameCount++
			if drawn.Before(start) || flushed.Before(drawn) {
				t.Errorf("non-monotonic frame times: start=%v drawn=%v flushed=%v", start, drawn, flushed)
			}
		},
	}

	// 1. 首帧允许绘制，Show 触发底层渲染并记录帧耗时。
	var skip1, skip2, skip3 bool
	var pendingAfterThrottles bool
	app.QueueUpdate(func() {
		skip1 = ts.beforeDraw(stub)
		ts.Show()
		// 在一帧间隔内连发两次绘制请求：均应跳过且仅安排一次补画。
		skip2 = ts.beforeDraw(stub)
		ts.Show()
		skip3 = ts.beforeDraw(stub)
		pendingAfterThrottles = ts.pending
		ts.Show()
	})

	if skip1 || !skip2 || !skip3 {
		t.Fatalf("beforeDraw skip flags = (%v, %v, %v), want (false, true, true)", skip1, skip2, skip3)
	}
	if !pendingAfterThrottles {
		t.Error("expected pending=true after throttled beforeDraw")
	}
	if stub.showCount != 1 || frameCount != 1 {
		t.Errorf("counts after 1 drawn + 1 skipped = (show=%d, onFrame=%d), want (1, 1)", stub.showCount, frameCount)
	}
	if len(reqs) != 3 || reqs[0].skipped || !reqs[1].skipped || !reqs[2].skipped {
		t.Errorf("onRequest sequence = %+v, want [false, true, true]", reqs)
	}

	// 2. 等待补画定时器执行清掉 pending，并越过 drawInterval 后，下一帧恢复正常绘制。
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		var pending bool
		app.QueueUpdate(func() {
			pending = ts.pending
		})
		if !pending {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(drawInterval)

	var skip4 bool
	app.QueueUpdate(func() {
		skip4 = ts.beforeDraw(stub)
		ts.onFrame = nil
		ts.Show()
	})
	if skip4 || stub.showCount != 2 {
		t.Errorf("catch-up frame = (skip=%v, showCount=%d), want (false, 2)", skip4, stub.showCount)
	}
}
