package core

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

func BenchmarkColorizer(b *testing.B) {
	colorizers := []struct {
		name    string
		command string
		run     func(context.Context, string, DiffOptions) (string, error)
	}{
		{"prism", "prism", colorizePrismDiff},
		{"split-diffs", "git-split-diffs", colorizeSplitDiff},
		{"delta", "delta", colorizeDeltaDiff},
	}
	sizes := []struct {
		name  string
		pairs int
	}{
		{"small", 10},
		{"large", 2000},
	}
	layouts := []struct {
		name       string
		sideBySide bool
	}{
		{"unified", false},
		{"side-by-side", true},
	}

	ctx := context.Background()
	for _, colorizer := range colorizers {
		b.Run(colorizer.name, func(b *testing.B) {
			if _, err := exec.LookPath(colorizer.command); err != nil {
				b.Skipf("%s not found in PATH", colorizer.command)
			}
			for _, size := range sizes {
				for _, layout := range layouts {
					b.Run(size.name+"/"+layout.name, func(b *testing.B) {
						diff := benchmarkDiff(size.pairs)
						options := DiffOptions{Width: 120, SideBySide: layout.sideBySide}

						// 先跑一次，避免把 split-diffs 首次写入主题文件的开销算进结果。
						if _, err := colorizer.run(ctx, diff, options); err != nil {
							b.Fatalf("%s warmup error: %v", colorizer.name, err)
						}

						b.ReportAllocs()
						b.SetBytes(int64(len(diff)))
						b.ResetTimer()
						for i := 0; i < b.N; i++ {
							if _, err := colorizer.run(ctx, diff, options); err != nil {
								b.Fatalf("%s error: %v", colorizer.name, err)
							}
						}
					})
				}
			}
		})
	}
}

func benchmarkDiff(pairs int) string {
	var b strings.Builder
	b.WriteString("diff --git a/bench.go b/bench.go\n")
	b.WriteString("index 1111111..2222222 100644\n")
	b.WriteString("--- a/bench.go\n")
	b.WriteString("+++ b/bench.go\n")
	fmt.Fprintf(&b, "@@ -1,%d +1,%d @@\n", pairs, pairs)
	for i := 0; i < pairs; i++ {
		fmt.Fprintf(&b, "-\tvalue := oldLine%d()\n", i)
		fmt.Fprintf(&b, "+\tvalue := newLine%d()\n", i)
	}
	return b.String()
}
