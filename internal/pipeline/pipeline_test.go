package pipeline

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ytstudy/internal/config"
	"ytstudy/internal/store"
)

func TestChunkEndAt(t *testing.T) {
	chunks := []chunkInfo{{offset: 0}, {offset: 120}}
	if got := chunkEndAt(0, chunks[:1], 0, 120, 19); got != 19 {
		t.Fatalf("短音频无 duration 应封顶到总时长: %v", got)
	}
	if got := chunkEndAt(0, chunks, 0, 120, 150); got != 120 {
		t.Fatalf("中间分片应封顶到下一分片起点: %v", got)
	}
	if got := chunkEndAt(1, chunks, 0, 120, 150); got != 150 {
		t.Fatalf("最后分片应封顶到总时长: %v", got)
	}
	if got := chunkEndAt(0, chunks, 90, 120, 150); got != 90 {
		t.Fatalf("响应带 duration 时应按其时长: %v", got)
	}
}

func TestAsrConfigSettingOverride(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &Manager{cfg: &config.Config{ASR: config.ASRConfig{Provider: "local"}}, store: st}
	if got := m.asrConfig().Provider; got != "local" {
		t.Fatalf("默认应跟随配置: %s", got)
	}
	if err := st.SetSettings(map[string]string{SettingASRProvider: "siliconflow"}); err != nil {
		t.Fatal(err)
	}
	if got := m.asrConfig().Provider; got != "siliconflow" {
		t.Fatalf("设置应覆盖默认 provider: %s", got)
	}
	if err := st.SetSettings(map[string]string{SettingASRProvider: "bogus"}); err != nil {
		t.Fatal(err)
	}
	if got := m.asrConfig().Provider; got != "local" {
		t.Fatalf("非法设置值应被忽略: %s", got)
	}
}

func TestRunAsrLocalCloudFallback(t *testing.T) {
	if got := normalizeAsrLanguage("None"); got != "" {
		t.Fatalf("None 应归一化为空: %q", got)
	}
	audio := filepath.Join(t.TempDir(), "audio.wav")
	cfg := &config.Config{ASR: config.ASRConfig{
		Provider:      "local",
		CloudFallback: true,
		Bin:           filepath.Join(t.TempDir(), "missing-tinyasr-cli"),
	}}
	m := &Manager{cfg: cfg}
	_, err := m.runAsr(context.Background(), audio, nil)
	if err == nil || !strings.Contains(err.Error(), "本地 ASR 失败") || !strings.Contains(err.Error(), "SILICONFLOW_API_KEY") {
		t.Fatalf("本地失败且云端兜底也失败时应合并报错: %v", err)
	}
	cfg.ASR.CloudFallback = false
	_, err = m.runAsr(context.Background(), audio, nil)
	if err == nil || strings.Contains(err.Error(), "云端 ASR 兜底") || !strings.Contains(err.Error(), "找不到本地 ASR 程序") {
		t.Fatalf("关闭云端兜底后应只返回本地错误: %v", err)
	}
}

func TestSplitAsrSentences(t *testing.T) {
	got := splitAsrSentences("Hello world. How are you? 你好。今天天气不错！好的")
	want := []string{"Hello world.", "How are you?", "你好。", "今天天气不错！", "好的"}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("第 %d 句: got %q want %q", i, got[i], want[i])
		}
	}

	// 超长句（>90 字符）在逗号/空格处再切，且切分点落在断句符之前
	long := strings.Repeat("这是一段很长的中文内容", 12) + "，后面还有内容"
	parts := splitAsrSentences(long)
	if len(parts) < 2 {
		t.Fatalf("超长句应被切分: %q", parts)
	}
	for _, p := range parts {
		if runeLen(p) > 90 {
			t.Errorf("切分后不应超过 90 字符: %d %q", runeLen(p), p)
		}
	}
	if strings.Contains(strings.Join(parts, ""), " ") {
		t.Errorf("中文超长句切分不应引入多余空格")
	}
}

