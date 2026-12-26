package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestCreateGetUpdateDelete(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	task, err := st.CreateTask("abc123", "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if task.Title == nil || *task.Title != "视频 dQw4w9WgXcQ" {
		t.Fatalf("默认标题不对: %v", task.Title)
	}
	if task.Status != "queued" || task.Favorite || task.Progress != 0 || task.Notes != "" {
		t.Fatalf("默认字段不对: %+v", task)
	}
	if task.Doc != nil && string(task.Doc) != "null" {
		t.Fatalf("doc 应为 null: %s", task.Doc)
	}
	if task.Transcript != nil {
		t.Fatal("transcript 应为 null")
	}
	if task.Chapters == nil || len(task.Chapters) != 0 {
		t.Fatal("chapters 应为空数组")
	}
	if task.CreatedAt == 0 || task.UpdatedAt == 0 {
		t.Fatal("时间戳应写入")
	}

	segJSON := `[{"start":0,"end":1.5,"text":"你好","orig":"hello"}]`
	metaJSON := `{"chapters":[{"time":0,"title":"开场"},{"time":60,"title":"主体"}],"description":"d"}`
	docJSON := `{"intro":"总览","sections":[{"heading":"h","time":10,"summary":"s","points":["p"],"terms":[],"question":"q"}],"frames":[],"thumbnail":"t"}`
	quizJSON := `{"questions":[{"question":"q","options":["a","b"],"answer":1,"explanation":"e"}]}`
	err = st.UpdateTask("abc123", map[string]any{
		"status": "ready", "stage": "完成", "progress": 100, "error": nil,
		"title": "真实标题", "author": "作者", "duration": 120, "thumbnail": "thumb",
		"transcript_json": segJSON, "transcript_lang": "zh-Hans", "transcript_source": "asr+llm+translated",
		"meta_json": metaJSON, "doc_json": docJSON, "quiz_json": quizJSON,
		"unknown_column": "ignored",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.GetTask("abc123")
	if err != nil || got == nil {
		t.Fatalf("读取失败: %v", err)
	}
	if *got.Title != "真实标题" || *got.Author != "作者" || got.Duration != 120 || got.Status != "ready" || got.Progress != 100 || got.Error != nil {
		t.Fatalf("更新字段不对: %+v", got)
	}
	if len(got.Chapters) != 2 || got.Chapters[1].Time != 60 || got.Chapters[1].Title != "主体" {
		t.Fatalf("章节解析不对: %+v", got.Chapters)
	}
	if got.Transcript == nil || *got.Transcript.Lang != "zh-Hans" || *got.Transcript.Source != "asr+llm+translated" {
		t.Fatalf("字幕元信息不对: %+v", got.Transcript)
	}
	var segs []map[string]any
	if err := json.Unmarshal(got.Transcript.Segments, &segs); err != nil || len(segs) != 1 || segs[0]["orig"] != "hello" {
		t.Fatalf("字幕 segments 不对: %s", got.Transcript.Segments)
	}
	if string(got.Doc) != docJSON || string(got.Quiz) != quizJSON {
		t.Fatalf("doc/quiz 应原样透传: %s %s", got.Doc, got.Quiz)
	}

	// 清空 error 字段为 NULL
	if err := st.UpdateTask("abc123", map[string]any{"error": "boom"}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.GetTask("abc123")
	if got.Error == nil || *got.Error != "boom" {
		t.Fatal("error 应写入")
	}
	_ = st.UpdateTask("abc123", map[string]any{"error": nil})
	got, _ = st.GetTask("abc123")
	if got.Error != nil {
		t.Fatal("error 应可置为 NULL")
	}

	// 收藏不更新 updated_at
	before := got.UpdatedAt
	if ok, err := st.SetFavorite("abc123", true); err != nil || !ok {
		t.Fatalf("收藏失败: %v", err)
	}
	got, _ = st.GetTask("abc123")
	if !got.Favorite || got.UpdatedAt != before {
		t.Fatal("收藏状态或 updated_at 不对")
	}
	if ok, _ := st.SetFavorite("missing", true); ok {
		t.Fatal("不存在的任务收藏应返回 false")
	}

	// 笔记
	if err := st.UpdateTask("abc123", map[string]any{"notes": "我的笔记", "notes_at": int64(1700000000000)}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.GetTask("abc123")
	if got.Notes != "我的笔记" || got.NotesAt == nil || *got.NotesAt != 1700000000000 {
		t.Fatalf("笔记更新不对: %+v", got)
	}

	if _, err := st.GetTask("missing"); err != nil {
		t.Fatal(err)
	}
	if missing, _ := st.GetTask("missing"); missing != nil {
		t.Fatal("不存在的任务应返回 nil")
	}

	if err := st.DeleteTask("abc123"); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetTask("abc123"); got != nil {
		t.Fatal("删除后应查不到")
	}
}

func TestListPaginationAndFavorite(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ids := []string{"a1", "b2", "c3", "d4", "e5"}
	for _, id := range ids {
		if _, err := st.CreateTask(id, "u", id, "t-"+id, "th"); err != nil {
			t.Fatal(err)
		}
	}
	// created_at 相同的情况下顺序不稳定，这里直接改 created_at 固定顺序（created_at 不在 UpdateTask 白名单内）
	for i, id := range ids {
		if _, err := st.db.Exec(`UPDATE tasks SET created_at = ? WHERE id = ?`, int64(1000+i), id); err != nil {
			t.Fatal(err)
		}
	}
	res, err := st.ListTasks(1, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 5 || res.TotalPages != 3 || res.Page != 1 || res.Limit != 2 || len(res.Tasks) != 2 {
		t.Fatalf("分页结果不对: %+v", res)
	}
	if res.Tasks[0].ID != "e5" || res.Tasks[1].ID != "d4" {
		t.Fatalf("应按 created_at 倒序: %v", res.Tasks)
	}
	res3, _ := st.ListTasks(3, 2, false)
	if len(res3.Tasks) != 1 || res3.Tasks[0].ID != "a1" {
		t.Fatalf("第 3 页结果不对: %+v", res3.Tasks)
	}
	resDef, _ := st.ListTasks(0, 0, false)
	if resDef.Page != 1 || resDef.Limit != 20 || len(resDef.Tasks) != 5 {
		t.Fatalf("默认分页不对: %+v", resDef)
	}
	resClamp, _ := st.ListTasks(1, 999, false)
	if resClamp.Limit != 100 || resClamp.TotalPages != 1 {
		t.Fatalf("limit 应限制在 100: %+v", resClamp)
	}

	_, _ = st.SetFavorite("b2", true)
	_, _ = st.SetFavorite("d4", true)
	fav, _ := st.ListTasks(1, 20, true)
	if fav.Total != 2 || len(fav.Tasks) != 2 {
		t.Fatalf("收藏列表不对: %+v", fav)
	}
	for _, tk := range fav.Tasks {
		if !tk.Favorite {
			t.Fatal("收藏列表项 favorite 应为 true")
		}
	}
}

// 旧库（无 favorite 列）打开时应自动补列且不丢数据。
func TestMigrateOldDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "studytube.db")
	old, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`
		CREATE TABLE tasks (
			id TEXT PRIMARY KEY, url TEXT NOT NULL, video_id TEXT NOT NULL,
			title TEXT, author TEXT, duration INTEGER DEFAULT 0, thumbnail TEXT,
			status TEXT NOT NULL DEFAULT 'queued', stage TEXT, progress INTEGER DEFAULT 0,
			error TEXT, notes TEXT NOT NULL DEFAULT '', notes_at INTEGER,
			transcript_json TEXT, transcript_lang TEXT, transcript_source TEXT,
			doc_json TEXT, quiz_json TEXT, meta_json TEXT,
			created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL
		);
		INSERT INTO tasks (id, url, video_id, title, status, notes, created_at, updated_at)
		VALUES ('old1', 'https://youtu.be/abcdefghijk', 'abcdefghijk', '旧任务', 'ready', '旧笔记', 1000, 2000);
	`)
	if err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("旧库打开失败: %v", err)
	}
	defer st.Close()
	got, err := st.GetTask("old1")
	if err != nil || got == nil {
		t.Fatalf("旧任务丢失: %v", err)
	}
	if got.Title == nil || *got.Title != "旧任务" || got.Notes != "旧笔记" || got.Favorite {
		t.Fatalf("旧任务数据不对: %+v", got)
	}
	if ok, err := st.SetFavorite("old1", true); err != nil || !ok {
		t.Fatalf("迁移后应可收藏: %v", err)
	}
	// 再次打开不应重复 ALTER
	st2, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatalf("二次打开失败: %v", err)
	}
	_ = st2.Close()
	if err := st.Ping(); err != nil {
		t.Fatalf("Ping 失败: %v", err)
	}
}

