package tui

import (
	"regexp"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/uniseg"
)

// clipboard 封装系统剪贴板写入。
type clipboard struct {
	screen tcell.Screen
}

// copy 把 text 写入系统剪贴板。tcell 通过 OSC 52 交给终端处理，
// 不依赖 pbcopy、xclip 等外部命令；终端不支持时由 tcell 静默忽略。
func (c *clipboard) copy(text string) bool {
	if c == nil || c.screen == nil || text == "" {
		return false
	}
	c.screen.SetClipboard([]byte(text))
	return true
}

// copyDiff 把选中的 diff 文本整理成新旧两个版本后写入剪贴板：
// 新版本包含上下文行和新增行，旧版本包含上下文行和删除行。
// 行号、+/- 符号、hunk 标题等装饰都会被去掉；不是 diff 的文本原样复制。
func (c *clipboard) copyDiff(diff string) bool {
	if c == nil || c.screen == nil || diff == "" {
		return false
	}
	text, ok := formatDiffCopy(diff)
	if !ok {
		text = diff
	}
	return c.copy(text)
}

// diffCopyLayout 标识一份 diff 文本的渲染方式。
type diffCopyLayout uint8

const (
	diffCopyNone               diffCopyLayout = iota
	diffCopyUnifiedNumbered                   // prism / git-split-diffs 单栏
	diffCopySideBySideNumbered                // prism / git-split-diffs 双栏
	diffCopyDeltaUnified                      // delta 单栏
	diffCopyDeltaSideBySide                   // delta 双栏
	diffCopyRawUnified                        // 无色化器时的原始 unified diff
)

var (
	// diffCopyCellPattern 匹配 prism / git-split-diffs 的行号与符号前缀，
	// 例如 "    4  + "：行号字段、两个空格、符号、一个空格，后面是内容。
	diffCopyCellPattern = regexp.MustCompile(`^( *\d+)  ([+\- ]) (.*)$`)

	// diffCopyDeltaUnifiedPattern 匹配 delta 单栏的行，例如 "  4 ⋮    │content"。
	diffCopyDeltaUnifiedPattern = regexp.MustCompile(`^([ 0-9]*)⋮([ 0-9]*)│(.*)$`)

	// diffCopyDeltaSideBySidePattern 匹配 delta 双栏的行，
	// 例如 "│  4 │content│  5 │content"。
	diffCopyDeltaSideBySidePattern = regexp.MustCompile(`^│([ 0-9]*)│(.*?)│([ 0-9]*)│(.*)$`)

	// diffCopyHunkHeaderPattern 匹配重写后的 hunk 标题，
	// 例如 "-1,6 +1,7 package main"。
	diffCopyHunkHeaderPattern = regexp.MustCompile(`^-\d+(?:,\d+)? \+\d+(?:,\d+)?(?: |$)`)
)

// diffCopyResult 收集整理后的新/旧版本行。
type diffCopyResult struct {
	newLines []string
	oldLines []string
}

// diffCopyRow 是一行逻辑 diff 内容；续行会先拼到对应的一侧再输出。
type diffCopyRow struct {
	old, new       string
	hasOld, hasNew bool
}

func (r *diffCopyRow) flush(result *diffCopyResult) {
	if r.hasNew {
		result.newLines = append(result.newLines, strings.TrimRight(r.new, " "))
	}
	if r.hasOld {
		result.oldLines = append(result.oldLines, strings.TrimRight(r.old, " "))
	}
}

// formatDiffCopy 把 diff 渲染文本整理成 "+++ / ---" 两段；
// ok 为 false 表示没有识别出 diff 内容，调用方应原样复制。
func formatDiffCopy(text string) (string, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "")
	lines := strings.Split(text, "\n")

	layout, half := detectDiffCopyLayout(lines)
	if layout == diffCopyNone {
		return "", false
	}

	var result diffCopyResult
	switch layout {
	case diffCopyUnifiedNumbered:
		parseNumberedUnified(lines, &result)
	case diffCopySideBySideNumbered:
		parseNumberedSideBySide(lines, half, &result)
	case diffCopyDeltaUnified:
		parseDeltaUnified(lines, &result)
	case diffCopyDeltaSideBySide:
		parseDeltaSideBySide(lines, &result)
	case diffCopyRawUnified:
		parseRawUnified(lines, &result)
	}
	if len(result.newLines) == 0 && len(result.oldLines) == 0 {
		return "", false
	}

	out := make([]string, 0, len(result.newLines)+len(result.oldLines)+2)
	out = append(out, "+++")
	out = append(out, result.newLines...)
	out = append(out, "---")
	out = append(out, result.oldLines...)
	return strings.Join(out, "\n"), true
}

