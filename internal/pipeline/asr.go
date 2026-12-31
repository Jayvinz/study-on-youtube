package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"ytstudy/internal/config"
	"ytstudy/internal/util"
)

// ASRResult 是语音识别结果。
type ASRResult struct {
	Language string
	Duration float64
	Segments []Segment
}

func parseAsrOutput(out, fallbackLang string) (*ASRResult, error) {
	start := strings.Index(out, "{")
	end := strings.LastIndex(out, "}")
	raw := out
	if start >= 0 && end > start {
		raw = out[start : end+1]
	}
	var parsed struct {
		Language json.RawMessage `json:"language"`
		Duration jsNum           `json:"duration"`
		Segments []struct {
			Start jsNum           `json:"start"`
			End   jsNum           `json:"end"`
			Text  json.RawMessage `json:"text"`
		} `json:"segments"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, errors.New("语音识别输出无法解析")
	}
	segments := make([]Segment, 0, len(parsed.Segments))
	for _, s := range parsed.Segments {
		st := parseMaybeNumber(s.Start.orZero())
		en := parseMaybeNumber(s.End.orZero())
		if st < 0 {
			st = 0
		}
		if en < 0 {
			en = 0
		}
		text := strings.TrimSpace(jsRawString(s.Text))
		if text == "" {
			continue
		}
		segments = append(segments, Segment{Start: st, End: en, Text: text})
	}
	if len(segments) == 0 {
		return nil, errors.New("语音识别未得到任何字幕内容")
	}
	for i := range segments {
		if !(segments[i].End > segments[i].Start) {
			if i+1 < len(segments) {
				segments[i].End = segments[i+1].Start
			} else {
				segments[i].End = segments[i].Start + 3
			}
		}
	}
	lang := strings.TrimSpace(jsRawString(parsed.Language))
	if lang == "" {
		lang = strings.TrimSpace(fallbackLang)
	}
	return &ASRResult{Language: lang, Duration: parsed.Duration.orZero(), Segments: segments}, nil
}

func parseMaybeNumber(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// asrLocalArgs 构造 tinyasr-cli 参数（音频路径 + 模型目录/语言包/语言/线程）。
func asrLocalArgs(a config.ASRConfig, audioPath string) []string {
	lang := strings.TrimSpace(a.Lang)
	if lang == "" {
		lang = "auto"
	}
	args := []string{audioPath, "--model-dir", a.ModelDir, "--models", a.Model, "--language", lang}
	if a.Threads > 0 {
		args = append(args, "--threads", strconv.Itoa(a.Threads))
	}
	return args
}

// runAsrLocal 用本地 TinyASR（tools/tinyasr-cli）识别音频；模型缺失时自动下载到 ASR_MODEL_DIR。
func (m *Manager) runAsrLocal(ctx context.Context, audioPath string) (*ASRResult, error) {
	a := m.cfg.ASR
	if _, err := exec.LookPath(a.Bin); err != nil {
		return nil, fmt.Errorf("找不到本地 ASR 程序 %s（ASR_BIN）：请先构建 tools/tinyasr-cli 并放到 bin/ 或设置 ASR_BIN", a.Bin)
	}
	if err := m.ensureAsrModels(ctx); err != nil {
		return nil, err
	}
	// 不设固定超时：长视频 CPU 识别耗时不可预估，由取消机制负责终止
	out, err := runCmd(ctx, a.Bin, asrLocalArgs(a, audioPath), cmdOpts{Timeout: 0})
	if err != nil {
		return nil, err
	}
	fallback := strings.TrimSpace(a.Lang)
	if strings.EqualFold(fallback, "auto") {
		fallback = ""
	}
	return parseAsrOutput(out, fallback)
}

// ── SiliconFlow 云端分片 ASR ──

func cleanAsrText(value string) string {
	var b strings.Builder
	pendingSpace := false
	for _, r := range value {
		if isEmojiRune(r) {
			continue
		}
		if unicode.IsSpace(r) {
			pendingSpace = true
			continue
		}
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

// isEmojiRune 近似 JS 的 \p{Extended_Pictographic} 及变体选择符/连接符/键帽。
func isEmojiRune(r rune) bool {
	switch {
	case r == 0xFE0F, r == 0x200D, r == 0x20E3:
		return true
	case r >= 0x1F000 && r <= 0x1FAFF:
		return true
	case r >= 0x2600 && r <= 0x27BF:
		return true
	case r >= 0x2B00 && r <= 0x2BFF:
		return true
	case r >= 0x2300 && r <= 0x23FF:
		return true
	case r >= 0x2190 && r <= 0x21AA:
		return true
	case r >= 0x2122 && r <= 0x2139:
		return true
	case r == 0x203C, r == 0x2049, r == 0x00A9, r == 0x00AE, r == 0x24C2,
		r == 0x25AA, r == 0x25AB, r == 0x25B6, r == 0x25C0,
		r >= 0x25FB && r <= 0x25FE,
		r == 0x2934, r == 0x2935, r == 0x3030, r == 0x303D, r == 0x3297, r == 0x3299:
		return true
	}
	return false
}

func normalizeAsrLanguage(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" || v == "unknown" || v == "auto" || v == "none" {
		return ""
	}
	switch v {
	case "chinese", "mandarin":
		return "zh"
	case "cantonese":
		return "yue"
	case "english":
		return "en"
	case "japanese":
		return "ja"
	case "korean":
		return "ko"
	case "french":
		return "fr"
	case "german":
		return "de"
	case "spanish":
		return "es"
	case "russian":
		return "ru"
	case "italian":
		return "it"
	case "portuguese":
		return "pt"
	case "arabic":
		return "ar"
	}
	return v
}

func isSentenceTerminator(r rune) bool {
	switch r {
	case '.', '!', '?', '。', '！', '？', '；', ';', '…':
		return true
	}
	return false
}

func isBreakRune(r rune) bool {
	return r == '，' || r == ',' || r == ' ' || r == '、'
}

// splitSentencesRaw 等价于按 (?<=[.!?。！？；;…])\s* 切分。
func splitSentencesRaw(text string) []string {
	runes := []rune(text)
	var out []string
	var cur []rune
	i := 0
	for i < len(runes) {
		r := runes[i]
		cur = append(cur, r)
		i++
		if isSentenceTerminator(r) {
			if s := strings.TrimSpace(string(cur)); s != "" {
				out = append(out, s)
			}
			cur = cur[:0]
			for i < len(runes) && unicode.IsSpace(runes[i]) {
				i++
			}
		}
	}
	if s := strings.TrimSpace(string(cur)); s != "" {
		out = append(out, s)
	}
	return out
}

// splitLongSentence 超长句在逗号/空格处再切（≤90 字符）。
func splitLongSentence(sentence string, maxLen int) []string {
	out := make([]string, 0)
	rest := []rune(sentence)
	for len(rest) > maxLen {
		win := rest[:maxLen]
		cut := -1
		for i := len(win) - 1; i >= 0; i-- {
			if isBreakRune(win[i]) {
				cut = i
				break
			}
		}
		if cut < 30 {
			cut = maxLen
		}
		out = append(out, strings.TrimSpace(string(rest[:cut])))
		rest = []rune(strings.TrimSpace(string(rest[cut:])))
	}
	if len(rest) > 0 {
		if s := strings.TrimSpace(string(rest)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func splitAsrSentences(text string) []string {
	out := make([]string, 0)
	for _, sentence := range splitSentencesRaw(text) {
		if runeLen(sentence) <= 90 {
			out = append(out, sentence)
			continue
		}
		out = append(out, splitLongSentence(sentence, 90)...)
	}
	return out
}

type sfChunkResp struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	Duration jsNum  `json:"duration"`
	Segments []struct {
		Start       jsNum  `json:"start"`
		End         jsNum  `json:"end"`
		Text        string `json:"text"`
		RefinedText string `json:"refined_text"`
		RawText     string `json:"raw_text"`
	} `json:"segments"`
}

type sfChunkError struct {
	msg        string
	retryable  bool
	retryAfter time.Duration
}

func (e *sfChunkError) Error() string { return e.msg }

func buildSiliconflowMultipart(chunkPath string, audio []byte, fields [][2]string) (string, []byte) {
	boundary := "----ytstudy" + strconv.FormatInt(time.Now().UnixNano(), 16) + util.RandomHex(8)
	var buf bytes.Buffer
	for _, f := range fields {
		buf.WriteString("--" + boundary + "\r\n")
		buf.WriteString(`Content-Disposition: form-data; name="` + f[0] + "\"\r\n\r\n")
		buf.WriteString(f[1] + "\r\n")
	}
	buf.WriteString("--" + boundary + "\r\n")
	buf.WriteString(`Content-Disposition: form-data; name="file"; filename="` + filepath.Base(chunkPath) + "\"\r\n")
	buf.WriteString("Content-Type: audio/mpeg\r\n\r\n")
	buf.Write(audio)
	buf.WriteString("\r\n--" + boundary + "--\r\n")
	return boundary, buf.Bytes()
}

