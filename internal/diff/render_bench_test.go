package diff

import (
	"fmt"
	"strings"
	"testing"
)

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

func BenchmarkRenderDiff(b *testing.B) {
	input := benchmarkDiff(2000)
	for _, layout := range []struct {
		name       string
		sideBySide bool
	}{
		{"unified", false},
		{"side-by-side", true},
	} {
		b.Run(layout.name, func(b *testing.B) {
			options := Options{Width: 120, SideBySide: layout.sideBySide}
			b.ReportAllocs()
			b.SetBytes(int64(len(input)))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				doc := RenderDiff(input, options)
				if len(doc.Rows) == 0 {
					b.Fatal("RenderDiff returned no rows")
				}
			}
		})
	}
}
