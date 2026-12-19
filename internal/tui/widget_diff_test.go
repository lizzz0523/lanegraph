package tui

import (
	"bytes"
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
	return core.Diff{Document: doc}
}

// diffRowPos 返回逻辑行 line 在屏幕上的坐标；假定调用前已排版且 line 在当前视口内。
func diffRowPos(v *diffView, line int) (int, int) {
	ix, iy, _, _ := v.GetInnerRect()
	top, _ := v.GetScrollOffset()
	return ix + 1, iy + line - max(top, 0)
}

func readRowText(screen tcell.Screen, x, y, width int) string {
	var b strings.Builder
	for col := x; col < x+width; col++ {
		r, _, _, _ := screen.GetContent(col, y)
		b.WriteRune(r)
	}
	return strings.TrimRight(b.String(), " ")
}

func placeholderRectsByColor(screen tcell.Screen, x, y, width, height int) map[tcell.Color]struct {
	minX, minY, maxX, maxY, count int
} {
	rects := make(map[tcell.Color]struct {
		minX, minY, maxX, maxY, count int
	})
	for row := y; row < y+height; row++ {
		for col := x; col < x+width; col++ {
			r, _, st, _ := screen.GetContent(col, row)
			if r != imagePlaceholder {
				continue
			}
			fg, _, _ := st.Decompose()
			rect, ok := rects[fg]
			if !ok {
				rect = struct{ minX, minY, maxX, maxY, count int }{col, row, col, row, 1}
			} else {
				rect.minX = min(rect.minX, col)
				rect.minY = min(rect.minY, row)
				rect.maxX = max(rect.maxX, col)
				rect.maxY = max(rect.maxY, row)
				rect.count++
			}
			rects[fg] = rect
		}
	}
	return rects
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

func TestDiffViewImagePreviewLayoutsAndInteraction(t *testing.T) {
	saveAndSetEastAsianWidth(t, false)

	store := newImageStore()
	store.SetEnabled(true)
	store.putPrepared(preparedImage{key: "old", png: []byte{1, 2, 3}, width: 64, height: 64})
	store.putPrepared(preparedImage{key: "new", png: []byte{4, 5, 6}, width: 64, height: 64})

	oldSide := &core.ImageSide{Key: "old", Format: "png", Width: 64, Height: 64, Size: 100}
	newSide := &core.ImageSide{Key: "new", Format: "png", Width: 64, Height: 64, Size: 200}

	// 用真实带 Rows/Blocks 的文本 diff 建立有效选区，随后切到图片模式，验证守卫确实拦截了交互。
	textDoc := buildRenderedDiff(sampleMultiHunkRaw, 70)
	dv := newDiffView()
	dv.SetImageStore(store)
	dv.SetDiff(textDoc)
	dv.SetRect(0, 0, 70, 14)
	dv.jumpChange(1)
	if dv.SelectedText() == "" || len(dv.SelectedLines()) == 0 {
		t.Fatal("precondition: expected non-empty selection on text diff")
	}

	// 宽屏（>=60）：双图左右并排，验证完整标题、居中占位符矩形和两个不同的 RGB imageID。
	imgDiff := core.Diff{
		Document: textDoc.Document,
		Image:    &core.ImageDiff{Old: oldSide, New: newSide},
	}
	dv.SetDiff(imgDiff)
	// 人为恢复选区坐标，直接测试 diffView.showingImage() 守卫是否生效（否则删守卫也能过）。
	dv.anchor = textDoc.Blocks[0].ContentStart
	dv.cursor = textDoc.Blocks[0].ContentStart

	screen := newTestScreen(t, 70, 14)
	dv.Draw(screen)

	leftW := (70 - 3) / 2
	rightX := leftW + 3
	rightW := 70 - 3 - leftW
	for row := 0; row < 14; row++ {
		if r, _ := cellAt(screen, leftW+1, row); r != '│' {
			t.Fatalf("side-by-side separator at (%d,%d) = %q, want '│'", leftW+1, row, r)
		}
	}
	if got := readRowText(screen, 0, 0, leftW); got != "Old · PNG 64×64 · 100 B" {
		t.Errorf("left header = %q, want %q", got, "Old · PNG 64×64 · 100 B")
	}
	if got := readRowText(screen, rightX, 0, rightW); got != "New · PNG 64×64 · 200 B" {
		t.Errorf("right header = %q, want %q", got, "New · PNG 64×64 · 200 B")
	}
	rects := placeholderRectsByColor(screen, 0, 0, 70, 14)
	if len(rects) != 2 {
		t.Fatalf("expected 2 distinct imageID rects, got %d: %+v", len(rects), rects)
	}
	// 64x64 @ 8x16 cell -> 8x4 cells，分别水平居中在左右槽位、从第 2 行开始。
	wantLeft := struct{ minX, minY, maxX, maxY, count int }{(leftW - 8) / 2, 2, (leftW-8)/2 + 7, 5, 32}
	wantRight := struct{ minX, minY, maxX, maxY, count int }{rightX + (rightW-8)/2, 2, rightX + (rightW-8)/2 + 7, 5, 32}
	if got := rects[imageIDColor(1)]; got != wantLeft {
		t.Errorf("left placeholder rect = %+v, want %+v", got, wantLeft)
	}
	if got := rects[imageIDColor(2)]; got != wantRight {
		t.Errorf("right placeholder rect = %+v, want %+v", got, wantRight)
	}

	// 图片模式下：点击仍可聚焦，MouseMove 不触发 hover，jumpChange / SelectedText / SelectedLines 均被拦截。
	var focus focusTracker
	consumed, cap := sendMouse(dv, tview.MouseLeftDown, 5, 5, tcell.ButtonPrimary, tcell.ModNone, focus.set)
	if !consumed || cap != nil || focus.current != dv {
		t.Errorf("image preview MouseLeftDown = (consumed=%v, cap=%v, current=%v), want (true, nil, dv)", consumed, cap, focus.current)
	}
	if consumed, cap = sendMouse(dv, tview.MouseMove, 5, 5, tcell.ButtonNone, tcell.ModNone, focus.set); consumed || cap != nil {
		t.Errorf("image preview MouseMove = (consumed=%v, cap=%v), want (false, nil)", consumed, cap)
	}
	origAnchor, origCursor := dv.anchor, dv.cursor
	dv.jumpChange(1)
	if dv.anchor != origAnchor || dv.cursor != origCursor {
		t.Errorf("image preview jumpChange modified selection from (%d,%d) to (%d,%d)", origAnchor, origCursor, dv.anchor, dv.cursor)
	}
	if dv.SelectedText() != "" || len(dv.SelectedLines()) != 0 {
		t.Errorf("image preview SelectedText/SelectedLines should be empty despite underlying selection")
	}

	// 窄屏且高度足够（<60 && >=12）：自动切换为上下堆叠，验证两个槽位都有完整标题和占位符网格。
	dv.SetRect(0, 0, 40, 14)
	screen = newTestScreen(t, 40, 14)
	dv.Draw(screen)
	topH := (14 - 1) / 2
	if r, _ := cellAt(screen, 0, topH); r != '─' {
		t.Errorf("narrow stacked separator at (0,%d) = %q, want '─'", topH, r)
	}
	if got := readRowText(screen, 0, 0, 40); got != "Old · PNG 64×64 · 100 B" {
		t.Errorf("stacked top header = %q", got)
	}
	if got := readRowText(screen, 0, topH+1, 40); got != "New · PNG 64×64 · 200 B" {
		t.Errorf("stacked bottom header = %q", got)
	}
	if got := placeholderRectsByColor(screen, 0, 0, 40, 14); len(got) != 2 {
		t.Errorf("stacked view expected 2 distinct imageID rects, got %d", len(got))
	}

	// 窄屏但高度不足（<60 && <12）：仍保持左右并排。
	dv.SetRect(0, 0, 40, 10)
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if r, _ := cellAt(screen, (40-3)/2+1, 0); r != '│' {
		t.Errorf("short narrow viewport should stay side-by-side, separator = %q", r)
	}

	// 单侧 Added / Deleted。
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{New: newSide, Added: true}})
	dv.SetRect(0, 0, 40, 10)
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if got := readRowText(screen, 0, 0, 40); got != "Added · PNG 64×64 · 200 B" {
		t.Errorf("added header = %q", got)
	}
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{Old: oldSide, Deleted: true}})
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if got := readRowText(screen, 0, 0, 40); got != "Deleted · PNG 64×64 · 100 B" {
		t.Errorf("deleted header = %q", got)
	}
	// 修改文件只有一侧是图片时不能标成 Added / Deleted。
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{New: newSide}})
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if got := readRowText(screen, 0, 0, 40); got != "New · PNG 64×64 · 200 B" {
		t.Errorf("modified new-only header = %q", got)
	}
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{Old: oldSide}})
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if got := readRowText(screen, 0, 0, 40); got != "Old · PNG 64×64 · 100 B" {
		t.Errorf("modified old-only header = %q", got)
	}

	// 视口过小（< 4x2 可用空间）：回退文本摘要，且 showingImage() 返回 false。
	dv.SetDiff(imgDiff)
	dv.anchor = textDoc.Blocks[0].ContentStart
	dv.cursor = textDoc.Blocks[0].ContentStart
	dv.SetRect(0, 0, 20, 3)
	screen = newTestScreen(t, 20, 3)
	dv.Draw(screen)
	if dv.showingImage() {
		t.Error("tiny viewport should not report showingImage() == true")
	}
	if dv.SelectedText() == "" {
		t.Error("tiny viewport text fallback should restore SelectedText()")
	}

	// 双图单侧未就绪（Old 就绪、New 缺失）：Active() == false，且不得泄漏上传 Old 到 store.pending。
	freshStore := newImageStore()
	freshStore.SetEnabled(true)
	freshStore.putPrepared(preparedImage{key: "old", png: []byte{1, 2, 3}, width: 64, height: 64})
	dv.SetImageStore(freshStore)
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{Old: oldSide, New: newSide}})
	dv.SetRect(0, 0, 70, 14)
	screen = newTestScreen(t, 70, 14)
	dv.Draw(screen)
	if dv.image.Active() {
		t.Error("half-ready image diff should not report Active()")
	}
	var leaked bytes.Buffer
	freshStore.Flush(&leaked)
	if leaked.Len() != 0 {
		t.Errorf("half-ready image diff leaked upload to pending: %q", leaked.String())
	}
	if got := readRowText(screen, 0, 0, 20); got != "Binary file" {
		t.Errorf("half-ready fallback = %q, want 'Binary file'", got)
	}

	// SetText 退出图片模式。
	dv.SetImageStore(store)
	dv.SetDiff(imgDiff)
	if !dv.image.Active() {
		t.Fatal("expected image active before SetText")
	}
	dv.SetText("plain text")
	if dv.image.Active() {
		t.Error("SetText should clear image preview state")
	}

	// store 禁用时回退到文本摘要。
	store.SetEnabled(false)
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: &core.ImageDiff{New: newSide}})
	dv.SetRect(0, 0, 40, 10)
	screen = newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if got := readRowText(screen, 0, 0, 20); got != "Binary file" {
		t.Errorf("disabled store fallback = %q, want 'Binary file'", got)
	}
}

