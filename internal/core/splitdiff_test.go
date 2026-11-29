package core

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

func TestSplitDiffHunkHeaderMatch(t *testing.T) {
	tests := []struct {
		name  string
		line  string
		match bool
	}{
		{"with context", "\x1b[38;5;1m@@ -1,4 +1,5 @@ context\x1b[39m", true},
		{"without context", "\x1b[38;5;1m@@ -1 +1 @@\x1b[39m", true},
		{"dim prefix", "\x1b[2m\x1b[38;5;1m@@ -1,4 +1,5 @@\x1b[39m\x1b[22m", true},
		{"plain text", "plain text", false},
		{"missing style", "@@ -1 +1 @@\x1b[39m", false},
		{"missing reset", "\x1b[38;5;1m@@ -1,4 +1,5 @@ context", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := splitDiffHunkHeader.MatchString(tt.line); got != tt.match {
				t.Errorf("MatchString(%q) = %v, want %v", tt.line, got, tt.match)
			}
		})
	}
}

func TestRewriteSplitDiffHunkHeader(t *testing.T) {
	const style = "\x1b[38;5;1m"

	line := style + "@@ -1,4 +1,5 @@ context\x1b[39m"
	match := splitDiffHunkHeader.FindStringSubmatch(line)
	if match == nil {
		t.Fatalf("hunk header did not match: %q", line)
	}

	want := style + splitDiffDeletedFg + "-1,4" +
		style + " " + splitDiffInsertedFg + "+1,5" +
		style + " context\x1b[39m"
	if got := rewriteSplitDiffHunkHeader(match); got != want {
		t.Errorf("rewriteSplitDiffHunkHeader() = %q, want %q", got, want)
	}
}

func TestRewriteSplitDiffOutputNoHunk(t *testing.T) {
	// 二进制 diff 只有文件标题，删掉会让面板变成空白。
	const input = "\x1b[1mBinary files a.png and b.png differ\x1b[0m\n"
	if got := rewriteSplitDiffOutput(input); got != input {
		t.Errorf("got %q, want unchanged %q", got, input)
	}
}

func TestRewriteSplitDiffOutputCRLF(t *testing.T) {
	if got, want := rewriteSplitDiffOutput("a\r\nb\r\n"), "a\nb\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRewriteSplitDiffOutputHeaderBlock(t *testing.T) {
	const (
		divider = "\x1b[2m────\x1b[39m"
		title   = "\x1b[38;5;1m ■■ a.txt \x1b[39m"
		hunk    = "\x1b[38;5;1m@@ -1,4 +1,5 @@\x1b[39m"
		content = " 1 line one"
	)

	input := strings.Join([]string{divider, title, divider, hunk, content}, "\n")
	match := splitDiffHunkHeader.FindStringSubmatch(hunk)
	want := strings.Join([]string{divider, rewriteSplitDiffHunkHeader(match), divider, content}, "\n")
	if got := rewriteSplitDiffOutput(input); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRewriteSplitDiffOutputWrappedHeader(t *testing.T) {
	const (
		style = "\x1b[38;5;1m"
		hunk  = style + "@@ -1,4 +1,5 @@\x1b[39m"
		cont  = style + "  (wrapped)\x1b[39m"
		body  = " 1 line one"
	)

	input := strings.Join([]string{hunk, cont, body}, "\n")
	match := splitDiffHunkHeader.FindStringSubmatch(hunk)
	want := strings.Join([]string{rewriteSplitDiffHunkHeader(match), cont, body}, "\n")
	if got := rewriteSplitDiffOutput(input); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestRewriteSplitDiffOutputGolden 用真实 git-split-diffs 输出固定重写结果。
// 需要更新期望值时运行：go test ./internal/core -run Golden -update
func TestRewriteSplitDiffOutputGolden(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "splitdiff", "raw-output.txt"))
	if err != nil {
		t.Fatal(err)
	}
	got := rewriteSplitDiffOutput(string(raw))

	goldenPath := filepath.Join("testdata", "splitdiff", "expected-output.txt")
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatal(err)
	}
	if got == string(want) {
		return
	}

	gotLines := strings.Split(got, "\n")
	wantLines := strings.Split(string(want), "\n")
	for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
		var g, w string
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if g != w {
			t.Fatalf("line %d:\n got %q\nwant %q", i+1, g, w)
		}
	}
}
