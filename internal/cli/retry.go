// Package cli 提供运维命令行子命令（retry-task）。
package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"ytstudy/internal/pipeline"
	"ytstudy/internal/store"
	"ytstudy/internal/util"
)

func clock(t time.Time) string { return t.Format("15:04:05") }

func sec(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }

// Retry 命令行重试某个任务，并打印带时间戳的阶段/进度日志与各阶段耗时。
func Retry(mgr *pipeline.Manager, st *store.Store, id string) int {
	row, err := st.GetTaskRow(id)
	if err != nil || row == nil {
		fmt.Printf("no such task: %s\n", id)
		return 2
	}
	totalStart := time.Now()
	fmt.Printf("[%s] 任务 %s 开始重试：%s（%s）\n", clock(totalStart), id, row.Title.String, durationLabel(row))
	status, stage, progress := row.Status, row.Stage.String, row.Progress.Int64
	errText := ""
	if row.Error.Valid {
		errText = row.Error.String
	}
	fmt.Printf("[%s] before: status=%s stage=%s progress=%d error=%s\n", clock(totalStart), status, stage, progress, quoteJSON(util.TruncRunes(errText, 160)))

	_ = st.UpdateTask(id, map[string]any{"status": "queued", "stage": "排队中", "progress": 0, "error": nil})
	mgr.Enqueue(id)

	lastKey := ""
	lastStage := ""
	stageStart := totalStart
	type stageTime struct {
		stage string
		ms    int64
	}
	var stageTimes []stageTime

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		r, err := st.GetTaskRow(id)
		if err != nil {
			fmt.Printf("[%s] 读取任务失败: %v\n", clock(time.Now()), err)
			continue
		}
		if r == nil {
			continue
		}
		now := time.Now()
		key := fmt.Sprintf("%s|%s|%d", r.Status, r.Stage.String, r.Progress.Int64)
		if key != lastKey {
			if r.Stage.String != lastStage {
				if lastStage != "" {
					d := now.Sub(stageStart)
					stageTimes = append(stageTimes, stageTime{stage: lastStage, ms: d.Milliseconds()})
					fmt.Printf("[%s] （上一阶段「%s」耗时 %s）\n", clock(now), lastStage, sec(d))
				}
				lastStage = r.Stage.String
				stageStart = now
			}
			errPart := ""
			if r.Error.Valid && r.Error.String != "" {
				errPart = "  error=" + quoteJSON(util.TruncRunes(r.Error.String, 200))
			}
			fmt.Printf("[%s] +%s  %s  %s  %d%%%s\n", clock(now), sec(now.Sub(totalStart)), r.Status, r.Stage.String, r.Progress.Int64, errPart)
			lastKey = key
		}
		if r.Status == "ready" || r.Status == "error" || r.Status == "cancelled" {
			stageTimes = append(stageTimes, stageTime{stage: lastStage, ms: now.Sub(stageStart).Milliseconds()})
			fmt.Printf("[%s] ===== 结束：status=%s total=%s =====\n", clock(now), r.Status, sec(now.Sub(totalStart)))
			parts := make([]string, len(stageTimes))
			for i, x := range stageTimes {
				parts[i] = fmt.Sprintf("%s %.1fs", x.stage, float64(x.ms)/1000)
			}
			fmt.Println("阶段耗时汇总：" + strings.Join(parts, " | "))
			printOutputs(st, id)
			if r.Status == "ready" {
				return 0
			}
			return 1
		}
	}
	return 1
}

func durationLabel(row *store.TaskRow) string {
	if row.Duration.Valid && row.Duration.Int64 > 0 {
		return fmt.Sprintf("%ds", row.Duration.Int64)
	}
	return "?s"
}

func quoteJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}

func printOutputs(st *store.Store, id string) {
	t, err := st.GetTask(id)
	if err != nil || t == nil {
		fmt.Println("读取产出失败")
		return
	}
	lang, source := "", ""
	segCount := 0
	seg0 := ""
	if t.Transcript != nil {
		if t.Transcript.Lang != nil {
			lang = *t.Transcript.Lang
		}
		if t.Transcript.Source != nil {
			source = *t.Transcript.Source
		}
		var segs []json.RawMessage
		if err := json.Unmarshal(t.Transcript.Segments, &segs); err == nil {
			segCount = len(segs)
			if segCount > 0 {
				seg0 = string(segs[0])
			}
		}
	}
	fmt.Printf("字幕：lang=%s source=%s segments=%d\n", lang, source, segCount)
	if seg0 != "" {
		fmt.Println("seg0: " + seg0)
	}
	intro := ""
	var doc struct {
		Intro string `json:"intro"`
	}
	if len(t.Doc) > 0 && json.Unmarshal(t.Doc, &doc) == nil {
		intro = doc.Intro
	}
	fmt.Println("doc intro: " + util.TruncRunes(intro, 80))
	var quiz struct {
		Questions []json.RawMessage `json:"questions"`
	}
	qn := 0
	if len(t.Quiz) > 0 && json.Unmarshal(t.Quiz, &quiz) == nil {
		qn = len(quiz.Questions)
	}
	fmt.Printf("quiz questions: %d\n", qn)
}
