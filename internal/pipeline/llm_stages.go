package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"ytstudy/internal/lang"
	"ytstudy/internal/llm"
	"ytstudy/internal/store"
	"ytstudy/internal/util"
)

// Segment 是一条带时间戳的字幕分段；orig 保存翻译前原文（仅非中文视频）。
type Segment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
	Orig  string  `json:"orig,omitempty"`
}

type batch[T any] struct {
	off   int
	items []T
}

// runBatches 分批并发执行：结果按批序返回，进度按完成比例回调。
func runBatches[T, R any](parent context.Context, items []T, batchSize, concurrency int, worker func(ctx context.Context, b batch[T]) (R, error), onProgress func(float64)) ([]R, error) {
	batches := make([]batch[T], 0)
	for off := 0; off < len(items); off += batchSize {
		end := min(off+batchSize, len(items))
		batches = append(batches, batch[T]{off: off, items: items[off:end]})
	}
	results := make([]R, len(batches))
	if len(batches) == 0 {
		return results, nil
	}
	conc := min(max(1, concurrency), len(batches))
	runCtx, cancel := context.WithCancel(parent)
	defer cancel()

	var next, done int64
	var wg sync.WaitGroup
	var errOnce sync.Once
	var firstErr error

	for w := 0; w < conc; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if runCtx.Err() != nil {
					return
				}
				idx := int(atomic.AddInt64(&next, 1)) - 1
				if idx >= len(batches) {
					return
				}
				res, err := worker(runCtx, batches[idx])
				if err != nil {
					errOnce.Do(func() { firstErr = err })
					cancel()
					return
				}
				results[idx] = res
				d := atomic.AddInt64(&done, 1)
				if onProgress != nil {
					onProgress(float64(d) / float64(len(batches)))
				}
			}
		}()
	}
	wg.Wait()
	if parent.Err() != nil {
		return nil, errAborted
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

// ── LLM 逐批修正 ASR 识别错误 ──

type fixItem struct {
	I     *jsNum  `json:"i"`
	Index *jsNum  `json:"index"`
	Text  *string `json:"text"`
	Fixed *string `json:"fixed"`
}

func isJSONArray(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	return len(b) > 0 && b[0] == '['
}

func runeLen(s string) int { return len([]rune(s)) }

// fixSegments 严格校验编号/数量/长度，异常批次保留原文。
func (m *Manager) fixSegments(ctx context.Context, segments []Segment, language string, onProgress func(float64)) ([]Segment, bool, error) {
	batchSize := m.cfg.ASR.FixBatch
	var applied atomic.Bool

	results, err := runBatches(ctx, segments, batchSize, m.cfg.ASR.LLMConcurrency, func(bctx context.Context, b batch[Segment]) ([]Segment, error) {
		items := b.items
		payloadItems := make([]map[string]any, len(items))
		for i, s := range items {
			payloadItems[i] = map[string]any{"i": i, "text": s.Text}
		}
		payload, _ := json.Marshal(map[string]any{"segments": payloadItems})
		msgs := []llm.Message{
			{Role: "system", Content: "你是严谨的字幕校对员。只修正语音识别文本中的识别错误、同音字、专有名词、标点和大小写；保持原语言，不要翻译，不要改写或增删内容，不要合并或拆分段落。只输出 JSON 对象，不要 markdown 代码块。"},
			{Role: "user", Content: fmt.Sprintf("以下是语音识别得到的字幕分段（语言：%s）。请逐条校对，返回数量相同、编号 i 一一对应的 JSON：{\"segments\":[{\"i\":0,\"text\":\"校对后的文本\"}]}\n%s", languageOrUnknown(language), payload)},
		}
		raw, err := m.llm.ChatJSON(bctx, msgs, llm.Options{MaxTokens: 12000, Temperature: 0.1})
		if err != nil {
			if bctx.Err() != nil {
				return nil, errAborted
			}
			log.Printf("[asr-fix] LLM 修正失败，保留原文：%s", util.TruncRunes(err.Error(), 200))
			return items, nil
		}

		fixed := validateFixResult(raw, items)
		if fixed == nil {
			log.Printf("[asr-fix] 批次 %d-%d 校验失败，保留 ASR 原文", b.off, b.off+len(items))
			return items, nil
		}
		applied.Store(true)
		return fixed, nil
	}, onProgress)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, errAborted
		}
		return nil, false, err
	}
	out := make([]Segment, 0, len(segments))
	for _, batchResult := range results {
		out = append(out, batchResult...)
	}
	return out, applied.Load(), nil
}

