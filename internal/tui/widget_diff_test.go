package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/lizzz0523/lanegraph/internal/core"
	"github.com/lizzz0523/lanegraph/internal/diff"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const sampleMultiHunkRaw = "diff --git a/app.go b/app.go\n" +
	"--- a/app.go\n" +
	"+++ b/app.go\n" +
	"@@ -1,3 +1,4 @@\n" +
	" package main\n" +
	"-var old = 1\n" +
	"+var next = 2\n" +
	"+var extra = 3\n" +
	" func f() {}\n" +
	"@@ -20,2 +21,3 @@\n" +
	" func g() {\n" +
	"+	return\n" +
	" }\n"

// buildRenderedDiff 使用与生产一致的渲染管线生成可直接传入 diffView.SetDiff 的文档。
func buildRenderedDiff(raw string, width int) core.Diff {
	doc := diff.RenderDiff(raw, diff.Options{Width: width})
	doc.Text = renderANSIDiff(doc.Text)
	return doc
}

// diffRowPos 返回逻辑行 line 在屏幕上的坐标；假定调用前已排版且 line 在当前视口内。
func diffRowPos(v *diffView, line int) (int, int) {
	ix, iy, _, _ := v.GetInnerRect()
	top, _ := v.GetScrollOffset()
	return ix + 1, iy + line - max(top, 0)
}

func TestDiffViewDrawCacheAndDrawFunc(t *testing.T) {
	screen := newTestScreen(t, 50, 14)
	var focus focusTracker

	doc := buildRenderedDiff(sampleMultiHunkRaw, 50)
	dv := newDiffView()
	dv.SetBackgroundColor(colorPanel.cell)
	dv.SetDiff(doc)
	dv.SetRect(0, 0, 50, 14)

	drawFuncCalls := 0
	dv.SetDrawFunc(func(_ tcell.Screen, _, _, _, _ int) (int, int, int, int) {
		drawFuncCalls++
		return dv.GetInnerRect()
	})

	// 第 1 帧：未命中缓存，Draw 和内部 TextView.Draw 各调用一次 DrawFunc。
	dv.Draw(screen)
	if drawFuncCalls != 2 {
		t.Fatalf("first DrawFunc calls = %d, want 2", drawFuncCalls)
	}
	contextLine := doc.Blocks[0].ContentStart
	cx, cy := diffRowPos(dv, contextLine)
	if bg := cellBG(screen, cx, cy); bg != colorPanel.cell {
		t.Fatalf("initial context line bg = %v, want colorPanel", bg)
	}

	// 第 2 帧：滚动和背景未变，命中缓存跳过 TextView.Draw（仅增加 1 次 DrawFunc），且从缓存回放文本。
	screen.Clear()
	dv.Draw(screen)
	if drawFuncCalls != 3 {
		t.Errorf("cached DrawFunc calls = %d, want 3 (1 more on cache hit)", drawFuncCalls)
	}
	contentLine := doc.Blocks[0].ContentStart + 1
	x, y := diffRowPos(dv, contentLine)
	if row := screenRow(screen, 0, y, 50); !strings.Contains(row, "var old") {
		t.Errorf("cached content row = %q, want 'var old'", row)
	}

	// 仅悬停变化时：复用底层缓存并在之上叠加 colorSelection 背景。
	sendMouse(dv, tview.MouseMove, x, y, tcell.ButtonNone, tcell.ModNone, focus.set)
	dv.Draw(screen)
	if bg := cellBG(screen, 48, y); bg != colorSelection.cell {
		t.Errorf("hovered line trailing bg = %v, want colorSelection", bg)
	}

	// 面板聚焦切换导致背景色变化时：cache key 变更，非悬停行应刷出新背景色。
	dv.SetBackgroundColor(colorPanelFocus.cell)
	dv.Draw(screen)
	if bg := cellBG(screen, cx, cy); bg != colorPanelFocus.cell {
		t.Errorf("bg after focus color switch = %v, want colorPanelFocus", bg)
	}
}

