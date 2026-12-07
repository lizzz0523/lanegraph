package diff

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"
)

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

// Render 把原始 unified diff 渲染成带 ANSI 颜色的文本。
func Render(input string, options Options) string {
	document := RenderDiff(input, options)
	if document.Text == "" {
		return ""
	}
	return document.Text + "\n"
}

// RenderDiff 把原始 unified diff 渲染成带行级结构的 Document。
// 没有可解析 hunk 时保留原文，Rows 和 Blocks 为空。
func RenderDiff(input string, options Options) Document {
	options = options.normalized()
	files := parseDiff(input)
	if len(files) == 0 {
		return Document{Text: strings.TrimRight(input, "\n")}
	}

	var b builder
	for _, file := range files {
		path := file.newPath
		if path == "" {
			path = file.oldPath
		}
		highlighter := newHighlighter(path)
		for _, diffHunk := range file.hunks {
			renderHunk(&b, diffHunk, highlighter, options)
		}
	}
	return Document{Text: b.String(), Rows: b.rows, Blocks: b.blocks}
}

func renderHunk(b *builder, hunk diffHunk, highlighter *highlighter, options Options) {
	block := Block{HeaderStart: len(b.rows)}
	divider := fgBorder + strings.Repeat("─", options.Width) + ansiReset
	b.writeRow(divider, Row{WrapOf: -1})
	renderHunkHeader(b, hunk, options.Width)
	b.writeRow(divider, Row{WrapOf: -1})
	block.HeaderEnd = len(b.rows)
	block.ContentStart = block.HeaderEnd

	if options.SideBySide {
		renderSideBySide(b, hunk, highlighter, options.Width)
	} else {
		renderUnified(b, hunk, highlighter, options.Width)
	}

	block.ContentEnd = len(b.rows)
	b.blocks = append(b.blocks, block)
}

func renderHunkHeader(b *builder, hunk diffHunk, width int) {
	used := uniseg.StringWidth(hunk.oldRange) + 1 + uniseg.StringWidth(hunk.newRange)
	if hunk.context != "" {
		used += 1 + uniseg.StringWidth(hunk.context)
	}

	line := b.beginRow()
	line.WriteString(fgHunk)
	line.WriteString(fgDeleted)
	line.WriteString(hunk.oldRange)
	line.WriteString(fgHunk)
	line.WriteString(" ")
	line.WriteString(fgInserted)
	line.WriteString(hunk.newRange)
	line.WriteString(fgHunk)
	if hunk.context != "" {
		line.WriteString(" ")
		line.WriteString(hunk.context)
	}
	if width > used {
		line.WriteString(strings.Repeat(" ", width-used))
	}
	line.WriteString(ansiReset)
	b.endRow(Row{WrapOf: -1})
}

type span struct {
	text string
	fg   string
	bg   string
}

func renderUnified(b *builder, hunk diffHunk, highlighter *highlighter, width int) {
	lnw := lineNoWidth(hunk)
	prefixWidth := lnw + 4
	contentWidth := width - prefixWidth
	if contentWidth < 1 {
		contentWidth = 1
	}

	for _, line := range hunk.lines {
		bg := lineBackground(line.kind)
		chunks := wrapSpans(highlighter.highlight(line.text, bg, line.emph), contentWidth)

		number, sign := line.oldNo, " "
		switch line.kind {
		case addedLine:
			number, sign = line.newNo, "+"
		case deletedLine:
			sign = "-"
		}

		first := -1
		for i, chunk := range chunks {
			row := Row{WrapOf: -1}
			if i == 0 {
				first = len(b.rows)
				switch line.kind {
				case contextLine:
					row.OldNo, row.NewNo = line.oldNo, line.newNo
					row.Old, row.New = line.text, line.text
					row.HasOld, row.HasNew = true, true
				case deletedLine:
					row.OldNo = line.oldNo
					row.Old, row.HasOld = line.text, true
				case addedLine:
					row.NewNo = line.newNo
					row.New, row.HasNew = line.text, true
				}
			} else {
				row.WrapOf = first
			}

			lineBuilder := b.beginRow()
			if i == 0 {
				writeLinePrefix(lineBuilder, number, sign, line.kind, lnw)
			} else {
				writeStyledCells(lineBuilder, lnw+4, " ", "", bg)
			}
			writeLineSpans(lineBuilder, chunk, contentWidth, bg)
			b.endRow(row)
		}
	}
}

