// YT 精学：个人 YouTube 精学站点（Go 版）。
//
// 用法：
//
//	ytstudy                         启动 HTTP 服务（默认 http://127.0.0.1:8787）
//	ytstudy serve                   同上
//	ytstudy hash-password <密码>     生成可写入 ADMIN_PASSWORD_HASH 的 scrypt 哈希
//	ytstudy retry-task <taskId>     命令行重试某个任务并打印阶段/进度日志
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ytstudy/internal/auth"
	"ytstudy/internal/cli"
	"ytstudy/internal/config"
	"ytstudy/internal/llm"
	"ytstudy/internal/pipeline"
	"ytstudy/internal/server"
	"ytstudy/internal/store"
)

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		os.Exit(serve())
	case "hash-password":
		if len(args) < 2 || args[1] == "" {
			fmt.Fprintln(os.Stderr, "用法: ytstudy hash-password <密码>")
			os.Exit(2)
		}
		h, err := auth.HashPassword(args[1])
		if err != nil {
			fmt.Fprintln(os.Stderr, "生成密码哈希失败:", err)
			os.Exit(1)
		}
		fmt.Println(h)
	case "retry-task":
		if len(args) < 2 || args[1] == "" {
			fmt.Fprintln(os.Stderr, "usage: ytstudy retry-task <taskId>")
			os.Exit(2)
		}
		os.Exit(retryTask(args[1]))
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n用法: ytstudy [serve | hash-password <密码> | retry-task <taskId>]\n", cmd)
		os.Exit(2)
	}
}

func asrDesc(cfg *config.Config) string {
	a := cfg.ASR
	switch a.Provider {
	case "modelscope-studio":
		return "ModelScope Studio (" + a.Model + ")"
	case "siliconflow":
		chunk := strconv.FormatFloat(a.SiliconFlow.ChunkSec, 'f', -1, 64)
		desc := fmt.Sprintf("SiliconFlow 云端 ASR (%s @ %s，分片 %ss × 并发 %d", a.SiliconFlow.Model, a.SiliconFlow.BaseURL, chunk, a.SiliconFlow.Concurrency)
		if a.LocalFallback {
			desc += "，失败回退本地 " + a.Model
		}
		return desc + ")"
	default:
		langPart := ", 自动检测语言"
		if a.Lang != "" {
			langPart = ", lang=" + a.Lang
		}
		return fmt.Sprintf("本地 ASR (%s%s)", a.Model, langPart)
	}
}

func serve() int {
	root := config.ResolveRoot()
	cfg, err := config.Load(config.OSEnv, root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}

	// 启动前安全校验：非本机监听必须配置管理员密码
	if !cfg.Auth.Enabled && !config.IsLoopbackHost(cfg.Host) && !cfg.AllowInsecureNoAuth {
		fmt.Fprintf(os.Stderr, "[security] 拒绝启动：HOST=%s 不是本机回环地址且未配置管理员密码。请设置 ADMIN_PASSWORD 或 ADMIN_PASSWORD_HASH；或改回 HOST=127.0.0.1；或显式设置 ALLOW_INSECURE_NO_AUTH=1（不推荐，公网暴露无认证）。\n", cfg.Host)
		return 1
	}

	st, err := store.Open(cfg.DataDir, cfg.MediaDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[db]", err)
		return 1
	}
	defer st.Close()

	llmClient := llm.New(cfg.LLM)
	mgr := pipeline.NewManager(&cfg, st, llmClient)

	// 服务重启恢复：中断中的任务标记失败；排队中的重新入队
	if ids, err := st.ListByStatus("running"); err == nil {
		for _, id := range ids {
			_ = st.UpdateTask(id, map[string]any{"status": "error", "error": "服务重启导致生成中断，请点击重试"})
		}
	}
	if ids, err := st.ListByStatus("queued"); err == nil {
		for _, id := range ids {
			mgr.Enqueue(id)
		}
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		fmt.Fprintf(os.Stderr, "监听 %s:%d 失败: %v\n", cfg.Host, cfg.Port, err)
		return 1
	}

	httpServer := &http.Server{Handler: server.New(&cfg, st, mgr)}

	fmt.Printf("YT 精学已启动: http://%s:%d\n", cfg.Host, cfg.Port)
	llmModel := cfg.LLM.Model
	if llmModel == "" {
		llmModel = "(未配置)"
	}
	llmURL := cfg.LLM.BaseURL
	if llmURL == "" {
		llmURL = "-"
	}
	fmt.Printf("LLM: %s @ %s\n", llmModel, llmURL)
	if len(cfg.Proxies) > 0 {
		masked := make([]string, len(cfg.Proxies))
		for i, p := range cfg.Proxies {
			masked[i] = config.MaskProxy(p)
		}
		fmt.Printf("代理: %s\n", strings.Join(masked, ", "))
	} else {
		fmt.Println("代理: (直连)")
	}
	fixLabel := "关"
	if cfg.ASR.LLMFix {
		fixLabel = "开"
	}
	fmt.Printf("字幕管线: %s (provider=%s) + LLM 修正%s\n", asrDesc(&cfg), cfg.ASR.Provider, fixLabel)
	cookieReady := cfg.CookieFile != "" && fileExists(cfg.CookieFile)
	cookieLabel := "未配置"
	if cookieReady {
		cookieLabel = "已加载"
	}
	jsLabel := cfg.JSRuntime
	if jsLabel == "" {
		jsLabel = "未检测到"
	}
	fmt.Printf("音频源: yt-dlp 最佳音轨（cookies: %s，JS 运行时: %s）\n", cookieLabel, jsLabel)
	if cfg.Auth.Enabled {
		fmt.Println("登录保护: 已启用")
	} else {
		fmt.Println("登录保护: 未启用（仅适合本机使用）")
	}
	if !cfg.Auth.Enabled && !config.IsLoopbackHost(cfg.Host) {
		log.Println("[security] 警告：ALLOW_INSECURE_NO_AUTH=1 已启用，无密码监听非本机地址，请勿暴露到公网")
	}
	if !config.IsLoopbackHost(cfg.Host) {
		log.Println("[security] 注意：当前监听非本机地址。若面向公网，请通过 HTTPS 反向代理暴露并设置 COOKIE_SECURE=1（见 README 部署说明）")
	}

	serveErr := make(chan error, 1)
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sigCh:
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(ctx)
		return 0
	case err := <-serveErr:
		if err != nil {
			fmt.Fprintln(os.Stderr, "[server]", err)
			return 1
		}
		return 0
	}
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func retryTask(id string) int {
	cfg, err := config.Load(config.OSEnv, config.ResolveRoot())
	if err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 1
	}
	st, err := store.Open(cfg.DataDir, cfg.MediaDir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[db]", err)
		return 1
	}
	defer st.Close()
	mgr := pipeline.NewManager(&cfg, st, llm.New(cfg.LLM))
	return cli.Retry(mgr, st, id)
}
