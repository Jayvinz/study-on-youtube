// Package pipeline 实现任务队列与「元数据 → 音轨 → ASR → LLM 修正 → 翻译 → 预习文稿 → 测验」全流程。
package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ytstudy/internal/config"
	"ytstudy/internal/lang"
	"ytstudy/internal/llm"
	"ytstudy/internal/store"
	"ytstudy/internal/util"
)

// QueueStatus 是队列状态（运行中的任务 ID 与排队数量）。
type QueueStatus struct {
	Running *string `json:"running"`
	Queued  int     `json:"queued"`
}

type activeTask struct {
	id     string
	cancel context.CancelFunc
}

// Manager 管理单并发任务队列。
type Manager struct {
	cfg   *config.Config
	store *store.Store
	llm   *llm.Client

	mu      sync.Mutex
	cond    *sync.Cond
	queue   []string
	current *activeTask
}

// NewManager 创建队列管理器并启动后台 worker。
func NewManager(cfg *config.Config, st *store.Store, llmClient *llm.Client) *Manager {
	m := &Manager{cfg: cfg, store: st, llm: llmClient}
	m.cond = sync.NewCond(&m.mu)
	go m.worker()
	return m
}

// primaryLanguage 返回当前生效的主语言：SQLite settings 优先，其次环境变量默认值，最后回退中文。
func (m *Manager) primaryLanguage() string {
	if m.store != nil {
		if v, ok, err := m.store.GetSetting(lang.SettingPrimary); err == nil && ok {
			if n := lang.Normalize(v); lang.Valid(n) {
				return n
			}
		}
	}
	if m.cfg != nil {
		if n := lang.Normalize(m.cfg.PrimaryLanguage); lang.Valid(n) {
			return n
		}
	}
	return lang.Default
}

func (m *Manager) worker() {
	for {
		m.mu.Lock()
		for len(m.queue) == 0 {
			m.cond.Wait()
		}
		id := m.queue[0]
		m.queue = m.queue[1:]
		ctx, cancel := context.WithCancel(context.Background())
		m.current = &activeTask{id: id, cancel: cancel}
		m.mu.Unlock()

		func() {
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[pipeline] unexpected error %v", r)
				}
				cancel()
				m.mu.Lock()
				m.current = nil
				m.mu.Unlock()
			}()
			m.runTask(ctx, id)
		}()
	}
}

// Enqueue 将任务加入队列（排队中或运行中则忽略）。
func (m *Manager) Enqueue(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil && m.current.id == id {
		return
	}
	for _, q := range m.queue {
		if q == id {
			return
		}
	}
	m.queue = append(m.queue, id)
	m.cond.Signal()
}

// CancelTask 停止任务：排队中直接移出队列；运行中触发取消（终止子进程与 LLM 请求）。
func (m *Manager) CancelTask(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, q := range m.queue {
		if q == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return true
		}
	}
	if m.current != nil && m.current.id == id {
		m.current.cancel()
		return true
	}
	return false
}

// QueueStatus 返回当前队列状态。
func (m *Manager) QueueStatus() QueueStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := QueueStatus{Queued: len(m.queue)}
	if m.current != nil {
		id := m.current.id
		st.Running = &id
	}
	return st
}

// ── 子进程与 yt-dlp ──

func (m *Manager) ytdlp(ctx context.Context, extraArgs []string, url string) (string, error) {
	base := []string{"--no-warnings", "--no-playlist"}
	// 仅在 cookies 文件真实存在时传参；不存在则明确不传（避免 yt-dlp 报错）
	if m.cfg.CookieFile != "" {
		if st, err := os.Stat(m.cfg.CookieFile); err == nil && !st.IsDir() {
			base = append(base, "--cookies", m.cfg.CookieFile)
		}
	}
	// n-challenge 求解需要 JS 运行时（bun / deno / node≥23.5）
	if m.cfg.JSRuntime != "" {
		base = append(base, "--js-runtimes", m.cfg.JSRuntime)
	}
	candidates := m.cfg.Proxies
	if len(candidates) == 0 {
		candidates = []string{""}
	}
	var lastErr error
	for i, proxy := range candidates {
		if ctx.Err() != nil {
			return "", errAborted
		}
		args := append([]string{}, base...)
		if proxy != "" {
			args = append(args, "--proxy", proxy)
		}
		args = append(args, extraArgs...)
		if url != "" {
			args = append(args, url)
		}
		out, err := runCmd(ctx, m.cfg.YTDLP, args, cmdOpts{Timeout: 600 * time.Second})
		if err == nil {
			return out, nil
		}
		lastErr = err
		if isAborted(ctx, err) {
			return "", err
		}
		if !reProxyRetryable.MatchString(err.Error()) || i == len(candidates)-1 {
			return "", err
		}
		log.Printf("[yt-dlp] 代理候选 #%d 失败（%s），切换到下一个代理重试", i+1, util.TruncRunes(err.Error(), 160))
	}
	return "", lastErr
}

