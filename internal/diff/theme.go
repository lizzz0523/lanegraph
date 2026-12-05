package diff

import "fmt"

func ansiFg(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func ansiBg(r, g, b uint8) string {
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

const ansiReset = "\x1b[0m"

var (
	fgText     = ansiFg(212, 212, 212)
	fgHunk     = ansiFg(255, 221, 153)
	fgBorder   = "\x1b[2m" + ansiFg(255, 241, 214)
	fgDeleted  = ansiFg(204, 102, 102)
	fgInserted = ansiFg(102, 204, 102)
	fgMuted    = ansiFg(102, 102, 102)

	fgWordDeleted  = ansiFg(255, 204, 204)
	bgWordDeleted  = ansiBg(144, 16, 17)
	fgWordInserted = ansiFg(204, 255, 204)
	bgWordInserted = ansiBg(0, 96, 0)

	bgDeleted  = ansiBg(59, 35, 35)
	bgInserted = ansiBg(32, 53, 42)

	// bgShade 是左右对照下某一侧没有对应行时的占位底色，
	// 取在面板底色和选中色之间，鼠标悬停时选中色仍然更亮。
	bgShade = ansiBg(58, 61, 68)

	fgDeletedNo  = ansiFg(176, 88, 88)
	bgDeletedNo  = ansiBg(51, 30, 30)
	fgInsertedNo = ansiFg(88, 176, 88)
	bgInsertedNo = ansiBg(27, 45, 36)
)
