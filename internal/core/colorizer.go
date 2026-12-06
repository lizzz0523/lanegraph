package core

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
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
	// diff hunk 标题色，与 split-diffs 主题一致
	fgHunk = ansiFg(255, 221, 153)
	// diff 旧/新侧语义色
	fgDeleted  = ansiFg(204, 102, 102)
	fgInserted = ansiFg(102, 204, 102)
)

// DiffColorizer 是 diff 着色器。
type DiffColorizer uint8

const (
	ColorizerPrism     DiffColorizer = iota // prism
	ColorizerDelta                          // delta
	ColorizerSplitDiff                      // git-split-diffs
)

// detectDiffColorizers 按优先级探测 PATH 中可用的 diff 着色器；
// preferred 可用时排在最前，否则保持默认顺序。
func detectDiffColorizers(preferred DiffColorizer) []DiffColorizer {
	var colorizers []DiffColorizer
	if _, err := exec.LookPath("prism"); err == nil {
		colorizers = append(colorizers, ColorizerPrism)
	}
	if _, err := exec.LookPath("delta"); err == nil {
		colorizers = append(colorizers, ColorizerDelta)
	}
	if _, err := exec.LookPath("git-split-diffs"); err == nil {
		colorizers = append(colorizers, ColorizerSplitDiff)
	}

	if !slices.Contains(colorizers, preferred) {
		return colorizers
	}
	ordered := []DiffColorizer{preferred}
	for _, colorizer := range colorizers {
		if colorizer != preferred {
			ordered = append(ordered, colorizer)
		}
	}
	return ordered
}

// colorizeDiff 按 options.Colorizers 的顺序依次尝试为原始 diff 着色；
// 空 diff 无需着色，全部不可用时返回原始 diff 和错误，由调用方决定如何展示。
func colorizeDiff(ctx context.Context, diff string, options DiffOptions) (string, error) {
	// 空 diff 没有可着色的内容，也不应该因为缺少着色器而报错。
	if diff == "" {
		return "", nil
	}
	if len(options.Colorizers) == 0 {
		return diff, errors.New("no diff colorizer available")
	}

	var err error
	for _, colorizer := range options.Colorizers {
		var output string
		switch colorizer {
		case ColorizerSplitDiff:
			output, err = colorizeSplitDiff(ctx, diff, options)
		case ColorizerDelta:
			output, err = colorizeDeltaDiff(ctx, diff, options)
		case ColorizerPrism:
			output, err = colorizePrismDiff(ctx, diff, options)
		default:
			continue
		}
		if err == nil {
			return output, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
	}
	return diff, err
}
