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
	sendKey(form.list, tcell.KeyRune, keymap.rebasePrev.ch, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseNext.ch, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseMoveUp.ch, tcell.ModNone, focus.set)
	sendKey(form.list, tcell.KeyRune, keymap.rebaseMoveDown.ch, tcell.ModNone, focus.set)
	if len(cycles) != 4 || cycles[0] != -1 || cycles[1] != 1 || cycles[2] != -1 || cycles[3] != 1 {
		t.Errorf("cycle callbacks = %v, want [-1 1 -1 1]", cycles)
	}
	if len(moves) != 2 || moves[0] != -1 || moves[1] != 1 {
		t.Errorf("move callbacks = %v, want [-1 1]", moves)
	}
	sendKey(form.list, tcell.KeyRune, keymap.listDown.ch, tcell.ModNone, focus.set)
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
	for _, k := range []key{
		keymap.diffWhitespace,
		keymap.diffSideBySide,
		keymap.diffContextDown,
		keymap.diffContextUp,
		keymap.diffFullContext,
	} {
		sendKey(hv.diff, tcell.KeyRune, k.ch, tcell.ModNone, focus.set)
	}
	if wsCount != 1 || sbsCount != 1 || fullCount != 1 || len(ctxDeltas) != 2 || ctxDeltas[0] != -1 || ctxDeltas[1] != 1 {
		t.Errorf("diff shortcut counts: ws=%d sbs=%d full=%d ctx=%v", wsCount, sbsCount, fullCount, ctxDeltas)
	}
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangeNext.ch, tcell.ModNone, focus.set)
	firstJump, _ := hv.diff.selectionRange()
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangeNext.ch, tcell.ModNone, focus.set)
	secondJump, _ := hv.diff.selectionRange()
	sendKey(hv.diff, tcell.KeyRune, keymap.diffChangePrev.ch, tcell.ModNone, focus.set)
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

func TestPaletteViewRenderAndLayout(t *testing.T) {
	screen := newTestScreen(t, 120, 40)
	selectedStyle := tcell.StyleDefault.Background(colorSelection.cell)
	view := newPaletteView(
		selectedStyle,
		func(string) {},
		func(int) {},
		func(int) {},
		func() {},
		func() {},
		func(int) {},
		func() {},
	)

	styledLabel := func(label string) string {
		return colorSuccess.markup(tview.Escape(label))
	}
	entries := []paletteEntry{
		{
			item:    paletteItem{label: "Push current branch", shortcut: "shift + p"},
			enabled: true,
		},
		{
			item: paletteItem{
				label:    "Delete ref",
				shortcut: "d",
				children: func() []paletteItem { return nil },
			},
			enabled: true,
		},
		{
			item:    paletteItem{label: "Styled action", labelStyle: styledLabel},
			enabled: true,
		},
		{
			item:    paletteItem{label: "Disabled action", shortcut: "x", labelStyle: styledLabel},
			enabled: false,
		},
	}

	view.SetEntries(entries)
	view.SetCurrent(0)
	view.Draw(screen)

	if _, _, _, h := view.GetRect(); h != 3+2+len(entries) {
		t.Fatalf("4-entry palette height = %d, want %d", h, 3+2+len(entries))
	}

	lx, ly, lw, _ := view.list.GetInnerRect()
	row0 := screenRow(screen, lx, ly, lw)
	labelIdx := strings.Index(row0, "Push current branch")
	shortcutIdx := strings.Index(row0, "shift + p")
	if labelIdx < 0 || shortcutIdx < 0 {
		t.Fatalf("row 0 = %q, want label and shortcut", row0)
	}
	if fg := cellFG(screen, lx+labelIdx, ly); fg != colorText.cell {
		t.Errorf("enabled label fg = %v, want colorText %v", fg, colorText.cell)
	}
	if fg := cellFG(screen, lx+shortcutIdx, ly); fg != colorAccent.cell {
		t.Errorf("enabled shortcut fg = %v, want colorAccent %v", fg, colorAccent.cell)
	}

	row1 := screenRow(screen, lx, ly+1, lw)
	if !strings.Contains(row1, "Delete ref") || !strings.Contains(row1, "d ›") {
		t.Errorf("children row 1 = %q, want label and 'd ›'", row1)
	}

	row2 := screenRow(screen, lx, ly+2, lw)
	if idx := strings.Index(row2, "Styled action"); idx < 0 {
		t.Fatalf("row 2 = %q, want Styled action", row2)
	} else if fg := cellFG(screen, lx+idx, ly+2); fg != colorSuccess.cell {
		t.Errorf("custom labelStyle fg = %v, want colorSuccess %v", fg, colorSuccess.cell)
	}

	// 禁用条目忽略 labelStyle，标签与快捷键均退回 muted 色。
	row3 := screenRow(screen, lx, ly+3, lw)
	dLabelIdx := strings.Index(row3, "Disabled action")
	dShortcutIdx := strings.Index(row3, "x")
	if dLabelIdx < 0 || dShortcutIdx < 0 {
		t.Fatalf("row 3 = %q, want Disabled action and shortcut x", row3)
	}
	if fg := cellFG(screen, lx+dLabelIdx, ly+3); fg != colorMuted.cell {
		t.Errorf("disabled label fg = %v, want colorMuted %v", fg, colorMuted.cell)
	}
	if fg := cellFG(screen, lx+dShortcutIdx, ly+3); fg != colorMuted.cell {
		t.Errorf("disabled shortcut fg = %v, want colorMuted %v", fg, colorMuted.cell)
	}

	// 条目减少或为空时高度收缩，空列表在列表区域居中显示 No Result。
	view.SetEntries(entries[:2])
	screen.Clear()
	view.Draw(screen)
	if _, _, _, h := view.GetRect(); h != 3+2+2 {
		t.Errorf("2-entry palette height = %d, want 7", h)
	}

	view.SetEntries(nil)
	screen.Clear()
	view.Draw(screen)
	if _, _, _, h := view.GetRect(); h != 3+2+1 {
		t.Errorf("empty palette height = %d, want 6", h)
	}
	lx, ly, lw, _ = view.list.GetInnerRect()
	if got := screenRow(screen, lx, ly, lw); !strings.Contains(got, "No Result") {
		t.Errorf("empty list row = %q, want No Result", got)
	}

	// 长列表受半屏高度上限约束，SetCurrent(last) 后绘制会滚动展示末尾条目。
	longEntries := make([]paletteEntry, 30)
	for i := range longEntries {
		longEntries[i] = paletteEntry{
			item:    paletteItem{label: fmt.Sprintf("Command %02d", i), shortcut: "x"},
			enabled: true,
		}
	}
	view.SetEntries(longEntries)
	view.SetCurrent(len(longEntries) - 1)
	screen.Clear()
	view.Draw(screen)
	if _, _, _, h := view.GetRect(); h != 40/2 {
		t.Errorf("long palette height = %d, want half screen %d", h, 40/2)
	}
	lx, ly, lw, lh := view.list.GetInnerRect()
	foundLast := false
	for row := 0; row < lh; row++ {
		if strings.Contains(screenRow(screen, lx, ly+row, lw), "Command 29") {
			foundLast = true
			break
		}
	}
	if !foundLast {
		t.Error("last command not visible after SetCurrent(29)")
	}

	// 窄屏宽度小于 label+shortcut 时 gap 收拢为 1，不 panic。
	narrow := newTestScreen(t, 24, 12)
	view.SetEntries(entries[:2])
	view.Draw(narrow)
	if _, _, w, h := view.GetRect(); w != 24 || h != 6 {
		t.Errorf("narrow palette rect = (%d, %d), want (24, 6)", w, h)
	}
	nx, ny, nw, _ := view.list.GetInnerRect()
	if got := screenRow(narrow, nx, ny, nw); !strings.Contains(got, "Push current branch s") {
		t.Errorf("narrow row 0 = %q, want 1-space gap before shortcut", got)
	}
}