func (m *Manager) siliconflowHTTPClient() *http.Client {
	// 直连（不走代理），与旧版 Node fetch 行为一致
	return &http.Client{Transport: &http.Transport{Proxy: nil}}
}

func (m *Manager) transcribeSiliconflowChunk(jobCtx context.Context, chunk chunkInfo, index int, boundary string, body []byte, client *http.Client) (*sfChunkResp, error) {
	sf := m.cfg.ASR.SiliconFlow
	endpoint := sf.BaseURL + "/audio/transcriptions"
	doRequest := func() (*sfChunkResp, error) {
		reqCtx, cancel := context.WithTimeout(jobCtx, sf.Timeout)
		defer cancel()
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+sf.APIKey)
		req.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		text, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg := util.TruncRunes(string(text), 300)
			var j struct {
				Message string          `json:"message"`
				Error   json.RawMessage `json:"error"`
			}
			if json.Unmarshal(text, &j) == nil {
				if j.Message != "" {
					msg = j.Message
				} else if len(j.Error) > 0 {
					var em struct {
						Message string `json:"message"`
					}
					if json.Unmarshal(j.Error, &em) == nil && em.Message != "" {
						msg = em.Message
					} else if s := jsRawString(j.Error); s != "" {
						msg = s
					}
				}
			}
			e := &sfChunkError{
				msg:       fmt.Sprintf("SiliconFlow ASR HTTP %d: %s", resp.StatusCode, util.TruncRunes(msg, 300)),
				retryable: resp.StatusCode == 429 || resp.StatusCode >= 500,
			}
			if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); reRetryAfterDigit.MatchString(ra) {
				if sec, err := strconv.Atoi(ra); err == nil {
					e.retryAfter = time.Duration(sec) * time.Second
				}
			}
			return nil, e
		}
		var out sfChunkResp
		if err := json.Unmarshal(text, &out); err != nil {
			return nil, &sfChunkError{msg: "SiliconFlow ASR 返回无法解析", retryable: true}
		}
		return &out, nil
	}

	var lastErr error
	for attempt := 1; attempt <= sf.MaxAttempts; attempt++ {
		if jobCtx.Err() != nil {
			return nil, errAborted
		}
		res, err := doRequest()
		if err == nil {
			return res, nil
		}
		lastErr = err
		if jobCtx.Err() != nil {
			return nil, errAborted
		}
		retryable := true
		var ce *sfChunkError
		wait := time.Duration(700<<(attempt-1)) * time.Millisecond // 700 * 2^(attempt-1)
		if wait > 8*time.Second {
			wait = 8 * time.Second
		}
		if errors.As(err, &ce) {
			retryable = ce.retryable
			if ce.retryAfter > 0 {
				wait = min(ce.retryAfter, 30*time.Second)
			}
		}
		if !retryable || attempt >= sf.MaxAttempts {
			return nil, err
		}
		log.Printf("[siliconflow] 第 %d 片第 %d 次请求失败（%s），%dms 后重试", index+1, attempt, util.TruncRunes(err.Error(), 120), wait.Milliseconds())
		if serr := sleepCtx(jobCtx, wait); serr != nil {
			return nil, errAborted
		}
	}
	return nil, lastErr
}

