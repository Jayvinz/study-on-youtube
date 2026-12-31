// Package config 解析环境变量与本地配置文件，生成服务运行配置。
package config

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ytstudy/internal/auth"
	"ytstudy/internal/lang"
)

// LLMConfig 是 OpenAI 兼容 Chat Completions 接口配置。
type LLMConfig struct {
	BaseURL string
	APIKey  string
	Model   string
}

// ASRConfig 是语音识别相关配置。
type ASRConfig struct {
	Provider       string
	LocalFallback  bool   // provider=siliconflow 时云端失败回退本地 TinyASR
	CloudFallback  bool   // provider=local 时本地失败回退云端 SiliconFlow
	Python         string // modelscope-studio 的 Python 解释器
	Bin            string // 本地 TinyASR 命令行程序（tinyasr-cli）
	Model          string // TinyASR 语言包名，逗号分隔（如 zh,en-ru-uk）
	Lang           string
	ModelDir       string
	ModelBaseURL   string // TinyASR 模型下载基址；显式置空则禁用自动下载
	Threads        int
	LLMFix         bool
	FixBatch       int
	LLMConcurrency int
	SiliconFlow    SiliconFlowConfig
	ModelScope     ModelScopeConfig
}

// SiliconFlowConfig 是云端分片 ASR 配置。
type SiliconFlowConfig struct {
	APIKey      string
	BaseURL     string
	Model       string
	ChunkSec    float64
	Concurrency int
	MaxAttempts int
	Timeout     time.Duration
}

// ModelScopeConfig 是实验性 ModelScope 创空间 ASR 配置。
type ModelScopeConfig struct {
	Token   string
	Script  string
	BaseURL string
	ASRAPI  string
	SRTAPI  string
}

// Config 是服务全部配置。
type Config struct {
	Root                string
	Host                string
	Port                int
	Proxies             []string
	FFmpeg              string
	YTDLP               string
	CookieFile          string
	JSRuntime           string
	DataDir             string
	MediaDir            string
	LLM                 LLMConfig
	Auth                auth.Resolved
	AllowInsecureNoAuth bool
	CookieSecure        bool
	TrustProxy          bool
	PrimaryLanguage     string
	ASR                 ASRConfig
}

// Getenv 抽象环境变量读取，便于测试。第二个返回值表示变量是否存在。
type Getenv func(key string) (string, bool)

// OSEnv 读取进程环境变量（能区分未设置与空字符串）。
func OSEnv(key string) (string, bool) { return os.LookupEnv(key) }

