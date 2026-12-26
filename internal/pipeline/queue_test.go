package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"ytstudy/internal/config"
	"ytstudy/internal/llm"
	"ytstudy/internal/store"
)

// TestMain 让测试二进制兼作假 yt-dlp：设置 YTSTUDY_FAKE_YTDLP=1 时只记录起止时间并睡眠。
func TestMain(m *testing.M) {
	if os.Getenv("YTSTUDY_FAKE_YTDLP") == "1" {
		fakeYtdlpMain()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeYtdlpMain() {
	args := os.Args[1:]
	url := ""
	if len(args) > 0 {
		url = args[len(args)-1]
	}
	ms := 300
	if v, err := strconv.Atoi(os.Getenv("YTSTUDY_FAKE_MS")); err == nil && v > 0 {
		ms = v
	}
	appendFakeLog(fmt.Sprintf("start %s %d", url, time.Now().UnixNano()))
	time.Sleep(time.Duration(ms) * time.Millisecond)
	appendFakeLog(fmt.Sprintf("end %s %d", url, time.Now().UnixNano()))
}

var fakeLogMu sync.Mutex

func appendFakeLog(line string) {
	path := os.Getenv("YTSTUDY_FAKE_LOG")
	if path == "" {
		return
	}
	fakeLogMu.Lock()
	defer fakeLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

type fakeSpan struct {
	url   string
	start int64
	end   int64
}

func readFakeSpans(t *testing.T, path string) map[string][]fakeSpan {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	starts := map[string][]int64{}
	spans := map[string][]fakeSpan{}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 {
			continue
		}
		ts, err := strconv.ParseInt(parts[2], 10, 64)
		if err != nil {
			continue
		}
		if parts[0] == "start" {
			starts[parts[1]] = append(starts[parts[1]], ts)
			continue
		}
		if parts[0] == "end" && len(starts[parts[1]]) > 0 {
			s := starts[parts[1]][0]
			starts[parts[1]] = starts[parts[1]][1:]
			spans[parts[1]] = append(spans[parts[1]], fakeSpan{url: parts[1], start: s, end: ts})
		}
	}
	return spans
}

func newQueueTestEnv(t *testing.T, sleepMs int) (*Manager, *store.Store, *config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "fake.log")
	t.Setenv("YTSTUDY_FAKE_YTDLP", "1")
	t.Setenv("YTSTUDY_FAKE_LOG", logPath)
	t.Setenv("YTSTUDY_FAKE_MS", strconv.Itoa(sleepMs))

	st, err := store.Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.Config{
		DataDir:  dir,
		MediaDir: filepath.Join(dir, "media"),
		YTDLP:    os.Args[0], // 测试二进制自身充当假 yt-dlp
	}
	mgr := NewManager(cfg, st, llm.New(config.LLMConfig{}))
	return mgr, st, cfg, logPath
}

func waitFor(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("等待超时：%s", desc)
}

func taskURL(id string) string { return "https://example.com/watch?v=" + id }

func TestQueueSingleConcurrencyAndDedup(t *testing.T) {
	mgr, st, _, logPath := newQueueTestEnv(t, 200)
	const idA, idB = "aaa0000001", "bbb0000002"
	for _, id := range []string{idA, idB} {
		if _, err := st.CreateTask(id, taskURL(id), id, "t-"+id, ""); err != nil {
			t.Fatal(err)
		}
	}
	mgr.Enqueue(idA)
	mgr.Enqueue(idB)
	// 运行中重复入队应被忽略
	waitFor(t, 5*time.Second, "A 开始运行", func() bool {
		st := mgr.QueueStatus()
		return st.Running != nil && *st.Running == idA
	})
	mgr.Enqueue(idA)
	qs := mgr.QueueStatus()
	if qs.Running == nil || *qs.Running != idA || qs.Queued != 1 {
		t.Fatalf("同一时刻只应有 A 运行、B 排队: %+v", qs)
	}

	// 等 A 结束、B 开始；具体是否重叠由假 yt-dlp 的起止时间戳判定
	waitFor(t, 10*time.Second, "B 开始运行", func() bool {
		st := mgr.QueueStatus()
		return st.Running != nil && *st.Running == idB
	})
	waitFor(t, 15*time.Second, "队列清空", func() bool {
		st := mgr.QueueStatus()
		return st.Running == nil && st.Queued == 0
	})

	spans := readFakeSpans(t, logPath)
	for _, id := range []string{idA, idB} {
		// 每个任务调用两次 yt-dlp（-J 元数据 + 下载音频）
		if n := len(spans[taskURL(id)]); n != 2 {
			t.Fatalf("任务 %s 应执行 2 次 yt-dlp，实际 %d 次（重复入队或漏跑）", id, n)
		}
	}
	// A 的全部调用都在 B 的调用之前完成，证明单并发 FIFO
	aLast := spans[taskURL(idA)][1].end
	bFirst := spans[taskURL(idB)][0].start
	if aLast > bFirst {
		t.Fatalf("任务执行重叠：A 结束 %d > B 开始 %d", aLast, bFirst)
	}
	for _, id := range []string{idA, idB} {
		row, err := st.GetTaskRow(id)
		if err != nil || row == nil {
			t.Fatal(err)
		}
		if row.Status != "error" {
			t.Fatalf("假 yt-dlp 未产出音频，任务应失败结束，实际 status=%s", row.Status)
		}
	}
}

func TestQueueCancelQueued(t *testing.T) {
	mgr, st, _, logPath := newQueueTestEnv(t, 300)
	const idA, idB = "ccc0000001", "ddd0000002"
	for _, id := range []string{idA, idB} {
		if _, err := st.CreateTask(id, taskURL(id), id, "t-"+id, ""); err != nil {
			t.Fatal(err)
		}
	}
	mgr.Enqueue(idA)
	mgr.Enqueue(idB)
	waitFor(t, 5*time.Second, "A 开始运行", func() bool {
		st := mgr.QueueStatus()
		return st.Running != nil && *st.Running == idA
	})
	if !mgr.CancelTask(idB) {
		t.Fatal("取消排队中的任务应返回 true")
	}
	if mgr.CancelTask(idB) {
		t.Fatal("重复取消应返回 false")
	}
	if st := mgr.QueueStatus(); st.Queued != 0 {
		t.Fatalf("取消后排队数应为 0: %+v", st)
	}
	waitFor(t, 10*time.Second, "A 结束且队列清空", func() bool {
		st := mgr.QueueStatus()
		return st.Running == nil && st.Queued == 0
	})
	// 给 worker 一点时间确认没有残留执行
	time.Sleep(100 * time.Millisecond)
	if spans := readFakeSpans(t, logPath); len(spans[taskURL(idB)]) != 0 {
		t.Fatalf("被取消的排队任务不应执行: %+v", spans[taskURL(idB)])
	}
	row, _ := st.GetTaskRow(idB)
	if row == nil || row.Status != "queued" {
		t.Fatalf("排队任务被取消后不应被 worker 改写状态: %+v", row)
	}
}

func TestQueueCancelRunning(t *testing.T) {
	mgr, st, _, logPath := newQueueTestEnv(t, 800)
	const idA, idB = "eee0000001", "fff0000002"
	for _, id := range []string{idA, idB} {
		if _, err := st.CreateTask(id, taskURL(id), id, "t-"+id, ""); err != nil {
			t.Fatal(err)
		}
	}
	mgr.Enqueue(idA)
	waitFor(t, 5*time.Second, "A 开始运行并进入子进程", func() bool {
		st := mgr.QueueStatus()
		if st.Running == nil || *st.Running != idA {
			return false
		}
		return len(readFakeSpans(t, logPath)[taskURL(idA)]) > 0 || fileContains(logPath, "start "+taskURL(idA))
	})
	mgr.Enqueue(idB)
	if !mgr.CancelTask(idA) {
		t.Fatal("取消运行中的任务应返回 true")
	}
	waitFor(t, 10*time.Second, "A 变为 cancelled", func() bool {
		row, _ := st.GetTaskRow(idA)
		return row != nil && row.Status == "cancelled"
	})
	// 队列应继续执行下一个任务
	waitFor(t, 15*time.Second, "B 运行并结束", func() bool {
		qs := mgr.QueueStatus()
		if qs.Running != nil || qs.Queued != 0 {
			return false
		}
		row, _ := st.GetTaskRow(idB)
		return row != nil && row.Status == "error"
	})
	row, _ := st.GetTaskRow(idA)
	if row == nil || row.Status != "cancelled" || !row.Stage.Valid || row.Stage.String != "已取消" {
		t.Fatalf("取消后的任务字段不对: %+v", row)
	}
}

func fileContains(path, sub string) bool {
	data, err := os.ReadFile(path)
	return err == nil && strings.Contains(string(data), sub)
}
