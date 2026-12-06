//go:build unix

package tui

import "syscall"

// suspendProcess 向整个进程组发送 SIGTSTP，复刻终端 Ctrl+Z 的行为。
// 用进程组而不是单个 pid，能让 go run 这类父进程也一起停下，
// shell 才收得到作业停止、拿回提示符。
func suspendProcess() {
	_ = syscall.Kill(0, syscall.SIGTSTP)
}
