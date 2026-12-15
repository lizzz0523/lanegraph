package tui

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// appendDistinctLog 等待时间戳推进后再追加调试日志，确保相邻两条日志时间严格递增。
func appendDistinctLog(log *core.DebugLog, message string) {
	if entries := log.Entries(); len(entries) > 0 {
		prev := entries[len(entries)-1].Time
		for !time.Now().After(prev) {
			time.Sleep(time.Millisecond)
		}
	}
	log.Append(message)
}

// testPalette 把 paletteState 和 paletteView 按 controller 的方式接起来，方便控件层测试。
type testPalette struct {
	state *paletteState
	view  *paletteView
}

func newTestPalette(items []paletteItem, selectedStyle tcell.Style, run func(func())) *testPalette {
	p := &testPalette{state: newTestPaletteState(items)}
	p.view = newPaletteView(
		selectedStyle,
		func(query string) {
			p.state.setQuery(query)
			p.refresh()
		},
		func(delta int) {
			p.state.move(delta)
			p.view.SetCurrent(p.state.current())
		},
		func(direction int) {
			p.state.move(direction * p.view.pageItems())
			p.view.SetCurrent(p.state.current())
		},
		func() {
			p.state.setCurrent(0)
			p.view.SetCurrent(p.state.current())
		},
		func() {
			p.state.setCurrent(p.state.count() - 1)
			p.view.SetCurrent(p.state.current())
		},
		func(index int) {
			p.state.setCurrent(index)
		},
		func() {
			action, execute := p.state.activate()
			switch action {
			case paletteActivatePush:
				p.view.SetInput("")
				p.refresh()
			case paletteActivateRun:
				if run != nil {
					run(execute)
				} else if execute != nil {
					execute()
				}
			}
		},
	)
	p.refresh()
	return p
}

func (p *testPalette) refresh() {
	p.view.SetEntries(p.state.entries())
	p.view.SetCurrent(p.state.current())
}

func (p *testPalette) pop() bool {
	if !p.state.pop() {
		return false
	}
	p.view.SetInput(p.state.query())
	p.refresh()
	return true
}

