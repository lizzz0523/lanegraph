package diff

import (
	"reflect"
	"strings"
	"testing"
)

func stripEmph(lines []diffLine) []diffLine {
	out := make([]diffLine, len(lines))
	for i, line := range lines {
		line.emph = nil
		out[i] = line
	}
	return out
}

func checkLines(t *testing.T, got, want []diffLine) {
	t.Helper()
	got = stripEmph(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines = %+v, want %+v", got, want)
	}
}

func rangeText(text string, ranges []runeRange) string {
	runes := []rune(text)
	var b strings.Builder
	for _, r := range ranges {
		b.WriteString(string(runes[r.start:r.end]))
	}
	return b.String()
}

func parseSingleHunk(t *testing.T, input string) diffHunk {
	t.Helper()
	files := parseDiff(input)
	if len(files) != 1 || len(files[0].hunks) != 1 {
		t.Fatalf("parseDiff() returned %d files, want 1 with 1 hunk", len(files))
	}
	return files[0].hunks[0]
}

func TestParseDiffSingleFile(t *testing.T) {
	const input = "diff --git a/foo.go b/foo.go\n" +
		"--- a/foo.go\n" +
		"+++ b/foo.go\n" +
		"@@ -1,3 +1,3 @@ func main()\n" +
		" a\n" +
		"-foo bar\n" +
		"+foo baz\n" +
		" c\n"

	files := parseDiff(input)
	if len(files) != 1 {
		t.Fatalf("files = %d, want 1", len(files))
	}
	file := files[0]
	if file.oldPath != "foo.go" || file.newPath != "foo.go" {
		t.Errorf("paths = %q, %q, want foo.go, foo.go", file.oldPath, file.newPath)
	}
	if len(file.hunks) != 1 {
		t.Fatalf("hunks = %d, want 1", len(file.hunks))
	}
	hunk := file.hunks[0]
	if hunk.oldRange != "-1,3" || hunk.newRange != "+1,3" || hunk.context != "func main()" {
		t.Errorf("hunk header = %q %q %q, want -1,3 +1,3 func main()", hunk.oldRange, hunk.newRange, hunk.context)
	}
	checkLines(t, hunk.lines, []diffLine{
		{kind: contextLine, text: "a", oldNo: 1, newNo: 1},
		{kind: deletedLine, text: "foo bar", oldNo: 2},
		{kind: addedLine, text: "foo baz", newNo: 2},
		{kind: contextLine, text: "c", oldNo: 3, newNo: 3},
	})
	if got := rangeText("foo bar", hunk.lines[1].emph); got != "bar" {
		t.Errorf("deleted emphasis = %q, want bar", got)
	}
	if got := rangeText("foo baz", hunk.lines[2].emph); got != "baz" {
		t.Errorf("added emphasis = %q, want baz", got)
	}
}

func TestParseDiffMultipleFiles(t *testing.T) {
	const input = "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -1,1 +1,1 @@\n" +
		"-old\n" +
		"+new\n" +
		"diff --git a/b.go b/b.go\n" +
		"--- a/b.go\n" +
		"+++ b/b.go\n" +
		"@@ -2,2 +2,2 @@\n" +
		" x\n" +
		"-y\n" +
		"+Y\n"

	files := parseDiff(input)
	if len(files) != 2 {
		t.Fatalf("files = %d, want 2", len(files))
	}
	if files[0].oldPath != "a.go" || files[0].newPath != "a.go" {
		t.Errorf("first file paths = %q, %q, want a.go, a.go", files[0].oldPath, files[0].newPath)
	}
	if len(files[0].hunks) != 1 {
		t.Fatalf("first file hunks = %d, want 1", len(files[0].hunks))
	}
	checkLines(t, files[0].hunks[0].lines, []diffLine{
		{kind: deletedLine, text: "old", oldNo: 1},
		{kind: addedLine, text: "new", newNo: 1},
	})

	if files[1].oldPath != "b.go" || files[1].newPath != "b.go" {
		t.Errorf("second file paths = %q, %q, want b.go, b.go", files[1].oldPath, files[1].newPath)
	}
	if len(files[1].hunks) != 1 {
		t.Fatalf("second file hunks = %d, want 1", len(files[1].hunks))
	}
	checkLines(t, files[1].hunks[0].lines, []diffLine{
		{kind: contextLine, text: "x", oldNo: 2, newNo: 2},
		{kind: deletedLine, text: "y", oldNo: 3},
		{kind: addedLine, text: "Y", newNo: 3},
	})
}

