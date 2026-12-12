package tui

import (
	"math"

	"github.com/gdamore/tcell/v2"
)

// fadingAlpha 是行尾渐隐的不透明度阶梯（由亮到暗）。
var fadingAlpha = []float64{0.80, 0.58, 0.38, 0.20}

// fading 给屏幕 (x, y) 起宽 width 列的单行文本右边缘叠加渐隐压暗；
// 颜色按每个格子的实际前景向实际背景混合，在普通底色、聚焦底色和选中底色上都自然过渡。
func fading(screen tcell.Screen, x, y, width int, defaultBg tcell.Color) {
	fadeCols := min(len(fadingAlpha), width/2)
	if fadeCols == 0 {
		return
	}
	fade := fadingAlpha[len(fadingAlpha)-fadeCols:]
	fadeStart := x + width - fadeCols

	for col := x; col < x+width; {
		mainc, combc, style, cellWidth := screen.GetContent(col, y)
		step := max(cellWidth, 1)
		if right := col + step - 1; right >= fadeStart && mainc != 0 && mainc != ' ' {
			fg, bg, _ := style.Decompose()
			if fg == tcell.ColorDefault || fg == tcell.ColorNone {
				fg = colorText.cell
			}
			if bg == tcell.ColorDefault || bg == tcell.ColorNone {
				bg = defaultBg
			}
			idx := min(right-fadeStart, len(fade)-1)
			fr, fgC, fb := fg.RGB()
			br, bgC, bb := bg.RGB()
			if fr >= 0 && br >= 0 {
				alpha := fade[idx]
				r := int32(math.Round(float64(br) + (float64(fr)-float64(br))*alpha))
				g := int32(math.Round(float64(bgC) + (float64(fgC)-float64(bgC))*alpha))
				b := int32(math.Round(float64(bb) + (float64(fb)-float64(bb))*alpha))
				fg = tcell.NewRGBColor(r, g, b)
			}
			screen.SetContent(col, y, mainc, combc, style.Foreground(fg))
		}
		col += step
	}
}
