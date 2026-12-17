package diff

import (
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// prismStyle 以 dark-plus 为基准，覆盖常用 token 类型。
var prismStyle = chroma.MustNewStyle("prism", chroma.StyleEntries{
	chroma.Text:                "#d4d4d4",
	chroma.Error:               "#f44747",
	chroma.Comment:             "#6a9955",
	chroma.Keyword:             "#569cd6",
	chroma.KeywordNamespace:    "#c586c0",
	chroma.KeywordType:         "#569cd6",
	chroma.Operator:            "#d4d4d4",
	chroma.Punctuation:         "#d4d4d4",
	chroma.Name:                "#d4d4d4",
	chroma.NameAttribute:       "#9cdcfe",
	chroma.NameBuiltin:         "#4ec9b0",
	chroma.NameClass:           "#4ec9b0",
	chroma.NameFunction:        "#dcdcaa",
	chroma.NameVariable:        "#9cdcfe",
	chroma.LiteralString:       "#ce9178",
	chroma.LiteralStringEscape: "#d7ba7d",
	chroma.LiteralNumber:       "#b5cea8",
})

type highlighter struct {
	lexer  chroma.Lexer
	colors map[chroma.TokenType]string
}

func newHighlighter(path string) *highlighter {
	lexer := lexers.Match(path)
	if lexer == nil {
		lexer = lexers.Fallback
	}
	return &highlighter{
		lexer:  chroma.Coalesce(lexer),
		colors: make(map[chroma.TokenType]string),
	}
}

type highlightLine struct {
	text string
	bg   string
	emph []runeRange
}

// highlight 为一组连续行生成语法着色片段，并叠加词级强调和整行背景。
// 同一组文本一次 tokenise，让多行注释、字符串等跨行语法状态得以保留。
func (h *highlighter) highlight(lines []highlightLine) [][]span {
	foregrounds := h.lineColors(lines)
	result := make([][]span, len(lines))
	for li, line := range lines {
		runes := []rune(line.text)
		if len(runes) == 0 {
			continue
		}

		foreground := foregrounds[li]
		background := make([]string, len(runes))
		for i := range background {
			background[i] = line.bg
		}

		for _, r := range line.emph {
			start := min(max(r.start, 0), len(runes))
			end := min(max(r.end, start), len(runes))
			for i := start; i < end; i++ {
				switch line.bg {
				case bgDeleted:
					foreground[i] = fgWordDeleted
					background[i] = bgWordDeleted
				case bgInserted:
					foreground[i] = fgWordInserted
					background[i] = bgWordInserted
				}
			}
		}

		var spans []span
		for i := 0; i < len(runes); {
			j := i + 1
			for j < len(runes) && foreground[j] == foreground[i] && background[j] == background[i] {
				j++
			}
			spans = append(spans, span{text: string(runes[i:j]), fg: foreground[i], bg: background[i]})
			i = j
		}
		result[li] = spans
	}
	return result
}

// lineColors 把一组连续行拼成文本一次 tokenise，返回每行每个 rune 的前景色。
// 每行末尾补一个换行，让以换行收尾的行注释规则也能匹配，并保证行号对齐。
func (h *highlighter) lineColors(lines []highlightLine) [][]string {
	colors := make([][]string, len(lines))
	var block strings.Builder
	for i, line := range lines {
		fg := make([]string, utf8.RuneCountInString(line.text))
		for j := range fg {
			fg[j] = fgText
		}
		colors[i] = fg
		block.WriteString(line.text)
		block.WriteByte('\n')
	}
	if len(lines) == 0 {
		return colors
	}

	iterator, err := h.lexer.Tokenise(nil, block.String())
	if err != nil {
		return colors
	}
	line, col := 0, 0
	for token := iterator(); token != chroma.EOF; token = iterator() {
		color := h.color(token.Type)
		for _, r := range token.Value {
			if r == '\n' {
				line++
				col = 0
				if line >= len(colors) {
					break
				}
				continue
			}
			if col < len(colors[line]) {
				colors[line][col] = color
			}
			col++
		}
		if line >= len(colors) {
			break
		}
	}
	return colors
}

func (h *highlighter) color(tokenType chroma.TokenType) string {
	if color, ok := h.colors[tokenType]; ok {
		return color
	}
	entry := prismStyle.Get(tokenType)
	color := fgText
	if entry.Colour.IsSet() {
		color = ansiFg(entry.Colour.Red(), entry.Colour.Green(), entry.Colour.Blue())
	}
	h.colors[tokenType] = color
	return color
}
