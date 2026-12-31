// Package server 实现 HTTP 服务：路由、鉴权门禁、安全响应头、静态资源与全部 JSON API。
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"ytstudy/internal/auth"
	"ytstudy/internal/config"
	"ytstudy/internal/cookies"
	"ytstudy/internal/executil"
	"ytstudy/internal/lang"
	"ytstudy/internal/pipeline"
	"ytstudy/internal/store"
	"ytstudy/internal/util"
)

const (
	sessionCookie = "yt_session"
	sessionTTL    = 7 * 24 * time.Hour
	maxBodyBytes  = 1024 * 1024
)

const csp = "default-src 'self'; " +
	"script-src 'self' https://www.youtube.com https://s.ytimg.com; " +
	"style-src 'self' 'unsafe-inline' https://www.youtube.com; " +
	"img-src 'self' data: https://i.ytimg.com https://*.ytimg.com; " +
	"frame-src https://www.youtube.com https://www.youtube-nocookie.com; " +
	"connect-src 'self' https://www.youtube.com; " +
	"media-src 'self' https://*.googlevideo.com; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

var mimeTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".webp": "image/webp",
	".svg":  "image/svg+xml",
}

var (
	reTaskOne      = regexp.MustCompile(`^/api/tasks/([a-f0-9]+)$`)
	reTaskCancel   = regexp.MustCompile(`^/api/tasks/([a-f0-9]+)/cancel$`)
	reTaskFavorite = regexp.MustCompile(`^/api/tasks/([a-f0-9]+)/favorite$`)
	reTaskNotes    = regexp.MustCompile(`^/api/tasks/([a-f0-9]+)/notes$`)
	reTaskRetry    = regexp.MustCompile(`^/api/tasks/([a-f0-9]+)/retry$`)
	reStudyPage    = regexp.MustCompile(`^/study/[a-f0-9]+/?$`)
	reMediaExt     = regexp.MustCompile(`(?i)\.(jpe?g|png|webp)$`)
	reVideoURL     = regexp.MustCompile(`(?:youtu\.be/|[?&]v=|/shorts/|/embed/|/live/)([A-Za-z0-9_-]{11})(?:[?&#/]|$)`)
	reVideoIDOnly  = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)
)

// Server 持有 HTTP 处理器所需的全部依赖。
type Server struct {
	cfg       *config.Config
	store     *store.Store
	mgr       *pipeline.Manager
	sessions  *auth.SessionStore
	limiter   *auth.LoginLimiter
	creds     *auth.Credentials
	startTime time.Time

	execMu    sync.Mutex
	execCache map[string]execCacheEntry
}

type execCacheEntry struct {
	at time.Time
	ok bool
}

// respWriter 记录响应头是否已写出，供 panic 兜底判断。
type respWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *respWriter) WriteHeader(code int) {
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *respWriter) Write(b []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(b)
}

// New 创建 HTTP 服务，并加载（首次启动时写入）管理员凭据。
func New(cfg *config.Config, st *store.Store, mgr *pipeline.Manager) (*Server, error) {
	creds, err := auth.LoadCredentials(st, cfg.Auth)
	if err != nil {
		return nil, err
	}
	return &Server{
		cfg:       cfg,
		store:     st,
		mgr:       mgr,
		sessions:  auth.NewSessionStore(sessionTTL),
		limiter:   auth.NewLoginLimiter(5, 15*time.Minute, 15*time.Minute),
		creds:     creds,
		startTime: time.Now(),
		execCache: make(map[string]execCacheEntry),
	}, nil
}

// AuthEnabled 报告是否启用登录保护（ALLOW_INSECURE_NO_AUTH=1 时关闭）。
func (s *Server) AuthEnabled() bool { return !s.cfg.AllowInsecureNoAuth }

// SetupRequired 报告是否仍需完成首次账号密码设置。
func (s *Server) SetupRequired() bool { return s.AuthEnabled() && s.creds.NeedsSetup() }

// Username 返回当前管理员账号。
func (s *Server) Username() string { return s.creds.Username() }

// ── 通用工具 ──