func parseBool(v string, present bool, fallback bool) bool {
	if !present || v == "" {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func parseBoolEnv(get Getenv, key string) bool {
	v, ok := get(key)
	return parseBool(v, ok, false)
}

// jsNumberOr 模拟 JS 的 `Number(v) || fallback`：无法解析或为 0 时取 fallback。
func jsNumberOr(v string, present bool, fallback float64) float64 {
	if !present || v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f == 0 {
		return fallback
	}
	return f
}

// ResolveProxies 代理优先级：PROXY（显式覆盖，置空=直连）→ HTTPS_PROXY → HTTP_PROXY → ALL_PROXY → 默认 Clash 端口。
func ResolveProxies(get Getenv) []string {
	var raw string
	if v, ok := get("PROXY"); ok {
		raw = strings.TrimSpace(v)
	} else {
		found := false
		for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy"} {
			if v, ok := get(k); ok {
				raw = strings.TrimSpace(v)
				found = true
				break
			}
		}
		if !found {
			raw = "http://127.0.0.1:7890"
		}
	}
	if raw == "" {
		return []string{}
	}
	out := make([]string, 0)
	for _, s := range strings.Split(raw, ",") {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ResolveLLM 解析 LLM 配置：环境变量齐全则用环境变量，否则回退读取 ~/.omp/agent/models.yml 的 open-design。
func ResolveLLM(get Getenv) LLMConfig {
	baseURL, _ := get("LLM_BASE_URL")
	apiKey, _ := get("LLM_API_KEY")
	model, _ := get("LLM_MODEL")
	if baseURL != "" && apiKey != "" && model != "" {
		return LLMConfig{BaseURL: baseURL, APIKey: apiKey, Model: model}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return LLMConfig{}
	}
	data, err := os.ReadFile(filepath.Join(home, ".omp", "agent", "models.yml"))
	if err != nil {
		return LLMConfig{}
	}
	yml := string(data)
	start := strings.Index(yml, "open-design:")
	if start < 0 {
		return LLMConfig{}
	}
	block := yml[start:]
	baseURL = firstMatch(regexp.MustCompile(`baseUrl:\s*(\S+)`), block)
	apiKey = firstMatch(regexp.MustCompile(`apiKey:\s*(\S+)`), block)
	model = firstMatch(regexp.MustCompile(`- id:\s*(\S+)`), block)
	if baseURL != "" && apiKey != "" && model != "" {
		return LLMConfig{BaseURL: baseURL, APIKey: apiKey, Model: model}
	}
	return LLMConfig{}
}

func firstMatch(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	return ""
}

func probeRuntimeVersion(name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, "--version").Output()
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(string(out))
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	return strings.TrimSpace(line)
}

// ResolveJSRuntime 解析 yt-dlp 求解 n-challenge 所需 JS 运行时：显式配置 → bun → deno → node(≥23.5)。
func ResolveJSRuntime(get Getenv) string {
	v, _ := get("YTDLP_JS_RUNTIME")
	if explicit := strings.TrimSpace(v); explicit != "" {
		return explicit
	}
	for _, name := range []string{"bun", "deno"} {
		if probeRuntimeVersion(name) != "" {
			return name
		}
	}
	nodeVer := probeRuntimeVersion("node")
	re := regexp.MustCompile(`^v?(\d+)\.(\d+)`)
	if m := re.FindStringSubmatch(nodeVer); len(m) == 3 {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		if major > 23 || (major == 23 && minor >= 5) {
			return "node"
		}
	}
	return ""
}

// ResolveRoot 定位程序根目录（包含 public/ 的目录）：优先可执行文件所在目录，其次当前工作目录。
func ResolveRoot() string {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		candidates = append(candidates, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, wd)
	}
	for _, dir := range candidates {
		if st, err := os.Stat(filepath.Join(dir, "public")); err == nil && st.IsDir() {
			return dir
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return "."
}

func trimSlash(s string) string {
	for strings.HasSuffix(s, "/") && len(s) > 1 {
		s = s[:len(s)-1]
	}
	return s
}

// Load 根据环境变量与根目录加载配置。
func Load(get Getenv, root string) (Config, error) {
	cfg := Config{Root: root}

	host, ok := get("HOST")
	if !ok || host == "" {
		host = "127.0.0.1"
	}
	cfg.Host = host
	portRaw, portOK := get("PORT")
	cfg.Port = int(jsNumberOr(portRaw, portOK, 8787))
	if cfg.Port <= 0 || cfg.Port > 65535 {
		cfg.Port = 8787
	}

	cfg.Proxies = ResolveProxies(get)

	ffmpeg, ok := get("FFMPEG")
	if !ok || ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	cfg.FFmpeg = ffmpeg

	localYTDLP := filepath.Join(root, "bin", "yt-dlp")
	if runtime.GOOS == "windows" {
		localYTDLP += ".exe"
	}
	if v, ok := get("YTDLP"); ok && v != "" {
		cfg.YTDLP = v
	} else if st, err := os.Stat(localYTDLP); err == nil && !st.IsDir() {
		cfg.YTDLP = localYTDLP
	} else {
		cfg.YTDLP = "yt-dlp"
	}

	cfg.DataDir = envOr(get, "DATA_DIR", filepath.Join(root, "data"))
	cfg.MediaDir = filepath.Join(cfg.DataDir, "media")

	if v, ok := get("YTDLP_COOKIES"); ok {
		cfg.CookieFile = strings.TrimSpace(v)
	} else {
		cfg.CookieFile = filepath.Join(cfg.DataDir, "cookies.txt")
	}

	cfg.JSRuntime = ResolveJSRuntime(get)
	cfg.LLM = ResolveLLM(get)

	authCfg, err := auth.ResolveAuth(get)
	if err != nil {
		return Config{}, err
	}
	cfg.Auth = authCfg

	cfg.AllowInsecureNoAuth = parseBoolEnv(get, "ALLOW_INSECURE_NO_AUTH")
	cfg.CookieSecure = parseBoolEnv(get, "COOKIE_SECURE")
	cfg.TrustProxy = parseBoolEnv(get, "TRUST_PROXY")

	// 主语言（翻译 / 预习文稿 / 测验 / 页面默认语言）：默认中文，未知取值回退默认
	primaryLang := lang.Normalize(envOr(get, "PRIMARY_LANGUAGE", lang.Default))
	if !lang.Valid(primaryLang) {
		primaryLang = lang.Default
	}
	cfg.PrimaryLanguage = primaryLang

	cfg.ASR = loadASR(get, root, cfg.DataDir)
	return cfg, nil
}

func envOr(get Getenv, key, def string) string {
	if v, ok := get(key); ok && v != "" {
		return v
	}
	return def
}

func loadASR(get Getenv, root, dataDir string) ASRConfig {
	a := ASRConfig{}
	a.Provider = "local"
	if v, ok := get("ASR_PROVIDER"); ok && strings.TrimSpace(v) != "" {
		a.Provider = strings.ToLower(strings.TrimSpace(v))
	}
	v, ok := get("ASR_LOCAL_FALLBACK")
	a.LocalFallback = parseBool(v, ok, true)
	v, ok = get("ASR_CLOUD_FALLBACK")
	a.CloudFallback = parseBool(v, ok, true)

	// Python 仅 modelscope-studio provider 使用
	if v, ok := get("ASR_PYTHON"); ok && v != "" {
		a.Python = v
	} else if runtime.GOOS == "windows" {
		a.Python = "python"
	} else {
		a.Python = "python3"
	}
	// 本地 TinyASR 命令行程序：ASR_BIN → 仓库/安装目录 bin/tinyasr-cli(.exe) → PATH
	localBin := filepath.Join(root, "bin", "tinyasr-cli")
	if runtime.GOOS == "windows" {
		localBin += ".exe"
	}
	if v, ok := get("ASR_BIN"); ok && v != "" {
		a.Bin = v
	} else if st, err := os.Stat(localBin); err == nil && !st.IsDir() {
		a.Bin = localBin
	} else {
		a.Bin = "tinyasr-cli"
	}
	a.Model = envOr(get, "ASR_MODEL", "zh,en-ru-uk")

	if v, ok := get("ASR_LANG"); ok {
		a.Lang = strings.TrimSpace(v)
	}
	a.ModelDir = envOr(get, "ASR_MODEL_DIR", filepath.Join(dataDir, "models"))
	// 显式置空 ASR_MODEL_BASE_URL 可禁用自动下载（离线部署时手动放置模型文件）
	if v, ok := get("ASR_MODEL_BASE_URL"); ok {
		a.ModelBaseURL = trimSlash(strings.TrimSpace(v))
	} else {
		a.ModelBaseURL = "https://huggingface.co/TelegramMessenger/TinyASR/resolve/main/models"
	}

	threadsRaw, ok := get("ASR_THREADS")
	threads := int(jsNumberOr(threadsRaw, ok, 0))
	if threads > 0 {
		a.Threads = threads
	}

	fixRaw, ok := get("ASR_LLM_FIX")
	a.LLMFix = parseBool(fixRaw, ok, true)

	batchRaw, ok := get("ASR_LLM_BATCH")
	a.FixBatch = int(math.Max(5, jsNumberOr(batchRaw, ok, 20)))

	concRaw, ok := get("LLM_CONCURRENCY")
	a.LLMConcurrency = clampInt(int(jsNumberOr(concRaw, ok, 2)), 1, 4)

	// SiliconFlow 云端分片 ASR
	sf := SiliconFlowConfig{}
	sf.APIKey, _ = get("SILICONFLOW_API_KEY")
	sf.BaseURL = trimSlash(envOr(get, "SILICONFLOW_BASE_URL", "https://api.siliconflow.cn/v1"))
	sf.Model = envOr(get, "SILICONFLOW_ASR_MODEL", "Qwen/Qwen3-ASR-1.7B")
	chunkRaw, ok := get("ASR_CHUNK_SEC")
	sf.ChunkSec = math.Max(30, jsNumberOr(chunkRaw, ok, 120))
	sfConcRaw, ok := get("ASR_CONCURRENCY")
	sf.Concurrency = clampInt(int(jsNumberOr(sfConcRaw, ok, 2)), 1, 4)
	attemptsRaw, ok := get("ASR_MAX_ATTEMPTS")
	sf.MaxAttempts = int(math.Max(1, jsNumberOr(attemptsRaw, ok, 3)))
	timeoutRaw, ok := get("ASR_API_TIMEOUT_MS")
	sf.Timeout = time.Duration(math.Max(10000, jsNumberOr(timeoutRaw, ok, 300000))) * time.Millisecond
	a.SiliconFlow = sf

	// ModelScope 创空间 ASR（实验）
	ms := ModelScopeConfig{}
	ms.Token, _ = get("MODELSCOPE_API_TOKEN")
	ms.Script = filepath.Join(root, "lib", "asr_modelscope.py")
	ms.BaseURL = trimSlash(envOr(get, "MODELSCOPE_STUDIO_URL", "https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net"))
	if v, ok := get("MODELSCOPE_ASR_API"); ok {
		ms.ASRAPI = strings.TrimSpace(v)
	}
	if v, ok := get("MODELSCOPE_SRT_API"); ok {
		ms.SRTAPI = strings.TrimSpace(v)
	}
	a.ModelScope = ms
	return a
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var reProxyCred = regexp.MustCompile(`(?i)^([a-z0-9+.-]+://)[^/@]*@`)

// MaskProxy 对代理 URL 中的凭据脱敏（user:pass@host → ***@host）。
func MaskProxy(proxy string) string {
	return reProxyCred.ReplaceAllString(proxy, "${1}***@")
}

// IsLoopbackHost 判断监听地址是否为本机回环。
func IsLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "localhost" || h == "::1" {
		return true
	}
	return strings.HasPrefix(h, "127.")
}