func languageOrUnknown(lang string) string {
	if lang == "" {
		return "未知"
	}
	return lang
}

// validateFixResult 解析并校验 LLM 修正结果；校验失败返回 nil。
func validateFixResult(raw json.RawMessage, items []Segment) []Segment {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	var rawList json.RawMessage
	if v, ok := top["segments"]; ok && isJSONArray(v) {
		rawList = v
	} else if v, ok := top["lines"]; ok && isJSONArray(v) {
		rawList = v
	} else {
		return nil
	}
	var list []json.RawMessage
	if err := json.Unmarshal(rawList, &list); err != nil || len(list) != len(items) {
		return nil
	}
	texts := make(map[int]string, len(list))
	for _, r := range list {
		var item fixItem
		_ = json.Unmarshal(r, &item) // 非对象时保持零值 → 校验失败
		var idxNum *jsNum
		if item.I != nil {
			idxNum = item.I
		} else {
			idxNum = item.Index
		}
		if idxNum == nil || !idxNum.isInt() {
			return nil
		}
		idx := int(idxNum.float())
		if idx < 0 || idx >= len(items) {
			return nil
		}
		if _, dup := texts[idx]; dup {
			return nil
		}
		text := ""
		if item.Text != nil {
			text = strings.TrimSpace(*item.Text)
		} else if item.Fixed != nil {
			text = strings.TrimSpace(*item.Fixed)
		}
		if text == "" {
			return nil
		}
		texts[idx] = text
	}
	if len(texts) != len(items) {
		return nil
	}
	cand := make([]Segment, len(items))
	for i, s := range items {
		cand[i] = s
		cand[i].Text = texts[i]
	}
	// 防止模型翻译/扩写：单段长度异常则整批保留原文
	for i, s := range cand {
		limit := max(120, runeLen(items[i].Text)*3+60)
		if runeLen(s.Text) > limit {
			return nil
		}
	}
	return cand
}

// ── 翻译为配置的主语言 ──

func (m *Manager) translateSegments(ctx context.Context, segments []Segment, srcLang, targetLang string, onProgress func(float64)) ([]Segment, error) {
	const batchSize = 50
	langLabel := srcLang
	if langLabel == "" {
		langLabel = "未知"
	}
	target := lang.MustInfo(targetLang)
	results, err := runBatches(ctx, segments, batchSize, m.cfg.ASR.LLMConcurrency, func(bctx context.Context, b batch[Segment]) ([]Segment, error) {
		type line struct {
			I int    `json:"i"`
			T string `json:"t"`
		}
		lines := make([]line, len(b.items))
		for i, s := range b.items {
			lines[i] = line{I: i, T: s.Text}
		}
		payload, _ := json.Marshal(map[string]any{"lines": lines})
		msgs := []llm.Message{
			{Role: "system", Content: fmt.Sprintf("你是专业字幕翻译。把给出的每条字幕（源语言：%s）翻译成自然、准确、口语化的%s（%s）。不要合并、拆分或省略任何一条。只输出 JSON：{\"lines\":[{\"i\":编号,\"text\":\"译文\"}]}。", langLabel, target.EnglishName, target.NativeName)},
			{Role: "user", Content: string(payload)},
		}
		raw, err := m.llm.ChatJSON(bctx, msgs, llm.Options{MaxTokens: 16000, Temperature: 0.2})
		if err != nil {
			return nil, err
		}
		textMap := parseTranslateResult(raw)
		out := make([]Segment, len(b.items))
		for i, s := range b.items {
			text := textMap[i]
			if text == "" {
				text = s.Text
			}
			// orig 保留原文（LLM 修正后、翻译前），供学习页「原文/双语」字幕切换使用
			out[i] = Segment{Start: s.Start, End: s.End, Text: text, Orig: s.Text}
		}
		return out, nil
	}, onProgress)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errAborted
		}
		return nil, err
	}
	out := make([]Segment, 0, len(segments))
	for _, r := range results {
		out = append(out, r...)
	}
	return out, nil
}

