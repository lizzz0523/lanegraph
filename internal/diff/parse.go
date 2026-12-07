package diff

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type lineKind uint8

const (
	contextLine lineKind = iota
	deletedLine
	addedLine
)

type diffLine struct {
	kind  lineKind
	text  string
	oldNo int
	newNo int
	emph  []runeRange

	// oldNoEOL、newNoEOL 记录 "\ No newline at end of file"：该侧末尾没有换行符。
	oldNoEOL bool
	newNoEOL bool
}

type diffHunk struct {
	oldRange string
	newRange string
	context  string
	lines    []diffLine

	oldLeft int
	newLeft int
}

type fileDiff struct {
	oldPath string
	newPath string
	hunks   []diffHunk

	// newFile、deletedFile 表示文件头的旧/新侧是 /dev/null。
	newFile     bool
	deletedFile bool
	// newFileMode 是 "new file mode" 记录的新文件权限，如 100755。
	newFileMode string
}

var hunkPattern = regexp.MustCompile(`^@@ -([0-9]+)(?:,([0-9]+))? \+([0-9]+)(?:,([0-9]+))? @@(.*)$`)

func parseDiff(input string) []fileDiff {
	var files []fileDiff
	var file fileDiff
	var current *diffHunk
	oldNo, newNo := 0, 0

	flushFile := func() {
		if len(file.hunks) > 0 {
			files = append(files, file)
		}
		file = fileDiff{}
		current = nil
	}

	for _, raw := range strings.Split(input, "\n") {
		line := strings.TrimSuffix(raw, "\r")

		if current != nil {
			// hunk 行数已经读完时，"No newline" 标记仍属于当前 hunk 的最后一行。
			if strings.HasPrefix(line, `\`) {
				parseHunkLine(current, line, &oldNo, &newNo)
				continue
			}
			if current.oldLeft > 0 || current.newLeft > 0 {
				parseHunkLine(current, line, &oldNo, &newNo)
				continue
			}
		}

		switch {
		case strings.HasPrefix(line, "diff --git "):
			flushFile()
		case strings.HasPrefix(line, "new file mode "):
			file.newFileMode = strings.TrimPrefix(line, "new file mode ")
		case strings.HasPrefix(line, "--- "):
			file.oldPath = cleanPath(strings.TrimPrefix(line, "--- "))
			file.newFile = file.oldPath == ""
		case strings.HasPrefix(line, "+++ "):
			file.newPath = cleanPath(strings.TrimPrefix(line, "+++ "))
			file.deletedFile = file.newPath == ""
		case strings.HasPrefix(line, "@@ "):
			match := hunkPattern.FindStringSubmatch(line)
			if match == nil {
				current = nil
				continue
			}
			oldNo, _ = strconv.Atoi(match[1])
			newNo, _ = strconv.Atoi(match[3])
			oldCount := rangeCount(match[2])
			newCount := rangeCount(match[4])
			file.hunks = append(file.hunks, diffHunk{
				oldRange: formatRange("-", match[1], match[2]),
				newRange: formatRange("+", match[3], match[4]),
				context:  strings.TrimSpace(match[5]),
				oldLeft:  oldCount,
				newLeft:  newCount,
			})
			current = &file.hunks[len(file.hunks)-1]
		}
	}
	flushFile()

	annotate(files)
	return files
}

func parseHunkLine(hunk *diffHunk, line string, oldNo, newNo *int) {
	if strings.HasPrefix(line, `\`) {
		if len(hunk.lines) == 0 {
			return
		}
		last := &hunk.lines[len(hunk.lines)-1]
		switch last.kind {
		case contextLine:
			last.oldNoEOL, last.newNoEOL = true, true
		case deletedLine:
			last.oldNoEOL = true
		case addedLine:
			last.newNoEOL = true
		}
		return
	}

	kind := contextLine
	text := line
	switch {
	case strings.HasPrefix(line, "+"):
		if hunk.newLeft == 0 {
			return
		}
		kind = addedLine
		text = line[1:]
		hunk.newLeft--
	case strings.HasPrefix(line, "-"):
		if hunk.oldLeft == 0 {
			return
		}
		kind = deletedLine
		text = line[1:]
		hunk.oldLeft--
	case strings.HasPrefix(line, " "):
		if hunk.oldLeft == 0 || hunk.newLeft == 0 {
			return
		}
		text = line[1:]
		hunk.oldLeft--
		hunk.newLeft--
	default:
		return
	}

	item := diffLine{kind: kind, text: text}
	switch kind {
	case contextLine:
		item.oldNo, item.newNo = *oldNo, *newNo
		(*oldNo)++
		(*newNo)++
	case deletedLine:
		item.oldNo = *oldNo
		(*oldNo)++
	case addedLine:
		item.newNo = *newNo
		(*newNo)++
	}
	hunk.lines = append(hunk.lines, item)
}

func cleanPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "/dev/null" {
		return ""
	}
	if len(path) >= 2 && path[0] == '"' && path[len(path)-1] == '"' {
		path = path[1 : len(path)-1]
	}
	if strings.HasPrefix(path, "a/") || strings.HasPrefix(path, "b/") {
		return path[2:]
	}
	return path
}

func rangeCount(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

func formatRange(sign, start, count string) string {
	if count == "" {
		return sign + start
	}
	return sign + start + "," + count
}

// annotate 把相邻的删除/新增行按顺序配对，计算词级高亮范围。
func annotate(files []fileDiff) {
	for fi := range files {
		for hi := range files[fi].hunks {
			hunk := &files[fi].hunks[hi]
			var deleted, added []int

			flush := func() {
				for i := 0; i < len(deleted) && i < len(added); i++ {
					oldLine := &hunk.lines[deleted[i]]
					newLine := &hunk.lines[added[i]]
					oldLine.emph, newLine.emph = wordDiff(oldLine.text, newLine.text)
				}
				deleted = deleted[:0]
				added = added[:0]
			}

			for i := range hunk.lines {
				switch hunk.lines[i].kind {
				case contextLine:
					flush()
				case deletedLine:
					if len(added) > 0 {
						flush()
					}
					deleted = append(deleted, i)
				case addedLine:
					added = append(added, i)
				}
			}
			flush()
		}
	}
}

type runeRange struct {
	start int
	end   int
}

type wordToken struct {
	text  string
	start int
	end   int
}

// wordDiff 返回 old/new 中需要强调的字符范围（rune 下标）。
// 以词为单位做 LCS，避免把引号、括号这类公共符号也标成改动。
func wordDiff(oldText, newText string) ([]runeRange, []runeRange) {
	oldTokens := tokenizeWords(oldText)
	newTokens := tokenizeWords(newText)
	if len(oldTokens) == 0 || len(newTokens) == 0 {
		return nil, nil
	}
	if (len(oldTokens)+1)*(len(newTokens)+1) > 250000 {
		return nil, nil
	}

	n, m := len(oldTokens), len(newTokens)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case oldTokens[i].text == newTokens[j].text:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	oldMatched := make([]bool, n)
	newMatched := make([]bool, m)
	matched := 0
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case oldTokens[i].text == newTokens[j].text:
			oldMatched[i] = true
			newMatched[j] = true
			matched++
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}

	// 和 git-split-diffs 一样按 token 数判断：改动比保留的还多时，
	// 这行基本等于重写，逐词高亮只会变成噪声，退回整行背景。
	if n+m-2*matched > matched {
		return nil, nil
	}

	var oldRanges, newRanges []runeRange
	appendUnmatched := func(tokens []wordToken, matched []bool, ranges *[]runeRange) {
		for i, token := range tokens {
			if matched[i] {
				continue
			}
			if len(*ranges) > 0 && (*ranges)[len(*ranges)-1].end == token.start {
				(*ranges)[len(*ranges)-1].end = token.end
			} else {
				*ranges = append(*ranges, runeRange{start: token.start, end: token.end})
			}
		}
	}
	appendUnmatched(oldTokens, oldMatched, &oldRanges)
	appendUnmatched(newTokens, newMatched, &newRanges)
	return oldRanges, newRanges
}

func tokenizeWords(text string) []wordToken {
	runes := []rune(text)
	var tokens []wordToken
	for i := 0; i < len(runes); {
		j := i
		switch {
		case isWordRune(runes[i]):
			for j < len(runes) && isWordRune(runes[j]) {
				j++
			}
		case unicode.IsSpace(runes[i]):
			for j < len(runes) && unicode.IsSpace(runes[j]) {
				j++
			}
		default:
			j++
		}
		tokens = append(tokens, wordToken{text: string(runes[i:j]), start: i, end: j})
		i = j
	}
	return tokens
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}