// 新库建表即包含 favorite 列，不需要依赖后续 ALTER 迁移。
func TestNewDatabaseSchemaHasFavorite(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	hasFav, err := hasColumn(st.db, "tasks", "favorite")
	if err != nil || !hasFav {
		t.Fatalf("新库 tasks 表应直接包含 favorite 列: has=%v err=%v", hasFav, err)
	}
}

func TestUpdateTaskIfStatus(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.CreateTask("c1", "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "dQw4w9WgXcQ", "t", ""); err != nil {
		t.Fatal(err)
	}
	// queued → running：条件匹配，应更新成功
	ok, err := st.UpdateTaskIfStatus("c1", []string{"running", "queued"}, map[string]any{"status": "running", "stage": "获取视频信息"})
	if err != nil || !ok {
		t.Fatalf("状态匹配时应更新成功: ok=%v err=%v", ok, err)
	}
	// running → ready
	ok, err = st.UpdateTaskIfStatus("c1", []string{"running", "queued"}, map[string]any{"status": "ready", "progress": 100})
	if err != nil || !ok {
		t.Fatalf("running 应可置为 ready: ok=%v err=%v", ok, err)
	}
	// 已 ready 的任务再尝试按 running/queued 条件更新为 cancelled：必须不生效
	ok, err = st.UpdateTaskIfStatus("c1", []string{"running", "queued"}, map[string]any{"status": "cancelled"})
	if err != nil || ok {
		t.Fatalf("状态不匹配时不应更新: ok=%v err=%v", ok, err)
	}
	got, _ := st.GetTask("c1")
	if got.Status != "ready" || got.Progress != 100 {
		t.Fatalf("ready 状态不应被覆盖: %+v", got)
	}
	// 不存在的任务 / 空参数
	if ok, err := st.UpdateTaskIfStatus("missing", []string{"running"}, map[string]any{"status": "error"}); err != nil || ok {
		t.Fatalf("不存在的任务应返回 false: ok=%v err=%v", ok, err)
	}
	if ok, err := st.UpdateTaskIfStatus("c1", nil, map[string]any{"status": "error"}); err != nil || ok {
		t.Fatalf("空状态列表应返回 false: ok=%v err=%v", ok, err)
	}
	if ok, err := st.UpdateTaskIfStatus("c1", []string{"ready"}, map[string]any{"not_a_column": 1}); err != nil || ok {
		t.Fatalf("无有效字段应返回 false: ok=%v err=%v", ok, err)
	}
}

func TestSettings(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir, filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if v, ok, err := st.GetSetting("missing"); err != nil || ok || v != "" {
		t.Fatalf("不存在的设置项应返回未找到: %q %v %v", v, ok, err)
	}
	if err := st.SetSettings(map[string]string{"admin_username": "admin", "admin_initialized": "0"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSettings(map[string]string{"admin_username": "teacher", "admin_password_hash": "scrypt$aa$bb"}); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := st.GetSetting("admin_username"); err != nil || !ok || v != "teacher" {
		t.Fatalf("设置项应可更新: %q %v %v", v, ok, err)
	}
	if v, ok, err := st.GetSetting("admin_initialized"); err != nil || !ok || v != "0" {
		t.Fatalf("未涉及的设置项应保留: %q %v %v", v, ok, err)
	}
	if err := st.DeleteSettings("admin_username", "admin_password_hash", "admin_initialized"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"admin_username", "admin_password_hash", "admin_initialized"} {
		if _, ok, err := st.GetSetting(k); err != nil || ok {
			t.Fatalf("设置项 %s 应已删除: ok=%v err=%v", k, ok, err)
		}
	}
}