func TestParseDiffMultipleHunks(t *testing.T) {
	const input = "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ -1 +1 @@\n" +
		"-a\n" +
		"+A\n" +
		"@@ -10,2 +20,2 @@\n" +
		" b\n" +
		"-c\n" +
		"+C\n"

	files := parseDiff(input)
	if len(files) != 1 || len(files[0].hunks) != 2 {
		t.Fatalf("parseDiff() = %d files, want 1 with 2 hunks", len(files))
	}

	hunks := files[0].hunks
	if hunks[0].oldRange != "-1" || hunks[0].newRange != "+1" {
		t.Errorf("first ranges = %q %q, want -1 +1", hunks[0].oldRange, hunks[0].newRange)
	}
	checkLines(t, hunks[0].lines, []diffLine{
		{kind: deletedLine, text: "a", oldNo: 1},
		{kind: addedLine, text: "A", newNo: 1},
	})

	if hunks[1].oldRange != "-10,2" || hunks[1].newRange != "+20,2" {
		t.Errorf("second ranges = %q %q, want -10,2 +20,2", hunks[1].oldRange, hunks[1].newRange)
	}
	checkLines(t, hunks[1].lines, []diffLine{
		{kind: contextLine, text: "b", oldNo: 10, newNo: 20},
		{kind: deletedLine, text: "c", oldNo: 11},
		{kind: addedLine, text: "C", newNo: 21},
	})
}

func TestParseDiffSkipsFileWithoutHunks(t *testing.T) {
	const input = "diff --git a/empty.txt b/empty.txt\n" +
		"--- a/empty.txt\n" +
		"+++ b/empty.txt\n" +
		"diff --git a/foo.go b/foo.go\n" +
		"--- a/foo.go\n" +
		"+++ b/foo.go\n" +
		"@@ -1,1 +1,1 @@\n" +
		"-old\n" +
		"+new\n"

	files := parseDiff(input)
	if len(files) != 1 {
		t.Fatalf("files = %d, want 1", len(files))
	}
	if files[0].oldPath != "foo.go" || files[0].newPath != "foo.go" {
		t.Errorf("paths = %q, %q, want foo.go, foo.go", files[0].oldPath, files[0].newPath)
	}
}

func TestParseDiffEmpty(t *testing.T) {
	inputs := []string{
		"",
		"plain text\n",
		"diff --git a/a.go b/a.go\n",
		"--- a/a.go\n+++ b/a.go\n",
	}
	for _, input := range inputs {
		if files := parseDiff(input); len(files) != 0 {
			t.Errorf("parseDiff(%q) = %d files, want 0", input, len(files))
		}
	}
}

