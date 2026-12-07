package diff

import (
	"strings"
	"testing"
)

// rowWithOld 返回旧侧内容为 text 的渲染行下标。
func rowWithOld(t *testing.T, doc Document, text string) int {
	t.Helper()
	for i, row := range doc.Rows {
		if row.HasOld && row.Old == text {
			return i
		}
	}
	t.Fatalf("no row with old content %q", text)
	return -1
}

// rowWithNew 返回新侧内容为 text 的渲染行下标。
func rowWithNew(t *testing.T, doc Document, text string) int {
	t.Helper()
	for i, row := range doc.Rows {
		if row.HasNew && row.New == text {
			return i
		}
	}
	t.Fatalf("no row with new content %q", text)
	return -1
}

// contextRow 返回内容为 text 的上下文行下标。
func contextRow(t *testing.T, doc Document, text string) int {
	t.Helper()
	for i, row := range doc.Rows {
		if row.HasOld && row.HasNew && row.Old == text && row.New == text {
			return i
		}
	}
	t.Fatalf("no context row %q", text)
	return -1
}

func TestDocumentTextForRowsUnified(t *testing.T) {
	input := "@@ -1,3 +1,3 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n" +
		" c\n"

	doc := RenderDiff(input, Options{Width: 40})
	block := doc.Blocks[0]

	text := doc.TextForRows(block.ContentStart, block.ContentEnd-1)
	if want := "+++\na\nB\nc\n---\na\nb\nc"; text != want {
		t.Errorf("TextForRows = %q, want %q", text, want)
	}

	text = doc.TextForRows(block.ContentEnd-1, block.ContentStart)
	if want := "+++\na\nB\nc\n---\na\nb\nc"; text != want {
		t.Errorf("TextForRows reversed = %q, want %q", text, want)
	}

	deleted := block.ContentStart + 1
	text = doc.TextForRows(deleted, deleted)
	if want := "+++\n---\nb"; text != want {
		t.Errorf("TextForRows deleted-only = %q, want %q", text, want)
	}

	added := block.ContentStart + 2
	text = doc.TextForRows(added, added)
	if want := "+++\nB\n---"; text != want {
		t.Errorf("TextForRows added-only = %q, want %q", text, want)
	}
}

func TestDocumentTextForRowsSideBySide(t *testing.T) {
	input := "@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n"

	doc := RenderDiff(input, Options{Width: 60, SideBySide: true})
	block := doc.Blocks[0]

	text := doc.TextForRows(block.ContentStart, block.ContentEnd-1)
	if want := "+++\na\nB\n---\na\nb"; text != want {
		t.Errorf("TextForRows = %q, want %q", text, want)
	}
}

func TestDocumentTextForRowsWrapped(t *testing.T) {
	input := "@@ -0,0 +1 @@\n" +
		"+abcdefghijklmnopqrstuvwxyz\n"

	doc := RenderDiff(input, Options{Width: 20})
	block := doc.Blocks[0]
	if block.ContentEnd-block.ContentStart < 2 {
		t.Fatalf("content rows = %d, want wrapped rows", block.ContentEnd-block.ContentStart)
	}

	first := block.ContentStart
	text := doc.TextForRows(first+1, first+1)
	if want := "+++\nabcdefghijklmnopqrstuvwxyz\n---"; text != want {
		t.Errorf("TextForRows continuation = %q, want %q", text, want)
	}

	text = doc.TextForRows(first, block.ContentEnd-1)
	if want := "+++\nabcdefghijklmnopqrstuvwxyz\n---"; text != want {
		t.Errorf("TextForRows wrapped rows = %q, want %q", text, want)
	}
}

func TestDocumentTextForRowsEmptySelection(t *testing.T) {
	input := "@@ -1 +1 @@\n" +
		"-a\n" +
		"+b\n"

	doc := RenderDiff(input, Options{Width: 40})
	block := doc.Blocks[0]

	if text := doc.TextForRows(block.HeaderStart, block.HeaderEnd-1); text != "" {
		t.Errorf("TextForRows header-only = %q, want empty", text)
	}
	if text := (Document{}).TextForRows(0, 0); text != "" {
		t.Errorf("TextForRows empty document = %q, want empty", text)
	}
}

