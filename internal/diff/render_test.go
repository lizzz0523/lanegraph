package diff

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"
)

var ansiPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func plain(s string) string {
	return ansiPattern.ReplaceAllString(s, "")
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

	out := plain(Render(input, Options{Width: 40}))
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

	out := plain(Render(input, Options{Width: 60, SideBySide: true}))
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if got := uniseg.StringWidth(line); got != 60 {
			t.Errorf("line width = %d, want 60: %q", got, line)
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
