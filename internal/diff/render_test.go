package diff

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// stripANSI 去掉 SGR 序列，便于断言渲染文本的内容和宽度。
func stripANSI(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
}

// assertDocumentAligned 检查 Text 的逻辑行数与 Rows 一一对应，并校验 Block 范围。
func assertDocumentAligned(t *testing.T, doc Document) {
	t.Helper()
	if doc.Text == "" {
		if len(doc.Rows) != 0 {
			t.Errorf("empty Text with %d rows", len(doc.Rows))
		}
		return
	}
	if got, want := len(strings.Split(doc.Text, "\n")), len(doc.Rows); got != want {
		t.Fatalf("Text lines = %d, rows = %d", got, want)
	}
	for index, block := range doc.Blocks {
		if block.HeaderStart < 0 ||
			block.HeaderEnd < block.HeaderStart ||
			block.ContentStart != block.HeaderEnd ||
			block.ContentEnd < block.ContentStart ||
			block.ContentEnd > len(doc.Rows) {
			t.Errorf("block %d = %+v, want valid ranges within %d rows", index, block, len(doc.Rows))
		}
	}
}

func TestRenderUnified(t *testing.T) {
	input := "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -1,3 +1,3 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n" +
		" c\n"

	out := stripANSI(Render(input, Options{Width: 40}))
	if strings.Contains(out, "@@") {
		t.Fatalf("hunk header still contains @@:\n%s", out)
	}
	if !strings.Contains(out, "-1,3 +1,3") {
		t.Fatalf("hunk header missing ranges:\n%s", out)
	}
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if got := uniseg.StringWidth(line); got != 40 {
			t.Errorf("line width = %d, want 40: %q", got, line)
		}
	}
}

func TestRenderSideBySide(t *testing.T) {
	input := "@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n"

	out := stripANSI(Render(input, Options{Width: 60, SideBySide: true}))
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if got := uniseg.StringWidth(line); got != 60 {
			t.Errorf("line width = %d, want 60: %q", got, line)
		}
	}
}

func TestWriteEmptyCells(t *testing.T) {
	for _, tc := range []struct {
		name string
		dots bool
		want string
	}{
		{"dots", true, "⢕"},
		{"background", false, " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := rendersBraille
			rendersBraille = tc.dots
			t.Cleanup(func() { rendersBraille = previous })

			var line strings.Builder
			writeEmptyCells(&line, 5)
			if got, want := stripANSI(line.String()), strings.Repeat(tc.want, 5); got != want {
				t.Errorf("writeEmptyCells = %q, want %q", got, want)
			}
		})
	}
}

func TestRenderDiffUnified(t *testing.T) {
	input := "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -1,3 +1,3 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n" +
		" c\n"

	doc := RenderDiff(input, Options{Width: 40})
	assertDocumentAligned(t, doc)

	if len(doc.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(doc.Blocks))
	}
	block := doc.Blocks[0]
	if got := block.ContentEnd - block.ContentStart; got != 4 {
		t.Fatalf("content rows = %d, want 4", got)
	}

	context := doc.Rows[block.ContentStart]
	if !context.HasOld || !context.HasNew || context.OldNo != 1 || context.NewNo != 1 ||
		context.Old != "a" || context.New != "a" {
		t.Errorf("context row = %+v, want old/new line 1 with a", context)
	}
	deleted := doc.Rows[block.ContentStart+1]
	if !deleted.HasOld || deleted.HasNew || deleted.OldNo != 2 || deleted.Old != "b" {
		t.Errorf("deleted row = %+v, want old line 2 with b", deleted)
	}
	added := doc.Rows[block.ContentStart+2]
	if added.HasOld || !added.HasNew || added.NewNo != 2 || added.New != "B" {
		t.Errorf("added row = %+v, want new line 2 with B", added)
	}
}

func TestRenderDiffSideBySide(t *testing.T) {
	input := "@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n"

	doc := RenderDiff(input, Options{Width: 60, SideBySide: true})
	assertDocumentAligned(t, doc)

	if len(doc.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(doc.Blocks))
	}
	block := doc.Blocks[0]
	if got := block.ContentEnd - block.ContentStart; got != 2 {
		t.Fatalf("content rows = %d, want 2", got)
	}

	context := doc.Rows[block.ContentStart]
	if !context.HasOld || !context.HasNew || context.Old != "a" || context.New != "a" {
		t.Errorf("context row = %+v, want old/new a", context)
	}
	changed := doc.Rows[block.ContentStart+1]
	if !changed.HasOld || !changed.HasNew || changed.Old != "b" || changed.New != "B" {
		t.Errorf("changed row = %+v, want old b / new B", changed)
	}
}

func TestRenderDiffWrappedRows(t *testing.T) {
	input := "@@ -0,0 +1 @@\n" +
		"+abcdefghijklmnopqrstuvwxyz\n"

	doc := RenderDiff(input, Options{Width: 20})
	assertDocumentAligned(t, doc)

	if len(doc.Blocks) != 1 {
		t.Fatalf("blocks = %d, want 1", len(doc.Blocks))
	}
	block := doc.Blocks[0]
	if block.ContentEnd-block.ContentStart < 2 {
		t.Fatalf("content rows = %d, want wrapped rows", block.ContentEnd-block.ContentStart)
	}

	first := block.ContentStart
	for line := first + 1; line < block.ContentEnd; line++ {
		if row := doc.Rows[line]; row.WrapOf != first {
			t.Errorf("row %d WrapOf = %d, want %d", line, row.WrapOf, first)
		}
	}
}

func TestRenderDiffPassthrough(t *testing.T) {
	input := "old mode 100644\nnew mode 100755\n"
	doc := RenderDiff(input, Options{Width: 40})
	if doc.Text != strings.TrimRight(input, "\n") {
		t.Errorf("Text = %q, want passthrough", doc.Text)
	}
	if len(doc.Rows) != 0 || len(doc.Blocks) != 0 {
		t.Errorf("rows = %d, blocks = %d, want empty structure", len(doc.Rows), len(doc.Blocks))
	}
}

func TestRenderDiffTabs(t *testing.T) {
	// 解析保留原始 tab，显示时展开成 4 个空格。
	doc := RenderDiff("@@ -1,1 +1,1 @@\n-\tfoo\n+\tbar\n", Options{Width: 40})
	out := stripANSI(doc.Text)
	if strings.Contains(out, "\t") {
		t.Errorf("rendered text still contains a tab: %q", out)
	}
	if !strings.Contains(out, "    bar") {
		t.Errorf("rendered text = %q, want tab expanded to 4 spaces", out)
	}
}
