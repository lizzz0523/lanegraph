//go:build !unix

package tui

// queryCellSize 在非 Unix 平台上回退为默认字符格像素比例（1:2）。
func queryCellSize() (float64, float64) {
	return defaultCellWidth, defaultCellHeight
}
