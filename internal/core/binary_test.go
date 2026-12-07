package core

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// writePNG 生成指定尺寸的 PNG，用于二进制 diff 的尺寸断言。
func writePNG(t *testing.T, repo *testRepo, path string, width, height int) {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	repo.write(path, buf.String())
}

var ansiSGR = regexp.MustCompile("\x1b\\[[0-9;]*m")

// stripANSI 去掉 SGR 序列，便于断言摘要的纯文本内容。
func stripANSI(text string) string {
	return ansiSGR.ReplaceAllString(text, "")
}

func assertDiffContains(t *testing.T, diff string, wants ...string) {
	t.Helper()
	diff = stripANSI(diff)
	for _, want := range wants {
		if !strings.Contains(diff, want) {
			t.Errorf("diff %q does not contain %q", diff, want)
		}
	}
}

func TestIsBinaryDiff(t *testing.T) {
	tests := []struct {
		name string
		diff string
		want bool
	}{
		{
			name: "modified",
			diff: "diff --git a/a.png b/a.png\nindex 1..2 100644\nBinary files a/a.png and b/a.png differ\n",
			want: true,
		},
		{
			name: "added",
			diff: "diff --git a/a.png b/a.png\nnew file mode 100644\nindex 0000000..1234567\nBinary files /dev/null and b/a.png differ\n",
			want: true,
		},
		{
			name: "text content",
			diff: "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-Binary files a and b differ\n+Binary files c and d differ\n",
			want: false,
		},
		{
			name: "context line",
			diff: "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n Binary files a and b differ\n",
			want: false,
		},
		{name: "empty", diff: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isBinaryDiff(tt.diff); got != tt.want {
				t.Errorf("isBinaryDiff() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestFormatBinarySize(t *testing.T) {
	tests := []struct {
		size int64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.0 KiB"},
		{1536, "1.5 KiB"},
		{768298, "750.3 KiB"},
		{1048576, "1.0 MiB"},
		{3 * 1024 * 1024 * 1024, "3.0 GiB"},
	}

	for _, tt := range tests {
		if got := formatBinarySize(tt.size); got != tt.want {
			t.Errorf("formatBinarySize(%d) = %q, want %q", tt.size, got, tt.want)
		}
	}
}

func TestGitFileDiffBinary(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepo(t)

	writePNG(t, repo, "logo.png", 8, 6)
	first := repo.commit("add image")
	writePNG(t, repo, "logo.png", 4, 3)
	second := repo.commit("resize image")

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	latest, root := commits[0], commits[1]
	if latest.Hash != second || root.Hash != first {
		t.Fatalf("commits = %q, %q; want %q, %q", latest.Hash, root.Hash, second, first)
	}

	files, err := GitCommitFiles(ctx, repo.dir, latest, nil)
	if err != nil {
		t.Fatal(err)
	}
	change := changeFor(t, files, ScopeCommit, "logo.png")
	diff, err := GitFileDiff(ctx, repo.dir, latest, nil, change, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "size: ", "image: PNG 8x6 → PNG 4x3")
	for _, want := range []string{
		ansiBold + "Binary file" + ansiNormal,
		ansiDim + "size: " + ansiNormal,
		fgDeleted,
		fgInserted,
	} {
		if !strings.Contains(diff.Text, want) {
			t.Errorf("diff %q does not contain %q", diff.Text, want)
		}
	}

	// 根提交新增文件只有新侧信息，不应出现箭头。
	files, err = GitCommitFiles(ctx, repo.dir, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	added := changeFor(t, files, ScopeCommit, "logo.png")
	diff, err = GitFileDiff(ctx, repo.dir, root, nil, added, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "size: ", "image: PNG 8x6")
	if strings.Contains(diff.Text, "→") {
		t.Errorf("added binary diff should not have an arrow: %q", diff.Text)
	}
}

func TestGitLocalFileDiffBinary(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepo(t)

	writePNG(t, repo, "logo.png", 8, 6)
	repo.commit("add image")
	writePNG(t, repo, "logo.png", 4, 3)

	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	unstaged := changeFor(t, changes, ScopeUnstaged, "logo.png")
	diff, err := GitLocalFileDiff(ctx, repo.dir, unstaged, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "image: PNG 8x6 → PNG 4x3")

	repo.git("add", "logo.png")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	staged := changeFor(t, changes, ScopeStaged, "logo.png")
	diff, err = GitLocalFileDiff(ctx, repo.dir, staged, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "image: PNG 8x6 → PNG 4x3")

	// 未跟踪文件只有新侧信息。
	writePNG(t, repo, "other.png", 2, 2)
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	untracked := changeFor(t, changes, ScopeUntracked, "other.png")
	diff, err = GitLocalFileDiff(ctx, repo.dir, untracked, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "image: PNG 2x2")
	if strings.Contains(diff.Text, "→") {
		t.Errorf("untracked binary diff should not have an arrow: %q", diff.Text)
	}

	// 删除后的二进制只有旧侧信息。
	if err := os.Remove(filepath.Join(repo.dir, "logo.png")); err != nil {
		t.Fatal(err)
	}
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	deleted := changeFor(t, changes, ScopeUnstaged, "logo.png")
	diff, err = GitLocalFileDiff(ctx, repo.dir, deleted, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertDiffContains(t, diff.Text, "Binary file\n", "image: PNG 4x3")
	if strings.Contains(diff.Text, "→") {
		t.Errorf("deleted binary diff should not have an arrow: %q", diff.Text)
	}
}
