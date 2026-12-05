package diff

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rivo/uniseg"
)

// Render 把原始 unified diff 渲染成带 ANSI 颜色的文本。
func Render(input string, options Options) string {
	options = options.normalized()
	files := parseDiff(input)
	if len(files) == 0 {
		return input
	}

	var b strings.Builder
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
	return b.String()
}

func renderHunk(b *strings.Builder, hunk diffHunk, highlighter *highlighter, options Options) {
	divider := fgBorder + strings.Repeat("─", options.Width) + ansiReset + "\n"
	b.WriteString(divider)
	renderHunkHeader(b, hunk, options.Width)
	b.WriteString(divider)

	if options.SideBySide {
		renderSideBySide(b, hunk, highlighter, options.Width)
	} else {
		renderUnified(b, hunk, highlighter, options.Width)
	}
}

func renderHunkHeader(b *strings.Builder, hunk diffHunk, width int) {
	used := uniseg.StringWidth(hunk.oldRange) + 1 + uniseg.StringWidth(hunk.newRange)
	if hunk.context != "" {
		used += 1 + uniseg.StringWidth(hunk.context)
	}

	b.WriteString(fgHunk)
	b.WriteString(fgDeleted)
	b.WriteString(hunk.oldRange)
	b.WriteString(fgHunk)
	b.WriteString(" ")
	b.WriteString(fgInserted)
	b.WriteString(hunk.newRange)
	b.WriteString(fgHunk)
	if hunk.context != "" {
		b.WriteString(" ")
		b.WriteString(hunk.context)
	}
	if width > used {
		b.WriteString(strings.Repeat(" ", width-used))
	}
	b.WriteString(ansiReset)
	b.WriteByte('\n')
}

type span struct {
	text string
	fg   string
	bg   string
}

func renderUnified(b *strings.Builder, hunk diffHunk, highlighter *highlighter, width int) {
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

		for i, chunk := range chunks {
			if i == 0 {
				b.WriteString(linePrefix(number, sign, line.kind, lnw))
			} else {
				b.WriteString(styledCells(lnw+4, " ", "", bg))
			}
			b.WriteString(renderSpans(chunk, contentWidth, bg))
			b.WriteByte('\n')
		}
	}
}

func renderSideBySide(b *strings.Builder, hunk diffHunk, highlighter *highlighter, width int) {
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

		for i := 0; i < max(len(oldChunks), len(newChunks)); i++ {
			var oldChunk, newChunk []span
			if i < len(oldChunks) {
				oldChunk = oldChunks[i]
			}
			if i < len(newChunks) {
				newChunk = newChunks[i]
			}

			switch {
			case row.old == nil:
				b.WriteString(styledCells(prefixWidth, "⢕", fgMuted, ""))
			case i == 0:
				b.WriteString(linePrefix(row.old.oldNo, oldSign, row.old.kind, lnw))
			default:
				b.WriteString(styledCells(lnw+4, " ", "", oldBg))
			}
			if row.old == nil {
				b.WriteString(styledCells(contentWidth, "⢕", fgMuted, ""))
			} else {
				b.WriteString(renderSpans(oldChunk, contentWidth, oldBg))
			}

			switch {
			case row.new == nil:
				b.WriteString(styledCells(prefixWidth, "⢕", fgMuted, ""))
			case i == 0:
				b.WriteString(linePrefix(row.new.newNo, newSign, row.new.kind, lnw))
			default:
				b.WriteString(styledCells(lnw+4, " ", "", newBg))
			}
			if row.new == nil {
				b.WriteString(styledCells(contentWidth, "⢕", fgMuted, ""))
			} else {
				b.WriteString(renderSpans(newChunk, contentWidth, newBg))
			}
			b.WriteByte('\n')
		}
	}
}

func renderSpans(spans []span, width int, lineBg string) string {
	var b strings.Builder
	used := 0
	for _, item := range spans {
		if item.text == "" {
			continue
		}
		background := item.bg
		if background == "" {
			background = lineBg
		}
		b.WriteString(item.fg)
		b.WriteString(background)
		b.WriteString(item.text)
		b.WriteString(ansiReset)
		used += uniseg.StringWidth(item.text)
	}
	if used < width {
		b.WriteString(styledCells(width-used, " ", "", lineBg))
	}
	return b.String()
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

func linePrefix(number int, sign string, kind lineKind, lnw int) string {
	numberFg, numberBg, signFg := fgMuted, "", ""
	switch kind {
	case deletedLine:
		numberFg, numberBg, signFg = fgDeletedNo, bgDeletedNo, fgDeleted
	case addedLine:
		numberFg, numberBg, signFg = fgInsertedNo, bgInsertedNo, fgInserted
	}
	background := lineBackground(kind)

	var b strings.Builder
	b.WriteString(numberFg)
	b.WriteString(numberBg)
	b.WriteString(fmt.Sprintf("%*d", lnw, number))
	b.WriteString(ansiReset)
	b.WriteString(background)
	b.WriteString("  ")
	b.WriteString(signFg)
	b.WriteString(sign)
	b.WriteString(" ")
	b.WriteString(ansiReset)
	return b.String()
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

// styledCells 用 char 填满 width 个单元格，并套上指定的前景色和背景色。
func styledCells(width int, char, fg, bg string) string {
	if width <= 0 {
		return ""
	}
	if fg == "" && bg == "" {
		return strings.Repeat(char, width)
	}
	return fg + bg + strings.Repeat(char, width) + ansiReset
}
