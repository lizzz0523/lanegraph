package diff

import "strings"

// Document 是渲染后的 diff。
type Document struct {
	// Text 是带 ANSI 的展示文本，不含末尾换行。
	Text string
	// Rows 与 Text 的逻辑行一一对应。
	Rows []Row
	// Blocks 记录每个 hunk 在渲染文本中的标题块和内容范围。
	Blocks []Block
}

// Row 描述一行渲染文本的来源。
type Row struct {
	// OldNo、NewNo 是旧/新版本行号；0 表示该侧不存在。
	OldNo int
	NewNo int
	// Old、New 是这一行对应的完整旧/新内容；折行续行留空。
	Old string
	New string
	// HasOld、HasNew 表示该侧是否存在内容。
	HasOld bool
	HasNew bool
	// WrapOf 是折行续行指向的首个物理行；不是续行时为 -1。
	WrapOf int
}

// Block 是一个 hunk 在渲染文本中的行范围，范围为左闭右开。
type Block struct {
	// HeaderStart、HeaderEnd 是标题块：上分隔线 + 标题（含折行）+ 下分隔线。
	HeaderStart int
	HeaderEnd   int
	// ContentStart、ContentEnd 是 diff 内容行。
	ContentStart int
	ContentEnd   int
}

// FormatRows 把渲染行 [start,end] 整理成 "+++ 新版本 / --- 旧版本" 两段。
// 两个端点都包含；ok 为 false 表示范围内没有 diff 内容。
func (d Document) FormatRows(start, end int) (string, bool) {
	if len(d.Rows) == 0 {
		return "", false
	}
	start = min(max(start, 0), len(d.Rows)-1)
	end = min(max(end, 0), len(d.Rows)-1)
	if start > end {
		start, end = end, start
	}

	var oldLines, newLines []string
	seen := make(map[int]struct{})
	for line := start; line <= end; line++ {
		// 折行续行归到首行，保证同一逻辑行只输出一次。
		first := line
		if wrap := d.Rows[line].WrapOf; wrap >= 0 {
			first = wrap
		}
		if _, ok := seen[first]; ok {
			continue
		}
		seen[first] = struct{}{}

		row := d.Rows[first]
		if row.HasOld {
			oldLines = append(oldLines, row.Old)
		}
		if row.HasNew {
			newLines = append(newLines, row.New)
		}
	}
	if len(oldLines) == 0 && len(newLines) == 0 {
		return "", false
	}

	out := make([]string, 0, len(newLines)+len(oldLines)+2)
	out = append(out, "+++")
	out = append(out, newLines...)
	out = append(out, "---")
	out = append(out, oldLines...)
	return strings.Join(out, "\n"), true
}
