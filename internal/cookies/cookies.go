// Package cookies 解析并校验 Netscape 格式 cookies.txt，提供状态查询与原子写入。
package cookies

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// loginCookieNames 登录态关键 cookie 名（出现任一即认为带 YouTube 登录态）。
var loginCookieNames = map[string]bool{
	"SID": true, "HSID": true, "SSID": true, "APISID": true, "SAPISID": true,
	"LOGIN_INFO": true, "__Secure-1PSID": true, "__Secure-3PSID": true,
	"__Secure-1PAPISID": true, "__Secure-3PAPISID": true, "__Secure-1PSIDTS": true, "__Secure-3PSIDTS": true,
}

var youtubeDomain = regexp.MustCompile(`(?i)(^|\.)youtube\.com$`)

// DomainCount 是域名的 cookie 计数。
type DomainCount struct {
	Domain string `json:"domain"`
	Count  int    `json:"count"`
}

// AnalyzeResult 是 cookies 文本的解析结论（不包含任何 cookie 值）。
type AnalyzeResult struct {
	OK       bool          `json:"ok"`
	Error    string        `json:"error,omitempty"`
	Total    int           `json:"total"`
	YouTube  int           `json:"youtube"`
	HasLogin bool          `json:"hasLogin"`
	BadLines int           `json:"badLines"`
	Domains  []DomainCount `json:"domains"`
}

var reCookieNewline = regexp.MustCompile(`\r?\n`)

// httpOnlyPrefix 是浏览器扩展导出 Netscape cookies 时给 HttpOnly cookie 加的行前缀，
// 形如 `#HttpOnly_.youtube.com\tTRUE\t...`：它不是注释，而是有效 cookie 行。
const httpOnlyPrefix = "#HttpOnly_"

// Analyze 解析并校验 Netscape 格式 cookies 文本。
func Analyze(text string) AnalyzeResult {
	lines := reCookieNewline.Split(text, -1)
	total := 0
	youtube := 0
	hasLogin := false
	badLines := 0
	counts := make(map[string]int)
	order := make([]string, 0)

	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		cookieLine := line
		if strings.HasPrefix(line, httpOnlyPrefix) {
			cookieLine = strings.TrimPrefix(line, httpOnlyPrefix)
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(cookieLine, "\t")
		if len(parts) < 7 {
			badLines++
			continue
		}
		domain := strings.ToLower(strings.TrimSpace(parts[0]))
		name := strings.TrimSpace(parts[5])
		if domain == "" || name == "" {
			badLines++
			continue
		}
		total++
		if _, seen := counts[domain]; !seen {
			order = append(order, domain)
		}
		counts[domain]++
		if youtubeDomain.MatchString(domain) {
			youtube++
			if loginCookieNames[name] {
				hasLogin = true
			}
		}
	}

	domains := make([]DomainCount, 0, len(order))
	for _, d := range order {
		domains = append(domains, DomainCount{Domain: d, Count: counts[d]})
	}
	sort.SliceStable(domains, func(i, j int) bool { return domains[i].Count > domains[j].Count })
	if len(domains) > 6 {
		domains = domains[:6]
	}

	base := AnalyzeResult{
		Total:    total,
		YouTube:  youtube,
		HasLogin: hasLogin,
		BadLines: badLines,
		Domains:  domains,
	}
	if total == 0 {
		base.Error = "未识别到任何 cookie：请导出 Netscape 格式的 cookies.txt（Tab 分隔的 7 列文本）"
		return base
	}
	if youtube == 0 {
		base.Error = "文件中没有 youtube.com 的 cookie，请先在浏览器登录 YouTube 后再导出"
		return base
	}
	if !hasLogin {
		base.Error = "文件中没有 YouTube 登录态 cookie（SID / LOGIN_INFO 等），请确认浏览器已登录 YouTube 后再导出"
		return base
	}
	base.OK = true
	return base
}

// Status 是对外的 cookies 状态。
type Status struct {
	Configured bool           `json:"configured"`
	Exists     bool           `json:"exists"`
	File       *string        `json:"file,omitempty"`
	Size       *int64         `json:"size,omitempty"`
	UpdatedAt  *float64       `json:"updatedAt,omitempty"`
	Summary    *AnalyzeResult `json:"summary"`
}

// ReadStatus 读取 cookies 文件状态（不暴露 cookie 值）。
func ReadStatus(cookieFile string) Status {
	if cookieFile == "" {
		return Status{Configured: false, Exists: false}
	}
	st, err := os.Stat(cookieFile)
	if err != nil || st.IsDir() {
		return Status{Configured: true, Exists: false}
	}
	status := Status{
		Configured: true,
		Exists:     true,
		File:       &cookieFile,
		Size:       ptrInt64(st.Size()),
		UpdatedAt:  ptrFloat(float64(st.ModTime().UnixNano()) / 1e6),
	}
	data, err := os.ReadFile(cookieFile)
	if err == nil {
		res := Analyze(string(data))
		res.Error = ""
		status.Summary = &res
	}
	return status
}

func ptrFloat(v float64) *float64 { return &v }
func ptrInt64(v int64) *int64     { return &v }

// WriteFile 原子写入 cookies 文件（先写临时文件再 rename，权限 0600）。
func WriteFile(cookieFile, text string) error {
	if cookieFile == "" {
		return fmt.Errorf("未配置 cookie 文件路径（YTDLP_COOKIES 为空）")
	}
	dir := filepath.Dir(cookieFile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	content := text
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	f, err := os.CreateTemp(dir, filepath.Base(cookieFile)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := func() { _ = os.Remove(tmp) }
	if _, err := f.WriteString(content); err != nil {
		_ = f.Close()
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmp, cookieFile); err != nil {
		cleanup()
		return err
	}
	_ = os.Chmod(cookieFile, 0o600)
	return nil
}
