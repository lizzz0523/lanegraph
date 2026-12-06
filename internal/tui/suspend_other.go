//go:build !unix

package tui

// suspendProcess 在没有 Unix 作业控制信号的平台上不做任何事；
// 这些平台的 screen 通常也不支持 Suspend，Application.Suspend 不会走到这里。
func suspendProcess() {}
