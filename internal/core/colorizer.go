package core

import (
	"fmt"

	"github.com/lizzz0523/lanegraph/internal/diff"
)

func ansiFg(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

// 通用 ANSI 属性
const (
	ansiBold      = "\x1b[1m"
	ansiDim       = "\x1b[2m"
	ansiNormal    = "\x1b[22m" // 关闭 bold/dim
	ansiDefaultFg = "\x1b[39m"
)

// diff 展示使用的 ANSI 序列；旧/新色与主题里删除行、新增行的前景色一致。
var (
	fgDeleted  = ansiFg(204, 102, 102)
	fgInserted = ansiFg(102, 204, 102)
)

// Diff 是渲染后的 diff：Text 用于展示，Rows 和 Blocks 保存行级结构。
type Diff = diff.Document

// Block 是一个 hunk 在渲染文本中的行范围。
type Block = diff.Block

// colorizeDiff 用内置渲染器为原始 diff 着色；空 diff 无需渲染。
func colorizeDiff(text string, options DiffOptions) (Diff, error) {
	if text == "" {
		return Diff{}, nil
	}
	return diff.RenderDiff(text, diff.Options{
		Width:      options.Width,
		SideBySide: options.SideBySide,
	}), nil
}