func TestRebaseFormActionsAndKeys(t *testing.T) {
	screen := newTestScreen(t, 120, 34)
	var focus focusTracker

	selectedStyle := tcell.StyleDefault.Background(colorSelection.cell)
	lines := []string{"abc111 feat: one", "abc222 fix: two", "abc333 docs: three", "abc444 chore: four"}
	actions := []core.RebaseAction{core.RebasePick, core.RebaseSquash, core.RebaseFixup, core.RebaseDrop}

	var cycles []int
	var moves []int
	canceled := 0
	confirmed := 0
	form := newRebaseForm(
		"Interactive Rebase onto main",
		lines,
		actions,
		selectedStyle,
		func(delta int) { moves = append(moves, delta) },
		func(delta int) { cycles = append(cycles, delta) },
		func() { canceled++ },
		func() { confirmed++ },
	)

	form.view.SetRect(0, 0, 120, 34)
	form.view.Draw(screen)

	// 验证动作列按左对齐和语义色渲染，且列表当前选中项处于第 0 行。
	_, ly, lw, _ := form.list.GetInnerRect()
	lx, _, _, _ := form.list.GetInnerRect()
	row0 := screenRow(screen, lx, ly, lw)
	if !strings.Contains(row0, "pick") || !strings.Contains(row0, "abc111") {
		t.Errorf("rebase row 0 = %q, want pick + abc111", row0)
	}
	wantColors := []tcell.Color{colorSuccess.cell, colorSecondary.cell, colorAccent.cell, colorDanger.cell}
	for i, want := range wantColors {
		if fg := cellFG(screen, lx+1, ly+i); fg != want {
			t.Errorf("action %s fg = %v, want %v", actions[i], fg, want)
		}
	}

	// 验证动作切换、移动提交以及 j/k 列表导航透传。
	focus.set(form.list)
	sendKey(form.list, tcell.KeyLeft, 0, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRight, 0, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebasePrev, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseNext, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseMoveUp, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseMoveDown, tcell.ModNone, focus.set)
	if len(cycles) != 4 || cycles[0] != -1 || cycles[1] != 1 || cycles[2] != -1 || cycles[3] != 1 {
		t.Errorf("cycle callbacks = %v, want [-1 1 -1 1]", cycles)
	}
	if len(moves) != 2 || moves[0] != -1 || moves[1] != 1 {
		t.Errorf("move callbacks = %v, want [-1 1]", moves)
	}
	sendKey(form.list, tcell.KeyRune, keymap.listDown, tcell.ModNone, focus.set)
	if form.list.CurrentItem() != 1 {
		t.Errorf("listDown inside rebaseForm = %d, want 1", form.list.CurrentItem())
	}

	// 更新提交顺序后列表重绘应体现新动作与顺序，错误提示应对 tview 颜色标记转义。
	form.SetCommits([]string{"abc222 fix: two", "abc111 feat: one"}, []core.RebaseAction{core.RebaseFixup, core.RebasePick})
	screen.Clear()
	form.view.Draw(screen)
	updatedRow0 := screenRow(screen, lx, ly, lw)
	updatedRow1 := screenRow(screen, lx, ly+1, lw)
	if !strings.Contains(updatedRow0, "fixup") || !strings.Contains(updatedRow0, "abc222") {
		t.Errorf("updated rebase row 0 = %q, want fixup + abc222", updatedRow0)
	}
	if !strings.Contains(updatedRow1, "pick") || !strings.Contains(updatedRow1, "abc111") {
		t.Errorf("updated rebase row 1 = %q, want pick + abc111", updatedRow1)
	}
	if fg := cellFG(screen, lx+1, ly); fg != colorAccent.cell {
		t.Errorf("updated row 0 action fg = %v, want colorAccent", fg)
	}
	if fg := cellFG(screen, lx+1, ly+1); fg != colorSuccess.cell {
		t.Errorf("updated row 1 action fg = %v, want colorSuccess", fg)
	}

	form.SetErrorHint("cannot drop [red] commits")
	if got := form.hint.GetText(true); !strings.Contains(got, "cannot drop [red] commits") {
		t.Errorf("error hint = %q, want escaped message", got)
	}
	form.ResetHint()
	if got := form.hint.GetText(true); !strings.Contains(got, "stashed and restored") {
		t.Errorf("reset hint = %q, want default message", got)
	}
	sendKey(form.cancelButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	sendKey(form.rebaseButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if canceled != 1 || confirmed != 1 {
		t.Errorf("button callbacks = (cancel=%d, confirm=%d), want (1, 1)", canceled, confirmed)
	}
}

func TestRewordFormInitialStateAndHints(t *testing.T) {
	screen := newTestScreen(t, 120, 52)
	var focus focusTracker

	var bodyLines []string
	for i := 1; i <= 16; i++ {
		bodyLines = append(bodyLines, "line "+strconv.Itoa(i))
	}
	commit := core.Commit{
		Hash:    "1234567890abcdef",
		Subject: "feat: support [red] escape",
		Body:    "\r\n" + strings.Join(bodyLines, "\r\n") + "\r\n",
	}
	canceled := 0
	confirmed := 0
	form := newRewordForm(
		commit,
		tcell.StyleDefault.Background(colorSelection.cell),
		func() { canceled++ },
		func() { confirmed++ },
	)

	if form.subject.GetText() != commit.Subject {
		t.Errorf("subject = %q, want %q", form.subject.GetText(), commit.Subject)
	}
	if gotDesc := form.description.GetText(); !strings.HasPrefix(gotDesc, "line 1\r\n") && !strings.HasPrefix(gotDesc, "line 1\n") || !strings.HasSuffix(gotDesc, "line 16") {
		t.Errorf("description = %q, want trimmed body from line 1 to line 16", gotDesc)
	}

	form.view.SetRect(0, 0, 120, 52)
	form.view.Draw(screen)

	// 顶部说明区正确转义 subject 中的 [red]，避免被当成颜色标签吃掉。
	var headerText strings.Builder
	for y := 15; y < 20; y++ {
		headerText.WriteString(screenRow(screen, 42, y, 36))
	}
	if !strings.Contains(headerText.String(), "feat: support [red] escape") {
		t.Errorf("rendered header = %q, want escaped subject", headerText.String())
	}

	// 多行 description 初始光标和视口必须停在顶部第 1 行，而非滚到底部最后一行。
	dx, dy, dw, dh := form.description.GetInnerRect()
	if dh <= 1 {
		t.Fatalf("expected multi-row description viewport, got height=%d", dh)
	}
	if row0 := strings.TrimSpace(screenRow(screen, dx, dy, dw)); row0 != "line 1" {
		t.Errorf("description top visible row = %q, want 'line 1' (should start scrolled at top)", row0)
	}

	// 错误提示转义颜色标记、恢复默认提示及按钮回调。
	form.SetErrorHint("subject [red] empty")
	if got := form.hint.GetText(true); !strings.Contains(got, "subject [red] empty") {
		t.Errorf("error hint = %q", got)
	}
	form.ResetHint()
	if got := form.hint.GetText(true); !strings.Contains(got, "stashed and restored") {
		t.Errorf("reset hint = %q", got)
	}

	sendKey(form.cancelButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	sendKey(form.rewordButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if canceled != 1 || confirmed != 1 {
		t.Errorf("button callbacks = (cancel=%d, confirm=%d), want (1, 1)", canceled, confirmed)
	}
}

func TestHistoryViewCommitsDiffAndShortcuts(t *testing.T) {
	screen := newTestScreen(t, 120, 30)
	var focus focusTracker

	var selectedCount, activatedCount, resizeCount, wsCount, sbsCount, fullCount int
	var ctxDeltas []int

	hv := newHistoryView(
		"dir/[red].go",
		tcell.StyleDefault.Background(colorSelection.cell),
		func() string { return "Unified" },
		func() { selectedCount++ },
		func() { activatedCount++ },
		func() { resizeCount++ },
		func() { wsCount++ },
		func() { sbsCount++ },
		func(d int) { ctxDeltas = append(ctxDeltas, d) },
		func() { fullCount++ },
	)

	// 空历史应显示 History (0) 与 (no history)。
	hv.SetCommits(nil)
	if hv.listPanel.GetTitle() != "History (0)" {
		t.Errorf("empty title = %q, want History (0)", hv.listPanel.GetTitle())
	}
	if !strings.Contains(hv.diff.GetText(true), "(no history)") {
		t.Errorf("empty diff text = %q, want (no history)", hv.diff.GetText(true))
	}

	// 加载历史记录应填充列表并选中第 0 条；禁用 hover 且转义主题中的颜色标记 [red]。
	hv.SetCommits([]core.Commit{
		{Hash: "aaa", Author: "Alice", Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Subject: "fix: [red]"},
		{Hash: "bbb", Author: "Bob", Date: time.Date(2026, 1, 1, 3, 4, 5, 0, time.UTC), Subject: "init"},
	})
	if hv.listPanel.GetTitle() != "History (2)" || hv.list.CurrentItem() != 0 || selectedCount != 1 {
		t.Errorf("SetCommits: title=%q current=%d selected=%d", hv.listPanel.GetTitle(), hv.list.CurrentItem(), selectedCount)
	}
	hv.view.SetRect(0, 0, 120, 30)
	hv.view.Draw(screen)
	lx, ly, lw, _ := hv.list.GetInnerRect()
	if row1 := screenRow(screen, lx, ly+1, lw); !strings.Contains(row1, "fix: [red]") {
		t.Errorf("history list row 1 = %q, want escaped 'fix: [red]'", row1)
	}
	sendMouse(hv.list, tview.MouseMove, lx+1, ly+2, tcell.ButtonNone, tcell.ModNone, focus.set)
	if hv.list.hover != -1 {
		t.Errorf("history list hover should be disabled, got %d", hv.list.hover)
	}
	sendKey(hv.list, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if activatedCount != 1 {
		t.Errorf("activatedCount = %d, want 1", activatedCount)
	}

	// 错误展示与 SetDiff / SetText 更新标题并回到顶部。
	hv.SetError("git failed")
	if hv.listPanel.GetTitle() != "History" || !strings.Contains(hv.diff.GetText(true), "failed to load history: git failed") {
		t.Errorf("SetError state: title=%q text=%q", hv.listPanel.GetTitle(), hv.diff.GetText(true))
	}

	doc := buildRenderedDiff(sampleMultiHunkRaw, 60)
	hv.view.SetRect(0, 0, 120, 30)
	hv.SetDiff("a/b.go", doc)
	hv.diff.ScrollTo(3, 0)
	hv.SetDiff("a/c.go", doc)
	hv.view.Draw(screen)
	if row, _ := hv.diff.GetScrollOffset(); row != 0 {
		t.Errorf("SetDiff did not scroll to beginning: row=%d", row)
	}
	if !strings.Contains(hv.diffPanel.GetTitle(), "a/c.go") {
		t.Errorf("diffPanel title = %q, want a/c.go", hv.diffPanel.GetTitle())
	}

	// DrawFunc 只在宽度变化时触发 onResize（上面 SetCommits 后首次 Draw 已触发一次）。
	resizeBefore := resizeCount
	hv.view.Draw(screen)
	if resizeCount != resizeBefore {
		t.Errorf("resizeCount on same width = %d, want %d", resizeCount, resizeBefore)
	}
	hv.view.SetRect(0, 0, 100, 30)
	hv.view.Draw(screen)
	if resizeCount != resizeBefore+1 {
		t.Errorf("resizeCount after width change = %d, want %d", resizeCount, resizeBefore+1)
	}

	// diff 快捷键路由：选项开关与改动块跳转。
	for _, key := range []rune{
		keymap.diffWhitespace,
		keymap.diffSideBySide,
		keymap.diffContextDown,
		keymap.diffContextUp,
		keymap.diffFullContext,
	} {
		sendKey(hv.diff, tcell.KeyRune, key, tcell.ModNone, focus.set)
	}
	if wsCount != 1 || sbsCount != 1 || fullCount != 1 || len(ctxDeltas) != 2 || ctxDeltas[0] != -1 || ctxDeltas[1] != 1 {
		t.Errorf("diff shortcut counts: ws=%d sbs=%d full=%d ctx=%v", wsCount, sbsCount, fullCount, ctxDeltas)
	}
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangeNext, tcell.ModNone, focus.set)
	firstJump, _ := hv.diff.selectionRange()
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangeNext, tcell.ModNone, focus.set)
	secondJump, _ := hv.diff.selectionRange()
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangePrev, tcell.ModNone, focus.set)
	backJump, _ := hv.diff.selectionRange()
	if firstJump < 0 || secondJump <= firstJump || backJump != firstJump {
		t.Errorf("change jumps = (%d -> %d -> %d), expected forward then back", firstJump, secondJump, backJump)
	}

	hv.SetText("a/d.go", "binary file")
	if !strings.Contains(hv.diffPanel.GetTitle(), "a/d.go") || hv.diff.GetText(true) != "binary file" {
		t.Errorf("SetText state: title=%q text=%q", hv.diffPanel.GetTitle(), hv.diff.GetText(true))
	}
}

func TestConsoleLogAndView(t *testing.T) {
	screen := newTestScreen(t, 80, 24)

	// nil DebugLog 也能安全渲染空提示。
	nilLog := newConsoleLog(nil)
	nilLog.SetRect(0, 0, 30, 4)
	nilLog.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 30)); got != "(no messages)" {
		t.Errorf("nil log row 0 = %q, want (no messages)", got)
	}

	log := &core.DebugLog{}
	cv := newConsoleView(log, nil)

	// 追加超过视口高度的日志：首次绘制应格式化为 HH:MM:SS message 并自动滚到底部。
	cv.view.SetRect(0, 0, 80, 24)
	for i := 0; i < 20; i++ {
		appendDistinctLog(log, "event line")
	}
	cv.view.Draw(screen)
	rowBefore, _ := cv.text.GetScrollOffset()
	if rowBefore <= 0 {
		t.Fatalf("expected consoleLog to scroll to end, got row=%d", rowBefore)
	}

	// 用户手动向上翻阅日志后，若没有新日志，重绘必须保留用户当前滚动位置。
	cv.text.ScrollTo(0, 0)
	cv.view.Draw(screen)
	if row, _ := cv.text.GetScrollOffset(); row != 0 {
		t.Errorf("redraw without new entries snapped scroll from 0 to %d", row)
	}

	// 有新日志追加时，应重建文本并重新滚到底部。
	appendDistinctLog(log, "latest message")
	cv.view.Draw(screen)
	if row, _ := cv.text.GetScrollOffset(); row <= 0 {
		t.Errorf("redraw after new entry did not scroll to end, row=%d", row)
	}
	_, ty, tw, th := cv.text.GetInnerRect()
	tx, _, _, _ := cv.text.GetInnerRect()
	lastVisible := strings.TrimSpace(screenRow(screen, tx, ty+th-1, tw))
	if !strings.Contains(lastVisible, "latest message") {
		t.Errorf("bottom line = %q, want latest message", lastVisible)
	}
}