func renderSideBySide(b *builder, hunk diffHunk, highlighter *highlighter, width int) {
	lnw := lineNoWidth(hunk)
	prefixWidth := lnw + 4
	contentWidth := (width - 2*prefixWidth) / 2
	if contentWidth < 1 {
		contentWidth = 1
	}

	for _, row := range pairLines(hunk) {
		oldBg, newBg := "", ""
		oldSign, newSign := " ", " "
		if row.old != nil {
			oldBg = lineBackground(row.old.kind)
			if row.old.kind == deletedLine {
				oldSign = "-"
			}
		}
		if row.new != nil {
			newBg = lineBackground(row.new.kind)
			if row.new.kind == addedLine {
				newSign = "+"
			}
		}

		var oldChunks, newChunks [][]span
		if row.old != nil {
			oldChunks = wrapSpans(highlighter.highlight(row.old.text, oldBg, row.old.emph), contentWidth)
		} else {
			oldChunks = [][]span{{}}
		}
		if row.new != nil {
			newChunks = wrapSpans(highlighter.highlight(row.new.text, newBg, row.new.emph), contentWidth)
		} else {
			newChunks = [][]span{{}}
		}

		first := -1
		for i := 0; i < max(len(oldChunks), len(newChunks)); i++ {
			var oldChunk, newChunk []span
			if i < len(oldChunks) {
				oldChunk = oldChunks[i]
			}
			if i < len(newChunks) {
				newChunk = newChunks[i]
			}

			meta := Row{WrapOf: -1}
			if i == 0 {
				first = len(b.rows)
				if row.old != nil {
					meta.OldNo = row.old.oldNo
					meta.Old, meta.HasOld = row.old.text, true
				}
				if row.new != nil {
					meta.NewNo = row.new.newNo
					meta.New, meta.HasNew = row.new.text, true
				}
			} else {
				meta.WrapOf = first
			}

			line := b.beginRow()
			switch {
			case row.old == nil:
				writeStyledCells(line, prefixWidth, "⢕", fgMuted, "")
			case i == 0:
				writeLinePrefix(line, row.old.oldNo, oldSign, row.old.kind, lnw)
			default:
				writeStyledCells(line, lnw+4, " ", "", oldBg)
			}
			if row.old == nil {
				writeStyledCells(line, contentWidth, "⢕", fgMuted, "")
			} else {
				writeLineSpans(line, oldChunk, contentWidth, oldBg)
			}

			switch {
			case row.new == nil:
				writeStyledCells(line, prefixWidth, "⢕", fgMuted, "")
			case i == 0:
				writeLinePrefix(line, row.new.newNo, newSign, row.new.kind, lnw)
			default:
				writeStyledCells(line, lnw+4, " ", "", newBg)
			}
			if row.new == nil {
				writeStyledCells(line, contentWidth, "⢕", fgMuted, "")
			} else {
				writeLineSpans(line, newChunk, contentWidth, newBg)
			}
			b.endRow(meta)
		}
	}
}

// writeLineSpans 写入一行的内容片段，并补齐到 width。
func writeLineSpans(line *strings.Builder, spans []span, width int, lineBg string) {
	used := 0
	for _, item := range spans {
		if item.text == "" {
			continue
		}
		background := item.bg
		if background == "" {
			background = lineBg
		}
		line.WriteString(item.fg)
		line.WriteString(background)
		line.WriteString(item.text)
		line.WriteString(ansiReset)
		used += uniseg.StringWidth(item.text)
	}
	if used < width {
		writeStyledCells(line, width-used, " ", "", lineBg)
	}
}

type cell struct {
	r  rune
	fg string
	bg string
}

