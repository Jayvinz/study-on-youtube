//go:build !windows

// Package executil 提供平台相关的子进程辅助：隐藏窗口与终止进程树。
package executil

import (
	"os/exec"
	"syscall"
	"time"
)

// HideWindow 在类 Unix 平台无需处理。
func HideWindow(cmd *exec.Cmd) {}

// KillTree 以进程组为单位终止子进程树：先 SIGTERM，3 秒后 SIGKILL。
func KillTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.AfterFunc(3*time.Second, func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})
}

// Prepare 让子进程成为独立进程组组长，便于整棵进程树一起终止。
func Prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