func TestRepaintChartRender(t *testing.T) {
	screen := newTestScreen(t, 64, 6)

	// stats 为 nil 时提示不可用。
	emptyChart := newRepaintChart(nil)
	emptyChart.SetRect(0, 0, 40, 4)
	emptyChart.Draw(screen)
	if got := strings.TrimSpace(screenRow(screen, 0, 0, 40)); got != "repaint stats unavailable" {
		t.Errorf("nil stats row = %q, want repaint stats unavailable", got)
	}

	// 构造含正常帧、卡顿帧（Peak > 2*drawInterval）和被节流跳过请求的真实统计窗口。
	now := time.Now()
	tNormal := now.Add(-15 * time.Second)
	tStalled := now.Add(-5 * time.Second)

	stats := &core.RepaintStats{}
	stats.Request(tNormal, false)
	stats.Frame(tNormal, tNormal.Add(2*time.Millisecond), tNormal.Add(3*time.Millisecond))

	for i := 0; i < 20; i++ {
		stats.Request(tStalled, i > 0)
	}
	stats.Frame(tStalled, tStalled.Add(3*drawInterval), tStalled.Add(4*drawInterval))

	// 宽屏绘制：标题行展示汇总指标与右侧 max 刻度，柱区分别出现正常帧与卡顿/节流颜色。
	screen.Clear()
	chart := newRepaintChart(stats)
	chart.SetBackgroundColor(colorPanel.cell)
	chart.SetRect(0, 0, 60, 5)
	chart.Draw(screen)

	header := screenRow(screen, 0, 0, 60)
	if !strings.Contains(header, "req ") || !strings.Contains(header, "draw ") || !strings.Contains(header, "max ") {
		t.Errorf("chart header missing summary metrics or max scale: %q", header)
	}
	_, afterPeak, hasPeak := strings.Cut(header, "peak ")
	peakStr, _, hasMS := strings.Cut(afterPeak, "ms")
	peakVal, err := strconv.ParseFloat(peakStr, 64)
	if !hasPeak || !hasMS || err != nil || peakVal < float64(2*drawInterval/time.Millisecond) {
		t.Errorf("chart header peak = %q (parsed=%v, err=%v), want >= %.1fms", header, peakVal, err, float64(2*drawInterval/time.Millisecond))
	}

	accentCol, dangerCol := -1, -1
	dangerMinY, skippedMinY := 5, 5
	for row := 1; row < 5; row++ {
		for col := 0; col < 60; col++ {
			r, style := cellAt(screen, col, row)
			if r == ' ' || r == 0 {
				continue
			}
			if !strings.ContainsRune("▁▂▃▄▅▆▇█", r) {
				t.Errorf("unexpected non-block glyph %q at (%d,%d)", r, col, row)
			}
			fg, bg, _ := style.Decompose()
			if fg == colorAccent.cell && accentCol < 0 {
				accentCol = col
			}
			if fg == colorDanger.cell {
				if dangerCol < 0 {
					dangerCol = col
				}
				dangerMinY = min(dangerMinY, row)
			}
			if fg == colorMuted.cell || bg == colorSelection.cell {
				skippedMinY = min(skippedMinY, row)
			}
		}
	}
	if accentCol < 0 || dangerCol < 0 || accentCol >= dangerCol {
		t.Errorf("column ordering invalid: accentCol=%d dangerCol=%d (want 0 <= accentCol < dangerCol)", accentCol, dangerCol)
	}
	if skippedMinY > dangerMinY {
		t.Errorf("skipped request bar should extend at or above danger frame bar: skippedMinY=%d dangerMinY=%d", skippedMinY, dangerMinY)
	}

	// 窄屏与单行高度边界：窄屏省略 max 刻度，height=1 仅画标题不 panic。
	screen.Clear()
	chart.SetRect(0, 0, 18, 1)
	chart.Draw(screen)
	if narrowHeader := screenRow(screen, 0, 0, 18); strings.Contains(narrowHeader, "max ") {
		t.Errorf("narrow header should omit max scale, got %q", narrowHeader)
	}
}