func TestCleanAsrText(t *testing.T) {
	in := "  Hello 😀\uFE0F   world 👨‍👩‍👧 1️⃣  \n\t 你好  "
	got := cleanAsrText(in)
	if got != "Hello world 1 你好" {
		t.Fatalf("got %q", got)
	}
	if cleanAsrText("") != "" {
		t.Fatal("空串应为空")
	}
}

func TestNormalizeAsrLanguage(t *testing.T) {
	cases := map[string]string{
		"Chinese": "zh", "MANDARIN": "zh", "English": "en", "Cantonese": "yue",
		"unknown": "", "auto": "", "": "", "ja": "ja", "French": "fr",
	}
	for in, want := range cases {
		if got := normalizeAsrLanguage(in); got != want {
			t.Errorf("normalizeAsrLanguage(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func TestIsChineseLang(t *testing.T) {
	segs := []Segment{{Text: "hello world"}}
	if !isChineseLang("zh", segs) || !isChineseLang("zh-CN", segs) || !isChineseLang("Chinese", segs) || !isChineseLang("yue", segs) {
		t.Fatal("中文语言标记应判为中文")
	}
	if isChineseLang("en", segs) {
		t.Fatal("en 不应判为中文")
	}
	if isChineseLang("", segs) {
		t.Fatal("英文文本按字符占比应判为非中文")
	}
	zh := []Segment{{Text: "今天天气不错，我们出去走走吧"}}
	if !isChineseLang("", zh) {
		t.Fatal("中文文本按字符占比应判为中文")
	}
	if isChineseLang("", nil) {
		t.Fatal("空文本不应判为中文")
	}
}

func TestMatchesPrimaryLang(t *testing.T) {
	zhSegs := []Segment{{Text: "今天天气不错，我们出去走走吧"}}
	enSegs := []Segment{{Text: "hello world"}}
	if !matchesPrimaryLang("zh", "zh-CN", enSegs) || !matchesPrimaryLang("zh", "", zhSegs) {
		t.Fatal("主语言中文：中文检测或中文启发式应判为同语言")
	}
	if matchesPrimaryLang("zh", "en", enSegs) || matchesPrimaryLang("zh", "", enSegs) {
		t.Fatal("主语言中文：英文内容应需要翻译")
	}
	if !matchesPrimaryLang("ja", "Japanese", enSegs) || !matchesPrimaryLang("en", "english", zhSegs) || !matchesPrimaryLang("id", "Indonesian", nil) {
		t.Fatal("主语言非中文：检测语言归一化后相同应跳过翻译")
	}
	if matchesPrimaryLang("ja", "en", enSegs) || matchesPrimaryLang("en", "zh", zhSegs) || matchesPrimaryLang("ja", "", zhSegs) {
		t.Fatal("主语言非中文：不同或未知语言应需要翻译")
	}
}

func TestParseTranslateResultAcceptsTextField(t *testing.T) {
	raw := json.RawMessage(`{"lines":[{"i":0,"text":"こんにちは"},{"i":1,"t":"世界"},{"i":2,"zh":"旧字段"},{"i":3}]}`)
	m := parseTranslateResult(raw)
	if m[0] != "こんにちは" || m[1] != "世界" || m[2] != "旧字段" || m[3] != "" {
		t.Fatalf("译文解析不对: %#v", m)
	}
}

func TestFmtTime(t *testing.T) {
	cases := map[float64]string{0: "0:00", 59.9: "0:59", 60: "1:00", 3661: "1:01:01", -5: "0:00", 36000: "10:00:00"}
	for in, want := range cases {
		if got := fmtTime(in); got != want {
			t.Errorf("fmtTime(%v) = %q，期望 %q", in, got, want)
		}
	}
}

func TestTranscriptTextTruncation(t *testing.T) {
	segs := make([]Segment, 0, 1200)
	for i := 0; i < 1200; i++ {
		segs = append(segs, Segment{Start: float64(i), End: float64(i) + 1, Text: strings.Repeat("字幕内容", 10)})
	}
	text := transcriptText(segs)
	// 25000 + 省略标记（约 16 字符）+ 20000
	if l := runeLen(text); l < 45000 || l > 45100 {
		t.Fatalf("截断后长度应受控: %d", l)
	}
	if !strings.Contains(text, "[...中间部分省略...]") {
		t.Fatal("超长字幕稿应带省略标记")
	}
	short := transcriptText([]Segment{{Start: 65, End: 70, Text: "你好"}})
	if short != "[1:05] 你好" {
		t.Fatalf("短字幕稿格式不对: %q", short)
	}
}

func TestParseAsrOutput(t *testing.T) {
	out := "some log\n{\"language\":\"zh\",\"duration\":12.5,\"segments\":[{\"start\":-1,\"end\":0,\"text\":\" 第一句 \"},{\"start\":3,\"end\":3,\"text\":\"\"},{\"start\":4,\"end\":4,\"text\":\"第二句\"}]}\n"
	res, err := parseAsrOutput(out, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Language != "zh" || res.Duration != 12.5 || len(res.Segments) != 2 {
		t.Fatalf("解析结果不对: %+v", res)
	}
	if res.Segments[0].Start != 0 || res.Segments[0].Text != "第一句" {
		t.Fatalf("分段 0 不对: %+v", res.Segments[0])
	}
	// end <= start 时用下一段 start 补齐；最后一段 +3
	if res.Segments[0].End != 4 || res.Segments[1].End != 7 {
		t.Fatalf("时间修正不对: %+v", res.Segments)
	}
	if _, err := parseAsrOutput("not json", ""); err == nil {
		t.Fatal("非法输出应报错")
	}
	if _, err := parseAsrOutput(`{"segments":[]}`, ""); err == nil || !strings.Contains(err.Error(), "未得到任何字幕内容") {
		t.Fatalf("空分段应报错: %v", err)
	}
	res2, err := parseAsrOutput(`{"segments":[{"start":0,"end":1,"text":"x"}]}`, "en")
	if err != nil || res2.Language != "en" {
		t.Fatalf("应回退 fallbackLang: %+v %v", res2, err)
	}
}

func TestValidateFixResult(t *testing.T) {
	items := []Segment{{Start: 0, End: 1, Text: "你好"}}
	raw := json.RawMessage(`{"segments":[{"i":0,"text":" 你好！ "}]}`)
	got := validateFixResult(raw, items)
	if got == nil || got[0].Text != "你好！" {
		t.Fatalf("应接受合法修正: %+v", got)
	}
	// lines 别名 + index 字段 + fixed 字段
	raw = json.RawMessage(`{"lines":[{"index":0,"fixed":"您好"}]}`)
	got = validateFixResult(raw, items)
	if got == nil || got[0].Text != "您好" {
		t.Fatalf("应兼容 lines/index/fixed: %+v", got)
	}
	invalid := []string{
		`{"segments":[]}`,
		`{"segments":[{"i":1,"text":"x"}]}`,
		`{"segments":[{"i":0,"text":""}]}`,
		`{"segments":[{"text":"x"}]}`,
		`{"segments":[{"i":0.5,"text":"x"}]}`,
		`{"segments":[{"i":0,"text":"x"},{"i":0,"text":"y"}]}`,
		`{"segments":[{"i":0,"text":"` + strings.Repeat("长", 200) + `"}]}`,
		`not json`,
		`[]`,
	}
	for _, in := range invalid {
		if got := validateFixResult(json.RawMessage(in), items); got != nil {
			t.Errorf("应判为无效: %s", in)
		}
	}
	// 数量一致时多段 map 校验
	three := []Segment{{Text: "a"}, {Text: "b"}, {Text: "c"}}
	okRaw := json.RawMessage(`{"segments":[{"i":2,"text":"C"},{"i":0,"text":"A"},{"i":1,"text":"B"}]}`)
	got = validateFixResult(okRaw, three)
	if got == nil || got[0].Text != "A" || got[1].Text != "B" || got[2].Text != "C" {
		t.Fatalf("应按编号映射: %+v", got)
	}
}

func TestParseTranslateResult(t *testing.T) {
	raw := json.RawMessage(`{"lines":[{"i":0,"zh":" 你好 "},{"i":1,"zh":""},{"i":2,"zh":"第三"}]}`)
	m := parseTranslateResult(raw)
	if m[0] != "你好" || m[1] != "" || m[2] != "第三" {
		t.Fatalf("解析结果不对: %v", m)
	}
	if len(parseTranslateResult(json.RawMessage(`[]`))) != 0 {
		t.Fatal("非对象结果应返回空 map")
	}
	if len(parseTranslateResult(json.RawMessage(`{"lines":"oops"}`))) != 0 {
		t.Fatal("非数组 lines 应返回空 map")
	}
	// 缺 i 的条目不能按零值写入第 0 条
	m = parseTranslateResult(json.RawMessage(`{"lines":[{"zh":"错译文"},{"i":1,"zh":"对"},{"i":null,"zh":"也不对"},{"i":"x","zh":"坏编号"}]}`))
	if _, ok := m[0]; ok || m[1] != "对" || len(m) != 1 {
		t.Fatalf("缺编号条目应被忽略: %v", m)
	}
}

func TestParseDocResult(t *testing.T) {
	raw := json.RawMessage(`{
		"intro":" 总览 ",
		"sections":[
			{"heading":" 第二节 ","time":"125.6","summary":"总结二","points":["a",1,"","b"],"terms":[{"term":"术语","desc":"解释"},{"term":"","desc":"x"}],"question":"思考"},
			{"heading":"","time":-5,"summary":"","points":["只有要点"]},
			{"heading":"空","time":999999,"summary":"","points":[]}
		]
	}`)
	doc, err := parseDocResult(raw, 300)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Intro != "总览" || len(doc.Sections) != 2 {
		t.Fatalf("解析结果不对: %+v", doc)
	}
	// 两个有效 section 按 time 升序排列：0（缺省标题/负时间归零）在前，126 在后
	s0 := doc.Sections[0]
	if s0.Heading != "要点" || s0.Time != 0 || len(s0.Points) != 1 || s0.Summary != "" {
		t.Fatalf("section 0（无标题/负时间）不对: %+v", s0)
	}
	s1 := doc.Sections[1]
	if s1.Time != 126 || s1.Heading != "第二节" || s1.Summary != "总结二" || s1.Question != "思考" {
		t.Fatalf("section 1 不对: %+v", s1)
	}
	if len(s1.Points) != 3 || s1.Points[1] != "1" {
		t.Fatalf("points 不对: %+v", s1.Points)
	}
	if len(s1.Terms) != 1 || s1.Terms[0].Term != "术语" || s1.Terms[0].Desc != "解释" {
		t.Fatalf("terms 不对: %+v", s1.Terms)
	}
	// 时间上限约束
	raw2 := json.RawMessage(`{"intro":"","sections":[{"heading":"h","time":9999,"summary":"s","points":[]}]}`)
	doc2, _ := parseDocResult(raw2, 50)
	if doc2.Sections[0].Time != 50 {
		t.Fatalf("time 应被限制在 durationCap: %d", doc2.Sections[0].Time)
	}
	if _, err := parseDocResult(json.RawMessage(`{"sections":[]}`), 100); err == nil {
		t.Fatal("无有效章节应报错")
	}
	if _, err := parseDocResult(json.RawMessage(`[]`), 100); err == nil {
		t.Fatal("非对象应报错")
	}
}

func TestParseQuizResult(t *testing.T) {
	raw := json.RawMessage(`{
		"questions":[
			{"question":"题1","options":["A","B","C","D"],"answer":"2","explanation":"解释"},
			{"question":"题2","options":["A","B"],"answer":9,"explanation":""},
			{"question":"题3","options":["A","B"],"answer":1.5},
			{"question":"","options":["A","B"]},
			{"question":"题5","options":["只有一项"]},
			{"question":"题6","options":[" A ","","B","C","D","E","F"],"answer":0}
		]
	}`)
	quiz, err := parseQuizResult(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(quiz.Questions) != 4 {
		t.Fatalf("有效题数不对: %+v", quiz.Questions)
	}
	if quiz.Questions[0].Answer != 2 || quiz.Questions[0].Explanation != "解释" {
		t.Fatalf("题1不对: %+v", quiz.Questions[0])
	}
	if quiz.Questions[1].Answer != 0 {
		t.Fatalf("越界 answer 应归 0: %+v", quiz.Questions[1])
	}
	if quiz.Questions[2].Answer != 0 {
		t.Fatalf("非整数 answer 应归 0: %+v", quiz.Questions[2])
	}
	if len(quiz.Questions[3].Options) != 6 || quiz.Questions[3].Options[0] != "A" {
		t.Fatalf("选项应去空并限制 6 个: %+v", quiz.Questions[3].Options)
	}
	if _, err := parseQuizResult(json.RawMessage(`{"questions":[]}`)); err == nil {
		t.Fatal("无题目应报错")
	}
	if _, err := parseQuizResult(json.RawMessage(`not json`)); err == nil {
		t.Fatal("非法 JSON 应报错")
	}
}

func TestFindAudioSource(t *testing.T) {
	dir := t.TempDir()
	if got := findAudioSource(dir); got != "" {
		t.Fatalf("空目录应返回空: %q", got)
	}
	_ = os.WriteFile(filepath.Join(dir, "audio-src.m4a"), make([]byte, 2000), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "audio-src.webm"), make([]byte, 5000), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "audio-src.m4a.part"), make([]byte, 9000), 0o644) // 文件名不匹配
	_ = os.WriteFile(filepath.Join(dir, "audio-src.opus"), make([]byte, 10), 0o644)       // 太小
	got := findAudioSource(dir)
	if filepath.Base(got) != "audio-src.webm" {
		t.Fatalf("应选最大的合法音轨: %q", got)
	}
}

func TestJSNumAndRawString(t *testing.T) {
	var n jsNum
	for _, s := range []string{`"12.5"`, `12.5`, `null`, `""`, `"abc"`, `true`} {
		_ = n.UnmarshalJSON([]byte(s))
	}
	_ = n.UnmarshalJSON([]byte(`"abc"`))
	if !math.IsNaN(float64(n)) {
		t.Fatal("\"abc\" 应转为 NaN")
	}
	_ = n.UnmarshalJSON([]byte(`null`))
	if n.orZero() != 0 || !n.isInt() {
		t.Fatal("null 应转为 0")
	}
	_ = n.UnmarshalJSON([]byte(`"3"`))
	if n.orZero() != 3 || !n.isInt() {
		t.Fatal("\"3\" 应转为 3")
	}
	_ = n.UnmarshalJSON([]byte(`1.5`))
	if n.isInt() {
		t.Fatal("1.5 不是整数")
	}
	if jsRawString(json.RawMessage(`"x"`)) != "x" || jsRawString(json.RawMessage(`12`)) != "12" || jsRawString(json.RawMessage(`null`)) != "" {
		t.Fatal("jsRawString 转换不对")
	}
}

func TestFriendlyError(t *testing.T) {
	if got := friendlyError(errString("ERROR: Sign in to confirm you're not a bot")); !strings.Contains(got, "Cookie 管理") {
		t.Fatalf("bot-check 应给出 cookies 提示: %s", got)
	}
	if got := friendlyError(errString("n challenge solving failed")); !strings.Contains(got, "yt-dlp-ejs") {
		t.Fatalf("JS 挑战失败应给出提示: %s", got)
	}
	if got := friendlyError(errString("boom")); got != "boom" {
		t.Fatalf("普通错误应原样返回: %s", got)
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestRunCmdNotFoundAndAbort(t *testing.T) {
	_, err := runCmd(context.Background(), "definitely-not-a-real-binary-xyz", nil, cmdOpts{Timeout: time.Second})
	if err == nil || !strings.Contains(err.Error(), "无法启动") {
		t.Fatalf("不存在的命令应返回无法启动: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runCmd(ctx, "definitely-not-a-real-binary-xyz", nil, cmdOpts{}); err != errAborted {
		t.Fatalf("已取消的 ctx 应立即返回 errAborted: %v", err)
	}
}