func TestDiffViewDragAndReverseSelection(t *testing.T) {
	screen := newTestScreen(t, 50, 14)
	var focus focusTracker

	doc := buildRenderedDiff(sampleMultiHunkRaw, 50)
	dv := newDiffView()
	dv.SetDiff(doc)
	dv.SetRect(0, 0, 50, 20)
	dv.Draw(screen)

	b0 := doc.Blocks[0]
	// b0 内容行：0=上下文("package main"), 1=删除("-var old = 1"), 2=新增("+var next = 2"), 3=新增("+var extra = 3"), 4=上下文("func f() {}")
	startX, startY := diffRowPos(dv, b0.ContentStart+1)
	endX, endY := diffRowPos(dv, b0.ContentStart+3)

	// 按下内容行开始拖拽并请求捕获鼠标，移出区域后仍应持续捕获并把行号钳制到边界。
	consumed, capture := sendMouse(dv, tview.MouseLeftDown, startX, startY, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !consumed || capture != dv || !dv.HasFocus() {
		t.Fatalf("MouseLeftDown = (%v, %v, focused=%v), want (true, dv, true)", consumed, capture, dv.HasFocus())
	}

	consumed, capture = sendMouse(dv, tview.MouseMove, endX, endY, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !consumed || capture != dv {
		t.Errorf("drag MouseMove = (%v, %v), want (true, dv)", consumed, capture)
	}
	// 模拟指针拖出底部边界：dragLineAt 钳制到末行；松开左键结束拖拽。
	sendMouse(dv, tview.MouseMove, endX, 100, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if gotStart, gotEnd := dv.selectionRange(); gotStart != b0.ContentStart+1 || gotEnd != len(doc.Rows)-1 {
		t.Errorf("clamped drag range = (%d, %d), want (%d, %d)", gotStart, gotEnd, b0.ContentStart+1, len(doc.Rows)-1)
	}
	sendMouse(dv, tview.MouseLeftUp, endX, endY, tcell.ButtonNone, tcell.ModNone, focus.set)
	if dv.dragging {
		t.Error("dragging should be false after MouseLeftUp")
	}

	// 反向拖拽（从下往上）：SelectedText 与 SelectedLines 应按规范化范围返回，且跳过上下文行。
	revStartX, revStartY := diffRowPos(dv, b0.ContentStart+4) // 上下文行
	revEndX, revEndY := diffRowPos(dv, b0.ContentStart+1)     // 删除行
	sendMouse(dv, tview.MouseLeftDown, revStartX, revStartY, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	sendMouse(dv, tview.MouseMove, revEndX, revEndY, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	// 若系统漏掉抬起事件而仅靠移动时按键位已松开，应能自行收尾拖拽。
	sendMouse(dv, tview.MouseMove, revEndX, revEndY, tcell.ButtonNone, tcell.ModNone, focus.set)
	if dv.dragging {
		t.Error("dragging should stop when ButtonPrimary is no longer pressed")
	}

	lines := dv.SelectedLines()
	if len(lines) != 3 {
		t.Fatalf("SelectedLines count = %d, want 3 changed lines (1 old + 2 new)", len(lines))
	}
	if !lines[0].Old || lines[0].Text != "var old = 1" {
		t.Errorf("first selected line = %+v, want old 'var old = 1'", lines[0])
	}
	if gotText := dv.SelectedText(); !strings.Contains(gotText, "var next = 2") || !strings.Contains(gotText, "var old = 1") {
		t.Errorf("SelectedText missing expected lines:\n%s", gotText)
	}

	// 点击内容行之外（如越界空白区）应清空选区。
	sendMouse(dv, tview.MouseLeftDown, 5, 19, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if dv.SelectedText() != "" || dv.SelectedLines() != nil {
		t.Errorf("clicking outside content rows should clear selection, got %q", dv.SelectedText())
	}
}

func TestDiffViewHunkHeaderToggleAndHighlight(t *testing.T) {
	screen := newTestScreen(t, 50, 16)
	var focus focusTracker

	doc := buildRenderedDiff(sampleMultiHunkRaw, 50)
	dv := newDiffView()
	dv.SetBackgroundColor(colorPanel.cell)
	dv.SetDiff(doc)
	dv.SetRect(0, 0, 50, 16)
	dv.Draw(screen)

	b0 := doc.Blocks[0]
	b1 := doc.Blocks[1]
	hx, hy := diffRowPos(dv, b0.HeaderStart)

	// 悬停在 hunk 标题块上不应产生悬停高亮。
	sendMouse(dv, tview.MouseMove, hx, hy, tcell.ButtonNone, tcell.ModNone, focus.set)
	if dv.hover != -1 {
		t.Errorf("hover on hunk header = %d, want -1", dv.hover)
	}

	// 点击 hunk 标题块整块选中该 hunk 的全部内容行，再点击一次取消选中。
	sendMouse(dv, tview.MouseLeftDown, hx, hy, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if s, e := dv.selectionRange(); s != b0.ContentStart || e != b0.ContentEnd-1 {
		t.Errorf("toggleHunk select = (%d, %d), want (%d, %d)", s, e, b0.ContentStart, b0.ContentEnd-1)
	}
	sendMouse(dv, tview.MouseLeftDown, hx, hy, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if s, e := dv.selectionRange(); s != -1 || e != -1 {
		t.Errorf("toggleHunk second click = (%d, %d), want (-1, -1)", s, e)
	}

	// 跨两个 hunk 拖拽选区时：两个 hunk 的内容行高亮，中间第二个 hunk 的标题块不得被高亮。
	sx, sy := diffRowPos(dv, b0.ContentStart+1)
	ex, ey := diffRowPos(dv, b1.ContentStart+1)
	sendMouse(dv, tview.MouseLeftDown, sx, sy, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	sendMouse(dv, tview.MouseMove, ex, ey, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	sendMouse(dv, tview.MouseLeftUp, ex, ey, tcell.ButtonNone, tcell.ModNone, focus.set)
	dv.Draw(screen)

	if bg := cellBG(screen, sx, sy); bg != colorSelection.cell {
		t.Errorf("selected hunk0 content bg = %v, want colorSelection", bg)
	}
	if bg := cellBG(screen, ex, ey); bg != colorSelection.cell {
		t.Errorf("selected hunk1 content bg = %v, want colorSelection", bg)
	}
	h1x, h1y := diffRowPos(dv, b1.HeaderStart)
	if bg := cellBG(screen, h1x, h1y); bg == colorSelection.cell {
		t.Errorf("middle hunk header should not be highlighted with colorSelection")
	}
}

func TestDiffViewRefreshPreservesInteraction(t *testing.T) {
	screen := newTestScreen(t, 50, 10)
	var focus focusTracker

	doc := buildRenderedDiff(sampleMultiHunkRaw, 50)
	dv := newDiffView()
	dv.SetReference("app.go")
	if dv.GetReference() != "app.go" {
		t.Fatalf("GetReference = %v, want app.go", dv.GetReference())
	}

	dv.SetDiff(doc)
	dv.SetRect(0, 0, 50, 8)
	dv.Draw(screen)

	dv.ScrollTo(2, 0)
	dv.Draw(screen)
	targetLine := doc.Blocks[0].ContentStart + 2
	x, y := diffRowPos(dv, targetLine)
	sendMouse(dv, tview.MouseLeftDown, x, y, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	sendMouse(dv, tview.MouseLeftUp, x, y, tcell.ButtonNone, tcell.ModNone, focus.set)

	// 模拟 notify 定时刷新返回相同 diff 文本：滚动位置、hover 与选区均应保留。
	dv.SetDiff(buildRenderedDiff(sampleMultiHunkRaw, 50))
	if row, _ := dv.GetScrollOffset(); row != 2 {
		t.Errorf("scroll offset after identical SetDiff = %d, want 2", row)
	}
	if s, e := dv.selectionRange(); s != targetLine || e != targetLine {
		t.Errorf("selection after identical SetDiff = (%d, %d), want (%d, %d)", s, e, targetLine, targetLine)
	}
	if dv.hover != targetLine {
		t.Errorf("hover after identical SetDiff = %d, want %d", dv.hover, targetLine)
	}

	// 禁用悬停或滚轮滚动应清除 hover；文本真正改变或 SetText 时清空交互状态。
	dv.SetHoverEnabled(false)
	if dv.hover != -1 {
		t.Errorf("hover after SetHoverEnabled(false) = %d, want -1", dv.hover)
	}
	dv.SetHoverEnabled(true)
	sendMouse(dv, tview.MouseMove, x, y, tcell.ButtonNone, tcell.ModNone, focus.set)
	sendMouse(dv, tview.MouseScrollDown, x, y, tcell.ButtonNone, tcell.ModNone, focus.set)
	if dv.hover != -1 {
		t.Errorf("hover after wheel scroll = %d, want -1", dv.hover)
	}

	dv.SetText("loading…")
	if len(dv.hunkAt) != 0 || dv.SelectedText() != "" {
		t.Errorf("SetText should clear hunkAt and selection, got len(hunkAt)=%d sel=%q", len(dv.hunkAt), dv.SelectedText())
	}
}

func TestDiffViewJumpChange(t *testing.T) {
	screen := newTestScreen(t, 36, 16)
	var focus focusTracker

	// 构造含 3 处改动块的 diff，其中第 2 处含超长行触发折行（WrapOf != -1），验证续行不会拆成新改动块。
	raw := "diff --git a/long.go b/long.go\n" +
		"--- a/long.go\n" +
		"+++ b/long.go\n" +
		"@@ -1,4 +1,5 @@\n" +
		" ctx1\n" +
		"-old1\n" +
		"+new1\n" +
		" ctx2\n" +
		"+this_is_a_very_long_added_line_that_must_wrap_across_rows\n" +
		" ctx3\n" +
		"@@ -30,2 +30,3 @@\n" +
		" ctx4\n" +
		"+last_change\n" +
		" ctx5\n"

	doc := buildRenderedDiff(raw, 36)
	if !slices.ContainsFunc(doc.Rows, func(r diff.Row) bool { return r.WrapOf != -1 }) {
		t.Fatal("expected wrapped row (WrapOf != -1) in rendered diff fixture")
	}
	dv := newDiffView()
	dv.SetDiff(doc)
	dv.SetRect(0, 0, 36, 10)

	starts := dv.changeStartLines()
	if len(starts) != 3 {
		t.Fatalf("changeStartLines = %v (len %d), want 3 distinct change blocks", starts, len(starts))
	}

	// 首次 Draw 之前（offset == -1）向下跳转应从顶部起步定位到第 0 个改动块，设置单行选区并置零滚动（< hunkJumpPadding）。
	dv.jumpChange(1)
	if s, e := dv.selectionRange(); s != starts[0] || e != starts[0] {
		t.Errorf("first jump selection = (%d, %d), want (%d, %d)", s, e, starts[0], starts[0])
	}

	// 绘制后继续向下跳到第 2、第 3 个改动块，检查视口停在 targetLine - hunkJumpPadding。
	dv.Draw(screen)
	dv.jumpChange(1)
	if s, _ := dv.selectionRange(); s != starts[1] {
		t.Errorf("second jump selection = %d, want %d", s, starts[1])
	}
	dv.jumpChange(1)
	if s, _ := dv.selectionRange(); s != starts[2] {
		t.Errorf("third jump selection = %d, want %d", s, starts[2])
	}
	if row, _ := dv.GetScrollOffset(); row != max(starts[2]-hunkJumpPadding, 0) {
		t.Errorf("scroll offset after jump to last = %d, want %d", row, max(starts[2]-hunkJumpPadding, 0))
	}

	// 已在最后一个改动块时继续 jumpChange(1) 不应改动选区。
	dv.jumpChange(1)
	if s, _ := dv.selectionRange(); s != starts[2] {
		t.Errorf("jump past end changed selection to %d, want %d", s, starts[2])
	}

	// 悬停优先级高于选区：选区停在末块时把鼠标移到首块，向下跳应从首块落到第 2 块。
	dv.ScrollTo(0, 0)
	dv.Draw(screen)
	hx0, hy0 := diffRowPos(dv, starts[0])
	sendMouse(dv, tview.MouseMove, hx0, hy0, tcell.ButtonNone, tcell.ModNone, focus.set)
	dv.jumpChange(1)
	if s, _ := dv.selectionRange(); s != starts[1] {
		t.Errorf("jumpChange(1) with hover on block 0 (selection was on block 2) = %d, want %d", s, starts[1])
	}
	if dv.hover != -1 {
		t.Errorf("hover after jumpChange(1) = %d, want -1", dv.hover)
	}

	// 反向验证：选区在中间块时把鼠标移到末块，向上跳应从末块落回中间块而非首块。
	dv.ScrollTo(max(starts[2]-hunkJumpPadding, 0), 0)
	dv.Draw(screen)
	hx2, hy2 := diffRowPos(dv, starts[2])
	sendMouse(dv, tview.MouseMove, hx2, hy2, tcell.ButtonNone, tcell.ModNone, focus.set)
	dv.jumpChange(-1)
	if s, _ := dv.selectionRange(); s != starts[1] {
		t.Errorf("jumpChange(-1) with hover on block 2 (selection was on block 1) = %d, want %d", s, starts[1])
	}
	if dv.hover != -1 {
		t.Errorf("hover after jumpChange(-1) = %d, want -1", dv.hover)
	}
}
