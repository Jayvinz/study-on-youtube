package pipeline

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"ytstudy/internal/executil"
)

// errAborted 表示任务被取消。
var errAborted = errors.New("任务已取消")

// isAborted 判断错误是否为取消导致。
func isAborted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, errAborted)
}

type cmdOpts struct {
	Timeout       time.Duration // 0 表示不设超时（由取消机制终止）
	Env           []string      // 追加到进程环境变量的 KEY=VALUE
	IncludeStderr bool          // 成功时把 stderr 拼在 stdout 之后
}

var (
	reErrorLine = regexp.MustCompile(`(?i)ERROR`)
	reNewline   = regexp.MustCompile(`\r?\n`)
)

// runCmd 运行外部命令并返回 stdout（失败时返回可读错误信息）。
func runCmd(ctx context.Context, cmd string, args []string, opts cmdOpts) (string, error) {
	if ctx.Err() != nil {
		return "", errAborted
	}
	c := exec.Command(cmd, args...)
	executil.Prepare(c)
	if len(opts.Env) > 0 {
		c.Env = append(os.Environ(), opts.Env...)
	}
	var out, errBuf bytes.Buffer
	c.Stdout = &out
	c.Stderr = &errBuf
	c.WaitDelay = 5 * time.Second

	if err := c.Start(); err != nil {
		return "", fmt.Errorf("无法启动 %s: %v", filepath.Base(cmd), err)
	}

	done := make(chan error, 1)
	go func() { done <- c.Wait() }()

	var timer <-chan time.Time
	if opts.Timeout > 0 {
		t := time.NewTimer(opts.Timeout)
		defer t.Stop()
		timer = t.C
	}

	select {
	case <-ctx.Done():
		go executil.KillTree(c)
		return "", errAborted
	case <-timer:
		go executil.KillTree(c)
		return "", fmt.Errorf("%s 执行超时", filepath.Base(cmd))
	case err := <-done:
		if ctx.Err() != nil {
			return "", errAborted
		}
		if err == nil {
			if opts.IncludeStderr {
				return out.String() + errBuf.String(), nil
			}
			return out.String(), nil
		}
		raw := errBuf.String()
		if strings.TrimSpace(raw) == "" {
			raw = out.String()
		}
		lines := make([]string, 0)
		for _, l := range reNewline.Split(raw, -1) {
			if t := strings.TrimSpace(l); t != "" {
				lines = append(lines, t)
			}
		}
		msg := ""
		for i := len(lines) - 1; i >= 0; i-- {
			if reErrorLine.MatchString(lines[i]) {
				msg = lines[i]
				break
			}
		}
		if msg == "" && len(lines) > 0 {
			msg = lines[len(lines)-1]
		}
		if msg == "" {
			msg = fmt.Sprintf("exit %d", exitCode(err))
		}
		return "", errors.New(msg)
	}
}

func exitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// sleepCtx 等待指定时长，期间可被取消。
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return errAborted
	case <-t.C:
		return nil
	}
}