func parseTranslateResult(raw json.RawMessage) map[int]string {
	out := make(map[int]string)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return out
	}
	rawLines, ok := top["lines"]
	if !ok || !isJSONArray(rawLines) {
		return out
	}
	var list []json.RawMessage
	if err := json.Unmarshal(rawLines, &list); err != nil {
		return out
	}
	// I 用指针：模型漏写编号时保持 nil 并跳过，避免零值 0 覆盖第 0 条字幕。
	// 译文兼容 text（新）/ zh（旧任务与旧测试）/ t 三种字段名。
	type trItem struct {
		I    *jsNum          `json:"i"`
		Text json.RawMessage `json:"text"`
		Zh   json.RawMessage `json:"zh"`
		T    json.RawMessage `json:"t"`
	}
	for _, r := range list {
		var item trItem
		if err := json.Unmarshal(r, &item); err != nil {
			continue
		}
		if item.I == nil || !item.I.isInt() {
			continue
		}
		val := strings.TrimSpace(jsRawString(item.Text))
		if val == "" {
			val = strings.TrimSpace(jsRawString(item.Zh))
		}
		if val == "" {
			val = strings.TrimSpace(jsRawString(item.T))
		}
		out[int(item.I.float())] = val
	}
	return out
}

// ── 语言判断与时间格式化 ──

func isChineseLang(lang string, segments []Segment) bool {
	l := strings.ToLower(lang)
	if l == "zh" || strings.HasPrefix(l, "zh-") || strings.HasPrefix(l, "zh_") || l == "chinese" || l == "yue" || strings.HasPrefix(l, "yue-") {
		return true
	}
	if l != "" {
		return false
	}
	var text strings.Builder
	for _, s := range segments {
		text.WriteString(s.Text)
	}
	t := text.String()
	runes := []rune(t)
	if len(runes) == 0 {
		return false
	}
	cjk := 0
	for _, r := range runes {
		if r >= 0x4e00 && r <= 0x9fff {
			cjk++
		}
	}
	return float64(cjk)/float64(len(runes)) > 0.25
}

// matchesPrimaryLang 判断 ASR 识别出的语言是否就是当前主语言（相同则跳过翻译）。
// 检测语言为空时：主语言为中文沿用汉字占比启发式；其他主语言视为需要翻译。
func matchesPrimaryLang(primary, detected string, segments []Segment) bool {
	if lang.Normalize(primary) == "zh" {
		return isChineseLang(detected, segments)
	}
	if strings.TrimSpace(detected) == "" {
		return false
	}
	return lang.Matches(primary, detected)
}

// outputLanguageRule 生成「全部用某语言输出」的 prompt 约束。
func outputLanguageRule(primary string) string {
	info := lang.MustInfo(primary)
	if info.Code == "en" {
		return "全部用英语（English）撰写；专业术语可使用英文原名。"
	}
	return fmt.Sprintf("全部用%s（%s）撰写；专业术语可保留英文原名并附%s说明。", info.EnglishName, info.NativeName, info.NativeName)
}

func fmtTime(sec float64) string {
	s := int64(sec)
	if s < 0 || math.IsNaN(sec) {
		s = 0
	}
	h := s / 3600
	m := (s % 3600) / 60
	ss := fmt.Sprintf("%02d", s%60)
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%s", h, m, ss)
	}
	return fmt.Sprintf("%d:%s", m, ss)
}

func transcriptText(segments []Segment) string {
	lines := make([]string, len(segments))
	for i, s := range segments {
		lines[i] = "[" + fmtTime(s.Start) + "] " + s.Text
	}
	text := strings.Join(lines, "\n")
	r := []rune(text)
	if len(r) <= 45000 {
		return text
	}
	return string(r[:25000]) + "\n[...中间部分省略...]\n" + string(r[len(r)-20000:])
}

var (
	reBotCheck    = regexp.MustCompile(`(?i)not a bot|Sign in to confirm|LOGIN_REQUIRED`)
	reJSChallenge = regexp.MustCompile(`(?i)n challenge|JS runtime|EJS|challenge solver|No video formats`)
)

func friendlyError(err error) string {
	m := err.Error()
	if reBotCheck.MatchString(m) {
		return "YouTube 要求登录验证：cookies 可能已过期。请联系管理员在「Cookie 管理」页面（/cookies）更新 cookies，然后点击「重试」。"
	}
	if reJSChallenge.MatchString(m) {
		return "yt-dlp 求解 JS 挑战失败：请安装 bun 或 deno，并安装 yt-dlp-ejs（pip install yt-dlp-ejs），或通过 YTDLP_JS_RUNTIME 指定运行时后重试。"
	}
	return util.TruncRunes(m, 500)
}

// ── 预习文稿 ──

// DocTerm 是术语条目。
type DocTerm struct {
	Term string `json:"term"`
	Desc string `json:"desc"`
}

// DocSection 是预习文稿的一个章节。
type DocSection struct {
	Heading  string    `json:"heading"`
	Time     int       `json:"time"`
	Summary  string    `json:"summary"`
	Points   []string  `json:"points"`
	Terms    []DocTerm `json:"terms"`
	Question string    `json:"question"`
}

