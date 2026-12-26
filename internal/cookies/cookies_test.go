package cookies

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validCookies = `# Netscape HTTP Cookie File
.youtube.com	TRUE	/	TRUE	0	SID	secret-sid-value
.youtube.com	TRUE	/	FALSE	0	PREF	f6=40000000
.example.com	FALSE	/	FALSE	0	foo	bar
`

func TestAnalyzeValid(t *testing.T) {
	r := Analyze(validCookies)
	if !r.OK || r.Error != "" {
		t.Fatalf("应校验通过: %+v", r)
	}
	if r.Total != 3 || r.YouTube != 2 || !r.HasLogin || r.BadLines != 0 {
		t.Fatalf("统计不对: %+v", r)
	}
	if len(r.Domains) != 2 || r.Domains[0].Domain != ".youtube.com" || r.Domains[0].Count != 2 {
		t.Fatalf("域名统计应按数量降序: %+v", r.Domains)
	}
}

func TestAnalyzeInvalid(t *testing.T) {
	empty := Analyze("# only comments\n\n")
	if empty.OK || !strings.Contains(empty.Error, "未识别到任何 cookie") {
		t.Fatalf("空文件应失败: %+v", empty)
	}
	noYT := Analyze("example.com\tFALSE\t/\tFALSE\t0\tSID\tx\n")
	if noYT.OK || !strings.Contains(noYT.Error, "没有 youtube.com") {
		t.Fatalf("无 youtube cookie 应失败: %+v", noYT)
	}
	noLogin := Analyze(".youtube.com\tTRUE\t/\tFALSE\t0\tPREF\tx\n")
	if noLogin.OK || !strings.Contains(noLogin.Error, "没有 YouTube 登录态") {
		t.Fatalf("无登录态应失败: %+v", noLogin)
	}
	messy := Analyze("bad\tline\n.youtube.com\tTRUE\t/\tTRUE\t0\tLOGIN_INFO\tx\n")
	if !messy.OK || messy.BadLines != 1 || messy.YouTube != 1 {
		t.Fatalf("应容忍坏行并统计: %+v", messy)
	}
}

func TestAnalyzeHttpOnlyPrefix(t *testing.T) {
	// 浏览器扩展导出的 HttpOnly cookie 带 "#HttpOnly_" 前缀，必须按有效行解析而不是当注释跳过
	text := "# Netscape HTTP Cookie File\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\tSID\thttp-only-sid\n" +
		"#HttpOnly_.youtube.com\tTRUE\t/\tTRUE\t0\t__Secure-3PSID\thttp-only-3psid\n" +
		"# this is a real comment\n"
	r := Analyze(text)
	if !r.OK || r.Error != "" {
		t.Fatalf("仅含 HttpOnly 登录态 cookie 的文件应校验通过: %+v", r)
	}
	if r.Total != 2 || r.YouTube != 2 || !r.HasLogin || r.BadLines != 0 {
		t.Fatalf("HttpOnly 前缀行统计不对: %+v", r)
	}
	if len(r.Domains) != 1 || r.Domains[0].Domain != ".youtube.com" || r.Domains[0].Count != 2 {
		t.Fatalf("域名应去掉 #HttpOnly_ 前缀: %+v", r.Domains)
	}
}

func TestReadStatusAndWrite(t *testing.T) {
	if st := ReadStatus(""); st.Configured || st.Exists || st.Summary != nil {
		t.Fatalf("未配置应返回 configured=false: %+v", st)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "sub", "cookies.txt")
	if st := ReadStatus(file); !st.Configured || st.Exists {
		t.Fatalf("不存在文件应返回 exists=false: %+v", st)
	}
	// 写入不带换行结尾，写后应补换行
	if err := WriteFile(file, strings.TrimRight(validCookies, "\n")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatal("写入应自动补换行")
	}
	st := ReadStatus(file)
	if !st.Exists || st.File == nil || *st.File != file || st.Size == nil || st.UpdatedAt == nil || st.Summary == nil || !st.Summary.OK {
		t.Fatalf("状态异常: %+v", st)
	}
	if st.Summary.Error != "" {
		t.Fatal("状态摘要不应包含 error 字段值")
	}
	if err := WriteFile("", "x"); err == nil {
		t.Fatal("未配置路径应报错")
	}
}
