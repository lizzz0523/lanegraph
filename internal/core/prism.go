package core

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// colorizePrismDiff 把原始 diff 交给 prism 着色。
func colorizePrismDiff(ctx context.Context, diff string, options DiffOptions) (string, error) {
	width := options.Width
	if width <= 0 {
		width = 80
	}
	args := []string{fmt.Sprintf("--width=%d", width)}
	if options.SideBySide {
		args = append(args, "--side-by-side")
	}

	cmd := exec.CommandContext(ctx, "prism", args...)
	cmd.Stdin = strings.NewReader(diff)
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("prism error: %w", err)
	}
	return string(output), nil
}