func wrapSpans(spans []span, width int) [][]span {
	if width <= 0 {
		width = 1
	}

	var cells []cell
	for _, item := range spans {
		for _, r := range item.text {
			cells = append(cells, cell{r: r, fg: item.fg, bg: item.bg})
		}
	}
	if len(cells) == 0 {
		return [][]span{{}}
	}

	var chunks [][]span
	start := 0
	for start < len(cells) {
		used, end, lastSpace := 0, start, -1
		for end < len(cells) {
			w := uniseg.StringWidth(string(cells[end].r))
			if used+w > width {
				break
			}
			used += w
			if cells[end].r == ' ' {
				lastSpace = end
			}
			end++
		}
		if end == start {
			end = start + 1
		}
		if end < len(cells) && lastSpace > start {
			end = lastSpace
		}
		chunk := cells[start:end]
		var chunkSpans []span
		for i := 0; i < len(chunk); {
			j := i + 1
			for j < len(chunk) && chunk[j].fg == chunk[i].fg && chunk[j].bg == chunk[i].bg {
				j++
			}
			text := make([]rune, 0, j-i)
			for _, item := range chunk[i:j] {
				text = append(text, item.r)
			}
			chunkSpans = append(chunkSpans, span{text: string(text), fg: chunk[i].fg, bg: chunk[i].bg})
			i = j
		}
		chunks = append(chunks, chunkSpans)
		start = end
		for start < len(cells) && cells[start].r == ' ' {
			start++
		}
	}
	if len(chunks) == 0 {
		chunks = append(chunks, []span{})
	}
	return chunks
}

type diffRow struct {
	old *diffLine
	new *diffLine
}

func pairLines(hunk diffHunk) []diffRow {
	var rows []diffRow
	var deleted, added []*diffLine
	flush := func() {
		for i := 0; i < len(deleted) || i < len(added); i++ {
			var oldLine, newLine *diffLine
			if i < len(deleted) {
				oldLine = deleted[i]
			}
			if i < len(added) {
				newLine = added[i]
			}
			rows = append(rows, diffRow{old: oldLine, new: newLine})
		}
		deleted = nil
		added = nil
	}

	for i := range hunk.lines {
		line := &hunk.lines[i]
		switch line.kind {
		case contextLine:
			flush()
			rows = append(rows, diffRow{old: line, new: line})
		case deletedLine:
			if len(added) > 0 {
				flush()
			}
			deleted = append(deleted, line)
		case addedLine:
			added = append(added, line)
		}
	}
	flush()
	return rows
}

func lineNoWidth(hunk diffHunk) int {
	maxNo := 0
	for _, line := range hunk.lines {
		maxNo = max(maxNo, line.oldNo, line.newNo)
	}
	width := len(strconv.Itoa(maxNo))
	if width < 5 {
		width = 5
	}
	return width
}

func lineBackground(kind lineKind) string {
	switch kind {
	case deletedLine:
		return bgDeleted
	case addedLine:
		return bgInserted
	default:
		return ""
	}
}

func writeLinePrefix(line *strings.Builder, number int, sign string, kind lineKind, lnw int) {
	numberFg, numberBg, signFg := fgMuted, "", ""
	switch kind {
	case deletedLine:
		numberFg, numberBg, signFg = fgDeletedNo, bgDeletedNo, fgDeleted
	case addedLine:
		numberFg, numberBg, signFg = fgInsertedNo, bgInsertedNo, fgInserted
	}
	background := lineBackground(kind)

	line.WriteString(numberFg)
	line.WriteString(numberBg)
	line.WriteString(fmt.Sprintf("%*d", lnw, number))
	line.WriteString(ansiReset)
	line.WriteString(background)
	line.WriteString("  ")
	line.WriteString(signFg)
	line.WriteString(sign)
	line.WriteString(" ")
	line.WriteString(ansiReset)
}

// writeStyledCells 用 char 填满 width 个单元格，并套上指定的前景色和背景色。
func writeStyledCells(line *strings.Builder, width int, char, fg, bg string) {
	if width <= 0 {
		return
	}
	if fg == "" && bg == "" {
		line.WriteString(strings.Repeat(char, width))
		return
	}
	line.WriteString(fg)
	line.WriteString(bg)
	line.WriteString(strings.Repeat(char, width))
	line.WriteString(ansiReset)
}

// builder 在拼接渲染文本的同时记录每一行的来源。
type builder struct {
	text   strings.Builder
	rows   []Row
	blocks []Block
}

// beginRow 返回当前行要写入的缓冲区；调用方写完后必须调用 endRow。
func (b *builder) beginRow() *strings.Builder {
	return &b.text
}

// endRow 结束一行，追加换行并记录行元数据。
func (b *builder) endRow(row Row) {
	b.text.WriteByte('\n')
	b.rows = append(b.rows, row)
}

// writeRow 追加一整行文本，并记录该行元数据。
func (b *builder) writeRow(text string, row Row) {
	b.beginRow().WriteString(text)
	b.endRow(row)
}

// String 返回不含末尾换行的渲染文本。
func (b *builder) String() string {
	return strings.TrimSuffix(b.text.String(), "\n")
}
