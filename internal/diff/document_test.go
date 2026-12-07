package diff

import "testing"

func TestDocumentFormatRowsUnified(t *testing.T) {
	input := "@@ -1,3 +1,3 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n" +
		" c\n"

	doc := RenderDiff(input, Options{Width: 40})
	block := doc.Blocks[0]

	text, ok := doc.FormatRows(block.ContentStart, block.ContentEnd-1)
	if !ok {
		t.Fatal("FormatRows returned ok = false")
	}
	if want := "+++\na\nB\nc\n---\na\nb\nc"; text != want {
		t.Errorf("FormatRows = %q, want %q", text, want)
	}

	text, ok = doc.FormatRows(block.ContentEnd-1, block.ContentStart)
	if !ok {
		t.Fatal("FormatRows reversed returned ok = false")
	}
	if want := "+++\na\nB\nc\n---\na\nb\nc"; text != want {
		t.Errorf("FormatRows reversed = %q, want %q", text, want)
	}

	deleted := block.ContentStart + 1
	text, ok = doc.FormatRows(deleted, deleted)
	if !ok {
		t.Fatal("FormatRows deleted-only returned ok = false")
	}
	if want := "+++\n---\nb"; text != want {
		t.Errorf("FormatRows deleted-only = %q, want %q", text, want)
	}

	added := block.ContentStart + 2
	text, ok = doc.FormatRows(added, added)
	if !ok {
		t.Fatal("FormatRows added-only returned ok = false")
	}
	if want := "+++\nB\n---"; text != want {
		t.Errorf("FormatRows added-only = %q, want %q", text, want)
	}
}

func TestDocumentFormatRowsSideBySide(t *testing.T) {
	input := "@@ -1,2 +1,2 @@\n" +
		" a\n" +
		"-b\n" +
		"+B\n"

	doc := RenderDiff(input, Options{Width: 60, SideBySide: true})
	block := doc.Blocks[0]

	text, ok := doc.FormatRows(block.ContentStart, block.ContentEnd-1)
	if !ok {
		t.Fatal("FormatRows returned ok = false")
	}
	if want := "+++\na\nB\n---\na\nb"; text != want {
		t.Errorf("FormatRows = %q, want %q", text, want)
	}
}

func TestDocumentFormatRowsWrapped(t *testing.T) {
	input := "@@ -0,0 +1 @@\n" +
		"+abcdefghijklmnopqrstuvwxyz\n"

	doc := RenderDiff(input, Options{Width: 20})
	block := doc.Blocks[0]
	if block.ContentEnd-block.ContentStart < 2 {
		t.Fatalf("content rows = %d, want wrapped rows", block.ContentEnd-block.ContentStart)
	}

	first := block.ContentStart
	text, ok := doc.FormatRows(first+1, first+1)
	if !ok {
		t.Fatal("FormatRows continuation returned ok = false")
	}
	if want := "+++\nabcdefghijklmnopqrstuvwxyz\n---"; text != want {
		t.Errorf("FormatRows continuation = %q, want %q", text, want)
	}

	text, ok = doc.FormatRows(first, block.ContentEnd-1)
	if !ok {
		t.Fatal("FormatRows wrapped rows returned ok = false")
	}
	if want := "+++\nabcdefghijklmnopqrstuvwxyz\n---"; text != want {
		t.Errorf("FormatRows wrapped rows = %q, want %q", text, want)
	}
}

func TestDocumentFormatRowsEmptySelection(t *testing.T) {
	input := "@@ -1 +1 @@\n" +
		"-a\n" +
		"+b\n"

	doc := RenderDiff(input, Options{Width: 40})
	block := doc.Blocks[0]

	if _, ok := doc.FormatRows(block.HeaderStart, block.HeaderEnd-1); ok {
		t.Error("FormatRows header-only returned ok = true")
	}
	if _, ok := (Document{}).FormatRows(0, 0); ok {
		t.Error("FormatRows empty document returned ok = true")
	}
}
