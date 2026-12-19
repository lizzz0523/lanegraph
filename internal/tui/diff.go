package tui

import (
	"context"
	"strconv"
	"strings"

	"github.com/lizzz0523/lanegraph/internal/core"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// MARK: diff

// imagePane 是单侧图片预览的纯展示条目，业务文案和颜色在这里组装完毕后交给控件绘制。
type imagePane struct {
	label      string
	labelColor tcell.Color
	meta       string
	key        string
	width      int
	height     int
}

// buildImagePanes 把 core.ImageDiff 转换为待展示的图片条目列表。
func buildImagePanes(img *core.ImageDiff) []imagePane {
	if img == nil {
		return nil
	}
	makePane := func(label string, labelColor tcell.Color, side *core.ImageSide) imagePane {
		return imagePane{
			label:      label,
			labelColor: labelColor,
			meta:       side.Meta(),
			key:        side.Key,
			width:      side.Width,
			height:     side.Height,
		}
	}
	switch {
	case img.Old != nil && img.New != nil:
		return []imagePane{
			makePane("Old", colorDanger.cell, img.Old),
			makePane("New", colorSuccess.cell, img.New),
		}
	case img.New != nil:
		label := "New"
		if img.Added {
			label = "Added"
		}
		return []imagePane{makePane(label, colorSuccess.cell, img.New)}
	case img.Old != nil:
		label := "Old"
		if img.Deleted {
			label = "Deleted"
		}
		return []imagePane{makePane(label, colorDanger.cell, img.Old)}
	default:
		return nil
	}
}

// renderDiff 把 diff 的 ANSI 文本转成 tview 文本，保留行级结构；
// 启用 KGP 图片预览时，同时在后台预解码图片两侧。
func renderDiff(ctx context.Context, images *imageStore, diff core.Diff, err error) (core.Diff, error) {
	if err != nil {
		return core.Diff{}, err
	}
	diff.Text = renderANSIDiff(diff.Text)
	if images != nil && images.Enabled() && diff.Image != nil {
		if diff.Image.Old != nil {
			images.Prepare(ctx, *diff.Image.Old)
		}
		if diff.Image.New != nil {
			images.Prepare(ctx, *diff.Image.New)
		}
	}
	return diff, nil
}

func renderANSIDiff(output string) string {
	output = strings.ReplaceAll(output, "\r", "")
	// 着色输出首尾可能带空行；末尾空行会在 TextView 中多出一行
	output = strings.Trim(output, "\n")

	var out strings.Builder
	out.Grow(len(output))

	var style ansiStyle
	pending := true
	for i := 0; i < len(output); {
		switch output[i] {
		case '\x1b':
			n := ansiEscapeLen(output[i:], &style)
			if n <= 0 {
				n = 1
			}
			i += n
			pending = true
		case '\n':
			out.WriteByte('\n')
			i++
			// 每行重新输出一次当前样式，避免 tview 跨行保留的状态和这里不一致
			pending = true
		default:
			end := i
			for end < len(output) && output[end] != '\x1b' && output[end] != '\n' {
				end++
			}
			if pending {
				out.WriteString(style.colorTag())
				pending = false
			}
			out.WriteString(tview.Escape(output[i:end]))
			i = end
		}
	}
	return out.String()
}

// MARK: ansi

// ansiEscapeLen 返回 s 开头 ANSI 转义序列消耗的字节数；SGR 会就地更新 style。
func ansiEscapeLen(s string, style *ansiStyle) int {
	if len(s) < 2 {
		return len(s)
	}

	switch s[1] {
	case '[':
		end := 2
		for end < len(s) && (s[end] < 0x40 || s[end] > 0x7e) {
			end++
		}
		if end >= len(s) {
			return len(s)
		}
		if s[end] == 'm' {
			style.applySGR(s[2:end])
		}
		return end + 1
	case ']':
		// OSC（例如超链接）：以 BEL 或 ST 结尾
		for end := 2; end < len(s); end++ {
			if s[end] == '\a' {
				return end + 1
			}
			if s[end] == '\x1b' && end+1 < len(s) && s[end+1] == '\\' {
				return end + 2
			}
		}
		return len(s)
	default:
		return 2
	}
}

type ansiStyle struct {
	fg, bg             string
	bold, dim, italic  bool
	underline, reverse bool
}

// colorTag 输出完整样式；未开启的属性用大写字母显式清除，避免样式延续到后续文本。
func (s *ansiStyle) colorTag() string {
	fg, bg := s.fg, s.bg
	if fg == "" {
		fg = "-"
	}
	if bg == "" {
		bg = "-"
	}

	var attrs [5]byte
	n := 0
	if s.bold {
		attrs[n] = 'b'
	} else {
		attrs[n] = 'B'
	}
	n++
	if s.dim {
		attrs[n] = 'd'
	} else {
		attrs[n] = 'D'
	}
	n++
	if s.italic {
		attrs[n] = 'i'
	} else {
		attrs[n] = 'I'
	}
	n++
	if s.underline {
		attrs[n] = 'u'
	} else {
		attrs[n] = 'U'
	}
	n++
	if s.reverse {
		attrs[n] = 'r'
	} else {
		attrs[n] = 'R'
	}
	n++

	return "[" + fg + ":" + bg + ":" + string(attrs[:n]) + "]"
}

// applySGR 解析 SGR 参数（ESC [ ... m 的中间部分）并就地更新样式。
func (s *ansiStyle) applySGR(params string) {
	if params == "" {
		*s = ansiStyle{}
		return
	}

	fields := strings.Split(params, ";")
	nums := make([]int, len(fields))
	for i, field := range fields {
		if field != "" {
			nums[i], _ = strconv.Atoi(field)
		}
	}

	for i := 0; i < len(nums); i++ {
		switch n := nums[i]; {
		case n == 0:
			*s = ansiStyle{}
		case n == 1:
			s.bold = true
		case n == 2:
			s.dim = true
		case n == 3:
			s.italic = true
		case n == 4:
			s.underline = true
		case n == 7:
			s.reverse = true
		case n == 21 || n == 22:
			s.bold = false
			s.dim = false
		case n == 23:
			s.italic = false
		case n == 24:
			s.underline = false
		case n == 27:
			s.reverse = false
		case n >= 30 && n <= 37:
			s.fg = ansiColor(tcell.PaletteColor(n - 30))
		case n == 38:
			if i+2 < len(nums) && nums[i+1] == 5 {
				s.fg = ansiColor(tcell.PaletteColor(clampByte(nums[i+2])))
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == 2 {
				s.fg = ansiColor(tcell.NewRGBColor(
					int32(clampByte(nums[i+2])),
					int32(clampByte(nums[i+3])),
					int32(clampByte(nums[i+4])),
				))
				i += 4
			}
		case n == 39:
			s.fg = ""
		case n >= 40 && n <= 47:
			s.bg = ansiColor(tcell.PaletteColor(n - 40))
		case n == 48:
			if i+2 < len(nums) && nums[i+1] == 5 {
				s.bg = ansiColor(tcell.PaletteColor(clampByte(nums[i+2])))
				i += 2
			} else if i+4 < len(nums) && nums[i+1] == 2 {
				s.bg = ansiColor(tcell.NewRGBColor(
					int32(clampByte(nums[i+2])),
					int32(clampByte(nums[i+3])),
					int32(clampByte(nums[i+4])),
				))
				i += 4
			}
		case n == 49:
			s.bg = ""
		case n >= 90 && n <= 97:
			s.fg = ansiColor(tcell.PaletteColor(n - 90 + 8))
		case n >= 100 && n <= 107:
			s.bg = ansiColor(tcell.PaletteColor(n - 100 + 8))
		}
	}
}

func ansiColor(c tcell.Color) string {
	return strings.ToLower(c.CSS())
}

func clampByte(v int) int {
	return min(max(v, 0), 255)
}
