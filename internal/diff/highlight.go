package diff

import (
	"strings"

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

// highlight 返回一行文本的语法着色片段，并把词级强调和整行背景叠加进去。
func (h *highlighter) highlight(text, lineBg string, emph []runeRange) []span {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}

	foreground := make([]string, len(runes))
	background := make([]string, len(runes))
	for i := range foreground {
		foreground[i] = fgText
		background[i] = lineBg
	}

	// 部分 lexer（如 Protocol Buffer）的行注释规则以换行收尾；
	// 逐行着色时补一个，保证本行按完整一行解析。
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	iterator, err := h.lexer.Tokenise(nil, text)
	if err == nil {
		pos := 0
		for token := iterator(); token != chroma.EOF; token = iterator() {
			value := []rune(token.Value)
			color := h.color(token.Type)
			for range value {
				if pos >= len(runes) {
					break
				}
				foreground[pos] = color
				pos++
			}
			if pos >= len(runes) {
				break
			}
		}
	}

	for _, r := range emph {
		start := min(max(r.start, 0), len(runes))
		end := min(max(r.end, start), len(runes))
		for i := start; i < end; i++ {
			switch lineBg {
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
	return spans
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