func writeJSON(rw *respWriter, code int, data any, headers map[string]string) {
	body, err := json.Marshal(data)
	if err != nil {
		body = []byte(`{"error":"internal error"}`)
		code = 500
	}
	h := rw.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	for k, v := range headers {
		h.Set(k, v)
	}
	rw.WriteHeader(code)
	_, _ = rw.Write(body)
}

func jsonError(rw *respWriter, code int, msg string) {
	writeJSON(rw, code, map[string]string{"error": msg}, nil)
}

// jsonErrorCode 返回带稳定错误码的错误响应，前端据此做界面语言本地化。
func jsonErrorCode(rw *respWriter, httpCode int, errCode, msg string) {
	writeJSON(rw, httpCode, map[string]string{"error": msg, "code": errCode}, nil)
}

// PrimaryLanguage 返回当前生效的主语言：SQLite settings 优先，其次环境变量默认值，最后回退中文。
func (s *Server) PrimaryLanguage() string {
	if v, ok, err := s.store.GetSetting(lang.SettingPrimary); err == nil && ok {
		if n := lang.Normalize(v); lang.Valid(n) {
			return n
		}
	}
	if n := lang.Normalize(s.cfg.PrimaryLanguage); lang.Valid(n) {
		return n
	}
	return lang.Default
}

// ASRProvider 返回当前生效的 ASR 优先方案：SQLite settings 优先，其次环境变量默认值。
func (s *Server) ASRProvider() string {
	if v, ok, err := s.store.GetSetting(pipeline.SettingASRProvider); err == nil && ok {
		if p := strings.ToLower(strings.TrimSpace(v)); p == "local" || p == "siliconflow" {
			return p
		}
	}
	return s.cfg.ASR.Provider
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if !s.cfg.TrustProxy {
		return false
	}
	proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0])
	return strings.ToLower(proto) == "https"
}

func (s *Server) applySecurityHeaders(rw *respWriter, r *http.Request) {
	h := rw.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Content-Security-Policy", csp)
	if s.isHTTPS(r) {
		h.Set("Strict-Transport-Security", "max-age=15552000")
	}
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxy {
		fwd := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
		if fwd != "" {
			return fwd
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return strings.TrimPrefix(host, "::ffff:")
}

func (s *Server) cookieAttrs(r *http.Request) string {
	attrs := "Path=/; HttpOnly; SameSite=Lax"
	if s.cfg.CookieSecure || s.isHTTPS(r) {
		attrs += "; Secure"
	}
	return attrs
}

func (s *Server) getSession(r *http.Request) *auth.Session {
	token := auth.ParseCookies(r.Header.Get("Cookie"))[sessionCookie]
	if token == "" {
		return nil
	}
	return s.sessions.Get(token)
}

// ExtractVideoID 从 YouTube 链接或 11 位视频 ID 中提取视频 ID。
func ExtractVideoID(input string) string {
	s := strings.TrimSpace(input)
	if m := reVideoURL.FindStringSubmatch(s); len(m) == 2 {
		return m[1]
	}
	if reVideoIDOnly.MatchString(s) {
		return s
	}
	return ""
}

func readBody(r *http.Request) (map[string]any, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	if err != nil {
		return nil, errors.New("读取请求体失败")
	}
	if len(data) > maxBodyBytes {
		return nil, errors.New("请求体过大")
	}
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, errors.New("无效的 JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("无效的 JSON")
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return map[string]any{}, nil
	}
	return obj, nil
}

// jsString 模拟 JS 的 String(v ?? ”)。
func jsString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// jsTruthy 模拟 JS 的 !!v。
func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case json.Number:
		f, err := t.Float64()
		return err == nil && f != 0
	default:
		return true
	}
}

func parseLooseInt(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return int(f)
}

// ── 静态文件 ──

