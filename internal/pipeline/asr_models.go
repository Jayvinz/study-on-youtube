package pipeline

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"ytstudy/internal/config"
)

type asrModelFile struct {
	dst string // ASR_MODEL_DIR 下的文件名
	src string // 远端 .gz 文件名
}

var (
	reAsrPackName    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	errModelNotFound = errors.New("HTTP 404")
)

// splitAsrModels 解析 ASR_MODEL（逗号分隔的 TinyASR 语言包名）。
func splitAsrModels(raw string) ([]string, error) {
	out := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if !reAsrPackName.MatchString(name) {
			return nil, fmt.Errorf("ASR_MODEL 中的模型包名不合法: %s", name)
		}
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("ASR_MODEL 为空：请配置 TinyASR 语言包（如 zh,en-ru-uk）")
	}
	return out, nil
}

func isAutoAsrLang(lang string) bool {
	v := strings.TrimSpace(lang)
	return v == "" || strings.EqualFold(v, "auto")
}

// asrModelFiles 列出本地 TinyASR 需要的文件（模型包 + VAD；自动检测语言时还需 tinylid）。
func asrModelFiles(a config.ASRConfig) ([]asrModelFile, error) {
	packs, err := splitAsrModels(a.Model)
	if err != nil {
		return nil, err
	}
	files := []asrModelFile{
		{dst: "silero_vad.onnx", src: "silero_vad.onnx.gz"},
	}
	if isAutoAsrLang(a.Lang) {
		files = append(files, asrModelFile{dst: "tinylid.bin", src: "tinylid.bin.gz"})
	}
	for _, pack := range packs {
		files = append(files, asrModelFile{dst: pack + ".tzf", src: pack + ".tzf.gz"})
	}
	return files, nil
}

// ensureAsrModels 确保 ASR_MODEL_DIR 下有所需的 TinyASR 模型文件；缺失时从 ASR_MODEL_BASE_URL 下载并解压。
func (m *Manager) ensureAsrModels(ctx context.Context) error {
	a := m.cfg.ASR
	if err := os.MkdirAll(a.ModelDir, 0o755); err != nil {
		return fmt.Errorf("创建 ASR 模型目录失败: %w", err)
	}
	files, err := asrModelFiles(a)
	if err != nil {
		return err
	}
	baseURL := strings.TrimRight(strings.TrimSpace(a.ModelBaseURL), "/")
	for _, f := range files {
		if ctx.Err() != nil {
			return errAborted
		}
		dst := filepath.Join(a.ModelDir, f.dst)
		if st, err := os.Stat(dst); err == nil && !st.IsDir() && st.Size() > 0 {
			continue
		}
		if baseURL == "" {
			return fmt.Errorf("缺少本地 ASR 模型文件 %s（ASR_MODEL_BASE_URL 为空，无法自动下载；请手动放入该文件）", dst)
		}
		log.Printf("[asr] 下载本地模型 %s → %s", f.src, dst)
		if err := m.downloadAsrModel(ctx, baseURL+"/"+f.src, dst); err != nil {
			if isAborted(ctx, err) {
				return errAborted
			}
			if errors.Is(err, errModelNotFound) {
				return fmt.Errorf("下载本地 ASR 模型 %s 失败（HTTP 404）：请检查 ASR_MODEL 是否为 TinyASR 语言包名（如 zh,en-ru-uk）；旧 faster-whisper 的 small/base/medium 已不适用；也可手动放入 %s，或设置 ASR_MODEL_BASE_URL", f.src, dst)
			}
			return fmt.Errorf("下载本地 ASR 模型 %s 失败（%v）；可手动下载放入 %s，或设置 ASR_MODEL_BASE_URL", f.src, err, dst)
		}
	}
	return nil
}

// downloadAsrModel 依次尝试代理候选与直连下载 .gz 并解压到 dst（原子替换）。
func (m *Manager) downloadAsrModel(ctx context.Context, rawURL, dst string) error {
	routes := append(append([]string{}, m.cfg.Proxies...), "")
	var lastErr error
	for _, proxy := range routes {
		if ctx.Err() != nil {
			return errAborted
		}
		if err := downloadGunzip(ctx, rawURL, dst, proxy); err != nil {
			lastErr = err
			where := "直连"
			if proxy != "" {
				where = "proxy=" + config.MaskProxy(proxy)
			}
			log.Printf("[asr] 模型下载失败（%s）: %v", where, err)
			continue
		}
		return nil
	}
	return lastErr
}

func downloadGunzip(ctx context.Context, rawURL, dst, proxy string) error {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	if proxy != "" {
		pu, err := url.Parse(proxy)
		if err != nil {
			return fmt.Errorf("代理地址无效: %w", err)
		}
		transport.Proxy = http.ProxyURL(pu)
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}

	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	// 显式要求不压缩传输：远端 .gz 本体原样下载，避免 HTTP 层透明解压后再次 gunzip
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errModelNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		return fmt.Errorf("响应不是有效 gzip: %w", err)
	}
	defer gz.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".asr-model-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := io.Copy(tmp, gz); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(tmpName); err != nil || st.Size() == 0 {
		return errors.New("下载内容为空")
	}
	return os.Rename(tmpName, dst)
}