// Doc 是预习文稿。
type Doc struct {
	Intro     string       `json:"intro"`
	Sections  []DocSection `json:"sections"`
	Frames    []any        `json:"frames"`
	Thumbnail string       `json:"thumbnail"`
}

func (m *Manager) generateDoc(ctx context.Context, title, author string, duration int, chapters []store.Chapter, segments []Segment, primaryLang string) (*Doc, error) {
	chapterLines := "（无章节信息，请依据字幕内容自行划分）"
	if len(chapters) > 0 {
		lines := make([]string, len(chapters))
		for i, c := range chapters {
			lines[i] = fmtTime(float64(c.Time)) + " " + c.Title
		}
		chapterLines = strings.Join(lines, "\n")
	}
	want := len(chapters)
	if want == 0 {
		want = 6
	}
	want = min(max(want, 4), 8)

	info := lang.MustInfo(primaryLang)
	prompt := fmt.Sprintf(`根据下面的 YouTube 视频信息和带时间戳的字幕稿，写一份%s（%s）「预习文稿」：学习者在看视频前阅读，就能抓住主线、关键概念与看点，并带着问题观看。

视频标题：%s
作者：%s
时长：%s
章节：
%s

字幕稿：
%s

输出 JSON 结构：
{"intro":"2-3 句总览：视频讲什么、为什么值得看","sections":[{"heading":"小标题","time":起始秒数(整数),"summary":"3-5 句：这一部分讲了什么、逻辑如何推进","points":["要点1","要点2","要点3"],"terms":[{"term":"术语/概念","desc":"一句话解释"}],"question":"观看这一部分时可以思考的问题"}]}

要求：
1. 共 %d 个 section，严格按视频时间顺序；time 必须是秒数（整数），尽量对齐上面给出的章节起点或字幕时间。
2. 每个 section 的 points 给 2-4 条；terms 给 1-4 个该部分最值得先认识的概念（没有可不给）；question 给 1 个思考题。
3. %s
4. 只总结字幕稿里出现的内容，不要编造视频之外的事实。`,
		info.EnglishName, info.NativeName, title, author, fmtTime(float64(duration)), chapterLines, transcriptText(segments), want, outputLanguageRule(primaryLang))

	msgs := []llm.Message{
		{Role: "system", Content: "你是资深视频学习教练，擅长把长视频浓缩成高质量的课前预习材料。只输出 JSON 对象，不要 markdown 代码块。"},
		{Role: "user", Content: prompt},
	}
	raw, err := m.llm.ChatJSON(ctx, msgs, llm.Options{MaxTokens: 12000, Temperature: 0.4})
	if err != nil {
		return nil, err
	}
	durationCap := max(10, duration)
	doc, err := parseDocResultLang(raw, durationCap, info.Heading)
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func parseDocResult(raw json.RawMessage, durationCap int) (*Doc, error) {
	return parseDocResultLang(raw, durationCap, lang.Heading(lang.Default))
}

func parseDocResultLang(raw json.RawMessage, durationCap int, defaultHeading string) (*Doc, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, errors.New("预习文稿生成失败：模型未返回有效章节")
	}
	intro := strings.TrimSpace(jsRawString(top["intro"]))
	sections := make([]DocSection, 0)
	var rawSections []json.RawMessage
	if secRaw, ok := top["sections"]; ok && isJSONArray(secRaw) {
		_ = json.Unmarshal(secRaw, &rawSections)
	}
	for _, rs := range rawSections {
		var s struct {
			Heading  json.RawMessage   `json:"heading"`
			Time     jsNum             `json:"time"`
			Summary  json.RawMessage   `json:"summary"`
			Points   []json.RawMessage `json:"points"`
			Terms    []json.RawMessage `json:"terms"`
			Question json.RawMessage   `json:"question"`
		}
		if err := json.Unmarshal(rs, &s); err != nil {
			continue
		}
		heading := strings.TrimSpace(jsRawString(s.Heading))
		if heading == "" {
			heading = defaultHeading
		}
		t := math.Round(s.Time.orZero())
		if t < 0 {
			t = 0
		}
		if t > float64(durationCap) {
			t = float64(durationCap)
		}
		summary := strings.TrimSpace(jsRawString(s.Summary))
		points := make([]string, 0, len(s.Points))
		for _, p := range s.Points {
			if v := strings.TrimSpace(jsRawString(p)); v != "" {
				points = append(points, v)
			}
		}
		if len(points) > 8 {
			points = points[:8]
		}
		terms := make([]DocTerm, 0, len(s.Terms))
		for _, rt := range s.Terms {
			var term struct {
				Term json.RawMessage `json:"term"`
				Desc json.RawMessage `json:"desc"`
			}
			if err := json.Unmarshal(rt, &term); err != nil {
				continue
			}
			name := strings.TrimSpace(jsRawString(term.Term))
			if name == "" {
				continue
			}
			terms = append(terms, DocTerm{Term: name, Desc: strings.TrimSpace(jsRawString(term.Desc))})
		}
		if len(terms) > 8 {
			terms = terms[:8]
		}
		question := strings.TrimSpace(jsRawString(s.Question))
		if summary == "" && len(points) == 0 {
			continue
		}
		sections = append(sections, DocSection{
			Heading: heading, Time: int(t), Summary: summary,
			Points: points, Terms: terms, Question: question,
		})
	}
	if len(sections) == 0 {
		return nil, errors.New("预习文稿生成失败：模型未返回有效章节")
	}
	sort.SliceStable(sections, func(i, j int) bool { return sections[i].Time < sections[j].Time })
	return &Doc{Intro: intro, Sections: sections}, nil
}