func TestCleanPath(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"added prefix", "a/foo.go", "foo.go"},
		{"modified prefix", "b/foo.go", "foo.go"},
		{"nested", "b/dir/foo.go", "dir/foo.go"},
		{"dev null", "/dev/null", ""},
		{"quoted", `"a/foo bar.go"`, "foo bar.go"},
		{"quoted modified", `"b/foo bar.go"`, "foo bar.go"},
		{"quoted plain", `"foo bar.go"`, "foo bar.go"},
		{"trim", "  a/foo.go  ", "foo.go"},
		{"plain", "foo.go", "foo.go"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanPath(tt.in); got != tt.want {
				t.Errorf("cleanPath(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseDiffPaths(t *testing.T) {
	const input = "diff --git a/new.go b/new.go\n" +
		"--- /dev/null\n" +
		"+++ b/new.go\n" +
		"@@ -0,0 +1,1 @@\n" +
		"+hello\n" +
		"diff --git a/old.go b/old.go\n" +
		"--- a/old.go\n" +
		"+++ /dev/null\n" +
		"@@ -1,1 +0,0 @@\n" +
		"-bye\n" +
		"diff --git \"a/foo bar.go\" \"b/foo bar.go\"\n" +
		"--- \"a/foo bar.go\"\n" +
		"+++ \"b/foo bar.go\"\n" +
		"@@ -1,1 +1,1 @@\n" +
		"-x\n" +
		"+y\n"

	files := parseDiff(input)
	if len(files) != 3 {
		t.Fatalf("files = %d, want 3", len(files))
	}

	if files[0].oldPath != "" || files[0].newPath != "new.go" {
		t.Errorf("new file paths = %q, %q, want \"\", new.go", files[0].oldPath, files[0].newPath)
	}
	if files[1].oldPath != "old.go" || files[1].newPath != "" {
		t.Errorf("deleted file paths = %q, %q, want old.go, \"\"", files[1].oldPath, files[1].newPath)
	}
	if files[2].oldPath != "foo bar.go" || files[2].newPath != "foo bar.go" {
		t.Errorf("quoted file paths = %q, %q, want foo bar.go, foo bar.go", files[2].oldPath, files[2].newPath)
	}
}

func TestParseDiffHunkHeaderVariants(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		oldRange string
		newRange string
		context  string
		lines    []diffLine
	}{
		{
			name:     "omitted counts",
			input:    "@@ -1 +1 @@\n x\n",
			oldRange: "-1",
			newRange: "+1",
			lines:    []diffLine{{kind: contextLine, text: "x", oldNo: 1, newNo: 1}},
		},
		{
			name:     "zero old count",
			input:    "@@ -0,0 +1,2 @@\n+a\n+b\n",
			oldRange: "-0,0",
			newRange: "+1,2",
			lines: []diffLine{
				{kind: addedLine, text: "a", newNo: 1},
				{kind: addedLine, text: "b", newNo: 2},
			},
		},
		{
			name:     "context text",
			input:    "@@ -10,2 +20,3 @@ section name\n x\n-y\n+Y\n+Z\n",
			oldRange: "-10,2",
			newRange: "+20,3",
			context:  "section name",
			lines: []diffLine{
				{kind: contextLine, text: "x", oldNo: 10, newNo: 20},
				{kind: deletedLine, text: "y", oldNo: 11},
				{kind: addedLine, text: "Y", newNo: 21},
				{kind: addedLine, text: "Z", newNo: 22},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hunk := parseSingleHunk(t, tt.input)
			if hunk.oldRange != tt.oldRange || hunk.newRange != tt.newRange || hunk.context != tt.context {
				t.Errorf("header = %q %q %q, want %q %q %q",
					hunk.oldRange, hunk.newRange, hunk.context,
					tt.oldRange, tt.newRange, tt.context)
			}
			checkLines(t, hunk.lines, tt.lines)
		})
	}
}

func TestParseDiffInvalidHunkHeader(t *testing.T) {
	const input = "diff --git a/a.go b/a.go\n" +
		"--- a/a.go\n" +
		"+++ b/a.go\n" +
		"@@ invalid @@\n" +
		"@@ -1,1 +1,1 @@\n" +
		"-old\n" +
		"+new\n"

	hunk := parseSingleHunk(t, input)
	if hunk.oldRange != "-1,1" || hunk.newRange != "+1,1" {
		t.Errorf("ranges = %q %q, want -1,1 +1,1", hunk.oldRange, hunk.newRange)
	}
	checkLines(t, hunk.lines, []diffLine{
		{kind: deletedLine, text: "old", oldNo: 1},
		{kind: addedLine, text: "new", newNo: 1},
	})
}

func TestParseDiffLineNumbers(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -10,4 +20,4 @@\n"+
		" ctx\n"+
		"-old1\n"+
		"-old2\n"+
		"+new1\n"+
		"+new2\n"+
		" ctx2\n")

	checkLines(t, hunk.lines, []diffLine{
		{kind: contextLine, text: "ctx", oldNo: 10, newNo: 20},
		{kind: deletedLine, text: "old1", oldNo: 11},
		{kind: deletedLine, text: "old2", oldNo: 12},
		{kind: addedLine, text: "new1", newNo: 21},
		{kind: addedLine, text: "new2", newNo: 22},
		{kind: contextLine, text: "ctx2", oldNo: 13, newNo: 23},
	})
}

func TestParseDiffCRLF(t *testing.T) {
	const input = "diff --git a/foo.go b/foo.go\r\n" +
		"--- a/foo.go\r\n" +
		"+++ b/foo.go\r\n" +
		"@@ -1,2 +1,2 @@\r\n" +
		" ctx\r\n" +
		"-old\r\n" +
		"+new\r\n"

	files := parseDiff(input)
	if len(files) != 1 {
		t.Fatalf("files = %d, want 1", len(files))
	}
	if files[0].oldPath != "foo.go" || files[0].newPath != "foo.go" {
		t.Errorf("paths = %q, %q, want foo.go, foo.go", files[0].oldPath, files[0].newPath)
	}
	checkLines(t, files[0].hunks[0].lines, []diffLine{
		{kind: contextLine, text: "ctx", oldNo: 1, newNo: 1},
		{kind: deletedLine, text: "old", oldNo: 2},
		{kind: addedLine, text: "new", newNo: 2},
	})
}

