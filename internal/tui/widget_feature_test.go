package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
)

// appendDistinctLog 确保新追加的调试日志拥有与最后一条不同的时间戳，避免同纳秒下被视为无变化。
func appendDistinctLog(log *core.DebugLog, message string) {
	var prev time.Time
	if entries := log.Entries(); len(entries) > 0 {
		prev = entries[len(entries)-1].Time
	}
	for {
		log.Append(message)
		entries := log.Entries()
		if !entries[len(entries)-1].Time.Equal(prev) {
			return
		}
		time.Sleep(time.Millisecond)
	}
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

	// 更新提交顺序与错误提示、恢复提示、焦点顺序及按钮回调。
	form.SetCommits([]string{"abc222 fix: two", "abc111 feat: one"}, []core.RebaseAction{core.RebaseFixup, core.RebasePick})
	form.SetErrorHint("cannot drop [all] commits")
	if got := form.hint.GetText(true); !strings.Contains(got, "cannot drop [all] commits") {
		t.Errorf("error hint = %q, want escaped message", got)
	}
	form.ResetHint()
	if got := form.hint.GetText(true); !strings.Contains(got, "stashed and restored") {
		t.Errorf("reset hint = %q, want default message", got)
	}
	focusables := form.focusables()
	if len(focusables) != 3 || focusables[0] != form.list || focusables[1] != form.cancelButton || focusables[2] != form.rebaseButton {
		t.Errorf("unexpected focusables order: %+v", focusables)
	}
	sendKey(form.cancelButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	sendKey(form.rebaseButton, tcell.KeyEnter, 0, tcell.ModNone, focus.set)
	if canceled != 1 || confirmed != 1 {
		t.Errorf("button callbacks = (cancel=%d, confirm=%d), want (1, 1)", canceled, confirmed)
	}
}

func TestRewordFormInitialStateAndHints(t *testing.T) {
	screen := newTestScreen(t, 120, 45)
	var focus focusTracker

	commit := core.Commit{
		Hash:    "1234567890abcdef",
		Subject: "feat: support [tag] escape",
		Body:    "\r\nline one\r\nline two\r\n",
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
	if form.description.GetText() != "line one\nline two" && form.description.GetText() != "line one\r\nline two" {
		t.Errorf("description = %q, want trimmed body", form.description.GetText())
	}

	form.view.SetRect(0, 0, 120, 45)
	form.view.Draw(screen)

	// 检查错误提示、恢复提示、Tab 顺序与按钮响应。
	form.SetErrorHint("subject cannot be empty")
	if got := form.hint.GetText(true); !strings.Contains(got, "subject cannot be empty") {
		t.Errorf("error hint = %q", got)
	}
	form.ResetHint()
	if got := form.hint.GetText(true); !strings.Contains(got, "stashed and restored") {
		t.Errorf("reset hint = %q", got)
	}

	focusables := form.focusables()
	if len(focusables) != 4 || focusables[0] != form.subject || focusables[1] != form.description ||
		focusables[2] != form.cancelButton || focusables[3] != form.rewordButton {
		t.Errorf("unexpected reword focusables: %+v", focusables)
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
		"dir/[file].go",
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

	// 初始列表应关闭 hover 且 item 间距为 1，focusables 包含列表和 diff。
	if hv.list.hoverEnabled || hv.list.gap != 1 {
		t.Errorf("list config = (hover=%v, gap=%d), want (false, 1)", hv.list.hoverEnabled, hv.list.gap)
	}
	if f := hv.focusables(); len(f) != 2 || f[0] != hv.list || f[1] != hv.diff {
		t.Errorf("focusables = %+v, want [list, diff]", f)
	}

	// 空历史应显示 History (0) 与 (no history)。
	hv.SetCommits(nil)
	if hv.listPanel.GetTitle() != "History (0)" {
		t.Errorf("empty title = %q, want History (0)", hv.listPanel.GetTitle())
	}
	if !strings.Contains(hv.diff.GetText(true), "(no history)") {
		t.Errorf("empty diff text = %q, want (no history)", hv.diff.GetText(true))
	}

	// 加载历史记录应填充列表并选中第 0 条。
	hv.SetCommits([]core.Commit{
		{Hash: "aaa", Author: "Alice", Date: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Subject: "fix: [panic]"},
		{Hash: "bbb", Author: "Bob", Date: time.Date(2026, 1, 1, 3, 4, 5, 0, time.UTC), Subject: "init"},
	})
	if hv.listPanel.GetTitle() != "History (2)" || hv.list.CurrentItem() != 0 || selectedCount != 1 {
		t.Errorf("SetCommits: title=%q current=%d selected=%d", hv.listPanel.GetTitle(), hv.list.CurrentItem(), selectedCount)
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

	// DrawFunc 只在宽度变化时触发 onResize。
	if resizeCount != 1 {
		t.Fatalf("resizeCount after first Draw = %d, want 1", resizeCount)
	}
	hv.view.Draw(screen)
	if resizeCount != 1 {
		t.Errorf("resizeCount on same width = %d, want 1", resizeCount)
	}
	hv.view.SetRect(0, 0, 100, 30)
	hv.view.Draw(screen)
	if resizeCount != 2 {
		t.Errorf("resizeCount after width change = %d, want 2", resizeCount)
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
	if f := cv.focusables(); len(f) != 1 || f[0] != cv.text {
		t.Errorf("consoleView focusables = %+v, want [cv.text]", f)
	}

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
	if !strings.Contains(header, "req ") || !strings.Contains(header, "draw ") || !strings.Contains(header, "peak ") {
		t.Errorf("chart header missing summary metrics: %q", header)
	}
	if !strings.Contains(header, "max ") {
		t.Errorf("wide chart header missing max scale: %q", header)
	}

	var sawAccent, sawDanger, sawSkipped bool
	for row := 1; row < 5; row++ {
		for col := 0; col < 60; col++ {
			r, style := cellAt(screen, col, row)
			if r == ' ' || r == 0 {
				continue
			}
			fg, bg, _ := style.Decompose()
			if fg == colorAccent.cell {
				sawAccent = true
			}
			if fg == colorDanger.cell {
				sawDanger = true
			}
			if fg == colorMuted.cell || bg == colorSelection.cell {
				sawSkipped = true
			}
		}
	}
	if !sawAccent || !sawDanger || !sawSkipped {
		t.Errorf("chart cell styles missing: accent=%v danger=%v skipped=%v", sawAccent, sawDanger, sawSkipped)
	}

	// 窄屏与单行高度边界：窄屏省略 max 刻度，height=1 仅画标题不 panic。
	screen.Clear()
	chart.SetRect(0, 0, 18, 1)
	chart.Draw(screen)
	if narrowHeader := screenRow(screen, 0, 0, 18); strings.Contains(narrowHeader, "max ") {
		t.Errorf("narrow header should omit max scale, got %q", narrowHeader)
	}
}
