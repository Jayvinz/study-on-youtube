//go:build windows

// Package executil 提供平台相关的子进程辅助：隐藏窗口与终止进程树。
package executil

import (
	"os/exec"
	"strconv"
	"syscall"
)

// HideWindow 让子进程不弹出控制台窗口。
func HideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}

// Prepare 让子进程不弹出控制台窗口。
func Prepare(cmd *exec.Cmd) {
	HideWindow(cmd)
}

// KillTree 在 Windows 下用 taskkill /T /F 终止整个进程树，失败则退回 Kill 当前进程。
func KillTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	kill := exec.Command("taskkill", "/pid", strconv.Itoa(pid), "/T", "/F")
	HideWindow(kill)
	if err := kill.Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}
