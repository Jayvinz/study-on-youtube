package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ytstudy/internal/config"
	"ytstudy/internal/llm"
	"ytstudy/internal/pipeline"
	"ytstudy/internal/store"
)

type testEnv struct {
	t      *testing.T
	ts     *httptest.Server
	cfg    config.Config
	store  *store.Store
	client *http.Client
}

func newTestServer(t *testing.T, extraEnv map[string]string) *testEnv {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dataDir := filepath.Join(t.TempDir(), "data")
	env := map[string]string{
		"DATA_DIR":       dataDir,
		"ADMIN_PASSWORD": "test-secret-password",
		"YTDLP":          "definitely-not-a-real-ytdlp-binary",
		"FFMPEG":         "definitely-not-a-real-ffmpeg-binary",
		"PROXY":          "",
	}
	for k, v := range extraEnv {
		env[k] = v
	}
	lookup := func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	cfg, err := config.Load(lookup, root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DataDir, cfg.MediaDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr := pipeline.NewManager(&cfg, st, llm.New(cfg.LLM))
	srv, err := New(&cfg, st, mgr)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv)
	t.Cleanup(func() {
		ts.Close()
		_ = st.Close()
	})
	return &testEnv{
		t:     t,
		ts:    ts,
		cfg:   cfg,
		store: st,
		client: &http.Client{
			Timeout: 10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

func (e *testEnv) do(method, path, body, cookie string) (*http.Response, []byte) {
	e.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.ts.URL+path, rd)
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func (e *testEnv) login() string {
	e.t.Helper()
	resp, data := e.do("POST", "/api/login", `{"username":"admin","password":"test-secret-password"}`, "")
	if resp.StatusCode != 200 {
		e.t.Fatalf("登录失败: %d %s", resp.StatusCode, data)
	}
	for _, c := range resp.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, sessionCookie+"=") {
			return strings.SplitN(c, ";", 2)[0]
		}
	}
	e.t.Fatal("登录响应没有下发会话 Cookie")
	return ""
}

func decodeJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("响应不是 JSON: %v: %s", err, data)
	}
	return m
}