var (
	reFFmpegDuration  = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
	reRetryAfterDigit = regexp.MustCompile(`^\d+$`)
)

// probeAudioDuration 读取音频时长（秒）：解析 ffmpeg -i 输出里的 Duration。
func (m *Manager) probeAudioDuration(ctx context.Context, audioPath string) float64 {
	out, err := runCmd(ctx, m.cfg.FFmpeg, []string{"-hide_banner", "-i", audioPath, "-f", "null", "-"}, cmdOpts{Timeout: 60 * time.Second, IncludeStderr: true})
	if err != nil {
		return 0
	}
	if mm := reFFmpegDuration.FindStringSubmatch(out); len(mm) == 4 {
		h, _ := strconv.ParseFloat(mm[1], 64)
		mnt, _ := strconv.ParseFloat(mm[2], 64)
		s, _ := strconv.ParseFloat(mm[3], 64)
		return h*3600 + mnt*60 + s
	}
	return 0
}

var (
	reSilenceStart = regexp.MustCompile(`silence_start:\s*(-?[\d.]+)`)
	reSilenceEnd   = regexp.MustCompile(`silence_end:\s*([\d.]+)`)
)

type silenceRange struct {
	start float64
	end   float64
	valid bool
}

// pickChunkCuts 在每片目标分界点附近找最安静的时刻作为切点，避免把单词从中间切开。
func (m *Manager) pickChunkCuts(ctx context.Context, audioPath string, totalDuration, chunkSec float64) ([]float64, error) {
	fixed := make([]float64, 0)
	for t := chunkSec; t <= totalDuration-10; t += chunkSec {
		fixed = append(fixed, round3(t))
	}
	if len(fixed) == 0 {
		return fixed, nil
	}
	silences := make([]silenceRange, 0)
	out, err := runCmd(ctx, m.cfg.FFmpeg, []string{
		"-hide_banner", "-nostats", "-i", audioPath,
		"-af", "silencedetect=noise=-35dB:d=0.25", "-f", "null", "-",
	}, cmdOpts{Timeout: 300 * time.Second, IncludeStderr: true})
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errAborted) {
			return nil, errAborted
		}
		log.Printf("[siliconflow] 静音检测失败，改用固定分片：%s", util.TruncRunes(err.Error(), 160))
		return fixed, nil
	}
	for _, raw := range reNewline.Split(out, -1) {
		line := strings.TrimSpace(raw)
		if mm := reSilenceStart.FindStringSubmatch(line); len(mm) == 2 {
			v, _ := strconv.ParseFloat(mm[1], 64)
			silences = append(silences, silenceRange{start: math.Max(0, v)})
			continue
		}
		if mm := reSilenceEnd.FindStringSubmatch(line); len(mm) == 2 {
			if len(silences) > 0 && !silences[len(silences)-1].valid {
				v, _ := strconv.ParseFloat(mm[1], 64)
				silences[len(silences)-1].end = v
				silences[len(silences)-1].valid = true
			}
		}
	}
	radius := math.Min(20, chunkSec/3)
	cuts := make([]float64, 0)
	for _, target := range fixed {
		best := math.NaN()
		for _, s := range silences {
			if !s.valid {
				continue
			}
			mid := (s.start + s.end) / 2
			d := math.Abs(mid - target)
			if d <= radius && (math.IsNaN(best) || d < math.Abs(best-target)) {
				best = mid
			}
		}
		chosen := target
		if !math.IsNaN(best) {
			chosen = best
		}
		cut := round3(chosen)
		prev := 0.0
		if len(cuts) > 0 {
			prev = cuts[len(cuts)-1]
		}
		if cut-prev >= 15 && totalDuration-cut >= 5 {
			cuts = append(cuts, cut)
		}
	}
	return cuts, nil
}