func serveFile(rw *respWriter, r *http.Request, file string, cache bool) {
	st, err := os.Stat(file)
	if err != nil || st.IsDir() {
		jsonError(rw, 404, "not found")
		return
	}
	f, err := os.Open(file)
	if err != nil {
		jsonError(rw, 404, "not found")
		return
	}
	defer f.Close()
	h := rw.Header()
	ct := mimeTypes[strings.ToLower(filepath.Ext(file))]
	if ct == "" {
		ct = "application/octet-stream"
	}
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.FormatInt(st.Size(), 10))
	if cache {
		h.Set("Cache-Control", "private, max-age=86400")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	rw.WriteHeader(200)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(rw, f)
}

// staticFiles 是 public/ 目录下允许直接访问的静态文件白名单。
var staticFiles = map[string]bool{
	"index.html":    true,
	"study.html":    true,
	"cookies.html":  true,
	"login.html":    true,
	"login.js":      true,
	"home.js":       true,
	"study.js":      true,
	"cookies.js":    true,
	"common.js":     true,
	"markdown.js":   true,
	"theme.js":      true,
	"i18n.js":       true,
	"settings.html": true,
	"settings.js":   true,
	"style.css":     true,
}

func (s *Server) serveStatic(rw *respWriter, r *http.Request, name string) {
	if !staticFiles[name] {
		jsonError(rw, 404, "not found")
		return
	}
	serveFile(rw, r, filepath.Join(s.cfg.Root, "public", name), false)
}

// ── 健康检查 ──

type healthCheck struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type healthPayload struct {
	OK        bool  `json:"ok"`
	UptimeSec int64 `json:"uptimeSec"`
	Checks    struct {
		DB       healthCheck `json:"db"`
		MediaDir healthCheck `json:"mediaDir"`
		YTDLP    healthCheck `json:"ytdlp"`
		FFmpeg   healthCheck `json:"ffmpeg"`
	} `json:"checks"`
	Proxy struct {
		Configured bool `json:"configured"`
	} `json:"proxy"`
	Auth struct {
		Enabled       bool `json:"enabled"`
		SetupRequired bool `json:"setupRequired"`
	} `json:"auth"`
	Queue           pipeline.QueueStatus `json:"queue"`
	PrimaryLanguage string               `json:"primaryLanguage"`
	ASRProvider     string               `json:"asrProvider"`
}

func (s *Server) checkExecutable(cmd string, args ...string) bool {
	s.execMu.Lock()
	if hit, ok := s.execCache[cmd]; ok && time.Since(hit.at) < 60*time.Second {
		s.execMu.Unlock()
		return hit.ok
	}
	s.execMu.Unlock()

	ok := false
	func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, cmd, args...)
		executil.Prepare(c)
		if err := c.Run(); err == nil {
			ok = true
		}
	}()

	s.execMu.Lock()
	s.execCache[cmd] = execCacheEntry{at: time.Now(), ok: ok}
	s.execMu.Unlock()
	return ok
}

func (s *Server) healthPayload() healthPayload {
	var p healthPayload
	if err := s.store.Ping(); err != nil {
		p.Checks.DB = healthCheck{OK: false, Error: err.Error()}
	} else {
		p.Checks.DB = healthCheck{OK: true}
	}
	writable := false
	if f, err := os.CreateTemp(s.cfg.MediaDir, ".health-*"); err == nil {
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		writable = true
	}
	p.Checks.MediaDir = healthCheck{OK: writable}
	p.Checks.YTDLP = healthCheck{OK: s.checkExecutable(s.cfg.YTDLP, "--version")}
	p.Checks.FFmpeg = healthCheck{OK: s.checkExecutable(s.cfg.FFmpeg, "-version")}
	p.OK = p.Checks.DB.OK && p.Checks.MediaDir.OK && p.Checks.YTDLP.OK && p.Checks.FFmpeg.OK
	p.UptimeSec = int64(math.Round(time.Since(s.startTime).Seconds()))
	p.Proxy.Configured = len(s.cfg.Proxies) > 0
	p.Auth.Enabled = s.AuthEnabled()
	p.Auth.SetupRequired = s.SetupRequired()
	p.Queue = s.mgr.QueueStatus()
	p.PrimaryLanguage = s.PrimaryLanguage()
	p.ASRProvider = s.ASRProvider()
	return p
}