func TestParseDiffNoNewlineMarker(t *testing.T) {
	t.Run("inside hunk", func(t *testing.T) {
		hunk := parseSingleHunk(t, "@@ -1,2 +1,2 @@\n"+
			"-old\n"+
			"\\ No newline at end of file\n"+
			"+new\n"+
			" ctx\n")

		checkLines(t, hunk.lines, []diffLine{
			{kind: deletedLine, text: "old", oldNo: 1},
			{kind: addedLine, text: "new", newNo: 1},
			{kind: contextLine, text: "ctx", oldNo: 2, newNo: 2},
		})
	})

	t.Run("trailing", func(t *testing.T) {
		hunk := parseSingleHunk(t, "@@ -1,1 +1,1 @@\n"+
			"-old\n"+
			"+new\n"+
			"\\ No newline at end of file\n")

		checkLines(t, hunk.lines, []diffLine{
			{kind: deletedLine, text: "old", oldNo: 1},
			{kind: addedLine, text: "new", newNo: 1},
		})
	})
}

func TestParseDiffTabExpansion(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -1,1 +1,1 @@\n"+
		"-foo\tbar\n"+
		"+foo\tbaz\n")

	checkLines(t, hunk.lines, []diffLine{
		{kind: deletedLine, text: "foo    bar", oldNo: 1},
		{kind: addedLine, text: "foo    baz", newNo: 1},
	})
}

func TestParseDiffBlankContextLine(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -1,3 +1,3 @@\n"+
		" a\n"+
		" \n"+
		" b\n")

	checkLines(t, hunk.lines, []diffLine{
		{kind: contextLine, text: "a", oldNo: 1, newNo: 1},
		{kind: contextLine, text: "", oldNo: 2, newNo: 2},
		{kind: contextLine, text: "b", oldNo: 3, newNo: 3},
	})
}

func TestAnnotatePairsDeletedAdded(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -1,2 +1,2 @@\n"+
		"-foo bar\n"+
		"-foo qux\n"+
		"+foo baz\n"+
		"+foo quux\n")

	if got := rangeText("foo bar", hunk.lines[0].emph); got != "bar" {
		t.Errorf("first deleted emphasis = %q, want bar", got)
	}
	if got := rangeText("foo qux", hunk.lines[1].emph); got != "qux" {
		t.Errorf("second deleted emphasis = %q, want qux", got)
	}
	if got := rangeText("foo baz", hunk.lines[2].emph); got != "baz" {
		t.Errorf("first added emphasis = %q, want baz", got)
	}
	if got := rangeText("foo quux", hunk.lines[3].emph); got != "quux" {
		t.Errorf("second added emphasis = %q, want quux", got)
	}
}

func TestAnnotateResetsOnContext(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -1,3 +1,3 @@\n"+
		"-foo a\n"+
		"+foo b\n"+
		" same\n"+
		"-foo c\n"+
		"+foo d\n")

	if got := rangeText("foo a", hunk.lines[0].emph); got != "a" {
		t.Errorf("first deleted emphasis = %q, want a", got)
	}
	if got := rangeText("foo b", hunk.lines[1].emph); got != "b" {
		t.Errorf("first added emphasis = %q, want b", got)
	}
	if got := rangeText("foo c", hunk.lines[3].emph); got != "c" {
		t.Errorf("second deleted emphasis = %q, want c", got)
	}
	if got := rangeText("foo d", hunk.lines[4].emph); got != "d" {
		t.Errorf("second added emphasis = %q, want d", got)
	}
}

func TestAnnotateLeavesExtraLinesUnpaired(t *testing.T) {
	hunk := parseSingleHunk(t, "@@ -1,2 +1,1 @@\n"+
		"-foo bar\n"+
		"-extra line\n"+
		"+foo baz\n")

	if got := rangeText("foo bar", hunk.lines[0].emph); got != "bar" {
		t.Errorf("paired deleted emphasis = %q, want bar", got)
	}
	if got := rangeText("foo baz", hunk.lines[2].emph); got != "baz" {
		t.Errorf("paired added emphasis = %q, want baz", got)
	}
	if len(hunk.lines[1].emph) != 0 {
		t.Errorf("unpaired deleted emph = %v, want nil", hunk.lines[1].emph)
	}
}