type chunkInfo struct {
	path   string
	offset float64
}

var reASRChunk = regexp.MustCompile(`^asr-chunk-\d+\.mp3$`)

func (m *Manager) runAsrSiliconflow(ctx context.Context, audioPath string, onProgress func(float64)) (*ASRResult, error) {
	sf := m.cfg.ASR.SiliconFlow
	if sf.APIKey == "" {
		return nil, errors.New("云端 ASR 需要设置 SILICONFLOW_API_KEY（SiliconFlow）")
	}
	dir := filepath.Dir(audioPath)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if reASRChunk.MatchString(e.Name()) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	totalDuration := m.probeAudioDuration(ctx, audioPath)
	var cuts []float64
	if totalDuration > 0 {
		var err error
		cuts, err = m.pickChunkCuts(ctx, audioPath, totalDuration, sf.ChunkSec)
		if err != nil {
			return nil, errAborted
		}
	}
	pattern := filepath.Join(dir, "asr-chunk-%03d.mp3")
	// 分片为 16k mono 32kbps mp3（每分钟约 240KB，远低于接口大小限制）
	var segArgs []string
	if len(cuts) > 0 {
		parts := make([]string, len(cuts))
		for i, c := range cuts {
			parts[i] = strconv.FormatFloat(c, 'f', -1, 64)
		}
		segArgs = []string{"-f", "segment", "-segment_times", strings.Join(parts, ","), "-reset_timestamps", "1"}
	} else {
		segArgs = []string{"-f", "segment", "-segment_time", strconv.FormatFloat(sf.ChunkSec, 'f', -1, 64), "-reset_timestamps", "1"}
	}
	ffArgs := []string{"-y", "-loglevel", "error", "-i", audioPath}
	ffArgs = append(ffArgs, segArgs...)
	ffArgs = append(ffArgs, "-ac", "1", "-ar", "16000", "-b:a", "32k", pattern)
	if _, err := runCmd(ctx, m.cfg.FFmpeg, ffArgs, cmdOpts{Timeout: 600 * time.Second}); err != nil {
		if isAborted(ctx, err) {
			return nil, errAborted
		}
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0)
	for _, e := range entries {
		if reASRChunk.MatchString(e.Name()) {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, errors.New("音频切分失败")
	}
	offsets := make([]float64, 0, len(cuts)+1)
	if len(cuts) > 0 {
		offsets = append(offsets, 0)
		offsets = append(offsets, cuts...)
	}
	chunks := make([]chunkInfo, len(files))
	for i, f := range files {
		offset := float64(i) * sf.ChunkSec
		if i < len(offsets) {
			offset = offsets[i]
		}
		chunks[i] = chunkInfo{path: filepath.Join(dir, f), offset: offset}
	}

	// 不传 response_format：Qwen3-ASR 不支持 verbose_json（会 400），默认响应已含 text/segments
	fields := [][2]string{{"model", sf.Model}}
	if m.cfg.ASR.Lang != "" && strings.ToLower(m.cfg.ASR.Lang) != "auto" {
		fields = append(fields, [2]string{"language", m.cfg.ASR.Lang})
	}
	client := m.siliconflowHTTPClient()

	results := make([]*sfChunkResp, len(chunks))
	jobCtx, cancelJob := context.WithCancel(ctx)
	defer cancelJob()
	var next, done int64
	var firstErr error
	var errOnce sync.Once
	var wg sync.WaitGroup
	workers := min(sf.Concurrency, len(chunks))
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if jobCtx.Err() != nil {
					return
				}
				idx := int(atomic.AddInt64(&next, 1)) - 1
				if idx >= len(chunks) {
					return
				}
				audio, rerr := os.ReadFile(chunks[idx].path)
				if rerr != nil {
					errOnce.Do(func() { firstErr = rerr })
					cancelJob()
					return
				}
				boundary, body := buildSiliconflowMultipart(chunks[idx].path, audio, fields)
				res, terr := m.transcribeSiliconflowChunk(jobCtx, chunks[idx], idx, boundary, body, client)
				if terr != nil {
					errOnce.Do(func() { firstErr = terr })
					cancelJob()
					return
				}
				results[idx] = res
				d := atomic.AddInt64(&done, 1)
				if onProgress != nil {
					onProgress(float64(d) / float64(len(chunks)))
				}
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return nil, errAborted
	}
	if firstErr != nil {
		return nil, firstErr
	}

	segments := make([]Segment, 0)
	detectedLang := ""
	addRangeSegments := func(text string, start, end float64) {
		parts := splitAsrSentences(text)
		if len(parts) == 0 {
			return
		}
		span := math.Max(0.05, end-start)
		total := 0
		for _, p := range parts {
			total += runeLen(p)
		}
		if total == 0 {
			total = 1
		}
		consumed := 0
		cursor := round2(start)
		for i, p := range parts {
			consumed += runeLen(p)
			isLast := i == len(parts)-1
			var rawEnd float64
			if isLast {
				rawEnd = start + span
			} else {
				rawEnd = start + float64(consumed)/float64(total)*span
			}
			segEnd := round2(math.Max(cursor+0.05, rawEnd))
			segments = append(segments, Segment{Start: cursor, End: segEnd, Text: p})
			cursor = segEnd
		}
	}
	for i, chunk := range chunks {
		data := results[i]
		if data == nil {
			continue
		}
		offset := chunk.offset
		if detectedLang == "" {
			detectedLang = normalizeAsrLanguage(data.Language)
		}
		chunkEnd := chunkEndAt(i, chunks, data.Duration.orZero(), sf.ChunkSec, totalDuration)
		added := 0
		for _, s := range data.Segments {
			rawText := s.Text
			if rawText == "" {
				rawText = s.RefinedText
			}
			if rawText == "" {
				rawText = s.RawText
			}
			text := cleanAsrText(rawText)
			if text == "" {
				continue
			}
			start := offset + math.Max(0, s.Start.orZero())
			end := offset + math.Max(0, s.End.orZero())
			if !(end > start) {
				end = math.Min(chunkEnd, start+1)
			}
			addRangeSegments(text, start, end)
			added++
		}
		if added == 0 {
			// 仅有整段 text（没有 segments）：在分片范围内按句切分、按字符占比估算时间戳
			if text := cleanAsrText(data.Text); text != "" {
				addRangeSegments(text, offset, chunkEnd)
			}
		}
	}
	if len(segments) == 0 {
		return nil, errors.New("SiliconFlow 语音识别未得到任何字幕内容")
	}
	sort.SliceStable(segments, func(i, j int) bool { return segments[i].Start < segments[j].Start })
	lang := detectedLang
	if m.cfg.ASR.Lang != "" && strings.ToLower(m.cfg.ASR.Lang) != "auto" {
		lang = m.cfg.ASR.Lang
	}
	duration := totalDuration
	if duration == 0 {
		maxEnd := 0.0
		for _, s := range segments {
			if s.End > maxEnd {
				maxEnd = s.End
			}
		}
		duration = maxEnd
	}
	return &ASRResult{Language: lang, Duration: duration, Segments: segments}, nil
}