// ── 路由 ──

func isPublicRoute(pathname, method string) bool {
	read := method == http.MethodGet || method == http.MethodHead
	if pathname == "/healthz" && read {
		return true
	}
	if (pathname == "/login" || pathname == "/login.html") && read {
		return true
	}
	if pathname == "/api/session" && read {
		return true
	}
	if pathname == "/api/login" && method == http.MethodPost {
		return true
	}
	if pathname == "/api/setup" && method == http.MethodPost {
		return true
	}
	if pathname == "/api/logout" && method == http.MethodPost {
		return true
	}
	if read && (pathname == "/style.css" || pathname == "/common.js" || pathname == "/login.js" || pathname == "/theme.js" || pathname == "/i18n.js") {
		return true
	}
	return false
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rw := &respWriter{ResponseWriter: w}
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[server] panic: %v\n%s", rec, debug.Stack())
			if !rw.wrote {
				jsonError(rw, 500, "服务器内部错误")
			}
		}
	}()
	s.route(rw, r)
}

func (s *Server) route(rw *respWriter, r *http.Request) {
	pathname := r.URL.Path
	if pathname == "" {
		pathname = "/"
	}
	method := r.Method
	read := method == http.MethodGet || method == http.MethodHead

	s.applySecurityHeaders(rw, r)

	sess := s.getSession(r)
	authEnabled := s.AuthEnabled()
	setupRequired := authEnabled && s.creds.NeedsSetup()
	authed := !authEnabled || (sess != nil && !setupRequired)
	if !authed && !isPublicRoute(pathname, method) {
		msg := "未登录"
		if authEnabled && setupRequired && sess != nil {
			msg = "请先完成初始账号密码设置"
		}
		if strings.HasPrefix(pathname, "/api/") || strings.HasPrefix(pathname, "/media/") {
			jsonError(rw, 401, msg)
			return
		}
		if read {
			rawPath := r.URL.EscapedPath()
			if rawPath == "" {
				rawPath = "/"
			}
			next := rawPath
			if r.URL.RawQuery != "" {
				next += "?" + r.URL.RawQuery
			}
			rw.Header().Set("Location", "/login?next="+urlQueryEscape(next))
			rw.WriteHeader(302)
			return
		}
		jsonError(rw, 401, msg)
		return
	}

	// ── 健康检查 ──
	if pathname == "/healthz" && read {
		p := s.healthPayload()
		code := 200
		if !p.OK {
			code = 503
		}
		writeJSON(rw, code, p, nil)
		return
	}

	// ── 登录 / 会话 ──
	if pathname == "/api/session" && method == http.MethodGet {
		out := map[string]any{
			"authEnabled":            authEnabled,
			"authed":                 authed,
			"primaryLanguage":        s.PrimaryLanguage(),
			"defaultPrimaryLanguage": s.cfg.PrimaryLanguage,
			"asrProvider":            s.ASRProvider(),
			"defaultAsrProvider":     s.cfg.ASR.Provider,
			"languages":              lang.All(),
		}
		if authEnabled {
			out["setupRequired"] = setupRequired
			if setupRequired && sess != nil {
				out["setupPending"] = true
			}
			if authed {
				out["username"] = s.creds.Username()
			}
		}
		writeJSON(rw, 200, out, nil)
		return
	}
	if pathname == "/api/login" && method == http.MethodPost {
		s.handleLogin(rw, r)
		return
	}
	if pathname == "/api/setup" && method == http.MethodPost {
		s.handleSetup(rw, r)
		return
	}
	if pathname == "/api/logout" && method == http.MethodPost {
		token := auth.ParseCookies(r.Header.Get("Cookie"))[sessionCookie]
		s.sessions.Destroy(token)
		rw.Header().Set("Set-Cookie", fmt.Sprintf("%s=; Max-Age=0; %s", sessionCookie, s.cookieAttrs(r)))
		writeJSON(rw, 200, map[string]any{"ok": true}, nil)
		return
	}
	if (pathname == "/login" || pathname == "/login.html") && read {
		if authed {
			rw.Header().Set("Location", "/")
			rw.WriteHeader(302)
			return
		}
		serveFile(rw, r, filepath.Join(s.cfg.Root, "public", "login.html"), false)
		return
	}

	// ── 设置 ──
	if pathname == "/settings" && read {
		serveFile(rw, r, filepath.Join(s.cfg.Root, "public", "settings.html"), false)
		return
	}
	if pathname == "/api/settings/language" && method == http.MethodPost {
		s.handleSetLanguage(rw, r)
		return
	}
	if pathname == "/api/settings/asr" && method == http.MethodPost {
		s.handleSetASR(rw, r)
		return
	}

	// ── Cookie 管理 ──
	if pathname == "/cookies" && read {
		serveFile(rw, r, filepath.Join(s.cfg.Root, "public", "cookies.html"), false)
		return
	}
	if pathname == "/api/cookies" && method == http.MethodGet {
		writeJSON(rw, 200, cookies.ReadStatus(s.cfg.CookieFile), nil)
		return
	}
	if pathname == "/api/cookies" && method == http.MethodPost {
		s.handleCookiesPost(rw, r)
		return
	}

	// ── 任务 API ──
	if pathname == "/api/tasks" && method == http.MethodGet {
		favParam := strings.ToLower(r.URL.Query().Get("favorite"))
		favorite := favParam == "1" || favParam == "true"
		result, err := s.store.ListTasks(
			parseLooseInt(r.URL.Query().Get("page")),
			parseLooseInt(r.URL.Query().Get("limit")),
			favorite,
		)
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		writeJSON(rw, 200, struct {
			store.ListResult
			Items []store.TaskSummary `json:"items"`
		}{ListResult: result, Items: result.Tasks}, nil)
		return
	}
	if pathname == "/api/tasks" && method == http.MethodPost {
		body, err := readBody(r)
		if err != nil {
			jsonError(rw, 400, err.Error())
			return
		}
		videoID := ExtractVideoID(jsString(body["url"]))
		if videoID == "" {
			jsonErrorCode(rw, 400, "invalid_url", "无法识别 YouTube 链接，请输入视频 URL 或 11 位视频 ID")
			return
		}
		id := util.RandomHex(5)
		task, err := s.store.CreateTask(id,
			"https://www.youtube.com/watch?v="+videoID,
			videoID,
			"视频 "+videoID,
			"https://i.ytimg.com/vi/"+videoID+"/hqdefault.jpg",
		)
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		s.mgr.Enqueue(id)
		writeJSON(rw, 201, task, nil)
		return
	}

	if m := reTaskOne.FindStringSubmatch(pathname); m != nil {
		switch method {
		case http.MethodGet:
			task, err := s.store.GetTask(m[1])
			if err != nil {
				jsonError(rw, 500, err.Error())
				return
			}
			if task == nil {
				jsonError(rw, 404, "任务不存在")
				return
			}
			writeJSON(rw, 200, task, nil)
			return
		case http.MethodDelete:
			task, err := s.store.GetTask(m[1])
			if err != nil {
				jsonError(rw, 500, err.Error())
				return
			}
			if task == nil {
				jsonError(rw, 404, "任务不存在")
				return
			}
			// 运行中的任务必须同时终止后台管线/子进程
			s.mgr.CancelTask(m[1])
			if err := s.store.DeleteTask(m[1]); err != nil {
				jsonError(rw, 500, err.Error())
				return
			}
			_ = os.RemoveAll(filepath.Join(s.cfg.MediaDir, m[1]))
			writeJSON(rw, 200, map[string]any{"ok": true}, nil)
			return
		}
	}
	if m := reTaskCancel.FindStringSubmatch(pathname); m != nil && method == http.MethodPost {
		row, err := s.store.GetTaskRow(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		if row == nil {
			jsonError(rw, 404, "任务不存在")
			return
		}
		wasActive := row.Status == "running" || row.Status == "queued"
		s.mgr.CancelTask(m[1])
		if wasActive {
			// 条件更新：仅当任务仍处于活动状态时写入 cancelled，避免覆盖刚好完成的状态
			if _, err := s.store.UpdateTaskIfStatus(m[1], []string{"running", "queued"}, map[string]any{"status": "cancelled", "stage": "已取消", "error": nil}); err != nil {
				jsonError(rw, 500, err.Error())
				return
			}
		}
		task, err := s.store.GetTask(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		writeJSON(rw, 200, task, nil)
		return
	}
	if m := reTaskFavorite.FindStringSubmatch(pathname); m != nil && (method == http.MethodPost || method == http.MethodDelete) {
		row, err := s.store.GetTaskRow(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		if row == nil {
			jsonError(rw, 404, "任务不存在")
			return
		}
		if method == http.MethodPost {
			body, err := readBody(r)
			if err != nil {
				jsonError(rw, 400, err.Error())
				return
			}
			fav := true
			if v, ok := body["favorite"]; ok {
				fav = jsTruthy(v)
			}
			if _, err := s.store.SetFavorite(m[1], fav); err != nil {
				jsonError(rw, 500, err.Error())
				return
			}
			writeJSON(rw, 200, map[string]any{"ok": true, "id": m[1], "favorite": fav}, nil)
			return
		}
		if _, err := s.store.SetFavorite(m[1], false); err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		writeJSON(rw, 200, map[string]any{"ok": true, "id": m[1], "favorite": false}, nil)
		return
	}
	if m := reTaskNotes.FindStringSubmatch(pathname); m != nil && method == http.MethodPatch {
		task, err := s.store.GetTask(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		if task == nil {
			jsonError(rw, 404, "任务不存在")
			return
		}
		body, err := readBody(r)
		if err != nil {
			jsonError(rw, 400, err.Error())
			return
		}
		notes := jsString(body["notes"])
		notesAt := time.Now().UnixMilli()
		if err := s.store.UpdateTask(m[1], map[string]any{"notes": notes, "notes_at": notesAt}); err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		writeJSON(rw, 200, map[string]any{"notesAt": notesAt}, nil)
		return
	}
	if m := reTaskRetry.FindStringSubmatch(pathname); m != nil && method == http.MethodPost {
		row, err := s.store.GetTaskRow(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		if row == nil {
			jsonError(rw, 404, "任务不存在")
			return
		}
		if row.Status == "running" || row.Status == "queued" {
			jsonError(rw, 409, "任务正在执行，请先停止")
			return
		}
		if err := s.store.UpdateTask(m[1], map[string]any{"status": "queued", "stage": "排队中", "progress": 0, "error": nil}); err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		s.mgr.Enqueue(m[1])
		task, err := s.store.GetTask(m[1])
		if err != nil {
			jsonError(rw, 500, err.Error())
			return
		}
		writeJSON(rw, 200, task, nil)
		return
	}

	// ── 媒体文件 ──
	if strings.HasPrefix(pathname, "/media/") {
		if !read {
			jsonError(rw, 405, "method not allowed")
			return
		}
		rel := strings.TrimPrefix(pathname, "/media/")
		if rel == "" || strings.ContainsRune(rel, 0) {
			jsonError(rw, 403, "forbidden")
			return
		}
		absMedia, err := filepath.Abs(s.cfg.MediaDir)
		if err != nil {
			jsonError(rw, 403, "forbidden")
			return
		}
		root := absMedia + string(filepath.Separator)
		file, err := filepath.Abs(filepath.Join(absMedia, rel))
		if err != nil || !strings.HasPrefix(file, root) {
			jsonError(rw, 403, "forbidden")
			return
		}
		if !reMediaExt.MatchString(file) {
			jsonError(rw, 403, "forbidden")
			return
		}
		serveFile(rw, r, file, true)
		return
	}

	// ── 学习页（独立页面） ──
	if reStudyPage.MatchString(pathname) && read {
		serveFile(rw, r, filepath.Join(s.cfg.Root, "public", "study.html"), false)
		return
	}

	// ── 静态前端（仅 public 目录白名单文件） ──
	if read {
		name := "index.html"
		if pathname != "/" {
			name = strings.TrimLeft(pathname, "/")
		}
		s.serveStatic(rw, r, name)
		return
	}

	jsonError(rw, 404, "not found")
}

func urlQueryEscape(s string) string {
	// 与 JS encodeURIComponent 对齐：除 A-Z a-z 0-9 - _ . ! ~ * ' ( ) 外全部百分号编码
	const unreserved = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(unreserved, c) >= 0 {
			b.WriteByte(c)
		} else {
			b.WriteString(fmt.Sprintf("%%%02X", c))
		}
	}
	return b.String()
}

func (s *Server) handleLogin(rw *respWriter, r *http.Request) {
	if !s.AuthEnabled() {
		jsonErrorCode(rw, 400, "login_disabled", "未启用登录保护，无需登录")
		return
	}
	ip := s.clientIP(r)
	lim := s.limiter.Check(ip)
	if lim.Locked {
		rw.Header().Set("Retry-After", strconv.FormatInt(lim.RetryAfterSec, 10))
		writeJSON(rw, 429, map[string]any{"code": "login_rate_limited", "error": fmt.Sprintf("尝试次数过多，请 %d 分钟后再试", (lim.RetryAfterSec+59)/60), "retryAfter": (lim.RetryAfterSec + 59) / 60}, nil)
		return
	}
	body, err := readBody(r)
	if err != nil {
		jsonErrorCode(rw, 400, "bad_request", err.Error())
		return
	}
	username := strings.TrimSpace(jsString(body["username"]))
	password := jsString(body["password"])
	if username == "" || password == "" || !s.creds.Verify(username, password) {
		s.limiter.Fail(ip)
		after := s.limiter.Check(ip)
		if after.Locked {
			rw.Header().Set("Retry-After", strconv.FormatInt(after.RetryAfterSec, 10))
			writeJSON(rw, 429, map[string]any{"code": "login_locked", "error": "账号或密码错误次数过多，已暂时锁定，请稍后再试", "retryAfter": (after.RetryAfterSec + 59) / 60}, nil)
			return
		}
		jsonErrorCode(rw, 401, "login_invalid", "账号或密码错误")
		return
	}
	s.limiter.Succeed(ip)
	token := s.sessions.Create()
	rw.Header().Set("Set-Cookie", fmt.Sprintf("%s=%s; Max-Age=%d; %s", sessionCookie, token, int64(sessionTTL/time.Second), s.cookieAttrs(r)))
	writeJSON(rw, 200, map[string]any{"ok": true, "needsSetup": s.creds.NeedsSetup()}, nil)
}

func (s *Server) handleSetup(rw *respWriter, r *http.Request) {
	if !s.AuthEnabled() {
		jsonErrorCode(rw, 400, "setup_disabled", "未启用登录保护，无需设置")
		return
	}
	token := auth.ParseCookies(r.Header.Get("Cookie"))[sessionCookie]
	if token == "" || s.sessions.Get(token) == nil {
		jsonErrorCode(rw, 401, "login_required", "请先登录")
		return
	}
	if !s.creds.NeedsSetup() {
		jsonErrorCode(rw, 409, "setup_already_done", auth.ErrAlreadyInitialized.Error())
		return
	}
	body, err := readBody(r)
	if err != nil {
		jsonErrorCode(rw, 400, "bad_request", err.Error())
		return
	}
	if err := s.creds.Setup(jsString(body["username"]), jsString(body["password"])); err != nil {
		var ve *auth.ValidationError
		switch {
		case errors.As(err, &ve):
			code := ve.Code
			if code == "" {
				code = "setup_invalid"
			}
			jsonErrorCode(rw, 400, code, err.Error())
		case errors.Is(err, auth.ErrAlreadyInitialized):
			jsonErrorCode(rw, 409, "setup_already_done", err.Error())
		default:
			jsonError(rw, 500, err.Error())
		}
		return
	}
	// 完成初始设置后，使其他旧会话失效（保留当前会话）
	s.sessions.DestroyAllExcept(token)
	log.Printf("[auth] 管理员账号已初始化：%s", s.creds.Username())
	writeJSON(rw, 200, map[string]any{"ok": true, "username": s.creds.Username()}, nil)
}

func (s *Server) handleSetLanguage(rw *respWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		jsonErrorCode(rw, 400, "bad_request", err.Error())
		return
	}
	raw := strings.TrimSpace(jsString(body["primaryLanguage"]))
	if raw == "" {
		if v, ok := body["language"]; ok {
			raw = strings.TrimSpace(jsString(v))
		}
	}
	if raw == "" {
		if err := s.store.DeleteSettings(lang.SettingPrimary); err != nil {
			jsonError(rw, 500, "保存主语言失败："+err.Error())
			return
		}
	} else {
		code := lang.Normalize(raw)
		if !lang.Valid(code) {
			jsonErrorCode(rw, 400, "invalid_language", "不支持的主语言："+raw)
			return
		}
		if err := s.store.SetSettings(map[string]string{lang.SettingPrimary: code}); err != nil {
			jsonError(rw, 500, "保存主语言失败："+err.Error())
			return
		}
	}
	cur := s.PrimaryLanguage()
	log.Printf("[settings] 主语言已更新为 %s", cur)
	writeJSON(rw, 200, map[string]any{
		"ok":                     true,
		"primaryLanguage":        cur,
		"defaultPrimaryLanguage": s.cfg.PrimaryLanguage,
	}, nil)
}

func (s *Server) handleSetASR(rw *respWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		jsonError(rw, 400, err.Error())
		return
	}
	raw, _ := body["asrProvider"].(string)
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		if err := s.store.DeleteSettings(pipeline.SettingASRProvider); err != nil {
			jsonError(rw, 500, "保存 ASR 方案失败："+err.Error())
			return
		}
	} else {
		if raw != "local" && raw != "siliconflow" {
			jsonErrorCode(rw, 400, "invalid_asr_provider", "不支持的 ASR 方案："+raw)
			return
		}
		if err := s.store.SetSettings(map[string]string{pipeline.SettingASRProvider: raw}); err != nil {
			jsonError(rw, 500, "保存 ASR 方案失败："+err.Error())
			return
		}
	}
	cur := s.ASRProvider()
	log.Printf("[settings] ASR 优先方案已更新为 %s", cur)
	writeJSON(rw, 200, map[string]any{
		"ok":                 true,
		"asrProvider":        cur,
		"defaultAsrProvider": s.cfg.ASR.Provider,
	}, nil)
}

func (s *Server) handleCookiesPost(rw *respWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		jsonError(rw, 400, err.Error())
		return
	}
	content, _ := body["content"].(string)
	if strings.TrimSpace(content) == "" {
		jsonError(rw, 400, "cookies 内容为空，请选择导出的 cookies.txt 文件")
		return
	}
	parsed := cookies.Analyze(content)
	if !parsed.OK {
		jsonError(rw, 400, parsed.Error)
		return
	}
	if err := cookies.WriteFile(s.cfg.CookieFile, content); err != nil {
		jsonError(rw, 500, "写入 cookies 文件失败："+err.Error())
		return
	}
	loginLabel := "否"
	if parsed.HasLogin {
		loginLabel = "是"
	}
	log.Printf("[cookies] 已由管理员更新 cookies 文件（youtube=%d 条，登录态=%s）", parsed.YouTube, loginLabel)
	status := cookies.ReadStatus(s.cfg.CookieFile)
	writeJSON(rw, 200, struct {
		OK bool `json:"ok"`
		cookies.Status
		Saved struct {
			Total    int  `json:"total"`
			YouTube  int  `json:"youtube"`
			HasLogin bool `json:"hasLogin"`
		} `json:"saved"`
	}{
		OK:     true,
		Status: status,
		Saved: struct {
			Total    int  `json:"total"`
			YouTube  int  `json:"youtube"`
			HasLogin bool `json:"hasLogin"`
		}{Total: parsed.Total, YouTube: parsed.YouTube, HasLogin: parsed.HasLogin},
	}, nil)
}
