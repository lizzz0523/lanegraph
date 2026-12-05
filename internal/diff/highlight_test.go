package diff

import (
	"testing"

	"github.com/alecthomas/chroma/v2"
)

func TestHighlightProtoLineComment(t *testing.T) {
	const text = "// English comment 中文注释"

	h := newHighlighter("foo.proto")
	spans := h.highlight(text, "", nil)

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