func TestAnnotateDoesNotPairAddedBeforeDeleted(t *testing.T) {
	// 当前实现按“先删除、后新增”的顺序配对；反过来时不会跨方向配对。
	hunk := parseSingleHunk(t, "@@ -1,1 +1,1 @@\n"+
		"+foo baz\n"+
		"-foo bar\n")

	if len(hunk.lines[0].emph) != 0 || len(hunk.lines[1].emph) != 0 {
		t.Errorf("emph = %v, %v, want nil for added-before-deleted", hunk.lines[0].emph, hunk.lines[1].emph)
	}
}

func TestParseDiffIgnoresLinesBeyondHunkCounts(t *testing.T) {
	tests := []struct {
		name  string
		input string
		lines []diffLine
	}{
		{
			name:  "stray deletion in addition hunk",
			input: "@@ -0,0 +1,2 @@\n+a\n-stray\n+b\n",
			lines: []diffLine{
				{kind: addedLine, text: "a", newNo: 1},
				{kind: addedLine, text: "b", newNo: 2},
			},
		},
		{
			name:  "stray addition in deletion hunk",
			input: "@@ -1,2 +0,0 @@\n-a\n+b\n-b\n",
			lines: []diffLine{
				{kind: deletedLine, text: "a", oldNo: 1},
				{kind: deletedLine, text: "b", oldNo: 2},
			},
		},
		{
			name:  "context line on zero old side",
			input: "@@ -0,0 +1,2 @@\n+a\n stray\n+b\n",
			lines: []diffLine{
				{kind: addedLine, text: "a", newNo: 1},
				{kind: addedLine, text: "b", newNo: 2},
			},
		},
		{
			name:  "unrecognized line",
			input: "@@ -1,2 +1,2 @@\n-a\n???\n-b\n+c\n+d\n",
			lines: []diffLine{
				{kind: deletedLine, text: "a", oldNo: 1},
				{kind: deletedLine, text: "b", oldNo: 2},
				{kind: addedLine, text: "c", newNo: 1},
				{kind: addedLine, text: "d", newNo: 2},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hunk := parseSingleHunk(t, tt.input)
			checkLines(t, hunk.lines, tt.lines)
		})
	}
}