var reProxyRetryable = regexp.MustCompile(`(?i)sign in to confirm|not a bot|login_required|connection reset|connection refused|timed out|timeout|tunnel connection failed|proxy|transporterror|unable to download|failed to resolve|eof occurred|ssl|network is unreachable|broken pipe|unable to connect`)

type ytMeta struct {
	Title      string `json:"title"`
	Uploader   string `json:"uploader"`
	Channel    string `json:"channel"`
	Duration   jsNum  `json:"duration"`
	Thumbnail  string `json:"thumbnail"`
	Thumbnails []struct {
		URL   string `json:"url"`
		Width jsNum  `json:"width"`
	} `json:"thumbnails"`
	Chapters []struct {
		StartTime jsNum  `json:"start_time"`
		Title     string `json:"title"`
	} `json:"chapters"`
	Description       string                     `json:"description"`
	Subtitles         map[string]json.RawMessage `json:"subtitles"`
	AutomaticCaptions map[string]json.RawMessage `json:"automatic_captions"`
}

type metaOut struct {
	Chapters          []store.Chapter `json:"chapters"`
	Description       string          `json:"description"`
	Subtitles         []string        `json:"subtitles"`
	AutomaticCaptions []string        `json:"automaticCaptions"`
}

func pickThumbnail(meta *ytMeta, videoID string) string {
	if meta.Thumbnail != "" {
		return meta.Thumbnail
	}
	best := ""
	bestWidth := -1.0
	for _, t := range meta.Thumbnails {
		w := t.Width.orZero()
		if w > bestWidth {
			bestWidth = w
			best = t.URL
		}
	}
	if best != "" {
		return best
	}
	return "https://i.ytimg.com/vi/" + videoID + "/hqdefault.jpg"
}

var reAudioSrc = regexp.MustCompile(`(?i)^audio-src\.[a-z0-9]{2,5}$`)

func findAudioSource(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best := ""
	var bestSize int64 = -1
	for _, e := range entries {
		name := e.Name()
		if !reAudioSrc.MatchString(name) {
			continue
		}
		p := filepath.Join(dir, name)
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || st.Size() <= 1000 {
			continue
		}
		if st.Size() > bestSize {
			bestSize = st.Size()
			best = p
		}
	}
	return best
}

// ── 主流程 ──

func (m *Manager) runTask(ctx context.Context, id string) {
	row, err := m.store.GetTaskRow(id)
	if err != nil {
		log.Printf("[pipeline] 读取任务 %s 失败: %v", id, err)
		return
	}
	if row == nil {
		return
	}
	dir := filepath.Join(m.cfg.MediaDir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[pipeline] 创建媒体目录失败: %v", err)
	}
	audioPath := filepath.Join(dir, "audio.wav")

	// 阶段耗时统计：每次进入新阶段时结算上一阶段，任务结束统一输出
	totalStart := time.Now()
	stageName := ""
	stageStart := totalStart
	var stageLog []string
	secStr := func(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }
	enterStage := func(name string) {
		now := time.Now()
		if stageName != "" {
			d := now.Sub(stageStart)
			stageLog = append(stageLog, stageName+" "+secStr(d))
			log.Printf("[pipeline] %s 阶段「%s」完成，耗时 %s", id, stageName, secStr(d))
		}
		stageName = name
		stageStart = now
	}

	err = m.process(ctx, id, row, dir, audioPath, enterStage)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errAborted) {
			log.Printf("[pipeline] task cancelled %s （阶段「%s」已运行 %s，总耗时 %s）",
				id, stageName, secStr(time.Since(stageStart)), secStr(time.Since(totalStart)))
			_, _ = m.store.UpdateTaskIfStatus(id, []string{"running", "queued"}, map[string]any{"status": "cancelled", "stage": "已取消", "error": nil})
			return
		}
		log.Printf("[pipeline] task failed %s %s （阶段「%s」已运行 %s，总耗时 %s）",
			id, err.Error(), stageName, secStr(time.Since(stageStart)), secStr(time.Since(totalStart)))
		// 条件更新：任务若已被取消/删除，不把状态覆盖回 error
		_, _ = m.store.UpdateTaskIfStatus(id, []string{"running", "queued"}, map[string]any{"status": "error", "error": friendlyError(err)})
		return
	}
	d := time.Since(stageStart)
	stageLog = append(stageLog, stageName+" "+secStr(d))
	log.Printf("[pipeline] %s 完成，总耗时 %s：%s", id, secStr(time.Since(totalStart)), strings.Join(stageLog, " | "))
}