func (m *Manager) runAsrModelscope(ctx context.Context, audioPath string) (*ASRResult, error) {
	a := m.cfg.ASR
	ms := a.ModelScope
	if ms.Token == "" {
		return nil, errors.New("ASR_PROVIDER=modelscope-studio 需要设置 MODELSCOPE_API_TOKEN")
	}
	args := []string{ms.Script, audioPath, "--base-url", ms.BaseURL}
	if a.Lang != "" && strings.ToLower(a.Lang) != "auto" {
		args = append(args, "--language", a.Lang)
	}
	if ms.ASRAPI != "" {
		args = append(args, "--asr-api", ms.ASRAPI)
	}
	if ms.SRTAPI != "" {
		args = append(args, "--srt-api", ms.SRTAPI)
	}
	// token 仅通过进程环境传递，不出现在命令行参数/日志里
	out, err := runCmd(ctx, a.Python, args, cmdOpts{Timeout: 0, Env: []string{"MODELSCOPE_API_TOKEN=" + ms.Token}})
	if err != nil {
		return nil, err
	}
	return parseAsrOutput(out, a.Lang)
}

// chunkEndAt 计算分片 i 的结束时间：响应缺少 duration 时（如 Qwen3-ASR）按分片时长估算，
// 并受下一分片起点与音频总时长约束，避免估算时间戳超出音频长度。
func chunkEndAt(i int, chunks []chunkInfo, dur, chunkSec, totalDuration float64) float64 {
	if dur == 0 {
		dur = chunkSec
	}
	end := chunks[i].offset + math.Max(1, math.Min(dur, chunkSec))
	if i+1 < len(chunks) {
		end = math.Min(end, chunks[i+1].offset)
	} else if totalDuration > 0 {
		end = math.Min(end, totalDuration)
	}
	return end
}

