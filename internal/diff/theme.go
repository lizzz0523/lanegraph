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
	fgText     = ansiFg(221, 225, 234)
	fgHunk     = ansiFg(212, 177, 114)
	fgBorder   = ansiFg(62, 68, 82)
	fgDeleted  = ansiFg(216, 122, 122)
	fgInserted = ansiFg(122, 194, 142)
	fgMuted    = ansiFg(108, 116, 134)

	fgWordDeleted  = ansiFg(242, 200, 200)
	bgWordDeleted  = ansiBg(104, 42, 46)
	fgWordInserted = ansiFg(200, 236, 210)
	bgWordInserted = ansiBg(38, 84, 56)

	bgDeleted  = ansiBg(46, 29, 33)
	bgInserted = ansiBg(27, 44, 36)
	bgMuted    = ansiBg(28, 31, 39)

	fgDeletedNo  = ansiFg(168, 96, 98)
	bgDeletedNo  = ansiBg(39, 25, 29)
	fgInsertedNo = ansiFg(92, 152, 110)
	bgInsertedNo = ansiBg(23, 37, 31)
)