// detectDiffCopyLayout 根据各着色器的输出特征判断布局，并返回双栏的半宽。
func detectDiffCopyLayout(lines []string) (diffCopyLayout, int) {
	width := 0
	for _, line := range lines {
		width = max(width, uniseg.StringWidth(line))
	}
	half := width / 2

	for _, line := range lines {
		if strings.HasPrefix(line, "│") && diffCopyDeltaSideBySidePattern.MatchString(line) {
			return diffCopyDeltaSideBySide, half
		}
	}
	for _, line := range lines {
		if diffCopyDeltaUnifiedPattern.MatchString(line) {
			return diffCopyDeltaUnified, half
		}
	}
	// prism 双栏用 ⢕ 填补缺失的一侧，这是最可靠的信号；
	// 只有删除行的 hunk 没有右栏，也能靠它识别出来。
	for _, line := range lines {
		if strings.ContainsRune(line, '⢕') {
			return diffCopySideBySideNumbered, half
		}
	}
	if half > 0 && looksNumberedSideBySide(lines, half) {
		return diffCopySideBySideNumbered, half
	}
	for _, line := range lines {
		if diffCopyCellPattern.MatchString(line) {
			return diffCopyUnifiedNumbered, half
		}
	}
	if looksRawDiff(lines) {
		return diffCopyRawUnified, half
	}
	return diffCopyNone, half
}

// looksNumberedSideBySide 判断是否存在一行的右半部分也带着行号前缀，
// 这是 prism / git-split-diffs 双栏与单栏最明显的区别。
func looksNumberedSideBySide(lines []string, half int) bool {
	for _, line := range lines {
		left, right := diffCopySplitColumn(line, half)
		if _, ok := diffCopyParseCell(right); !ok {
			continue
		}
		if _, ok := diffCopyParseCell(left); ok || diffCopyFiller(left) {
			return true
		}
	}
	return false
}

// looksRawDiff 判断是不是没有经过着色器的原始 unified diff。
func looksRawDiff(lines []string) bool {
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "@@"),
			strings.HasPrefix(line, "diff "),
			strings.HasPrefix(line, "index "),
			strings.HasPrefix(line, "--- "),
			strings.HasPrefix(line, "+++ "):
			return true
		}
	}
	for _, line := range lines {
		if line == "" {
			continue
		}
		if line[0] == '+' || line[0] == '-' {
			return true
		}
	}
	return false
}

// parseNumberedUnified 解析 prism / git-split-diffs 的单栏输出。
func parseNumberedUnified(lines []string, result *diffCopyResult) {
	var current *diffCopyRow
	lineNoWidth := 5
	flush := func() {
		if current != nil {
			current.flush(result)
			current = nil
		}
	}

	for _, line := range lines {
		if match := diffCopyCellPattern.FindStringSubmatch(line); match != nil {
			flush()
			lineNoWidth = len(match[1])
			current = &diffCopyRow{}
			content := strings.TrimRight(match[3], " ")
			switch match[2] {
			case "+":
				current.new, current.hasNew = content, true
			case "-":
				current.old, current.hasOld = content, true
			default:
				current.old, current.new = content, content
				current.hasOld, current.hasNew = true, true
			}
			continue
		}

		if current != nil {
			if chunk, ok := diffCopyContinuation(line, lineNoWidth+4); ok && strings.TrimSpace(chunk) != "" {
				if current.hasNew {
					current.new = joinWrapped(current.new, chunk, true)
				}
				if current.hasOld {
					current.old = joinWrapped(current.old, chunk, true)
				}
				continue
			}
		}
		flush()
	}
	flush()
}

