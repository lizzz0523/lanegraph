package tui

import "github.com/gdamore/tcell/v2"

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
