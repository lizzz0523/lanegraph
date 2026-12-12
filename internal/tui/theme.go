package tui

import (
	"fmt"

	"github.com/gdamore/tcell/v2"
)

// 本文件只定义颜色和颜色标记，不包含尺寸和控件样式。
// themeColor 同时保存 tview markup 标签和 tcell 颜色：
// tag 用于文本内容，cell 用于控件样式。
type themeColor struct {
	tag  string
	cell tcell.Color
}

// 重置前景色、背景色和属性。
const colorReset = "[-::-]"

// markup 用主题色包裹文本；bold 为 true 时附加粗体。
func (c themeColor) markup(text string, bold ...bool) string {
	tag := c.tag
	if len(bold) > 0 && bold[0] {
		tag += "[::b]"
	}
	return tag + text + colorReset
}

// hexColor 从 0xRRGGBB 构造主题色，tag 和 cell 使用同一个颜色。
func hexColor(rgb int32) themeColor {
	return themeColor{
		tag:  fmt.Sprintf("[#%06x]", rgb),
		cell: tcell.NewHexColor(rgb),
	}
}

var (
	// 文本语义色（克制的低饱和真彩）
	colorText      = hexColor(0xdde1ea)
	colorMuted     = hexColor(0x7a8294)
	colorSubtle    = hexColor(0x4a5060)
	colorSecondary = hexColor(0xd4b172)
	colorAccent    = hexColor(0x78bed4)
	colorSuccess   = hexColor(0x7ac28e)
	colorDanger    = hexColor(0xd87a7a)
	colorInfo      = hexColor(0x7b9fd8)
	colorSpecial   = hexColor(0xb590d4)

	// 层级背景色（画布 -> 面板 -> 浮层 -> 控件 -> 选中）
	colorCanvas       = hexColor(0x0d0e12)
	colorPanel        = hexColor(0x15171d)
	colorPanelFocus   = hexColor(0x1b1e26)
	colorPopup        = hexColor(0x191c24)
	colorPopupFocus   = hexColor(0x1f232d)
	colorElement      = hexColor(0x1f232e)
	colorElementFocus = hexColor(0x252a37)
	colorSelection    = hexColor(0x2e3446)
	colorHighlight    = hexColor(0x1d333a)
	colorOnAccent     = hexColor(0x0d0e12)
	colorTransparent  = themeColor{cell: tcell.ColorNone}
)