// parseNumberedSideBySide 解析 prism / git-split-diffs 的双栏输出：
// 左栏是删除/上下文，右栏是新增/上下文。
func parseNumberedSideBySide(lines []string, half int, result *diffCopyResult) {
	var current *diffCopyRow
	lineNoWidth := 5
	flush := func() {
		if current != nil {
			current.flush(result)
			current = nil
		}
	}

	for _, line := range lines {
		leftText, rightText := diffCopySplitColumn(line, half)
		left, leftOK := diffCopyParseCell(leftText)
		right, rightOK := diffCopyParseCell(rightText)

		if leftOK || rightOK {
			flush()
			current = &diffCopyRow{}
			if leftOK {
				lineNoWidth = left.width
				content := strings.TrimRight(left.content, " ")
				if left.sign == '-' || left.sign == ' ' {
					current.old, current.hasOld = content, true
				}
			}
			if rightOK {
				lineNoWidth = right.width
				content := strings.TrimRight(right.content, " ")
				if right.sign == '+' || right.sign == ' ' {
					current.new, current.hasNew = content, true
				}
			}
			continue
		}

		if current != nil {
			appended := false
			if current.hasNew {
				if chunk, ok := diffCopyContinuation(rightText, lineNoWidth+4); ok && strings.TrimSpace(chunk) != "" {
					current.new = joinWrapped(current.new, chunk, true)
					appended = true
				}
			}
			if current.hasOld {
				if chunk, ok := diffCopyContinuation(leftText, lineNoWidth+4); ok && strings.TrimSpace(chunk) != "" {
					current.old = joinWrapped(current.old, chunk, true)
					appended = true
				}
			}
			if appended {
				continue
			}
		}
		flush()
	}
	flush()
}

// parseDeltaUnified 解析 delta 的单栏输出。
func parseDeltaUnified(lines []string, result *diffCopyResult) {
	var current *diffCopyRow
	flush := func() {
		if current != nil {
			current.flush(result)
			current = nil
		}
	}

	for _, line := range lines {
		match := diffCopyDeltaUnifiedPattern.FindStringSubmatch(line)
		if match == nil {
			flush()
			continue
		}
		flush()

		left := strings.TrimSpace(match[1]) != ""
		right := strings.TrimSpace(match[2]) != ""
		content := strings.TrimRight(match[3], " ")
		switch {
		case left && right:
			current = &diffCopyRow{old: content, new: content, hasOld: true, hasNew: true}
		case left:
			current = &diffCopyRow{old: content, hasOld: true}
		case right:
			current = &diffCopyRow{new: content, hasNew: true}
		}
	}
	flush()
}

// parseDeltaSideBySide 解析 delta 的双栏输出。
func parseDeltaSideBySide(lines []string, result *diffCopyResult) {
	var current *diffCopyRow
	flush := func() {
		if current != nil {
			current.flush(result)
			current = nil
		}
	}

	for _, line := range lines {
		match := diffCopyDeltaSideBySidePattern.FindStringSubmatch(line)
		if match == nil {
			flush()
			continue
		}

		leftHas := strings.TrimSpace(match[1]) != ""
		rightHas := strings.TrimSpace(match[3]) != ""
		if leftHas || rightHas {
			flush()
			current = &diffCopyRow{}
			switch {
			case leftHas && rightHas:
				// 两边都有行号：上下文行或成对修改，左侧是旧内容、右侧是新内容。
				current.old, current.hasOld = cleanDeltaCell(match[2], false), true
				current.new, current.hasNew = cleanDeltaCell(match[4], false), true
			case leftHas:
				current.old, current.hasOld = cleanDeltaCell(match[2], false), true
			case rightHas:
				current.new, current.hasNew = cleanDeltaCell(match[4], false), true
			}
			continue
		}

		// 两侧行号都为空，是上一行的折行续行。
		if current != nil {
			if current.hasOld {
				current.old = joinWrapped(current.old, cleanDeltaCell(match[2], true), false)
			}
			if current.hasNew {
				current.new = joinWrapped(current.new, cleanDeltaCell(match[4], true), false)
			}
		}
	}
	flush()
}