func TestRangeCount(t *testing.T) {
	tests := []struct {
		in   string
		want int
	}{
		{"", 1},
		{"0", 0},
		{"1", 1},
		{"12", 12},
	}
	for _, tt := range tests {
		if got := rangeCount(tt.in); got != tt.want {
			t.Errorf("rangeCount(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestFormatRange(t *testing.T) {
	tests := []struct {
		sign  string
		start string
		count string
		want  string
	}{
		{"-", "1", "", "-1"},
		{"+", "1", "3", "+1,3"},
		{"-", "0", "0", "-0,0"},
	}
	for _, tt := range tests {
		if got := formatRange(tt.sign, tt.start, tt.count); got != tt.want {
			t.Errorf("formatRange(%q, %q, %q) = %q, want %q", tt.sign, tt.start, tt.count, got, tt.want)
		}
	}
}

func TestTokenizeWords(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want []wordToken
	}{
		{
			name: "ascii",
			in:   "abc def",
			want: []wordToken{
				{text: "abc", start: 0, end: 3},
				{text: " ", start: 3, end: 4},
				{text: "def", start: 4, end: 7},
			},
		},
		{
			name: "punctuation",
			in:   "a,b",
			want: []wordToken{
				{text: "a", start: 0, end: 1},
				{text: ",", start: 1, end: 2},
				{text: "b", start: 2, end: 3},
			},
		},
		{
			name: "unicode rune offsets",
			in:   "中文 x_1!",
			want: []wordToken{
				{text: "中文", start: 0, end: 2},
				{text: " ", start: 2, end: 3},
				{text: "x_1", start: 3, end: 6},
				{text: "!", start: 6, end: 7},
			},
		},
		{
			name: "whitespace only",
			in:   "  ",
			want: []wordToken{{text: "  ", start: 0, end: 2}},
		},
		{
			name: "empty",
			in:   "",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tokenizeWords(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("tokenizeWords(%q) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

func TestIsWordRune(t *testing.T) {
	tests := []struct {
		r    rune
		want bool
	}{
		{'a', true},
		{'Z', true},
		{'0', true},
		{'_', true},
		{'中', true},
		{' ', false},
		{'\t', false},
		{'-', false},
		{'.', false},
		{'!', false},
	}
	for _, tt := range tests {
		if got := isWordRune(tt.r); got != tt.want {
			t.Errorf("isWordRune(%q) = %v, want %v", tt.r, got, tt.want)
		}
	}
}

func TestWordDiff(t *testing.T) {
	oldRanges, newRanges := wordDiff("abc def", "abc xyz")
	if len(oldRanges) != 1 || len(newRanges) != 1 {
		t.Fatalf("ranges = %v, %v, want one each", oldRanges, newRanges)
	}
	if got := []rune("abc def")[oldRanges[0].start:oldRanges[0].end]; string(got) != "def" {
		t.Errorf("old range = %q, want def", string(got))
	}
	if got := []rune("abc xyz")[newRanges[0].start:newRanges[0].end]; string(got) != "xyz" {
		t.Errorf("new range = %q, want xyz", string(got))
	}
}

func TestWordDiffSkipsMostlyRewrittenLines(t *testing.T) {
	oldRanges, newRanges := wordDiff(
		`	output, err := gitOutput(ctx, repo, nil, "stash", "list", "--format=%gd%x00%H%x00%gs")`,
		`	// 和 GitCommits 一样把提交的 parents、作者和时间一起取出，避免为展示 stash 再查一次 git。`,
	)
	if len(oldRanges) != 0 || len(newRanges) != 0 {
		t.Fatalf("ranges = %v, %v, want none for mostly rewritten lines", oldRanges, newRanges)
	}
}

func TestWordDiffEdgeCases(t *testing.T) {
	t.Run("identical", func(t *testing.T) {
		oldRanges, newRanges := wordDiff("same text", "same text")
		if len(oldRanges) != 0 || len(newRanges) != 0 {
			t.Errorf("ranges = %v, %v, want none", oldRanges, newRanges)
		}
	})

	t.Run("empty side", func(t *testing.T) {
		for _, tt := range []struct {
			name    string
			oldText string
			newText string
		}{
			{"empty old", "", "x"},
			{"empty new", "x", ""},
		} {
			t.Run(tt.name, func(t *testing.T) {
				oldRanges, newRanges := wordDiff(tt.oldText, tt.newText)
				if len(oldRanges) != 0 || len(newRanges) != 0 {
					t.Errorf("ranges = %v, %v, want none", oldRanges, newRanges)
				}
			})
		}
	})

	t.Run("unicode rune offsets", func(t *testing.T) {
		oldText, newText := "中文 测试", "中文 变更"
		oldRanges, newRanges := wordDiff(oldText, newText)
		if got := rangeText(oldText, oldRanges); got != "测试" {
			t.Errorf("old emphasis = %q, want 测试", got)
		}
		if got := rangeText(newText, newRanges); got != "变更" {
			t.Errorf("new emphasis = %q, want 变更", got)
		}
	})

	t.Run("common punctuation stays unmarked", func(t *testing.T) {
		oldText, newText := "call(foo, bar)", "call(foo, baz)"
		oldRanges, newRanges := wordDiff(oldText, newText)
		if got := rangeText(oldText, oldRanges); got != "bar" {
			t.Errorf("old emphasis = %q, want bar", got)
		}
		if got := rangeText(newText, newRanges); got != "baz" {
			t.Errorf("new emphasis = %q, want baz", got)
		}
	})

	t.Run("merges adjacent unmatched tokens", func(t *testing.T) {
		oldText, newText := "p q keep xx yy", "p q keep zz"
		oldRanges, newRanges := wordDiff(oldText, newText)
		if len(oldRanges) != 1 {
			t.Fatalf("old ranges = %v, want one merged range", oldRanges)
		}
		if got := rangeText(oldText, oldRanges); got != "xx yy" {
			t.Errorf("old emphasis = %q, want xx yy", got)
		}
		if got := rangeText(newText, newRanges); got != "zz" {
			t.Errorf("new emphasis = %q, want zz", got)
		}
	})

	t.Run("large input guard", func(t *testing.T) {
		oldText := strings.Repeat("a ", 250) + "X"
		newText := strings.Repeat("a ", 250) + "Y"
		oldRanges, newRanges := wordDiff(oldText, newText)
		if len(oldRanges) != 0 || len(newRanges) != 0 {
			t.Errorf("ranges = %v, %v, want none above size guard", oldRanges, newRanges)
		}
	})
}