func TestCommandPaletteFilterNavigationAndEmptyState(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	activated := -1
	items := []paletteItem{
		{label: "Push current branch", shortcut: "shift + p", execute: func() { activated = 0 }},
		{label: "Stash local changes", shortcut: "shift + s", available: func() bool { return false }, execute: func() { activated = 1 }},
		{label: "Pull current branch", shortcut: "p", execute: func() { activated = 2 }},
	}
	palette := newTestPalette(items, tcell.StyleDefault, func(execute func()) {
		if execute != nil {
			execute()
		}
	})
	view := palette.view

	view.Draw(screen)
	_, _, _, fullHeight := view.GetRect()
	lx, ly, lw, _ := view.list.GetInnerRect()
	row := screenRow(screen, lx, ly, lw)
	if !strings.Contains(row, "Push current branch") || !strings.Contains(row, "shift + p") {
		t.Errorf("first command row = %q, want description and shortcut", row)
	}

	// 输入过滤忽略大小写，结果保留原命令顺序并重置选中项。
	view.input.SetText("current", false)
	if len(palette.state.top().filtered) != 2 || view.list.CurrentItem() != 0 {
		t.Fatalf("filtered = %v, current = %d, want two commands at first item", palette.state.top().filtered, view.list.CurrentItem())
	}
	if palette.state.top().items[palette.state.top().filtered[0]].label != "Push current branch" ||
		palette.state.top().items[palette.state.top().filtered[1]].label != "Pull current branch" {
		t.Errorf("filter current = %v", palette.state.top().filtered)
	}
	view.Draw(screen)
	if _, _, _, filteredHeight := view.GetRect(); filteredHeight >= fullHeight {
		t.Errorf("filtered height = %d, want less than unfiltered height %d", filteredHeight, fullHeight)
	}

	// 输入框聚焦时上下键移动列表，Enter 执行选中的可用命令。
	focus := &focusTracker{}
	focus.set(view.input)
	sendKey(view.input, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	if view.list.CurrentItem() != 1 {
		t.Errorf("current after Down = %d, want 1", view.list.CurrentItem())
	}
	sendKey(view.input, tcell.KeyUp, 0, tcell.ModNone, focus.set)
	if view.list.CurrentItem() != 0 {
		t.Errorf("current after Up = %d, want 0", view.list.CurrentItem())
	}
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if activated != 0 {
		t.Errorf("activated = %d, want 0", activated)
	}

	// 不可用命令即使被选中，Enter 也不执行。
	view.input.SetText("stash", false)
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if activated != 0 {
		t.Errorf("disabled command activated index %d, want unchanged 0", activated)
	}

	// 没有匹配命令时展示 No Result 占位。
	view.input.SetText("no-such-command", false)
	if len(palette.state.top().filtered) != 0 {
		t.Fatalf("filtered = %v, want empty", palette.state.top().filtered)
	}
	screen.Clear()
	view.Draw(screen)
	if _, _, _, emptyHeight := view.GetRect(); emptyHeight > fullHeight {
		t.Errorf("empty result height = %d, want <= %d", emptyHeight, fullHeight)
	}
	width, height := screen.Size()
	found := false
	for y := 0; y < height; y++ {
		if strings.Contains(screenRow(screen, 0, y, width), "No Result") {
			found = true
			break
		}
	}
	if !found {
		t.Error("empty result did not display No Result")
	}
}

func TestCommandPaletteScrollsLongList(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	items := make([]paletteItem, 30)
	for i := range items {
		items[i] = paletteItem{
			label:    fmt.Sprintf("Command %02d", i),
			shortcut: "x",
		}
	}
	palette := newTestPalette(items, tcell.StyleDefault, nil)
	view := palette.view
	view.Draw(screen)

	// 超出屏幕一半时高度被限制，列表仍可滚动到最后一项。
	if _, _, _, height := view.GetRect(); height > 40/2 {
		t.Fatalf("palette height = %d, want <= half screen", height)
	}
	view.list.SetCurrentItem(len(items) - 1)
	screen.Clear()
	view.Draw(screen)
	lx, ly, lw, lh := view.list.GetInnerRect()
	found := false
	for row := 0; row < lh; row++ {
		if strings.Contains(screenRow(screen, lx, ly+row, lw), "Command 29") {
			found = true
			break
		}
	}
	if !found {
		t.Error("last command is not visible after scrolling")
	}
}

func TestCommandPaletteTargetSelection(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	activated := ""
	items := []paletteItem{
		{label: "Show help", shortcut: "?", execute: func() { activated = "help" }},
		{
			label:    "Delete branch or tag",
			shortcut: "d",
			children: func() []paletteItem {
				return []paletteItem{
					{label: "Branch: main", execute: func() { activated = "main" }},
					{label: "Tag: v1.0", execute: func() { activated = "v1.0" }},
				}
			},
		},
	}
	palette := newTestPalette(items, tcell.StyleDefault, func(execute func()) {
		if execute != nil {
			execute()
		}
	})
	view := palette.view
	focus := &focusTracker{}
	focus.set(view.input)
	view.input.SetText("delete", false)
	view.Draw(screen)

	lx, ly, lw, _ := view.list.GetInnerRect()
	row := screenRow(screen, lx, ly, lw)
	if !strings.Contains(row, "Delete branch or tag") || !strings.Contains(row, "d ›") {
		t.Errorf("target command row = %q, want description and 'd ›'", row)
	}
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if palette.state.depth() != 2 || activated != "" {
		t.Fatalf("stack depth = %d, activated = %q, want target level without activation", palette.state.depth(), activated)
	}
	if len(palette.state.top().filtered) != 2 {
		t.Fatalf("target filtered = %v, want two targets", palette.state.top().filtered)
	}
	screen.Clear()
	view.Draw(screen)
	lx, ly, lw, _ = view.list.GetInnerRect()
	if got := screenRow(screen, lx, ly, lw); !strings.Contains(got, "Branch: main") {
		t.Errorf("first target row = %q, want Branch: main", got)
	}
	if got := screenRow(screen, lx, ly+1, lw); !strings.Contains(got, "Tag: v1.0") {
		t.Errorf("second target row = %q, want Tag: v1.0", got)
	}

	// 二级搜索过滤目标，Enter 把选中的目标交给对应命令执行。
	view.input.SetText("v1", false)
	if len(palette.state.top().filtered) != 1 || palette.state.top().items[palette.state.top().filtered[0]].label != "Tag: v1.0" {
		t.Fatalf("filtered targets = %v, want Tag: v1.0", palette.state.top().filtered)
	}
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if activated != "v1.0" {
		t.Errorf("activated = %q, want v1.0", activated)
	}

	// 返回上一级恢复原来的搜索文本、过滤结果和选中项。
	if !palette.pop() {
		t.Fatal("pop from target level returned false")
	}
	if palette.state.depth() != 1 {
		t.Errorf("stack depth after pop = %d, want 1", palette.state.depth())
	}
	if got := view.input.GetText(); got != "delete" {
		t.Errorf("input after pop = %q, want delete", got)
	}
	if _, _, _, col := view.input.GetCursor(); col != len("delete") {
		t.Errorf("input cursor column after pop = %d, want %d", col, len("delete"))
	}
	if len(palette.state.top().filtered) != 1 || palette.state.top().items[palette.state.top().filtered[0]].label != "Delete branch or tag" {
		t.Errorf("filtered commands after pop = %v", palette.state.top().filtered)
	}
	// 清空过滤后选中第二项进入下级，返回时恢复选中项。
	view.input.SetText("", false)
	view.list.SetCurrentItem(1)
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if palette.state.depth() != 2 {
		t.Fatalf("stack depth = %d, want 2", palette.state.depth())
	}
	if !palette.pop() || view.list.CurrentItem() != 1 {
		t.Errorf("current after pop = %d, want 1", view.list.CurrentItem())
	}
	if palette.pop() {
		t.Error("pop from first level returned true")
	}
}
