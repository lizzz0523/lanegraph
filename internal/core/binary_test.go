package core

import (
	"bytes"
	"context"
	"image"
	"image/color"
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

func TestBinaryDiffImageMetadataAndPreview(t *testing.T) {
	ctx := context.Background()
	repo := newTestRepo(t)

	// 纯二进制非图片文件不应填充 Image。
	repo.write("blob.bin", "\x00\x01\x02\x03\x04")
	repo.commit("add bin")
	repo.write("blob.bin", "\x00\x01\x02\x03\x05")
	changes, err := GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	binDiff, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "blob.bin"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if binDiff.Image != nil {
		t.Fatalf("non-image binary diff.Image = %+v, want nil", binDiff.Image)
	}

	// commit 修改图片：Old 和 New 都应有元数据、Key 不同且能 LoadPreview。
	writePNG(t, repo, "pic.png", 12, 8)
	repo.commit("add pic")
	writePNG(t, repo, "pic.png", 6, 4)
	second := repo.commit("update pic")

	commits, err := GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if commits[0].Hash != second {
		t.Fatalf("latest hash = %q, want %q", commits[0].Hash, second)
	}
	files, err := GitCommitFiles(ctx, repo.dir, commits[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	cd, err := GitFileDiff(ctx, repo.dir, commits[0], nil, changeFor(t, files, ScopeCommit, "pic.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cd.Image == nil || cd.Image.Old == nil || cd.Image.New == nil {
		t.Fatalf("modified commit image diff = %+v, want both Old and New", cd.Image)
	}
	if cd.Image.Old.Key == "" || cd.Image.New.Key == "" || cd.Image.Old.Key == cd.Image.New.Key {
		t.Errorf("keys = (%q, %q), want distinct non-empty", cd.Image.Old.Key, cd.Image.New.Key)
	}
	if cd.Image.Old.Width != 12 || cd.Image.Old.Height != 8 || cd.Image.New.Width != 6 || cd.Image.New.Height != 4 {
		t.Errorf("dims = (%dx%d, %dx%d), want (12x8, 6x4)", cd.Image.Old.Width, cd.Image.Old.Height, cd.Image.New.Width, cd.Image.New.Height)
	}
	imgOld, err := cd.Image.Old.LoadPreview(ctx)
	if err != nil {
		t.Fatalf("Old.LoadPreview: %v", err)
	}
	if imgOld.Bounds().Dx() != 12 || imgOld.Bounds().Dy() != 8 {
		t.Errorf("loaded old bounds = %v, want 12x8", imgOld.Bounds())
	}

	// worktree 图片修改后 Key 必须变化；未修改时保持不变。
	writePNG(t, repo, "pic.png", 10, 10)
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	ld1, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "pic.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ld1Again, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "pic.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ld1.Image.Key() != ld1Again.Image.Key() {
		t.Errorf("unchanged worktree keys differ: %q vs %q", ld1.Image.Key(), ld1Again.Image.Key())
	}
	writePNG(t, repo, "pic.png", 14, 14)
	ld2, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "pic.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ld1.Image.New.Key == ld2.Image.New.Key {
		t.Errorf("changed worktree key stayed %q", ld1.Image.New.Key)
	}

	// 新增（根提交）、未跟踪、暂存、删除、重命名图片均应正确填充 Image 对应侧。
	writePNG(t, repo, "added.png", 3, 2)
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	untrackedDiff, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUntracked, "added.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if untrackedDiff.Image == nil || untrackedDiff.Image.Old != nil || untrackedDiff.Image.New == nil {
		t.Errorf("untracked diff.Image = %+v, want only New", untrackedDiff.Image)
	}

	repo.git("add", "added.png")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	stagedAddDiff, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeStaged, "added.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stagedAddDiff.Image == nil || stagedAddDiff.Image.Old != nil || stagedAddDiff.Image.New == nil {
		t.Errorf("staged added diff.Image = %+v, want only New", stagedAddDiff.Image)
	}
	repo.commit("add added.png")

	// 暂存修改：Old 和 New 都是 git spec。
	writePNG(t, repo, "added.png", 5, 4)
	repo.git("add", "added.png")
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	stagedModDiff, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeStaged, "added.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if stagedModDiff.Image == nil || stagedModDiff.Image.Old == nil || stagedModDiff.Image.New == nil {
		t.Errorf("staged modified diff.Image = %+v, want both Old and New", stagedModDiff.Image)
	} else if stagedModDiff.Image.Old.Key == stagedModDiff.Image.New.Key {
		t.Errorf("staged modified keys should differ: %q", stagedModDiff.Image.Old.Key)
	} else if _, err := stagedModDiff.Image.New.LoadPreview(ctx); err != nil {
		t.Errorf("staged modified New.LoadPreview: %v", err)
	}

	// 删除：仅 Old 非 nil。
	if err := os.Remove(filepath.Join(repo.dir, "added.png")); err != nil {
		t.Fatal(err)
	}
	changes, err = GitLocalChanges(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	delDiff, err := GitLocalFileDiff(ctx, repo.dir, changeFor(t, changes, ScopeUnstaged, "added.png"), DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if delDiff.Image == nil || delDiff.Image.Old == nil || delDiff.Image.New != nil {
		t.Errorf("deleted diff.Image = %+v, want only Old", delDiff.Image)
	}

	// 重命名并微调（确保 git -M 识别为 R 且输出 Binary files ... differ）：两侧都存在。
	// 先写一张带渐变的大图使微调 1 像素仍保持高相似度，git 才会判定为 Rxx。
	var bigBuf bytes.Buffer
	bigImg := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			bigImg.SetRGBA(x, y, color.RGBA{R: uint8(x * 4), G: uint8(y * 4), B: uint8((x + y) * 2), A: 255})
		}
	}
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&bigBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	repo.write("orig.png", bigBuf.String())
	repo.commit("add orig.png")

	bigImg.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	bigBuf.Reset()
	if err := enc.Encode(&bigBuf, bigImg); err != nil {
		t.Fatal(err)
	}
	repo.git("mv", "orig.png", "renamed.png")
	repo.write("renamed.png", bigBuf.String())
	renameCommitHash := repo.commit("rename png")
	commits, err = GitCommits(ctx, repo.dir)
	if err != nil {
		t.Fatal(err)
	}
	if commits[0].Hash != renameCommitHash {
		t.Fatalf("latest hash = %q, want %q", commits[0].Hash, renameCommitHash)
	}
	files, err = GitCommitFiles(ctx, repo.dir, commits[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	renChange := changeFor(t, files, ScopeCommit, "renamed.png")
	if !strings.HasPrefix(renChange.Status, "R") {
		t.Fatalf("expected rename status Rxx, got %+v", renChange)
	}
	renDiff, err := GitFileDiff(ctx, repo.dir, commits[0], nil, renChange, DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if renDiff.Image == nil || renDiff.Image.Old == nil || renDiff.Image.New == nil {
		t.Errorf("renamed commit diff.Image = %+v, want both Old and New", renDiff.Image)
	}
}