func TestFitImageCells(t *testing.T) {
	tests := []struct {
		name               string
		imgW, imgH         int
		maxCols, maxRows   int
		cellW, cellH       float64
		wantCols, wantRows int
	}{
		{"invalid_zero", 0, 10, 20, 10, 8, 16, 0, 0},
		{"small_no_upscale", 32, 32, 40, 20, 8, 16, 4, 2},
		{"landscape_fit_width", 1600, 800, 40, 40, 8, 16, 40, 10},
		{"portrait_fit_height", 800, 1600, 40, 20, 8, 16, 20, 20},
		{"custom_cell_ratio", 200, 200, 40, 40, 10, 10, 20, 20},
		{"tall_terminal_clamps_preserving_aspect", 2000, 4000, 200, 200, 8, 16, 129, 129},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cols, rows := fitImageCells(tt.imgW, tt.imgH, tt.maxCols, tt.maxRows, tt.cellW, tt.cellH)
			if cols != tt.wantCols || rows != tt.wantRows {
				t.Errorf("fitImageCells() = (%d, %d), want (%d, %d)", cols, rows, tt.wantCols, tt.wantRows)
			}
		})
	}
}

func TestDrawImagePlaceholder(t *testing.T) {
	saveAndSetEastAsianWidth(t, false)

	screen := newTestScreen(t, 10, 5)
	const id uint32 = 0x010203
	drawImagePlaceholder(screen, 2, 1, 4, 2, id, colorPanel.cell)

	wantFG := tcell.NewRGBColor(0x01, 0x02, 0x03)
	for r := 0; r < 2; r++ {
		main0, comb0, style0, _ := screen.GetContent(2, 1+r)
		if main0 != imagePlaceholder {
			t.Errorf("col0 row%d main = %U, want %U", r, main0, imagePlaceholder)
		}
		wantComb := []rune{imageDiacritics[r], imageDiacritics[0]}
		if !slices.Equal(comb0, wantComb) {
			t.Errorf("col0 row%d comb = %v, want %v", r, comb0, wantComb)
		}
		fg, bg, _ := style0.Decompose()
		if fg != wantFG || bg != colorPanel.cell {
			t.Errorf("col0 row%d style = (fg=%v, bg=%v), want (%v, %v)", r, fg, bg, wantFG, colorPanel.cell)
		}

		for c := 1; c < 4; c++ {
			mainc, combc, stylec, _ := screen.GetContent(2+c, 1+r)
			if mainc != imagePlaceholder || len(combc) != 0 {
				t.Errorf("col%d row%d = (%U, %v), want (%U, empty)", c, r, mainc, combc, imagePlaceholder)
			}
			fg, bg, _ := stylec.Decompose()
			if fg != wantFG || bg != colorPanel.cell {
				t.Errorf("col%d row%d style = (fg=%v, bg=%v), want (%v, %v)", c, r, fg, bg, wantFG, colorPanel.cell)
			}
		}
	}
}