// ── 测验题 ──

// QuizQuestion 是单道单选题。
type QuizQuestion struct {
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Answer      int      `json:"answer"`
	Explanation string   `json:"explanation"`
}

// Quiz 是测验。
type Quiz struct {
	Questions []QuizQuestion `json:"questions"`
}

func (m *Manager) generateQuiz(ctx context.Context, segments []Segment, primaryLang string) (*Quiz, error) {
	info := lang.MustInfo(primaryLang)
	prompt := fmt.Sprintf(`根据下面的视频字幕稿，出 6 道%s（%s）单选题（若字幕内容确实很少，可少出几道），考查对核心概念、原理和逻辑的理解，不要考细枝末节，不要照抄原句。

输出 JSON 结构：
{"questions":[{"question":"题干","options":["选项A","选项B","选项C","选项D"],"answer":正确选项下标(0-3 的整数),"explanation":"为什么选这个、其他选项错在哪"}]}

要求：
1. 题干、选项、解析全部用%s（%s）撰写。
2. 只考字幕稿中出现的内容，不要编造视频之外的事实。

字幕稿：
%s`, info.EnglishName, info.NativeName, info.EnglishName, info.NativeName, transcriptText(segments))
	msgs := []llm.Message{
		{Role: "system", Content: "你是严谨的测验出题人。只输出 JSON 对象，不要 markdown 代码块。"},
		{Role: "user", Content: prompt},
	}
	raw, err := m.llm.ChatJSON(ctx, msgs, llm.Options{MaxTokens: 10000, Temperature: 0.4})
	if err != nil {
		return nil, err
	}
	return parseQuizResult(raw)
}

func parseQuizResult(raw json.RawMessage) (*Quiz, error) {
	var top map[string]json.RawMessage
	rawQuestions := make([]json.RawMessage, 0)
	if err := json.Unmarshal(raw, &top); err == nil {
		if qRaw, ok := top["questions"]; ok && isJSONArray(qRaw) {
			_ = json.Unmarshal(qRaw, &rawQuestions)
		}
	}
	questions := make([]QuizQuestion, 0)
	for _, rq := range rawQuestions {
		var q struct {
			Question    json.RawMessage   `json:"question"`
			Options     []json.RawMessage `json:"options"`
			Answer      jsNum             `json:"answer"`
			Explanation json.RawMessage   `json:"explanation"`
		}
		if err := json.Unmarshal(rq, &q); err != nil {
			continue
		}
		options := make([]string, 0, len(q.Options))
		for _, o := range q.Options {
			if v := strings.TrimSpace(jsRawString(o)); v != "" {
				options = append(options, v)
			}
		}
		if len(options) > 6 {
			options = options[:6]
		}
		answer := 0
		if q.Answer.isInt() {
			a := int(q.Answer.float())
			if a >= 0 && a < len(options) {
				answer = a
			}
		}
		question := strings.TrimSpace(jsRawString(q.Question))
		if question == "" || len(options) < 2 {
			continue
		}
		questions = append(questions, QuizQuestion{
			Question:    question,
			Options:     options,
			Answer:      answer,
			Explanation: strings.TrimSpace(jsRawString(q.Explanation)),
		})
	}
	if len(questions) > 8 {
		questions = questions[:8]
	}
	if len(questions) == 0 {
		return nil, errors.New("测验题生成失败：题目数量不足")
	}
	return &Quiz{Questions: questions}, nil
}
