package core

import (
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// binarySide 描述二进制 diff 一侧的内容来源：
// spec 是 git 对象表达式（如 "HEAD:a.png"、":a.png"），worktree 是工作区相对路径；
// 两者都为空表示该侧不存在（新增或删除）。
type binarySide struct {
	spec     string
	worktree string
}

// isBinaryDiff 判断原始 diff 中是否有二进制文件提示。
// diff 命令固定使用英文环境，这里只匹配 git 的原始提示。
func isBinaryDiff(diff string) bool {
	for line := range strings.Lines(diff) {
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "Binary files ") && strings.HasSuffix(line, " differ") {
			return true
		}
	}
	return false
}

// commitBinarySides 返回 commit diff 两侧的对象来源；根提交没有旧侧。
func commitBinarySides(commit Commit, compare *Commit, change FileChange) (binarySide, binarySide) {
	oldPath := change.Path
	if change.OldPath != "" {
		oldPath = change.OldPath
	}

	var old binarySide
	if base := commit.diffBase(compare); base != "" {
		old.spec = base + ":" + oldPath
	}
	return old, binarySide{spec: commit.Hash + ":" + change.Path}
}

// localBinarySides 返回本地变更两侧的对象来源，索引侧用 ":" 前缀读取暂存内容。
func localBinarySides(change FileChange) (binarySide, binarySide) {
	oldPath := change.Path
	if change.OldPath != "" {
		oldPath = change.OldPath
	}

	switch change.Scope {
	case ScopeStaged:
		return binarySide{spec: "HEAD:" + oldPath}, binarySide{spec: ":" + change.Path}
	case ScopeUnstaged:
		return binarySide{spec: ":" + oldPath}, binarySide{worktree: change.Path}
	case ScopeUntracked:
		return binarySide{}, binarySide{worktree: change.Path}
	default:
		return binarySide{}, binarySide{}
	}
}

// binaryDiffSummary 返回二进制变更的纯文本摘要，颜色由 TUI 统一处理。
// 大小和图片信息都是尽力读取，失败时省略对应字段，不影响 diff 展示。
func binaryDiffSummary(ctx context.Context, repo string, change FileChange, old, new binarySide) string {
	switch {
	case change.Status == "?" || strings.HasPrefix(change.Status, "A"):
		old = binarySide{}
	case strings.HasPrefix(change.Status, "D"):
		new = binarySide{}
	}

	oldSize, hasOldSize := binarySideSize(ctx, repo, old)
	newSize, hasNewSize := binarySideSize(ctx, repo, new)
	oldFormat, oldWidth, oldHeight, hasOldImage := binarySideImage(ctx, repo, old)
	newFormat, newWidth, newHeight, hasNewImage := binarySideImage(ctx, repo, new)

	var oldSizeLabel, newSizeLabel string
	if hasOldSize {
		oldSizeLabel = formatBinarySize(oldSize)
	}
	if hasNewSize {
		newSizeLabel = formatBinarySize(newSize)
	}

	var oldImageLabel, newImageLabel string
	if hasOldImage {
		oldImageLabel = fmt.Sprintf("%s %dx%d", strings.ToUpper(oldFormat), oldWidth, oldHeight)
	}
	if hasNewImage {
		newImageLabel = fmt.Sprintf("%s %dx%d", strings.ToUpper(newFormat), newWidth, newHeight)
	}

	var b strings.Builder
	b.WriteString(ansiBold + "Binary file" + ansiNormal + "\n")
	if line := joinBinarySides(oldSizeLabel, newSizeLabel, hasOldSize, hasNewSize); line != "" {
		b.WriteString(ansiDim + "size: " + ansiNormal)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if line := joinBinarySides(oldImageLabel, newImageLabel, hasOldImage, hasNewImage); line != "" {
		b.WriteString(ansiDim + "image: " + ansiNormal)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// joinBinarySides 拼出 old → new，缺一侧时只显示存在的一侧。
func joinBinarySides(old, new string, hasOld, hasNew bool) string {
	switch {
	case hasOld && hasNew:
		return diffDeletedFg + old + ansiDefaultFg + " → " + diffInsertedFg + new + ansiDefaultFg
	case hasNew:
		return diffInsertedFg + new + ansiDefaultFg
	case hasOld:
		return diffDeletedFg + old + ansiDefaultFg
	default:
		return ""
	}
}

// formatBinarySize 返回便于阅读的二进制文件大小；1024 进制，1 KiB 以上保留一位小数。
func formatBinarySize(size int64) string {
	units := []string{"B", "KiB", "MiB", "GiB"}
	value := float64(size)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", size)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// binarySideSize 读取一侧的字节数；读取失败时 ok 为 false。
func binarySideSize(ctx context.Context, repo string, side binarySide) (int64, bool) {
	switch {
	case side.worktree != "":
		info, err := os.Stat(filepath.Join(repo, side.worktree))
		if err != nil || info.IsDir() {
			return 0, false
		}
		return info.Size(), true
	case side.spec != "":
		output, err := gitOutputTrimmed(ctx, repo, "cat-file", "-s", side.spec)
		if err != nil {
			return 0, false
		}
		size, err := strconv.ParseInt(output, 10, 64)
		if err != nil {
			return 0, false
		}
		return size, true
	default:
		return 0, false
	}
}

// binarySideImage 只读取文件头，返回格式和宽高；不是图片或读取失败时 ok 为 false。
func binarySideImage(ctx context.Context, repo string, side binarySide) (string, int, int, bool) {
	switch {
	case side.worktree != "":
		file, err := os.Open(filepath.Join(repo, side.worktree))
		if err != nil {
			return "", 0, 0, false
		}
		defer file.Close()
		return decodeImageConfig(file)
	case side.spec != "":
		return decodeGitImageConfig(ctx, repo, side.spec)
	default:
		return "", 0, 0, false
	}
}

func decodeImageConfig(reader io.Reader) (string, int, int, bool) {
	config, format, err := image.DecodeConfig(reader)
	if err != nil {
		return "", 0, 0, false
	}
	return format, config.Width, config.Height, true
}

// decodeGitImageConfig 从 git 对象流式读取文件头，避免把大文件整个读入内存。
func decodeGitImageConfig(ctx context.Context, repo, spec string) (string, int, int, bool) {
	cmd := exec.CommandContext(ctx, "git", "cat-file", "blob", spec)
	cmd.Dir = repo
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", 0, 0, false
	}
	if err := cmd.Start(); err != nil {
		return "", 0, 0, false
	}

	format, width, height, ok := decodeImageConfig(stdout)
	// 先关闭读端再 Wait，否则 cat-file 可能阻塞在写满的管道上。
	stdout.Close()
	_ = cmd.Wait()
	return format, width, height, ok
}
