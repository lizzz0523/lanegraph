package diff

import (
	"fmt"
	"strings"
)

// Document 是渲染后的 diff。
type Document struct {
	// Text 是带 ANSI 的展示文本，不含末尾换行。
	Text string
	// Rows 与 Text 的逻辑行一一对应。
	Rows []Row
	// Blocks 记录每个 hunk 在渲染文本中的标题块和内容范围。
	Blocks []Block
	// NewFile、DeletedFile 表示原始 diff 的旧/新侧是 /dev/null，即新建或删除文件。
	// 已跟踪文件被清空或原本为空时，某一侧没有内容行，但文件仍然存在。
	NewFile     bool
	DeletedFile bool
	// NewFileMode 是新建文件的权限（如 100755）；补丁里缺少它时 git 会按 100644 建文件。
	NewFileMode string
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
	// OldNoEOL、NewNoEOL 表示该侧内容末尾没有换行符，对应 diff 里的
	// "\ No newline at end of file"；生成补丁时缺少它会 apply 失败。
	OldNoEOL bool
	NewNoEOL bool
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

// TextForRows 把渲染行 [start,end] 整理成 "+++ 新版本 / --- 旧版本" 两段。
// 两个端点都包含；范围内没有 diff 内容时返回空串。
func (d Document) TextForRows(start, end int) string {
	var oldLines, newLines []string
	for _, line := range d.logicalRows(start, end) {
		row := d.Rows[line]
		if row.HasOld {
			oldLines = append(oldLines, row.Old)
		}
		if row.HasNew {
			newLines = append(newLines, row.New)
		}
	}
	if len(oldLines) == 0 && len(newLines) == 0 {
		return ""
	}

	out := make([]string, 0, len(newLines)+len(oldLines)+2)
	out = append(out, "+++")
	out = append(out, newLines...)
	out = append(out, "---")
	out = append(out, oldLines...)
	return strings.Join(out, "\n")
}

// LineRef 按文件行号标识一行改动；开不开 -w，同一行的行号和文本都不变。
type LineRef struct {
	// Old 为 true 表示旧侧（删除行），否则是新侧（新增行）。
	Old  bool
	No   int
	Text string
}

// LinesForRows 返回渲染行 [start,end] 中改动行的 LineRef；上下文行不收集。
// 左右对照里配对显示的修改行，新旧两侧都会收集。
func (d Document) LinesForRows(start, end int) []LineRef {
	var lines []LineRef
	for _, line := range d.logicalRows(start, end) {
		row := d.Rows[line]
		if row.HasOld && row.HasNew && row.Old == row.New {
			continue
		}
		if row.HasOld {
			lines = append(lines, LineRef{Old: true, No: row.OldNo, Text: row.Old})
		}
		if row.HasNew {
			lines = append(lines, LineRef{No: row.NewNo, Text: row.New})
		}
	}
	return lines
}

// PatchForLines 把 lines 对应的改动整理成 unified patch 文本。
// reverse 为 true 时新侧是索引内容（取消暂存），否则旧侧是索引内容（暂存）。
// 未选中的改动保持在索引侧：索引里有的行输出为上下文，没有的行直接略去。
// 左右对照会把一对删除/新增放在同一行，要精确按行生成补丁时应传入单栏的 Document。
// ok 为 false 表示 lines 里有找不到的行（diff 已经变化），或者没有可应用的改动。
func (d Document) PatchForLines(lines []LineRef, path string, reverse bool) (string, bool) {
	if len(d.Rows) == 0 || len(lines) == 0 || path == "" {
		return "", false
	}
	type lineKey struct {
		old bool
		no  int
	}
	wanted := make(map[lineKey]string, len(lines))
	for _, line := range lines {
		wanted[lineKey{line.Old, line.No}] = line.Text
	}

	selected := make(map[int]struct{})
	found := 0
	for _, line := range d.logicalRows(0, len(d.Rows)-1) {
		row := d.Rows[line]
		if row.HasOld && row.HasNew && row.Old == row.New {
			continue
		}
		if text, ok := wanted[lineKey{true, row.OldNo}]; ok && row.HasOld && text == row.Old {
			selected[line] = struct{}{}
			found++
		}
		if text, ok := wanted[lineKey{false, row.NewNo}]; ok && row.HasNew && text == row.New {
			selected[line] = struct{}{}
			found++
		}
	}
	if found < len(wanted) {
		return "", false
	}

	var hunks []string
	oldTotal, newTotal := 0, 0
	for _, block := range d.Blocks {
		if block.ContentEnd <= block.ContentStart {
			continue
		}

		var body []string
		oldStart, newStart := 0, 0
		oldCount, newCount := 0, 0
		changed := false
		for _, line := range d.logicalRows(block.ContentStart, block.ContentEnd-1) {
			row := d.Rows[line]
			_, picked := selected[line]
			if picked && !(row.HasOld && row.HasNew && row.Old == row.New) {
				changed = true
			}
			// 起始行取该侧第一条内容行；删除行不消耗新侧行号，
			// 所以第一条新侧行的 NewNo 就是 hunk 的 newStart，反之亦然。
			if oldStart == 0 && row.HasOld {
				oldStart = row.OldNo
			}
			if newStart == 0 && row.HasNew {
				newStart = row.NewNo
			}
			for _, out := range patchLines(row, picked, reverse) {
				body = append(body, out)
				switch out[0] {
				case ' ':
					oldCount++
					newCount++
				case '-':
					oldCount++
				case '+':
					newCount++
				}
			}
		}
		if !changed {
			continue
		}

		// 该侧原本没有内容行时 start 为 0；保留未选中的改动后生成了这一侧的
		// 上下文行（例如只暂存删除文件的一部分），行号要落在第 1 行。
		if oldStart == 0 && oldCount > 0 {
			oldStart = 1
		}
		if newStart == 0 && newCount > 0 {
			newStart = 1
		}
		oldTotal += oldCount
		newTotal += newCount
		hunks = append(hunks, fmt.Sprintf("@@ -%d,%d +%d,%d @@\n%s\n",
			oldStart, oldCount, newStart, newCount, strings.Join(body, "\n")))
	}
	if len(hunks) == 0 {
		return "", false
	}

	oldLabel, newLabel := "a/"+path, "b/"+path
	// 只有文件本身不存在时才写 /dev/null；否则 git 会把空文件当成新建或删除。
	if oldTotal == 0 && d.NewFile {
		oldLabel = "/dev/null"
	}
	if newTotal == 0 && d.DeletedFile {
		newLabel = "/dev/null"
	}
	// 新建文件的权限只能写在 git 扩展头里，需要带上 diff --git 行。
	var header string
	if oldLabel == "/dev/null" && d.NewFileMode != "" {
		header = "diff --git a/" + path + " b/" + path + "\nnew file mode " + d.NewFileMode + "\n"
	}
	return header + "--- " + oldLabel + "\n+++ " + newLabel + "\n" + strings.Join(hunks, ""), true
}

// logicalRows 返回 [start,end] 覆盖的逻辑行，折行续行归到首行，按出现顺序排列。
func (d Document) logicalRows(start, end int) []int {
	if len(d.Rows) == 0 {
		return nil
	}
	start = min(max(start, 0), len(d.Rows)-1)
	end = min(max(end, 0), len(d.Rows)-1)
	if start > end {
		start, end = end, start
	}

	var rows []int
	last := -1
	for line := start; line <= end; line++ {
		first := line
		if wrap := d.Rows[line].WrapOf; wrap >= 0 {
			first = wrap
		}
		if first == last {
			continue
		}
		last = first
		rows = append(rows, first)
	}
	return rows
}

// patchLines 把一行渲染文本转换成补丁行；picked 表示该行在选区里。
// 未选中的改动要保持在索引侧，索引里不存在的行直接略去。
func patchLines(row Row, picked, reverse bool) []string {
	switch {
	case row.HasOld && row.HasNew && row.Old == row.New:
		return withNoEOL([]string{" " + row.Old}, row.OldNoEOL || row.NewNoEOL)
	case row.HasOld && row.HasNew:
		// 左右对照里配对显示的修改行，新旧内容同时存在。
		if picked {
			lines := withNoEOL([]string{"-" + row.Old}, row.OldNoEOL)
			return withNoEOL(append(lines, "+"+row.New), row.NewNoEOL)
		}
		if reverse {
			return withNoEOL([]string{" " + row.New}, row.NewNoEOL)
		}
		return withNoEOL([]string{" " + row.Old}, row.OldNoEOL)
	case picked && row.HasOld:
		return withNoEOL([]string{"-" + row.Old}, row.OldNoEOL)
	case picked && row.HasNew:
		return withNoEOL([]string{"+" + row.New}, row.NewNoEOL)
	case row.HasOld && !reverse:
		return withNoEOL([]string{" " + row.Old}, row.OldNoEOL)
	case row.HasNew && reverse:
		return withNoEOL([]string{" " + row.New}, row.NewNoEOL)
	}
	return nil
}

// withNoEOL 在缺少末尾换行的行后追加 diff 标记；少了这一行补丁会 apply 失败。
func withNoEOL(lines []string, noEOL bool) []string {
	if !noEOL {
		return lines
	}
	return append(lines, `\ No newline at end of file`)
}
