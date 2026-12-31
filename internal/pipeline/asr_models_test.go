package pipeline

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"ytstudy/internal/config"
)

func gzBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSplitAsrModels(t *testing.T) {
	got, err := splitAsrModels(" zh , en-ru-uk , zh ")
	if err != nil || !reflect.DeepEqual(got, []string{"zh", "en-ru-uk"}) {
		t.Fatalf("got %v err %v", got, err)
	}
	for _, bad := range []string{"", " ", "../x", "zh/../x", "a b"} {
		if _, err := splitAsrModels(bad); err == nil {
			t.Errorf("%q 应报错", bad)
		}
	}
}

func TestAsrModelFiles(t *testing.T) {
	auto, err := asrModelFiles(config.ASRConfig{Model: "zh,en-ru-uk", Lang: ""})
	if err != nil {
		t.Fatal(err)
	}
	wantAuto := []asrModelFile{
		{"silero_vad.onnx", "silero_vad.onnx.gz"},
		{"tinylid.bin", "tinylid.bin.gz"},
		{"zh.tzf", "zh.tzf.gz"},
		{"en-ru-uk.tzf", "en-ru-uk.tzf.gz"},
	}
	if !reflect.DeepEqual(auto, wantAuto) {
		t.Fatalf("auto files = %v", auto)
	}
	fixed, err := asrModelFiles(config.ASRConfig{Model: "zh", Lang: "zh"})
	if err != nil {
		t.Fatal(err)
	}
	wantFixed := []asrModelFile{
		{"silero_vad.onnx", "silero_vad.onnx.gz"},
		{"zh.tzf", "zh.tzf.gz"},
	}
	if !reflect.DeepEqual(fixed, wantFixed) {
		t.Fatalf("fixed files = %v", fixed)
	}
}

func TestAsrLocalArgs(t *testing.T) {
	a := config.ASRConfig{ModelDir: "/models", Model: "zh,en-ru-uk", Lang: "", Threads: 0}
	got := asrLocalArgs(a, "/tmp/a.wav")
	want := []string{"/tmp/a.wav", "--model-dir", "/models", "--models", "zh,en-ru-uk", "--language", "auto"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	a.Lang = "zh"
	a.Threads = 4
	got = asrLocalArgs(a, "/tmp/a.wav")
	want = []string{"/tmp/a.wav", "--model-dir", "/models", "--models", "zh,en-ru-uk", "--language", "zh", "--threads", "4"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestEnsureAsrModelsDownloadsAndCaches(t *testing.T) {
	payloads := map[string]string{
		"/silero_vad.onnx.gz": "vad-bytes",
		"/tinylid.bin.gz":     "lid-bytes",
		"/zh.tzf.gz":          "zh-model",
		"/en-ru-uk.tzf.gz":    "en-model",
	}
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, ok := payloads[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(gzBytes(t, body))
	}))
	defer srv.Close()

	dir := t.TempDir()
	m := &Manager{cfg: &config.Config{ASR: config.ASRConfig{
		Model:        "zh,en-ru-uk",
		Lang:         "",
		ModelDir:     dir,
		ModelBaseURL: srv.URL,
	}}}
	if err := m.ensureAsrModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"silero_vad.onnx": "vad-bytes",
		"tinylid.bin":     "lid-bytes",
		"zh.tzf":          "zh-model",
		"en-ru-uk.tzf":    "en-model",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q err %v", name, got, err)
		}
	}
	if n := hits.Load(); n != 4 {
		t.Fatalf("应下载 4 个文件，实际请求 %d 次", n)
	}
	// 再次调用应命中本地缓存，不再请求
	if err := m.ensureAsrModels(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 4 {
		t.Fatalf("已缓存时不应重复下载，实际请求 %d 次", n)
	}
}

func TestEnsureAsrModelsErrors(t *testing.T) {
	// 远端 404：报错包含文件名与提示
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	m := &Manager{cfg: &config.Config{ASR: config.ASRConfig{
		Model: "zh", Lang: "zh", ModelDir: dir, ModelBaseURL: srv.URL,
	}}}
	err := m.ensureAsrModels(context.Background())
	if err == nil || !strings.Contains(err.Error(), "silero_vad.onnx.gz") || !strings.Contains(err.Error(), "ASR_MODEL_BASE_URL") || !strings.Contains(err.Error(), "TinyASR 语言包名") {
		t.Fatalf("应返回可读的下载失败错误（含 404 提示）: %v", err)
	}

	// ASR_MODEL_BASE_URL 为空：不联网，提示手动放置
	dir2 := t.TempDir()
	m2 := &Manager{cfg: &config.Config{ASR: config.ASRConfig{
		Model: "zh", Lang: "zh", ModelDir: dir2, ModelBaseURL: "",
	}}}
	err = m2.ensureAsrModels(context.Background())
	if err == nil || !strings.Contains(err.Error(), "缺少本地 ASR 模型文件") {
		t.Fatalf("空 baseURL 应提示缺少模型文件: %v", err)
	}

	// 非法包名
	m3 := &Manager{cfg: &config.Config{ASR: config.ASRConfig{
		Model: "../evil", Lang: "zh", ModelDir: dir2, ModelBaseURL: "",
	}}}
	if err := m3.ensureAsrModels(context.Background()); err == nil || !strings.Contains(err.Error(), "不合法") {
		t.Fatalf("非法包名应报错: %v", err)
	}

	// 取消
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m4 := &Manager{cfg: &config.Config{ASR: config.ASRConfig{
		Model: "zh", Lang: "zh", ModelDir: t.TempDir(), ModelBaseURL: srv.URL,
	}}}
	if err := m4.ensureAsrModels(ctx); err != errAborted {
		t.Fatalf("取消应返回 errAborted: %v", err)
	}
}