// SettingASRProvider 是 SQLite settings 中保存的 ASR 优先方案（local / siliconflow）。
const SettingASRProvider = "asr_provider"

// asrConfig 返回当前生效的 ASR 配置：SQLite 设置优先于环境变量默认值。
func (m *Manager) asrConfig() config.ASRConfig {
	a := m.cfg.ASR
	if m.store != nil {
		if v, ok, err := m.store.GetSetting(SettingASRProvider); err == nil && ok {
			switch p := strings.ToLower(strings.TrimSpace(v)); p {
			case "local", "siliconflow":
				a.Provider = p
			}
		}
	}
	return a
}

// runAsr 按 provider 调度识别：local 失败且开启云端兜底时回退 SiliconFlow；
// siliconflow 失败且开启本地兜底时回退本地 TinyASR。
func (m *Manager) runAsr(ctx context.Context, audioPath string, onProgress func(float64)) (*ASRResult, error) {
	a := m.asrConfig()
	switch a.Provider {
	case "local":
		res, err := m.runAsrLocal(ctx, audioPath)
		if err == nil {
			return res, nil
		}
		if isAborted(ctx, err) {
			return nil, errAborted
		}
		if !a.CloudFallback {
			return nil, err
		}
		localMsg := util.TruncRunes(err.Error(), 300)
		log.Printf("[asr] 本地识别失败，自动回退云端 SiliconFlow 兜底：%s", localMsg)
		if onProgress != nil {
			onProgress(0)
		}
		started := time.Now()
		cloud, cerr := m.runAsrSiliconflow(ctx, audioPath, onProgress)
		if cerr != nil {
			if isAborted(ctx, cerr) {
				return nil, errAborted
			}
			return nil, fmt.Errorf("本地 ASR 失败（%s）；云端 ASR 兜底也失败（%s）", localMsg, util.TruncRunes(cerr.Error(), 200))
		}
		log.Printf("[asr] 云端兜底识别成功（%d 段，耗时 %.1fs）", len(cloud.Segments), time.Since(started).Seconds())
		return cloud, nil
	case "siliconflow":
		res, err := m.runAsrSiliconflow(ctx, audioPath, onProgress)
		if err == nil {
			return res, nil
		}
		if isAborted(ctx, err) {
			return nil, errAborted
		}
		if !a.LocalFallback {
			return nil, err
		}
		cloudMsg := util.TruncRunes(err.Error(), 300)
		log.Printf("[asr] 云端分片识别失败，自动回退本地 TinyASR 兜底：%s", cloudMsg)
		if onProgress != nil {
			onProgress(0)
		}
		started := time.Now()
		local, lerr := m.runAsrLocal(ctx, audioPath)
		if lerr != nil {
			if isAborted(ctx, lerr) {
				return nil, errAborted
			}
			return nil, fmt.Errorf("云端 ASR 失败（%s）；本地 ASR 兜底也失败（%s）", cloudMsg, util.TruncRunes(lerr.Error(), 200))
		}
		log.Printf("[asr] 本地兜底识别成功（%d 段，耗时 %.1fs）", len(local.Segments), time.Since(started).Seconds())
		return local, nil
	case "modelscope-studio":
		return m.runAsrModelscope(ctx, audioPath)
	default:
		return nil, fmt.Errorf("不支持的 ASR_PROVIDER: %s（可选 siliconflow / local / modelscope-studio）", a.Provider)
	}
}
