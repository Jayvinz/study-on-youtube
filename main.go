// Study on YouTube：个人 YouTube 精学站点（Go 版）。
//
// 用法：
//
//	ytstudy                         启动 HTTP 服务（默认 http://127.0.0.1:8787）
//	ytstudy serve                   同上
//	ytstudy version                 打印版本号
//	ytstudy hash-password <密码>     生成可写入 ADMIN_PASSWORD_HASH 的 scrypt 哈希
//	ytstudy reset-auth              清除已保存的管理员账号密码（下次启动恢复初始凭据）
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
	"ytstudy/internal/lang"
	"ytstudy/internal/llm"
	"ytstudy/internal/pipeline"
	"ytstudy/internal/server"
	"ytstudy/internal/store"
)

// version 在发布构建时通过 -ldflags "-X main.version=v0.9.0" 注入。
var version = "dev"

func main() {
	args := os.Args[1:]
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		os.Exit(serve())
	case "version", "--version", "-v":
		fmt.Println(version)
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
	case "reset-auth":
		os.Exit(resetAuth())
	case "retry-task":
		if len(args) < 2 || args[1] == "" {
			fmt.Fprintln(os.Stderr, "usage: ytstudy retry-task <taskId>")
			os.Exit(2)
		}
		os.Exit(retryTask(args[1]))
	default:
		fmt.Fprintf(os.Stderr, "未知子命令: %s\n用法: ytstudy [serve | version | hash-password <密码> | reset-auth | retry-task <taskId>]\n", cmd)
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
		desc := fmt.Sprintf("本地 ASR (%s%s)", a.Model, langPart)
		if a.CloudFallback {
			desc += "，失败回退 SiliconFlow 云端 " + a.SiliconFlow.Model
		}
		return desc
	}
}

func serve() int {
	root := config.ResolveRoot()
	cfg, err := config.Load(config.OSEnv, root)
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

	llmClient := llm.New(cfg.LLM)
	mgr := pipeline.NewManager(&cfg, st, llmClient)
	srv, err := server.New(&cfg, st, mgr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "[auth]", err)
		return 1
	}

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

	httpServer := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	fmt.Printf("Study on YouTube 已启动: http://%s:%d（版本 %s）\n", cfg.Host, cfg.Port, version)
	llmModel := cfg.LLM.Model
	if llmModel == "" {
		llmModel = "(未配置)"
	}
	llmURL := cfg.LLM.BaseURL
	if llmURL == "" {
		llmURL = "-"
	}
	fmt.Printf("LLM: %s @ %s\n", llmModel, llmURL)
	fmt.Printf("主语言: %s (%s)（可用 PRIMARY_LANGUAGE 或设置页调整）\n", lang.NativeName(srv.PrimaryLanguage()), srv.PrimaryLanguage())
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
	effCfg := cfg
	effCfg.ASR.Provider = srv.ASRProvider()
	fmt.Printf("字幕管线: %s (provider=%s) + LLM 修正%s\n", asrDesc(&effCfg), effCfg.ASR.Provider, fixLabel)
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
	if srv.AuthEnabled() {
		if srv.SetupRequired() {
			fmt.Printf("登录保护: 已启用（默认账号 %s / 默认密码 %s，首次登录后需完成账号密码设置）\n", auth.DefaultUsername, auth.DefaultPassword)
		} else {
			fmt.Printf("登录保护: 已启用（管理员账号: %s）\n", srv.Username())
		}
	} else {
		fmt.Println("登录保护: 未启用（ALLOW_INSECURE_NO_AUTH=1，仅适合本机使用）")
	}
	if !srv.AuthEnabled() && !config.IsLoopbackHost(cfg.Host) {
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

func resetAuth() int {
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
	if err := st.DeleteSettings(auth.SettingUsername, auth.SettingPasswordHash, auth.SettingInitialized); err != nil {
		fmt.Fprintln(os.Stderr, "重置管理员凭据失败:", err)
		return 1
	}
	fmt.Printf("已清除管理员账号密码。下次启动服务后将恢复初始凭据（默认账号 %s / 默认密码 %s，或环境变量 ADMIN_PASSWORD* 指定的初始密码），首次登录需重新设置。\n", auth.DefaultUsername, auth.DefaultPassword)
	return 0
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