func (m *Manager) process(ctx context.Context, id string, row *store.TaskRow, dir, audioPath string, enterStage func(string)) error {
	upd := func(fields map[string]any) error { return m.store.UpdateTask(id, fields) }
	url := row.URL
	// 任务开始时固定主语言，避免生成过程中管理员切换设置导致同任务前后语言不一致
	primaryLang := m.primaryLanguage()

	if ctx.Err() != nil {
		return errAborted
	}
	enterStage("获取视频信息")
	if err := upd(map[string]any{"status": "running", "stage": "获取视频信息", "progress": 5, "error": nil}); err != nil {
		return err
	}

	// 元数据/章节由 yt-dlp 获取（走 cookies + JS 运行时）；失败时用最少信息继续
	var meta *ytMeta
	rawMeta, err := m.ytdlp(ctx, []string{"-J"}, url)
	if err != nil {
		if isAborted(ctx, err) {
			return errAborted
		}
		log.Printf("[meta] 获取视频信息失败，使用最少信息继续：%s", util.TruncRunes(err.Error(), 200))
	} else {
		var parsed ytMeta
		if jerr := json.Unmarshal([]byte(rawMeta), &parsed); jerr != nil {
			log.Printf("[meta] 获取视频信息失败，使用最少信息继续：无法解析 yt-dlp 返回的视频信息")
		} else {
			meta = &parsed
			if werr := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(rawMeta), 0o644); werr != nil {
				log.Printf("[meta] 写入 meta.json 失败：%s", util.TruncRunes(werr.Error(), 200))
			}
		}
	}
	if ctx.Err() != nil {
		return errAborted
	}

	duration := 0
	if meta != nil {
		duration = int(math.Round(meta.Duration.orZero()))
	}
	chapters := make([]store.Chapter, 0)
	if meta != nil {
		capDur := math.Max(float64(duration), 1)
		for _, c := range meta.Chapters {
			ct := int(math.Round(c.StartTime.orZero()))
			title := strings.TrimSpace(c.Title)
			if float64(ct) >= 0 && float64(ct) < capDur {
				chapters = append(chapters, store.Chapter{Time: int64(ct), Title: title})
			}
		}
	}
	metaOutData := metaOut{
		Chapters:          chapters,
		Subtitles:         sortedKeys(metaSubtitles(meta)),
		AutomaticCaptions: sortedKeys(metaAutoCaptions(meta)),
	}
	if meta != nil {
		metaOutData.Description = util.TruncRunes(meta.Description, 4000)
	}
	metaJSON, _ := json.Marshal(metaOutData)

	title := ""
	if row.Title.Valid {
		title = row.Title.String
	}
	if meta != nil {
		if meta.Title != "" {
			title = meta.Title
		}
	}
	author := ""
	if meta != nil {
		author = meta.Uploader
		if author == "" {
			author = meta.Channel
		}
	}
	thumbnail := ""
	if row.Thumbnail.Valid {
		thumbnail = row.Thumbnail.String
	}
	if meta != nil {
		thumbnail = pickThumbnail(meta, row.VideoID)
	}

	enterStage("下载音频")
	if err := upd(map[string]any{
		"title": title, "author": author, "duration": duration, "thumbnail": thumbnail,
		"meta_json": string(metaJSON), "stage": "下载音频", "progress": 10,
	}); err != nil {
		return err
	}

	// 仅下载最佳音轨（m4a 优先），不下载视频；已下载过则复用
	audioSrc := findAudioSource(dir)
	if audioSrc == "" {
		if _, err := m.ytdlp(ctx, []string{
			"-f", "bestaudio[ext=m4a]/bestaudio",
			"-o", filepath.Join(dir, "audio-src.%(ext)s"),
		}, url); err != nil {
			if isAborted(ctx, err) {
				return errAborted
			}
			return err
		}
		audioSrc = findAudioSource(dir)
		if audioSrc == "" {
			return errors.New("音频下载失败或文件为空")
		}
	}
	if ctx.Err() != nil {
		return errAborted
	}

	enterStage("提取音频")
	if err := upd(map[string]any{"stage": "提取音频", "progress": 32}); err != nil {
		return err
	}
	if _, err := runCmd(ctx, m.cfg.FFmpeg, []string{
		"-y", "-loglevel", "error", "-i", audioSrc,
		"-vn", "-ac", "1", "-ar", "16000", "-c:a", "pcm_s16le", audioPath,
	}, cmdOpts{Timeout: 600 * time.Second}); err != nil {
		if isAborted(ctx, err) {
			return errAborted
		}
		return err
	}
	if st, err := os.Stat(audioPath); err != nil || st.Size() < 1000 {
		return errors.New("音频抽取失败")
	}
	if ctx.Err() != nil {
		return errAborted
	}

	enterStage("语音识别")
	if err := upd(map[string]any{"stage": "语音识别", "progress": 38}); err != nil {
		return err
	}
	asr, err := m.runAsr(ctx, audioPath, func(ratio float64) {
		_ = upd(map[string]any{"progress": 38 + int(math.Round(ratio*20))})
	})
	if err != nil {
		if isAborted(ctx, err) {
			return errAborted
		}
		return err
	}
	if ctx.Err() != nil {
		return errAborted
	}
	if duration == 0 && asr.Duration > 0 {
		duration = int(math.Round(asr.Duration))
	}
	segments := asr.Segments
	llmFixed := false

	if m.cfg.ASR.LLMFix {
		enterStage("修正字幕")
		if err := upd(map[string]any{"stage": "修正字幕", "progress": 58}); err != nil {
			return err
		}
		fixed, applied, ferr := m.fixSegments(ctx, segments, asr.Language, func(ratio float64) {
			_ = upd(map[string]any{"progress": 58 + int(math.Round(ratio*12))})
		})
		if ferr != nil {
			if isAborted(ctx, ferr) {
				return errAborted
			}
			return ferr
		}
		segments = fixed
		llmFixed = applied
		if ctx.Err() != nil {
			return errAborted
		}
	}

	translated := false
	if !matchesPrimaryLang(primaryLang, asr.Language, segments) {
		translateStage := "翻译字幕为" + lang.NativeName(primaryLang)
		enterStage(translateStage)
		if err := upd(map[string]any{"stage": translateStage, "progress": 72}); err != nil {
			return err
		}
		tr, terr := m.translateSegments(ctx, segments, asr.Language, primaryLang, func(ratio float64) {
			_ = upd(map[string]any{"progress": 72 + int(math.Round(ratio*10))})
		})
		if terr != nil {
			if isAborted(ctx, terr) {
				return errAborted
			}
			return terr
		}
		segments = tr
		translated = true
		if ctx.Err() != nil {
			return errAborted
		}
	}

	srcParts := []string{"asr"}
	if llmFixed {
		srcParts = append(srcParts, "llm")
	}
	if translated {
		srcParts = append(srcParts, "translated")
	}
	source := strings.Join(srcParts, "+")

	enterStage("生成预习文稿")
	transcriptJSON, err := json.Marshal(segments)
	if err != nil {
		return err
	}
	if err := upd(map[string]any{
		"transcript_json":   string(transcriptJSON),
		"transcript_lang":   lang.TranscriptTag(primaryLang),
		"transcript_source": source,
		"stage":             "生成预习文稿",
		"progress":          84,
	}); err != nil {
		return err
	}

	doc, err := m.generateDoc(ctx, title, author, duration, chapters, segments, primaryLang)
	if err != nil {
		if isAborted(ctx, err) {
			return errAborted
		}
		return err
	}
	if ctx.Err() != nil {
		return errAborted
	}
	// 预习文稿不再从原视频抽帧配图（不依赖视频下载），只保留文字与时间点
	doc.Frames = []any{}
	doc.Thumbnail = thumbnail
	enterStage("生成测验题")
	docJSON, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if err := upd(map[string]any{"doc_json": string(docJSON), "stage": "生成测验题", "progress": 95}); err != nil {
		return err
	}

	quiz, err := m.generateQuiz(ctx, segments, primaryLang)
	if err != nil {
		if isAborted(ctx, err) {
			return errAborted
		}
		return err
	}
	if ctx.Err() != nil {
		return errAborted
	}
	quizJSON, err := json.Marshal(quiz)
	if err != nil {
		return err
	}
	// 收尾条件更新：仅当任务仍处于活动状态时才置为 ready；若恰好在收尾前被取消/删除，
	// 不覆盖 cancelled 状态，并按取消处理。
	done, err := m.store.UpdateTaskIfStatus(id, []string{"running", "queued"}, map[string]any{
		"quiz_json": string(quizJSON),
		"status":    "ready",
		"stage":     "完成",
		"progress":  100,
		"error":     nil,
	})
	if err != nil {
		return err
	}
	if !done && ctx.Err() != nil {
		return errAborted
	}
	return nil
}

func metaSubtitles(meta *ytMeta) map[string]json.RawMessage {
	if meta == nil {
		return nil
	}
	return meta.Subtitles
}

func metaAutoCaptions(meta *ytMeta) map[string]json.RawMessage {
	if meta == nil {
		return nil
	}
	return meta.AutomaticCaptions
}

func sortedKeys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