func TestPaletteViewInputLockAndCallbacks(t *testing.T) {
	var focus focusTracker
	var queries []string
	var moves []int
	var pages []int
	firsts, lasts, activates := 0, 0, 0
	var selects []int

	view := newPaletteView(
		tcell.StyleDefault,
		func(q string) { queries = append(queries, q) },
		func(d int) { moves = append(moves, d) },
		func(d int) { pages = append(pages, d) },
		func() { firsts++ },
		func() { lasts++ },
		func(i int) { selects = append(selects, i) },
		func() { activates++ },
	)

	view.SetEntries([]paletteEntry{
		{item: paletteItem{label: "One"}, enabled: true},
		{item: paletteItem{label: "Two"}, enabled: true},
		{item: paletteItem{label: "Three"}, enabled: true},
	})
	view.SetCurrent(0)

	// 用户输入触发 onQuery；SetInput 受 inputLock 保护不触发 onQuery 且光标停在末尾。
	view.input.SetText("abc", true)
	if len(queries) != 1 || queries[0] != "abc" {
		t.Fatalf("SetText queries = %v, want [abc]", queries)
	}
	view.SetInput("restored")
	if len(queries) != 1 {
		t.Errorf("SetInput leaked onQuery callbacks: %v", queries)
	}
	if got := view.input.GetText(); got != "restored" {
		t.Errorf("input text = %q, want restored", got)
	}
	if _, _, _, col := view.input.GetCursor(); col != len("restored") {
		t.Errorf("input cursor col = %d, want %d", col, len("restored"))
	}

	// 输入框按键全部正确转发到对应回调。
	focus.set(view.input)
	sendKey(view.input, tcell.KeyUp, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyPgUp, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyPgDn, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyHome, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyEnd, 0, tcell.ModNone, focus.set)
	sendKey(view.input, tcell.KeyEnter, 0, tcell.ModNone, focus.set)

	if fmt.Sprint(moves) != "[-1 1]" {
		t.Errorf("moves = %v, want [-1 1]", moves)
	}
	if fmt.Sprint(pages) != "[-1 1]" {
		t.Errorf("pages = %v, want [-1 1]", pages)
	}
	if firsts != 1 || lasts != 1 || activates != 1 {
		t.Errorf("counts = (first=%d, last=%d, activate=%d), want (1, 1, 1)", firsts, lasts, activates)
	}

	// 列表自身导航与激活同步触发 onSelect 和 onActivate。
	focus.set(view.list)
	sendKey(view.list, tcell.KeyDown, 0, tcell.ModNone, focus.set)
	sendKey(view.list, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if len(selects) == 0 || selects[len(selects)-1] != 1 {
		t.Errorf("list selects = %v, want trailing 1", selects)
	}
	if activates != 2 {
		t.Errorf("activates after list Enter = %d, want 2", activates)
	}
}
