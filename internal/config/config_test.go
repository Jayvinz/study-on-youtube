package config

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func envFrom(m map[string]string) Getenv {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestResolveProxies(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"default", map[string]string{}, []string{"http://127.0.0.1:7890"}},
		{"proxy wins", map[string]string{"PROXY": "socks5://127.0.0.1:1080", "HTTPS_PROXY": "http://x:1"}, []string{"socks5://127.0.0.1:1080"}},
		{"proxy empty forces direct", map[string]string{"PROXY": "", "HTTPS_PROXY": "http://x:1"}, []string{}},
		{"https proxy with list", map[string]string{"HTTPS_PROXY": "http://a:1, http://b:2"}, []string{"http://a:1", "http://b:2"}},
		{"lowercase env", map[string]string{"https_proxy": "http://lower:1"}, []string{"http://lower:1"}},
		{"all_proxy fallback", map[string]string{"ALL_PROXY": "socks5://c:3"}, []string{"socks5://c:3"}},
	}
	for _, c := range cases {
		got := ResolveProxies(envFrom(c.env))
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(envFrom(map[string]string{}), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "127.0.0.1" || cfg.Port != 8787 {
		t.Fatalf("默认监听不对: %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.FFmpeg != "ffmpeg" || cfg.YTDLP != "yt-dlp" {
		t.Fatalf("默认工具不对: %s %s", cfg.FFmpeg, cfg.YTDLP)
	}
	if cfg.ASR.Provider != "local" || !cfg.ASR.CloudFallback || !cfg.ASR.LocalFallback || !cfg.ASR.LLMFix || cfg.ASR.LLMConcurrency != 2 {
		t.Fatalf("默认 ASR 配置不对: %+v", cfg.ASR)
	}
	if cfg.ASR.Model != "zh,en-ru-uk" || cfg.ASR.Bin != "tinyasr-cli" || cfg.ASR.FixBatch != 20 {
		t.Fatalf("默认 ASR 模型配置不对: %+v", cfg.ASR)
	}
	if cfg.ASR.ModelBaseURL != "https://huggingface.co/TelegramMessenger/TinyASR/resolve/main/models" {
		t.Fatalf("默认 ASR 模型下载地址不对: %q", cfg.ASR.ModelBaseURL)
	}
	sf := cfg.ASR.SiliconFlow
	if sf.BaseURL != "https://api.siliconflow.cn/v1" || sf.Model != "Qwen/Qwen3-ASR-1.7B" || sf.ChunkSec != 120 || sf.Concurrency != 2 || sf.MaxAttempts != 3 {
		t.Fatalf("默认 SiliconFlow 配置不对: %+v", sf)
	}
	if cfg.TrustProxy || cfg.CookieSecure || cfg.AllowInsecureNoAuth || cfg.Auth.Enabled {
		t.Fatal("布尔默认值应为 false")
	}

	if cfg.PrimaryLanguage != "zh" {
		t.Fatalf("默认主语言应为 zh，实际 %q", cfg.PrimaryLanguage)
	}
}

func TestLoadOverrides(t *testing.T) {
	root := t.TempDir()
	env := map[string]string{
		"HOST":                 "0.0.0.0",
		"PORT":                 "9000",
		"DATA_DIR":             root + "/data-x",
		"PROXY":                "",
		"FFMPEG":               "/usr/bin/ffmpeg",
		"YTDLP_COOKIES":        "",
		"ASR_PROVIDER":         " SILICONFLOW ",
		"ASR_LOCAL_FALLBACK":   "0",
		"ASR_CLOUD_FALLBACK":   "0",
		"ASR_LLM_FIX":          "false",
		"ASR_LLM_BATCH":        "3",
		"LLM_CONCURRENCY":      "9",
		"ASR_CHUNK_SEC":        "10",
		"ASR_CONCURRENCY":      "0",
		"ASR_MAX_ATTEMPTS":     "0",
		"ASR_API_TIMEOUT_MS":   "1",
		"ASR_THREADS":          "8",
		"ASR_BIN":              "/opt/bin/tinyasr-cli",
		"ASR_MODEL":            "zh,ja",
		"ASR_MODEL_BASE_URL":   "https://example.test/models///",
		"ASR_PYTHON":           "/opt/py/bin/python",
		"SILICONFLOW_BASE_URL": "https://example.test/v1///",
		"ADMIN_PASSWORD":       "pw",
		"TRUST_PROXY":          "1",
		"COOKIE_SECURE":        "yes",
	}
	cfg, err := Load(envFrom(env), root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "0.0.0.0" || cfg.Port != 9000 || cfg.DataDir != root+"/data-x" {
		t.Fatalf("基础配置不对: %+v", cfg)
	}
	if len(cfg.Proxies) != 0 {
		t.Fatalf("PROXY 置空应强制直连: %v", cfg.Proxies)
	}
	if cfg.CookieFile != "" {
		t.Fatalf("YTDLP_COOKIES 显式置空应禁用 cookies: %q", cfg.CookieFile)
	}
	if cfg.ASR.Provider != "siliconflow" || cfg.ASR.LocalFallback || cfg.ASR.CloudFallback || cfg.ASR.LLMFix {
		t.Fatalf("ASR provider/布尔覆盖不对: %+v", cfg.ASR)
	}
	if cfg.ASR.FixBatch != 5 || cfg.ASR.LLMConcurrency != 4 {
		t.Fatalf("ASR 数值范围限制不对: batch=%d conc=%d", cfg.ASR.FixBatch, cfg.ASR.LLMConcurrency)
	}
	sf := cfg.ASR.SiliconFlow
	// JS 的 `Number(v) || 默认值` 语义：0 会回落到默认值 2 / 3，再被上下限夹取
	if sf.ChunkSec != 30 || sf.Concurrency != 2 || sf.MaxAttempts != 3 || sf.Timeout.Milliseconds() != 10000 {
		t.Fatalf("SiliconFlow 范围限制不对: %+v", sf)
	}
	if sf.BaseURL != "https://example.test/v1" {
		t.Fatalf("BaseURL 应去掉尾部斜杠: %q", sf.BaseURL)
	}
	if cfg.ASR.Threads != 8 || !cfg.Auth.Enabled || !cfg.TrustProxy || !cfg.CookieSecure {
		t.Fatalf("其他配置不对: %+v", cfg)
	}
	if cfg.ASR.Bin != "/opt/bin/tinyasr-cli" || cfg.ASR.Model != "zh,ja" || cfg.ASR.Python != "/opt/py/bin/python" {
		t.Fatalf("ASR 覆盖配置不对: %+v", cfg.ASR)
	}
	if cfg.ASR.ModelBaseURL != "https://example.test/models" {
		t.Fatalf("ASR_MODEL_BASE_URL 应去掉尾部斜杠: %q", cfg.ASR.ModelBaseURL)
	}
}

func TestLoadASRLocalBinAndEmptyBaseURL(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binName := "tinyasr-cli"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}
	if err := os.WriteFile(filepath.Join(binDir, binName), []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(envFrom(map[string]string{"ASR_MODEL_BASE_URL": ""}), root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ASR.Bin != filepath.Join(binDir, binName) {
		t.Fatalf("应优先使用 root/bin/%s: %q", binName, cfg.ASR.Bin)
	}
	if cfg.ASR.ModelBaseURL != "" {
		t.Fatalf("ASR_MODEL_BASE_URL 显式置空应禁用自动下载: %q", cfg.ASR.ModelBaseURL)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for _, h := range []string{"127.0.0.1", "127.1.2.3", "localhost", "::1", "[::1]"} {
		if !IsLoopbackHost(h) {
			t.Errorf("%s 应视为回环", h)
		}
	}
	for _, h := range []string{"0.0.0.0", "192.168.1.2", "::", "example.com", ""} {
		if IsLoopbackHost(h) {
			t.Errorf("%s 不应视为回环", h)
		}
	}
}

func TestMaskProxy(t *testing.T) {
	if got := MaskProxy("http://user:pass@127.0.0.1:7890"); got != "http://***@127.0.0.1:7890" {
		t.Fatalf("脱敏结果不对: %s", got)
	}
	if got := MaskProxy("socks5://127.0.0.1:1080"); got != "socks5://127.0.0.1:1080" {
		t.Fatalf("无凭据不应改变: %s", got)
	}
}

func TestPrimaryLanguageEnv(t *testing.T) {
	cases := map[string]string{
		"":           "zh",
		"ja":         "ja",
		"JA":         "ja",
		"ko-KR":      "ko",
		"Arabic":     "ar",
		"indonesian": "id",
		"en":         "en",
		"fr":         "zh", // 不支持的语言回退默认
	}
	for in, want := range cases {
		cfg, err := Load(envFrom(map[string]string{"PRIMARY_LANGUAGE": in}), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if cfg.PrimaryLanguage != want {
			t.Errorf("PRIMARY_LANGUAGE=%q → %q，期望 %q", in, cfg.PrimaryLanguage, want)
		}
	}
}