func TestDiffViewShowingImageTracksActualDraw(t *testing.T) {
	saveAndSetEastAsianWidth(t, false)

	store := newImageStore()
	store.SetEnabled(true)
	store.putPrepared(preparedImage{key: "old", png: []byte{1, 2, 3}, width: 64, height: 64})
	store.putPrepared(preparedImage{key: "new", png: []byte{4, 5, 6}, width: 64, height: 64})
	sides := &core.ImageDiff{
		Old: &core.ImageSide{Key: "old", Format: "png", Width: 64, Height: 64},
		New: &core.ImageSide{Key: "new", Format: "png", Width: 64, Height: 64},
	}

	dv := newDiffView()
	dv.SetImageStore(store)
	dv.SetDiff(core.Diff{Document: diff.Document{Text: "Binary file"}, Image: sides})

	// 零宽视口下 drawContent 会回退文本，showingImage 必须与实际绘制一致。
	dv.SetRect(0, 0, 0, 10)
	screen := newTestScreen(t, 40, 10)
	dv.Draw(screen)
	if dv.showingImage() {
		t.Error("zero-width rect must fall back to text and report showingImage() == false")
	}

	dv.SetRect(0, 0, 70, 14)
	screen = newTestScreen(t, 70, 14)
	dv.Draw(screen)
	if !dv.showingImage() {
		t.Error("image diff drawn at 70x14 should report showingImage() == true")
	}

	// SetText 后即使还没重绘，也不能继续按图片模式拦截交互。
	dv.SetText("plain text")
	if dv.showingImage() {
		t.Error("SetText must clear showingImage() before next draw")
	}
}