// parseRawUnified 解析没有经过着色器的原始 unified diff。
func parseRawUnified(lines []string, result *diffCopyResult) {
	var current *diffCopyRow
	flush := func() {
		if current != nil {
			current.flush(result)
			current = nil
		}
	}

	for _, line := range lines {
		if line == "" || isDiffCopyHeader(line) {
			flush()
			continue
		}
		switch line[0] {
		case ' ':
			flush()
			content := line[1:]
			current = &diffCopyRow{old: content, new: content, hasOld: true, hasNew: true}
		case '+':
			flush()
			current = &diffCopyRow{new: line[1:], hasNew: true}
		case '-':
			flush()
			current = &diffCopyRow{old: line[1:], hasOld: true}
		default:
			flush()
		}
	}
	flush()
}

// isDiffCopyHeader 判断原始 diff 中的标题/元信息行。
// 不 TrimSpace，避免把 " --- " 这类上下文行当成文件头。
func isDiffCopyHeader(line string) bool {
	return strings.HasPrefix(line, "@@") ||
		strings.HasPrefix(line, "diff ") ||
		strings.HasPrefix(line, "index ") ||
		strings.HasPrefix(line, "new file") ||
		strings.HasPrefix(line, "deleted file") ||
		strings.HasPrefix(line, "similarity ") ||
		strings.HasPrefix(line, "rename ") ||
		strings.HasPrefix(line, "Binary files") ||
		strings.HasPrefix(line, "--- ") ||
		strings.HasPrefix(line, "+++ ") ||
		diffCopyHunkHeaderPattern.MatchString(line)
}

// diffCopyCell 是 prism / git-split-diffs 单侧的前缀信息。
type diffCopyCell struct {
	sign    byte
	content string
	width   int
}

func diffCopyParseCell(text string) (diffCopyCell, bool) {
	match := diffCopyCellPattern.FindStringSubmatch(text)
	if match == nil {
		return diffCopyCell{}, false
	}
	return diffCopyCell{sign: match[2][0], content: match[3], width: len(match[1])}, true
}

// diffCopyFiller 判断一侧是否只是占位符（空格或 prism 的 ⢕）。
func diffCopyFiller(text string) bool {
	for _, r := range text {
		if r != ' ' && r != '⢕' {
			return false
		}
	}
	return true
}

// diffCopyContinuation 从续行里取出内容。续行的前缀是 prefix 个空格。
func diffCopyContinuation(line string, prefix int) (string, bool) {
	if prefix <= 0 || len(line) < prefix {
		return "", false
	}
	if strings.TrimLeft(line[:prefix], " ") != "" {
		return "", false
	}
	return line[prefix:], true
}

// diffCopySplitColumn 按显示宽度把一行切成左右两半。
func diffCopySplitColumn(text string, column int) (string, string) {
	if column <= 0 {
		return "", text
	}
	width := 0
	for i, r := range text {
		size := len(string(r))
		cell := uniseg.StringWidth(string(r))
		if width+cell > column {
			// column 落在宽字符中间；正常渲染不会出现，用空格补齐左侧。
			return text[:i] + strings.Repeat(" ", column-width), text[i:]
		}
		if width+cell == column {
			end := i + size
			return text[:end], text[end:]
		}
		width += cell
	}
	return text, ""
}

// joinWrapped 把续行拼回上一段内容。wordWrap 表示折行发生在空格处，
// 空格被渲染器丢掉，因此补一个空格；delta 的折行标记之间直接拼接。
func joinWrapped(current, chunk string, wordWrap bool) string {
	if wordWrap {
		chunk = strings.TrimSpace(chunk)
		if current == "" {
			return chunk
		}
		return strings.TrimRight(current, " ") + " " + chunk
	}
	return current + strings.TrimRight(chunk, " ")
}

// cleanDeltaCell 去掉 delta 的截断/折行标记。
func cleanDeltaCell(text string, continuation bool) string {
	text = strings.TrimRight(text, " ")
	text = strings.TrimSuffix(text, "↵")
	text = strings.TrimSuffix(text, "↴")
	text = strings.TrimRight(text, " ")
	if continuation {
		// 截断续行形如 "        …w")"：省略号前的空格只是对齐，不是内容。
		if index := strings.IndexRune(text, '…'); index >= 0 && strings.TrimSpace(text[:index]) == "" {
			text = strings.TrimLeft(text[index+len("…"):], " ")
		}
	}
	return text
}