func TestAuthGateAndPublicRoutes(t *testing.T) {
	e := newTestServer(t, nil)

	// 未登录访问受保护页面 → 302 到登录页并带 next
	resp, _ := e.do("GET", "/?fav=1", "", "")
	if resp.StatusCode != 302 {
		t.Fatalf("未登录访问首页应 302: %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/login?next=%2F%3Ffav%3D1" {
		t.Fatalf("登录跳转地址不对: %q", loc)
	}
	resp, _ = e.do("GET", "/study/abcdef1234", "", "")
	if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "/login?next=") || !strings.Contains(resp.Header.Get("Location"), "%2Fstudy%2Fabcdef1234") {
		t.Fatalf("学习页应跳转登录: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// 未登录访问 API / 媒体 → 401 JSON
	resp, data := e.do("GET", "/api/tasks", "", "")
	if resp.StatusCode != 401 || decodeJSON(t, data)["error"] != "未登录" {
		t.Fatalf("未登录 API 应 401: %d %s", resp.StatusCode, data)
	}
	resp, _ = e.do("POST", "/api/tasks", `{"url":"dQw4w9WgXcQ"}`, "")
	if resp.StatusCode != 401 {
		t.Fatalf("未登录写接口应 401: %d", resp.StatusCode)
	}
	resp, _ = e.do("GET", "/media/x.jpg", "", "")
	if resp.StatusCode != 401 {
		t.Fatalf("未登录媒体应 401: %d", resp.StatusCode)
	}
	// 公开资源
	resp, data = e.do("GET", "/login", "", "")
	if resp.StatusCode != 200 || !strings.Contains(string(data), "<form") {
		t.Fatalf("登录页应公开可访问: %d", resp.StatusCode)
	}
	resp, data = e.do("GET", "/style.css", "", "")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("style.css 应公开: %d %s", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	resp, data = e.do("GET", "/api/session", "", "")
	if resp.StatusCode != 200 {
		t.Fatalf("session 接口应公开: %d", resp.StatusCode)
	}
	m := decodeJSON(t, data)
	if m["authEnabled"] != true || m["authed"] != false || m["setupRequired"] != false {
		t.Fatalf("session 返回不对: %v", m)
	}
	// /healthz 免登录（yt-dlp/ffmpeg 不存在 → 503，但结构完整）
	resp, data = e.do("GET", "/healthz", "", "")
	if resp.StatusCode != 503 {
		t.Fatalf("healthz 应返回 503（工具缺失）: %d %s", resp.StatusCode, data)
	}
	h := decodeJSON(t, data)
	if h["ok"] != false {
		t.Fatal("healthz ok 应为 false")
	}
	checks, _ := h["checks"].(map[string]any)
	for _, k := range []string{"db", "mediaDir", "ytdlp", "ffmpeg"} {
		if _, ok := checks[k]; !ok {
			t.Fatalf("healthz 缺少检查项 %s: %s", k, data)
		}
	}
	if checks["db"].(map[string]any)["ok"] != true || checks["mediaDir"].(map[string]any)["ok"] != true {
		t.Fatalf("db/mediaDir 应正常: %s", data)
	}
	if _, ok := h["queue"].(map[string]any); !ok {
		t.Fatalf("healthz 缺少 queue: %s", data)
	}
	if h["auth"].(map[string]any)["enabled"] != true {
		t.Fatalf("healthz auth 应为 enabled: %s", data)
	}
}

func TestSecurityHeadersAndStaticWhitelist(t *testing.T) {
	e := newTestServer(t, nil)
	cookie := e.login()

	resp, _ := e.do("GET", "/", "", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("已登录首页应 200: %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("首页 Content-Type 不对: %s", resp.Header.Get("Content-Type"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatal("缺少安全响应头")
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "https://www.youtube.com") {
		t.Fatalf("CSP 不对: %s", csp)
	}
	if resp.Header.Get("Strict-Transport-Security") != "" {
		t.Fatal("非 HTTPS 不应下发 HSTS")
	}
	if resp.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("静态文件 Cache-Control 应为 no-cache: %s", resp.Header.Get("Cache-Control"))
	}

	// 白名单之外的路径 / 敏感文件不能访问
	for _, p := range []string{"/data/studytube.db", "/cookies.txt", "/../server.js", "/deploy/youtube.service", "/lib/asr_modelscope.py", "/go.mod", "/something.js", "/nonexistent.html"} {
		resp, _ := e.do("GET", p, "", cookie)
		if resp.StatusCode != 404 {
			t.Errorf("%s 应不可访问（404），得到 %d", p, resp.StatusCode)
		}
	}
	// 学习页路由只允许十六进制 ID
	if resp, _ := e.do("GET", "/study/abc123", "", cookie); resp.StatusCode != 200 {
		t.Fatalf("合法学习页应 200: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/study/not-hex", "", cookie); resp.StatusCode != 404 {
		t.Fatalf("非法学习页应 404: %d", resp.StatusCode)
	}
	// 媒体路径越界 / 非图片扩展名
	if resp, _ := e.do("GET", "/media/..%2f..%2fstudytube.db", "", cookie); resp.StatusCode != 403 {
		t.Fatalf("媒体越界应 403: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", "/media/x.txt", "", cookie); resp.StatusCode != 403 {
		t.Fatalf("非图片媒体应 403: %d", resp.StatusCode)
	}
	if resp, _ := e.do("POST", "/media/x.jpg", "", cookie); resp.StatusCode != 405 {
		t.Fatalf("媒体非 GET 应 405: %d", resp.StatusCode)
	}
}

func TestLoginLogoutAndRateLimit(t *testing.T) {
	e := newTestServer(t, nil)
	// 错误密码
	resp, data := e.do("POST", "/api/login", `{"username":"admin","password":"wrong"}`, "")
	if resp.StatusCode != 401 || decodeJSON(t, data)["error"] != "账号或密码错误" {
		t.Fatalf("错误密码应 401: %d %s", resp.StatusCode, data)
	}
	// 非法 JSON
	resp, _ = e.do("POST", "/api/login", `{bad`, "")
	if resp.StatusCode != 400 {
		t.Fatalf("非法 JSON 应 400: %d", resp.StatusCode)
	}
	// 正确密码 → 会话 Cookie 属性
	resp, _ = e.do("POST", "/api/login", `{"username":"admin","password":"test-secret-password"}`, "")
	if resp.StatusCode != 200 {
		t.Fatalf("登录应成功: %d", resp.StatusCode)
	}
	sc := resp.Header.Get("Set-Cookie")
	for _, attr := range []string{"yt_session=", "Max-Age=604800", "Path=/", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(sc, attr) {
			t.Fatalf("Set-Cookie 缺少 %q: %s", attr, sc)
		}
	}
	if strings.Contains(sc, "Secure") {
		t.Fatalf("未开启 COOKIE_SECURE 不应带 Secure: %s", sc)
	}
	token := strings.SplitN(strings.TrimPrefix(sc, "yt_session="), ";", 2)[0]

	resp, data = e.do("GET", "/api/session", "", "yt_session="+token)
	m := decodeJSON(t, data)
	if m["authed"] != true || m["authEnabled"] != true || m["username"] != "admin" {
		t.Fatalf("登录后 session 应为 authed: %v", m)
	}
	// 已登录访问 /login 应跳回首页
	resp, _ = e.do("GET", "/login", "", "yt_session="+token)
	if resp.StatusCode != 302 || resp.Header.Get("Location") != "/" {
		t.Fatalf("已登录访问登录页应 302 /: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	// 退出登录
	resp, _ = e.do("POST", "/api/logout", "", "yt_session="+token)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("退出登录不对: %d %s", resp.StatusCode, resp.Header.Get("Set-Cookie"))
	}
	resp, _ = e.do("GET", "/api/tasks", "", "yt_session="+token)
	if resp.StatusCode != 401 {
		t.Fatalf("退出后旧令牌应失效: %d", resp.StatusCode)
	}

	// 连续 5 次错误密码 → 锁定的 429 与 Retry-After
	e2 := newTestServer(t, nil)
	for i := 0; i < 4; i++ {
		resp, _ := e2.do("POST", "/api/login", `{"username":"admin","password":"wrong"}`, "")
		if resp.StatusCode != 401 {
			t.Fatalf("第 %d 次错误应 401: %d", i+1, resp.StatusCode)
		}
	}
	resp, data = e2.do("POST", "/api/login", `{"username":"admin","password":"wrong"}`, "")
	if resp.StatusCode != 429 {
		t.Fatalf("第 5 次错误应 429: %d %s", resp.StatusCode, data)
	}
	if resp.Header.Get("Retry-After") == "" {
		t.Fatal("429 应带 Retry-After")
	}
	// 锁定期间即使密码正确也拒绝
	resp, _ = e2.do("POST", "/api/login", `{"username":"admin","password":"test-secret-password"}`, "")
	if resp.StatusCode != 429 {
		t.Fatalf("锁定期间应仍 429: %d", resp.StatusCode)
	}
}

func TestTaskLifecycle(t *testing.T) {
	e := newTestServer(t, nil)
	cookie := e.login()

	// 无效链接
	resp, data := e.do("POST", "/api/tasks", `{"url":"not a youtube url"}`, cookie)
	if resp.StatusCode != 400 || !strings.Contains(decodeJSON(t, data)["error"].(string), "无法识别 YouTube 链接") {
		t.Fatalf("无效链接应 400: %d %s", resp.StatusCode, data)
	}
	// 创建任务（yt-dlp 不存在 → 后台管线最终进入 error）
	for _, u := range []string{"https://www.youtube.com/watch?v=dQw4w9WgXcQ", "https://youtu.be/abcdefghijk?t=1"} {
		resp, data = e.do("POST", "/api/tasks", `{"url":"`+u+`"}`, cookie)
		if resp.StatusCode != 201 {
			t.Fatalf("创建任务应 201: %d %s", resp.StatusCode, data)
		}
		task := decodeJSON(t, data)
		if len(task["id"].(string)) != 10 || task["status"] != "queued" || task["videoId"] == "" {
			t.Fatalf("创建返回不对: %v", task)
		}
		if task["videoId"] != "dQw4w9WgXcQ" && task["videoId"] != "abcdefghijk" {
			t.Fatalf("videoId 提取不对: %v", task)
		}
	}
	// 仅 11 位 ID 也可
	resp, data = e.do("POST", "/api/tasks", `{"url":"abcdefghijk"}`, cookie)
	if resp.StatusCode != 201 {
		t.Fatalf("11 位视频 ID 应可创建: %d %s", resp.StatusCode, data)
	}
	id := decodeJSON(t, data)["id"].(string)

	// 等待后台管线失败（yt-dlp 不存在）
	deadline := time.Now().Add(8 * time.Second)
	var detail map[string]any
	for {
		resp, data = e.do("GET", "/api/tasks/"+id, "", cookie)
		if resp.StatusCode != 200 {
			t.Fatalf("读取任务应 200: %d %s", resp.StatusCode, data)
		}
		detail = decodeJSON(t, data)
		if detail["status"] == "error" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("任务未按预期失败: %v", detail)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !strings.Contains(detail["error"].(string), "无法启动") {
		t.Fatalf("错误信息应说明无法启动 yt-dlp: %v", detail["error"])
	}
	if detail["doc"] != nil || detail["transcript"] != nil || detail["quiz"] != nil {
		t.Fatalf("失败任务不应有产出: %v", detail)
	}
	if chapters, ok := detail["chapters"].([]any); !ok || len(chapters) != 0 {
		t.Fatalf("chapters 应为空数组: %v", detail["chapters"])
	}

	// 列表：tasks 与 items 同时存在；分页参数生效
	resp, data = e.do("GET", "/api/tasks?page=1&limit=2", "", cookie)
	list := decodeJSON(t, data)
	if resp.StatusCode != 200 || list["total"].(float64) != 3 || list["totalPages"].(float64) != 2 || list["page"].(float64) != 1 || list["limit"].(float64) != 2 {
		t.Fatalf("列表分页不对: %s", data)
	}
	if len(list["tasks"].([]any)) != 2 || len(list["items"].([]any)) != 2 {
		t.Fatalf("列表应同时返回 tasks 与 items: %s", data)
	}

	// 笔记 PATCH
	resp, data = e.do("PATCH", "/api/tasks/"+id+"/notes", `{"notes":"# 标题\n[0:01] 笔记"}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["notesAt"].(float64) <= 0 {
		t.Fatalf("笔记保存失败: %d %s", resp.StatusCode, data)
	}
	resp, data = e.do("GET", "/api/tasks/"+id, "", cookie)
	if decodeJSON(t, data)["notes"] != "# 标题\n[0:01] 笔记" {
		t.Fatalf("笔记未保存: %s", data)
	}
	resp, _ = e.do("PATCH", "/api/tasks/missing0000/notes", `{"notes":"x"}`, cookie)
	if resp.StatusCode != 404 {
		t.Fatalf("不存在任务的笔记应 404: %d", resp.StatusCode)
	}
	resp, _ = e.do("PATCH", "/api/tasks/"+id+"/notes", `{bad`, cookie)
	if resp.StatusCode != 400 {
		t.Fatalf("非法 JSON 应 400: %d", resp.StatusCode)
	}

	// 收藏：POST 默认 true、显式 false、DELETE
	resp, data = e.do("POST", "/api/tasks/"+id+"/favorite", `{}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["favorite"] != true {
		t.Fatalf("收藏失败: %d %s", resp.StatusCode, data)
	}
	resp, data = e.do("GET", "/api/tasks?favorite=1", "", cookie)
	if decodeJSON(t, data)["total"].(float64) != 1 {
		t.Fatalf("收藏筛选不对: %s", data)
	}
	resp, data = e.do("POST", "/api/tasks/"+id+"/favorite", `{"favorite":false}`, cookie)
	if decodeJSON(t, data)["favorite"] != false {
		t.Fatalf("显式取消收藏不对: %s", data)
	}
	resp, data = e.do("POST", "/api/tasks/"+id+"/favorite", `{}`, cookie)
	resp, data = e.do("DELETE", "/api/tasks/"+id+"/favorite", "", cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["favorite"] != false {
		t.Fatalf("DELETE 取消收藏不对: %d %s", resp.StatusCode, data)
	}

	// 重试 → 排队 → 取消
	resp, data = e.do("POST", "/api/tasks/"+id+"/retry", `{}`, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("重试应 200: %d %s", resp.StatusCode, data)
	}
	if st := decodeJSON(t, data)["status"]; st != "queued" && st != "running" {
		t.Fatalf("重试后状态不对: %s", data)
	}
	resp, data = e.do("POST", "/api/tasks/"+id+"/cancel", `{}`, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("取消应 200: %d %s", resp.StatusCode, data)
	}
	cancelStatus := decodeJSON(t, data)["status"]
	if cancelStatus != "cancelled" && cancelStatus != "error" {
		t.Fatalf("取消后状态不对: %s", data)
	}

	// 删除任务
	resp, data = e.do("DELETE", "/api/tasks/"+id, "", cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["ok"] != true {
		t.Fatalf("删除失败: %d %s", resp.StatusCode, data)
	}
	resp, _ = e.do("GET", "/api/tasks/"+id, "", cookie)
	if resp.StatusCode != 404 {
		t.Fatalf("删除后应 404: %d", resp.StatusCode)
	}
	resp, _ = e.do("DELETE", "/api/tasks/"+id, "", cookie)
	if resp.StatusCode != 404 {
		t.Fatalf("重复删除应 404: %d", resp.StatusCode)
	}
}

func TestCancelDoesNotOverrideFinishedTask(t *testing.T) {
	e := newTestServer(t, nil)
	cookie := e.login()
	resp, data := e.do("POST", "/api/tasks", `{"url":"dQw4w9WgXcQ"}`, cookie)
	if resp.StatusCode != 201 {
		t.Fatalf("创建任务失败: %d %s", resp.StatusCode, data)
	}
	id := decodeJSON(t, data)["id"].(string)
	// 等待后台管线失败，再把任务置为已完成，模拟“恰好完成时收到取消请求”
	deadline := time.Now().Add(8 * time.Second)
	for {
		row, err := e.store.GetTaskRow(id)
		if err == nil && row != nil && row.Status != "queued" && row.Status != "running" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("任务未结束")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := e.store.UpdateTask(id, map[string]any{"status": "ready", "stage": "完成", "progress": 100}); err != nil {
		t.Fatal(err)
	}
	resp, data = e.do("POST", "/api/tasks/"+id+"/cancel", `{}`, cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("取消接口应 200: %d %s", resp.StatusCode, data)
	}
	if st := decodeJSON(t, data)["status"]; st != "ready" {
		t.Fatalf("已完成的任务不应被取消覆盖: %s", data)
	}
	row, _ := e.store.GetTaskRow(id)
	if row == nil || row.Status != "ready" {
		t.Fatalf("数据库中任务应保持 ready: %+v", row)
	}
}

func TestCookiesAPI(t *testing.T) {
	e := newTestServer(t, nil)
	cookie := e.login()

	resp, data := e.do("GET", "/api/cookies", "", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("读取 cookies 状态失败: %d %s", resp.StatusCode, data)
	}
	st := decodeJSON(t, data)
	if st["configured"] != true || st["exists"] != false || st["summary"] != nil {
		t.Fatalf("初始状态不对: %s", data)
	}
	// 空内容
	resp, data = e.do("POST", "/api/cookies", `{"content":"  "}`, cookie)
	if resp.StatusCode != 400 || !strings.Contains(decodeJSON(t, data)["error"].(string), "内容为空") {
		t.Fatalf("空内容应 400: %d %s", resp.StatusCode, data)
	}
	// 无登录态的 cookies
	resp, data = e.do("POST", "/api/cookies", `{"content":".youtube.com\tTRUE\t/\tFALSE\t0\tPREF\tx\n"}`, cookie)
	if resp.StatusCode != 400 {
		t.Fatalf("缺少登录态应 400: %d %s", resp.StatusCode, data)
	}
	// 合法 cookies
	valid := ".youtube.com\tTRUE\t/\tTRUE\t0\tSID\tabc\n.youtube.com\tTRUE\t/\tFALSE\t0\tPREF\tf6=1\n"
	body, _ := json.Marshal(map[string]string{"content": valid})
	resp, data = e.do("POST", "/api/cookies", string(body), cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("上传合法 cookies 应 200: %d %s", resp.StatusCode, data)
	}
	m := decodeJSON(t, data)
	if m["ok"] != true || m["exists"] != true {
		t.Fatalf("上传返回不对: %s", data)
	}
	saved := m["saved"].(map[string]any)
	if saved["total"].(float64) != 2 || saved["youtube"].(float64) != 2 || saved["hasLogin"] != true {
		t.Fatalf("saved 统计不对: %s", data)
	}
	summary := m["summary"].(map[string]any)
	if summary["youtube"].(float64) != 2 || summary["hasLogin"] != true {
		t.Fatalf("summary 不对: %s", data)
	}
	if bytes.Contains(data, []byte("abc")) {
		t.Fatal("响应不应回显 cookie 值")
	}
	// 状态应读到刚写入的文件
	resp, data = e.do("GET", "/api/cookies", "", cookie)
	st = decodeJSON(t, data)
	if st["exists"] != true || st["summary"] == nil {
		t.Fatalf("写入后状态不对: %s", data)
	}
	// 页面可访问
	resp, data = e.do("GET", "/cookies", "", cookie)
	if resp.StatusCode != 200 || !bytes.Contains(data, []byte("cookie")) {
		t.Fatalf("cookies 页面应可访问: %d", resp.StatusCode)
	}
}

func TestExtractVideoID(t *testing.T) {
	cases := map[string]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":          "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ?t=42":                    "dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ":           "dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ":            "dQw4w9WgXcQ",
		"https://www.youtube.com/live/dQw4w9WgXcQ?si=x":        "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?list=PL1&v=dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"  dQw4w9WgXcQ  ":                         "dQw4w9WgXcQ",
		"https://example.com/watch?v=dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=short":   "",
		"":                                        "",
		"not a url":                               "",
	}
	for in, want := range cases {
		if got := ExtractVideoID(in); got != want {
			t.Errorf("ExtractVideoID(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestTrustProxyHTTPSAndCookieSecure(t *testing.T) {
	e := newTestServer(t, map[string]string{"TRUST_PROXY": "1", "COOKIE_SECURE": "1"})
	req, _ := http.NewRequest("GET", e.ts.URL+"/healthz", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Strict-Transport-Security") != "max-age=15552000" {
		t.Fatalf("HTTPS 请求应下发 HSTS: %v", resp.Header)
	}
	resp, _ = e.do("POST", "/api/login", `{"username":"admin","password":"test-secret-password"}`, "")
	if !strings.Contains(resp.Header.Get("Set-Cookie"), "; Secure") {
		t.Fatalf("COOKIE_SECURE=1 时 Cookie 应带 Secure: %s", resp.Header.Get("Set-Cookie"))
	}
}

func TestDefaultCredentialsAndForcedSetup(t *testing.T) {
	e := newTestServer(t, map[string]string{"ADMIN_PASSWORD": ""})

	resp, data := e.do("GET", "/api/session", "", "")
	m := decodeJSON(t, data)
	if resp.StatusCode != 200 || m["authEnabled"] != true || m["authed"] != false || m["setupRequired"] != true {
		t.Fatalf("默认应启用登录且等待首次设置: %d %s", resp.StatusCode, data)
	}
	if _, ok := m["setupPending"]; ok {
		t.Fatalf("未登录时不应返回 setupPending: %s", data)
	}

	// 登录页应包含账号、密码与首次设置表单
	resp, data = e.do("GET", "/login", "", "")
	if resp.StatusCode != 200 || !strings.Contains(string(data), `id="login-username"`) || !strings.Contains(string(data), `id="setup-form"`) {
		t.Fatalf("登录页应包含账号输入与设置表单: %d", resp.StatusCode)
	}

	// 错误凭据
	resp, data = e.do("POST", "/api/login", `{"username":"admin","password":"wrong"}`, "")
	if resp.StatusCode != 401 || decodeJSON(t, data)["error"] != "账号或密码错误" {
		t.Fatalf("错误密码应 401: %d %s", resp.StatusCode, data)
	}

	// 默认账号 admin + 默认密码 123abc 登录成功，但需完成一次性设置
	resp, data = e.do("POST", "/api/login", `{"username":"admin","password":"123abc"}`, "")
	if resp.StatusCode != 200 || decodeJSON(t, data)["needsSetup"] != true {
		t.Fatalf("默认凭据登录应要求设置: %d %s", resp.StatusCode, data)
	}
	cookie := ""
	for _, c := range resp.Header.Values("Set-Cookie") {
		if strings.HasPrefix(c, sessionCookie+"=") {
			cookie = strings.SplitN(c, ";", 2)[0]
		}
	}
	if cookie == "" {
		t.Fatal("默认凭据登录后应下发会话 Cookie")
	}

	// 设置完成前，受保护页面与接口仍不可用
	resp, data = e.do("GET", "/api/tasks", "", cookie)
	if resp.StatusCode != 401 || decodeJSON(t, data)["error"] != "请先完成初始账号密码设置" {
		t.Fatalf("未完成设置时 API 应 401: %d %s", resp.StatusCode, data)
	}
	resp, _ = e.do("GET", "/", "", cookie)
	if resp.StatusCode != 302 || !strings.HasPrefix(resp.Header.Get("Location"), "/login?next=") {
		t.Fatalf("未完成设置时页面应跳回登录页: %d %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	resp, data = e.do("GET", "/api/session", "", cookie)
	m = decodeJSON(t, data)
	if m["authed"] != false || m["setupRequired"] != true || m["setupPending"] != true {
		t.Fatalf("待设置会话的 session 返回不对: %s", data)
	}
	resp, data = e.do("GET", "/login", "", cookie)
	if resp.StatusCode != 200 || !strings.Contains(string(data), `id="setup-form"`) {
		t.Fatalf("待设置会话访问登录页应返回设置页面: %d", resp.StatusCode)
	}

	// 未登录不能调用设置接口
	resp, _ = e.do("POST", "/api/setup", `{"username":"teacher","password":"newpass123"}`, "")
	if resp.StatusCode != 401 {
		t.Fatalf("未登录设置应 401: %d", resp.StatusCode)
	}

	// 非法输入校验
	badCases := []string{
		`{"username":"a","password":"newpass123"}`,
		`{"username":"ab","password":"short"}`,
		`{"username":"ab","password":"123abc"}`,
		`{"username":"ab cd","password":"newpass123"}`,
	}
	for _, body := range badCases {
		resp, data = e.do("POST", "/api/setup", body, cookie)
		if resp.StatusCode != 400 {
			t.Fatalf("非法设置输入应 400: %s → %d %s", body, resp.StatusCode, data)
		}
	}

	// 合法设置
	resp, data = e.do("POST", "/api/setup", `{"username":"teacher","password":"newpass123"}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["username"] != "teacher" {
		t.Fatalf("设置新账号密码失败: %d %s", resp.StatusCode, data)
	}
	resp, data = e.do("GET", "/api/session", "", cookie)
	m = decodeJSON(t, data)
	if m["authed"] != true || m["setupRequired"] != false || m["username"] != "teacher" {
		t.Fatalf("设置后会话应完全登录: %s", data)
	}
	resp, _ = e.do("GET", "/api/tasks", "", cookie)
	if resp.StatusCode != 200 {
		t.Fatalf("设置后受保护接口应可访问: %d", resp.StatusCode)
	}
	resp, data = e.do("POST", "/api/setup", `{"username":"other","password":"newpass456"}`, cookie)
	if resp.StatusCode != 409 {
		t.Fatalf("重复设置应 409: %d %s", resp.StatusCode, data)
	}

	// 默认凭据失效，新凭据可登录
	e.do("POST", "/api/logout", "", cookie)
	for _, body := range []string{
		`{"username":"admin","password":"123abc"}`,
		`{"username":"teacher","password":"123abc"}`,
		`{"username":"admin","password":"newpass123"}`,
	} {
		resp, _ = e.do("POST", "/api/login", body, "")
		if resp.StatusCode != 401 {
			t.Fatalf("旧/错误凭据应被拒绝: %s → %d", body, resp.StatusCode)
		}
	}
	resp, data = e.do("POST", "/api/login", `{"username":"teacher","password":"newpass123"}`, "")
	if resp.StatusCode != 200 || decodeJSON(t, data)["needsSetup"] != false {
		t.Fatalf("新凭据应可直接登录: %d %s", resp.StatusCode, data)
	}
}

func TestInsecureNoAuthBypass(t *testing.T) {
	e := newTestServer(t, map[string]string{"ADMIN_PASSWORD": "", "ALLOW_INSECURE_NO_AUTH": "1"})
	resp, data := e.do("GET", "/api/session", "", "")
	m := decodeJSON(t, data)
	if resp.StatusCode != 200 || m["authEnabled"] != false || m["authed"] != true {
		t.Fatalf("ALLOW_INSECURE_NO_AUTH=1 应免登录: %d %s", resp.StatusCode, data)
	}
	if resp, _ := e.do("GET", "/", "", ""); resp.StatusCode != 200 {
		t.Fatalf("免登录时首页应 200: %d", resp.StatusCode)
	}
	resp, data = e.do("GET", "/healthz", "", "")
	if h := decodeJSON(t, data); h["auth"].(map[string]any)["enabled"] != false {
		t.Fatalf("healthz auth.enabled 应为 false: %s", data)
	}
}

func TestASRProviderSessionAndSettings(t *testing.T) {
	e := newTestServer(t, map[string]string{"ASR_PROVIDER": "siliconflow"})

	resp, data := e.do("GET", "/api/session", "", "")
	m := decodeJSON(t, data)
	if resp.StatusCode != 200 || m["asrProvider"] != "siliconflow" || m["defaultAsrProvider"] != "siliconflow" {
		t.Fatalf("session ASR 方案不对: %d %s", resp.StatusCode, data)
	}

	resp, _ = e.do("POST", "/api/settings/asr", `{"asrProvider":"local"}`, "")
	if resp.StatusCode != 401 {
		t.Fatalf("未登录修改 ASR 方案应 401: %d", resp.StatusCode)
	}

	cookie := e.login()
	resp, data = e.do("POST", "/api/settings/asr", `{"asrProvider":"bogus"}`, cookie)
	if resp.StatusCode != 400 || decodeJSON(t, data)["code"] != "invalid_asr_provider" {
		t.Fatalf("不支持的 ASR 方案应 400: %d %s", resp.StatusCode, data)
	}

	resp, data = e.do("POST", "/api/settings/asr", `{"asrProvider":"local"}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["asrProvider"] != "local" {
		t.Fatalf("修改 ASR 方案失败: %d %s", resp.StatusCode, data)
	}
	resp, data = e.do("GET", "/api/session", "", cookie)
	if decodeJSON(t, data)["asrProvider"] != "local" {
		t.Fatalf("session 应反映新 ASR 方案: %s", data)
	}
	_, data = e.do("GET", "/healthz", "", "")
	if decodeJSON(t, data)["asrProvider"] != "local" {
		t.Fatalf("healthz 应返回 ASR 方案: %s", data)
	}
	resp, data = e.do("GET", "/settings", "", cookie)
	if resp.StatusCode != 200 || !strings.Contains(string(data), `id="asr-provider"`) {
		t.Fatalf("设置页应包含 ASR 方案选择: %d", resp.StatusCode)
	}

	resp, data = e.do("POST", "/api/settings/asr", `{"asrProvider":""}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["asrProvider"] != "siliconflow" {
		t.Fatalf("清空设置应回退 env 默认: %d %s", resp.StatusCode, data)
	}
}

func TestPrimaryLanguageSessionAndSettings(t *testing.T) {
	e := newTestServer(t, map[string]string{"PRIMARY_LANGUAGE": "ja"})

	// 未登录也可读取主语言与语言列表（登录页据此本地化）
	resp, data := e.do("GET", "/api/session", "", "")
	m := decodeJSON(t, data)
	if resp.StatusCode != 200 || m["primaryLanguage"] != "ja" || m["defaultPrimaryLanguage"] != "ja" {
		t.Fatalf("session 主语言不对: %d %s", resp.StatusCode, data)
	}
	langs, _ := m["languages"].([]any)
	if len(langs) != 8 {
		t.Fatalf("应返回 8 种受支持语言: %s", data)
	}
	// 公共静态资源（界面文案与主题初始化脚本）无需登录即可访问
	for _, staticPath := range []string{"/theme.js", "/i18n.js", "/common.js"} {
		resp, _ = e.do("GET", staticPath, "", "")
		if resp.StatusCode != 200 {
			t.Fatalf("公共资源 %s 应可访问: %d", staticPath, resp.StatusCode)
		}
	}

	// 未登录不能修改主语言
	resp, _ = e.do("POST", "/api/settings/language", `{"primaryLanguage":"ko"}`, "")
	if resp.StatusCode != 401 {
		t.Fatalf("未登录修改主语言应 401: %d", resp.StatusCode)
	}

	cookie := e.login()
	// 非法语言
	resp, data = e.do("POST", "/api/settings/language", `{"primaryLanguage":"fr"}`, cookie)
	if resp.StatusCode != 400 || decodeJSON(t, data)["code"] != "invalid_language" {
		t.Fatalf("不支持的语言应 400: %d %s", resp.StatusCode, data)
	}

	// 合法修改：DB 覆盖 env
	resp, data = e.do("POST", "/api/settings/language", `{"primaryLanguage":"ko"}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["primaryLanguage"] != "ko" {
		t.Fatalf("修改主语言失败: %d %s", resp.StatusCode, data)
	}
	resp, data = e.do("GET", "/api/session", "", cookie)
	if decodeJSON(t, data)["primaryLanguage"] != "ko" {
		t.Fatalf("session 应反映新主语言: %s", data)
	}
	// healthz 暴露主语言
	_, data = e.do("GET", "/healthz", "", "")
	if decodeJSON(t, data)["primaryLanguage"] != "ko" {
		t.Fatalf("healthz 应返回主语言: %s", data)
	}
	// 设置页可访问
	resp, data = e.do("GET", "/settings", "", cookie)
	if resp.StatusCode != 200 || !strings.Contains(string(data), `id="primary-language"`) {
		t.Fatalf("设置页应可访问: %d", resp.StatusCode)
	}

	// 置空恢复环境变量默认值
	resp, data = e.do("POST", "/api/settings/language", `{"primaryLanguage":""}`, cookie)
	if resp.StatusCode != 200 || decodeJSON(t, data)["primaryLanguage"] != "ja" {
		t.Fatalf("清空设置应回退 env 默认: %d %s", resp.StatusCode, data)
	}
}
