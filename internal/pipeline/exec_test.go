package pipeline

import (
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

func longRunningCmd() (string, []string) {
	if runtime.GOOS == "windows" {
		return "ping", []string{"-n", "30", "127.0.0.1"}
	}
	return "sleep", []string{"30"}
}

func TestRunCmdTimeoutKillsProcess(t *testing.T) {
	cmd, args := longRunningCmd()
	start := time.Now()
	_, err := runCmd(context.Background(), cmd, args, cmdOpts{Timeout: 400 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "执行超时") {
		t.Fatalf("超时应返回执行超时错误: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("超时后应尽快返回并终止子进程，实际耗时 %v", time.Since(start))
	}
}

func TestRunCmdCancelKillsProcess(t *testing.T) {
	cmd, args := longRunningCmd()
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runCmd(ctx, cmd, args, cmdOpts{Timeout: 0})
	if err != errAborted {
		t.Fatalf("取消应返回 errAborted: %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("取消后应尽快返回，实际耗时 %v", time.Since(start))
	}
}
