package diff

import (
	"strings"
	"testing"

	"github.com/alecthomas/chroma/v2"
)

func TestRenderBlockCommentLines(t *testing.T) {
	entry := prismStyle.Get(chroma.Comment)
	wantFg := ansiFg(entry.Colour.Red(), entry.Colour.Green(), entry.Colour.Blue())

	const header = "diff --git a/Foo.kt b/Foo.kt\n" +
		"--- a/Foo.kt\n" +
		"+++ b/Foo.kt\n"
	cases := []struct {
		name  string
		input string
	}{
		{
			name: "context",
			input: header +
				"@@ -1,3 +1,3 @@\n" +
				" /**\n" +
				"  * context comment\n" +
				"  */\n",
		},
		{
			name: "deleted",
			input: header +
				"@@ -1,3 +0,0 @@\n" +
				"-/**\n" +
				"- * deleted comment\n" +
				"- */\n",
		},
		{
			name: "added",
			input: header +
				"@@ -0,0 +1,3 @@\n" +
				"+/**\n" +
				"+ * added comment\n" +
				"+ */\n",
		},
		{
			// 修改块里改动行夹在上下文行之间：旧侧靠删除行延续注释状态，新侧靠新增行延续注释状态。
			name: "modified",
			input: header +
				"@@ -1,5 +1,5 @@\n" +
				" /**\n" +
				"  * first context\n" +
				"- * old comment\n" +
				"+ * new comment\n" +
				"  * second context\n" +
				"  */\n",
		},
	}
	for _, tc := range cases {
		for _, sideBySide := range []bool{false, true} {
			name := tc.name
			if sideBySide {
				name += "/side-by-side"
			} else {
				name += "/unified"
			}
			t.Run(name, func(t *testing.T) {
				doc := RenderDiff(tc.input, Options{Width: 80, SideBySide: sideBySide})
				found := false
				for _, line := range strings.Split(doc.Text, "\n") {
					if !strings.Contains(line, "comment") {
						continue
					}
					found = true
					if !strings.Contains(line, wantFg) {
						t.Errorf("comment line is not highlighted as comment: %q", line)
					}
				}
				if !found {
					t.Fatalf("rendered diff has no comment line:\n%s", doc.Text)
				}
			})
		}
	}
}

func TestHighlightProtoLineComment(t *testing.T) {
	const text = "// English comment 中文注释"

	h := newHighlighter("foo.proto")
	spans := h.highlight([]highlightLine{{text: text}})[0]

	entry := prismStyle.Get(chroma.CommentSingle)
	wantFg := ansiFg(entry.Colour.Red(), entry.Colour.Green(), entry.Colour.Blue())

	var got string
	for _, item := range spans {
		got += item.text
		if item.fg != wantFg {
			t.Errorf("span %q fg = %q, want comment color %q", item.text, item.fg, wantFg)
		}
	}
	if got != text {
		t.Fatalf("highlighted text = %q, want %q", got, text)
	}
}
