package core

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/mattn/go-runewidth"
)

// colorizeDeltaDiff 把原始 diff 交给 git-delta 着色。
// side-by-side 使用固定宽度（面板内宽）并无限折行以完整展示内容，其余情况保持 variable 宽度。
func colorizeDeltaDiff(ctx context.Context, diff string, options DiffOptions) (string, error) {
	args := []string{
		"--paging=never", "--no-gitconfig", "--true-color=always",
		"--syntax-theme=Visual Studio Dark+",
		"--line-numbers", "--file-style=omit",
		// 保留原始 hunk 标题，加上与 split-diffs 一致的分隔线
		"--hunk-header-style=raw",
		"--hunk-header-decoration-style=#fff1d6 dim ul ol",
		"--whitespace-error-style=magenta dim",
		"--line-numbers-left-style=gray",
		"--line-numbers-right-style=gray",
		"--line-numbers-zero-style=gray",
		"--inline-hint-style=gray",
		// 压暗 +/− 行的整行底色；强调片段使用 split-diffs 的词级配色
		"--minus-style=syntax \"#3b2323\"",
		"--plus-style=syntax \"#20352a\"",
		"--minus-emph-style=#ffcccc \"#901011\"",
		"--plus-emph-style=#ccffcc \"#006000\"",
	}
	if options.SideBySide {
		width := options.Width
		if width <= 0 {
			width = 80
		}
		args = append(args,
			"--side-by-side",
			fmt.Sprintf("--width=%d", width),
			"--wrap-max-lines=unlimited",
		)
	} else {
		args = append(args, "--width=variable")
	}

	cmd := exec.CommandContext(ctx, "delta", args...)
	cmd.Stdin = strings.NewReader(diff)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git-delta error: %w", err)
	}
	return rewriteDeltaOutput(string(output), options.Width), nil
}

var (
	// deltaHunkHeader 匹配 delta --hunk-header-style=raw 输出的原始 hunk 标题。
	deltaHunkHeader = regexp.MustCompile(`^@@ (-[^ ]+) (\+[^ ]+)(.*)$`)
	// deltaHunkDecoration 匹配 hunk 标题上下的分隔线。
	deltaHunkDecoration = regexp.MustCompile(`^(\x1b\[[0-9;]*m)?(─+)(\x1b\[[0-9;]*m)?$`)
)

// rewriteDeltaOutput 去掉 delta 在 hunk 前多出的空行，
// 并给原始 hunk 标题补上 split-diffs 的标题色，旧/新范围分别着红/绿。
// split-diffs 的 hunk 标题和分隔线会铺满整个面板宽度，这里按面板内宽补齐。
func rewriteDeltaOutput(output string, width int) string {
	lines := strings.Split(strings.TrimLeft(output, "\n"), "\n")

	out := make([]string, 0, len(lines))
	for i, line := range lines {
		// delta 在每个 hunk 前输出一个空行，split-diffs 没有这个间隔。
		if line == "" && i+1 < len(lines) {
			next := lines[i+1]
			if deltaHunkDecoration.MatchString(next) || strings.HasPrefix(next, "@@") {
				continue
			}
		}

		if match := deltaHunkDecoration.FindStringSubmatch(line); match != nil {
			if width > 0 {
				line = match[1] + strings.Repeat("─", width) + match[3]
			}
			out = append(out, line)
			continue
		}

		var styled string
		if match := deltaHunkHeader.FindStringSubmatch(line); match != nil {
			styled = rewriteDeltaHunkHeader(match)
		} else if strings.HasPrefix(line, "@@") {
			styled = diffHeaderFg + line
		} else {
			out = append(out, line)
			continue
		}
		if padding := width - runewidth.StringWidth(line); padding > 0 {
			styled += strings.Repeat(" ", padding)
		}
		out = append(out, styled+ansiDefaultFg)
	}
	return strings.Join(out, "\n")
}

// rewriteDeltaHunkHeader 给 delta 的原始 hunk 标题着色，
// 旧/新范围分别着红/绿；结尾 reset 由调用方统一追加。
func rewriteDeltaHunkHeader(match []string) string {
	var b strings.Builder
	b.WriteString(diffHeaderFg)
	b.WriteString(diffDeletedFg)
	b.WriteString(match[1])
	b.WriteString(diffHeaderFg)
	b.WriteString(" ")
	b.WriteString(diffInsertedFg)
	b.WriteString(match[2])
	b.WriteString(diffHeaderFg)
	b.WriteString(strings.TrimPrefix(match[3], " @@"))
	return b.String()
}
