package core

import (
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/diff"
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

// binaryDiff 返回二进制变更的纯文本摘要，颜色由 TUI 统一处理；
// 至少一侧是可识别图片时，同时填充 Image 字段供终端图片预览使用。
// 大小和图片信息都是尽力读取，失败时省略对应字段，不影响 diff 展示。
func binaryDiff(ctx context.Context, repo string, change FileChange, old, new binarySide) Diff {
	switch {
	case change.Status == "?" || strings.HasPrefix(change.Status, "A"):
		old = binarySide{}
	case strings.HasPrefix(change.Status, "D"):
		new = binarySide{}
	}

	oldInfo := inspectBinarySide(ctx, repo, old)
	newInfo := inspectBinarySide(ctx, repo, new)

	var b strings.Builder
	b.WriteString(ansiBold + "Binary file" + ansiNormal + "\n")
	if line := joinBinarySides(oldInfo.sizeLabel(), newInfo.sizeLabel(), oldInfo.hasSize, newInfo.hasSize); line != "" {
		b.WriteString(ansiDim + "size: " + ansiNormal)
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if line := joinBinarySides(oldInfo.imageLabel(), newInfo.imageLabel(), oldInfo.hasImage, newInfo.hasImage); line != "" {
		b.WriteString(ansiDim + "image: " + ansiNormal)
		b.WriteString(line)
		b.WriteByte('\n')
	}

	result := Diff{
		Document: diff.Document{Text: strings.TrimSuffix(b.String(), "\n")},
	}
	if oldInfo.hasImage || newInfo.hasImage {
		result.Image = &ImageDiff{
			Old: oldInfo.imageSide(repo),
			New: newInfo.imageSide(repo),
		}
	}
	return result
}

type binarySideInfo struct {
	side     binarySide
	size     int64
	hasSize  bool
	key      string
	format   string
	width    int
	height   int
	hasImage bool
}

func (info binarySideInfo) sizeLabel() string {
	if !info.hasSize {
		return ""
	}
	return formatBinarySize(info.size)
}

func (info binarySideInfo) imageLabel() string {
	if !info.hasImage {
		return ""
	}
	return fmt.Sprintf("%s %dx%d", strings.ToUpper(info.format), info.width, info.height)
}

func (info binarySideInfo) imageSide(repo string) *ImageSide {
	if !info.hasImage {
		return nil
	}
	size := info.size
	if !info.hasSize {
		size = -1
	}
	key := info.key
	if key == "" {
		if info.side.worktree != "" {
			key = "wt:" + info.side.worktree
		} else {
			key = "git:" + info.side.spec
		}
	}
	return &ImageSide{
		Repo:     repo,
		Spec:     info.side.spec,
		Worktree: info.side.worktree,
		Key:      key,
		Format:   info.format,
		Width:    info.width,
		Height:   info.height,
		Size:     size,
	}
}

func inspectBinarySide(ctx context.Context, repo string, side binarySide) binarySideInfo {
	size, key, hasSize := binarySideMeta(ctx, repo, side)
	format, width, height, hasImage := binarySideImage(ctx, repo, side)
	return binarySideInfo{
		side:     side,
		size:     size,
		hasSize:  hasSize,
		key:      key,
		format:   format,
		width:    width,
		height:   height,
		hasImage: hasImage,
	}
}

// joinBinarySides 拼出 old → new，缺一侧时只显示存在的一侧。
func joinBinarySides(old, new string, hasOld, hasNew bool) string {
	switch {
	case hasOld && hasNew:
		return fgDeleted + old + ansiDefaultFg + " → " + fgInserted + new + ansiDefaultFg
	case hasNew:
		return fgInserted + new + ansiDefaultFg
	case hasOld:
		return fgDeleted + old + ansiDefaultFg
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

// binarySideMeta 读取一侧的字节数与内容指纹；读取失败时 ok 为 false。
func binarySideMeta(ctx context.Context, repo string, side binarySide) (int64, string, bool) {
	switch {
	case side.worktree != "":
		info, err := os.Stat(filepath.Join(repo, side.worktree))
		if err != nil || info.IsDir() {
			return 0, "", false
		}
		key := fmt.Sprintf("wt:%s:%d:%d", side.worktree, info.Size(), info.ModTime().UnixNano())
		return info.Size(), key, true
	case side.spec != "":
		cmd := exec.CommandContext(ctx, "git", "cat-file", "--batch-check=%(objectname) %(objectsize)")
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader(side.spec + "\n")
		output, err := cmd.Output()
		if err != nil {
			return 0, "", false
		}
		line := strings.TrimSpace(string(output))
		oid, sizeText, ok := strings.Cut(line, " ")
		if !ok || oid == "" || strings.HasSuffix(line, " missing") {
			return 0, "", false
		}
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil {
			return 0, "", false
		}
		return size, "git:" + oid, true
	default:
		return 0, "", false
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
