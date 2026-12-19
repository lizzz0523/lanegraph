//go:build unix

package tui

import (
	"os"

	"golang.org/x/sys/unix"
)

// queryCellSize 通过 TIOCGWINSZ 读取单个字符格的像素宽高；获取失败时返回默认值。
func queryCellSize() (float64, float64) {
	for _, f := range []*os.File{os.Stdout, os.Stdin} {
		ws, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
		if err == nil && ws.Col > 0 && ws.Row > 0 && ws.Xpixel > 0 && ws.Ypixel > 0 {
			return float64(ws.Xpixel) / float64(ws.Col), float64(ws.Ypixel) / float64(ws.Row)
		}
	}
	return defaultCellWidth, defaultCellHeight
}