func TestDocumentPatchForLinesStageInsertion(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,4 @@\n"+
		" a\n"+
		"+x\n"+
		"+y\n"+
		" b\n", Options{Width: 80})
	added := rowWithNew(t, doc, "x")

	patch, ok := doc.PatchForLines(doc.LinesForRows(added, added), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	// 未选中的 y 不能进入暂存区。
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,2 +1,3 @@\n" +
		" a\n" +
		"+x\n" +
		" b\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesUnstageInsertion(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,4 @@\n"+
		" a\n"+
		"+x\n"+
		"+y\n"+
		" b\n", Options{Width: 80})
	added := rowWithNew(t, doc, "x")

	patch, ok := doc.PatchForLines(doc.LinesForRows(added, added), "f.txt", true)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	// 取消暂存时未选中的新增行属于索引侧，要作为上下文保留。
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,3 +1,4 @@\n" +
		" a\n" +
		"+x\n" +
		" y\n" +
		" b\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesUnstageDeletion(t *testing.T) {
	doc := RenderDiff("@@ -1,4 +1,2 @@\n"+
		" a\n"+
		"-b\n"+
		"-c\n"+
		" d\n", Options{Width: 80})
	deleted := rowWithOld(t, doc, "b")

	patch, ok := doc.PatchForLines(doc.LinesForRows(deleted, deleted), "f.txt", true)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	// 未选中的删除行不在索引里，直接略去。
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,3 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		" d\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesSideBySideReplace(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,2 @@\n"+
		" a\n"+
		"-b\n"+
		"+B\n", Options{Width: 80, SideBySide: true})
	replaced := rowWithOld(t, doc, "b")

	patch, ok := doc.PatchForLines(doc.LinesForRows(replaced, replaced), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesMultipleHunks(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,3 @@\n"+
		" a\n"+
		"+x\n"+
		" b\n"+
		"@@ -10,2 +11,3 @@\n"+
		" j\n"+
		"+y\n"+
		" k\n", Options{Width: 80})
	first := rowWithNew(t, doc, "x")
	second := rowWithNew(t, doc, "y")

	patch, ok := doc.PatchForLines(doc.LinesForRows(first, second), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,2 +1,3 @@\n" +
		" a\n" +
		"+x\n" +
		" b\n" +
		"@@ -10,2 +11,3 @@\n" +
		" j\n" +
		"+y\n" +
		" k\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesNewFile(t *testing.T) {
	doc := RenderDiff("--- /dev/null\n"+
		"+++ b/f.txt\n"+
		"@@ -0,0 +1,2 @@\n"+
		"+a\n"+
		"+b\n", Options{Width: 80})
	added := rowWithNew(t, doc, "a")

	patch, ok := doc.PatchForLines(doc.LinesForRows(added, added), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	want := "--- /dev/null\n" +
		"+++ b/f.txt\n" +
		"@@ -0,0 +1,1 @@\n" +
		"+a\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesDeletedFile(t *testing.T) {
	doc := RenderDiff("--- a/f.txt\n"+
		"+++ /dev/null\n"+
		"@@ -1,2 +0,0 @@\n"+
		"-a\n"+
		"-b\n", Options{Width: 80})
	first := rowWithOld(t, doc, "a")
	last := rowWithOld(t, doc, "b")

	// 整份文件都选中时补丁删除索引里的文件。
	patch, ok := doc.PatchForLines(doc.LinesForRows(first, last), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	want := "--- a/f.txt\n" +
		"+++ /dev/null\n" +
		"@@ -1,2 +0,0 @@\n" +
		"-a\n" +
		"-b\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}

	// 只选中一部分时其余删除行留在索引里，目标仍是普通文件。
	patch, ok = doc.PatchForLines(doc.LinesForRows(first, first), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines partial returned ok = false")
	}
	want = "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,2 +1,1 @@\n" +
		"-a\n" +
		" b\n"
	if patch != want {
		t.Errorf("partial patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesNoNewline(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,2 @@\n"+
		" a\n"+
		"-b\n"+
		"\\ No newline at end of file\n"+
		"+B\n"+
		"\\ No newline at end of file\n", Options{Width: 80})
	deleted := rowWithOld(t, doc, "b")
	inserted := rowWithNew(t, doc, "B")

	patch, ok := doc.PatchForLines(doc.LinesForRows(deleted, inserted), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	want := "--- a/f.txt\n" +
		"+++ b/f.txt\n" +
		"@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"\\ No newline at end of file\n" +
		"+B\n" +
		"\\ No newline at end of file\n"
	if patch != want {
		t.Errorf("patch = %q, want %q", patch, want)
	}
}

func TestDocumentPatchForLinesWrapped(t *testing.T) {
	doc := RenderDiff("@@ -0,0 +1 @@\n+abcdefghijklmnopqrstuvwxyz\n", Options{Width: 20})
	block := doc.Blocks[0]
	if block.ContentEnd-block.ContentStart < 2 {
		t.Fatalf("content rows = %d, want wrapped rows", block.ContentEnd-block.ContentStart)
	}

	// 选中续行也应该按整条逻辑行生成补丁。
	patch, ok := doc.PatchForLines(doc.LinesForRows(block.ContentStart+1, block.ContentStart+1), "f.txt", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	if !strings.Contains(patch, "+abcdefghijklmnopqrstuvwxyz\n") {
		t.Errorf("patch = %q, want the full added line", patch)
	}
}

func TestDocumentPatchForLinesNoChanges(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,2 @@\n"+
		" a\n"+
		"-b\n"+
		"+B\n", Options{Width: 80})
	context := contextRow(t, doc, "a")
	added := rowWithNew(t, doc, "B")

	if lines := doc.LinesForRows(context, context); len(lines) != 0 {
		t.Errorf("LinesForRows on context rows = %+v, want none", lines)
	}
	if _, ok := doc.PatchForLines(nil, "f.txt", false); ok {
		t.Error("PatchForLines without lines returned ok = true")
	}
	if _, ok := (Document{}).PatchForLines(doc.LinesForRows(added, added), "f.txt", false); ok {
		t.Error("PatchForLines on empty document returned ok = true")
	}
	if _, ok := doc.PatchForLines(doc.LinesForRows(added, added), "", false); ok {
		t.Error("PatchForLines without path returned ok = true")
	}
}

func TestDocumentPatchForLinesStale(t *testing.T) {
	doc := RenderDiff("@@ -1,2 +1,2 @@\n"+
		" a\n"+
		"-b\n"+
		"+B\n", Options{Width: 80})

	// 行号或文本对不上说明 diff 已经变化，不能按猜测的位置生成补丁。
	for _, line := range []LineRef{
		{No: 2, Text: "C"},
		{No: 3, Text: "B"},
		{Old: true, No: 2, Text: "B"},
	} {
		if _, ok := doc.PatchForLines([]LineRef{line}, "f.txt", false); ok {
			t.Errorf("PatchForLines(%+v) returned ok = true", line)
		}
	}
}

func TestDocumentRowsKeepTabs(t *testing.T) {
	doc := RenderDiff("@@ -1,1 +1,1 @@\n-\tfoo\n+\tbar\n", Options{Width: 40})
	deleted := rowWithOld(t, doc, "\tfoo")

	text := doc.TextForRows(deleted, deleted)
	if want := "+++\n---\n\tfoo"; text != want {
		t.Errorf("TextForRows = %q, want %q", text, want)
	}

	patch, ok := doc.PatchForLines(doc.LinesForRows(deleted, deleted), "f.go", false)
	if !ok {
		t.Fatal("PatchForLines returned ok = false")
	}
	if !strings.Contains(patch, "-\tfoo\n") {
		t.Errorf("patch = %q, want the raw tab preserved", patch)
	}
}
