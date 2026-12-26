// Package store 封装 SQLite 持久化（任务表），与旧版数据的表结构完全兼容。
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Chapter 是视频章节。
type Chapter struct {
	Time  int64  `json:"time"`
	Title string `json:"title"`
}

// TaskSummary 是任务列表中的摘要信息。
type TaskSummary struct {
	ID        string  `json:"id"`
	URL       string  `json:"url"`
	VideoID   string  `json:"videoId"`
	Title     *string `json:"title"`
	Author    *string `json:"author"`
	Duration  int64   `json:"duration"`
	Thumbnail *string `json:"thumbnail"`
	Status    string  `json:"status"`
	Stage     *string `json:"stage"`
	Progress  int64   `json:"progress"`
	Error     *string `json:"error"`
	NotesAt   *int64  `json:"notesAt"`
	Favorite  bool    `json:"favorite"`
	CreatedAt int64   `json:"createdAt"`
	UpdatedAt int64   `json:"updatedAt"`
}

// Transcript 是带时间戳的字幕数据。
type Transcript struct {
	Lang     *string         `json:"lang"`
	Source   *string         `json:"source"`
	Segments json.RawMessage `json:"segments"`
}

// TaskDetail 是学习页所需的完整任务信息。
type TaskDetail struct {
	TaskSummary
	Notes      string          `json:"notes"`
	Chapters   []Chapter       `json:"chapters"`
	Transcript *Transcript     `json:"transcript"`
	Doc        json.RawMessage `json:"doc"`
	Quiz       json.RawMessage `json:"quiz"`
}

// ListResult 是分页任务列表。
type ListResult struct {
	Tasks      []TaskSummary `json:"tasks"`
	Page       int           `json:"page"`
	Limit      int           `json:"limit"`
	Total      int           `json:"total"`
	TotalPages int           `json:"totalPages"`
}

// TaskRow 对应 tasks 表的一行原始数据。
type TaskRow struct {
	ID               string
	URL              string
	VideoID          string
	Title            sql.NullString
	Author           sql.NullString
	Duration         sql.NullInt64
	Thumbnail        sql.NullString
	Status           string
	Stage            sql.NullString
	Progress         sql.NullInt64
	Error            sql.NullString
	Notes            sql.NullString
	NotesAt          sql.NullInt64
	TranscriptJSON   sql.NullString
	TranscriptLang   sql.NullString
	TranscriptSource sql.NullString
	DocJSON          sql.NullString
	QuizJSON         sql.NullString
	MetaJSON         sql.NullString
	Favorite         sql.NullInt64
	CreatedAt        sql.NullInt64
	UpdatedAt        sql.NullInt64
}

// Store 是数据库句柄。
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  url TEXT NOT NULL,
  video_id TEXT NOT NULL,
  title TEXT,
  author TEXT,
  duration INTEGER DEFAULT 0,
  thumbnail TEXT,
  status TEXT NOT NULL DEFAULT 'queued',
  stage TEXT,
  progress INTEGER DEFAULT 0,
  error TEXT,
  notes TEXT NOT NULL DEFAULT '',
  notes_at INTEGER,
  transcript_json TEXT,
  transcript_lang TEXT,
  transcript_source TEXT,
  doc_json TEXT,
  quiz_json TEXT,
  meta_json TEXT,
  favorite INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
`

// updatable 列白名单（与旧版保持一致）。
var updatable = map[string]bool{
	"title": true, "author": true, "duration": true, "thumbnail": true,
	"status": true, "stage": true, "progress": true, "error": true,
	"notes": true, "notes_at": true, "transcript_json": true,
	"transcript_lang": true, "transcript_source": true,
	"doc_json": true, "quiz_json": true, "meta_json": true, "updated_at": true,
}

// Open 打开（必要时创建）数据目录与数据库。
func Open(dataDir, mediaDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录失败: %w", err)
	}
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建媒体目录失败: %w", err)
	}
	dbPath := filepath.Join(dataDir, "studytube.db")
	dsn := "file:" + filepath.ToSlash(dbPath) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// 单连接串行访问，避免 SQLite 并发写冲突；本服务并发很低。
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化数据库失败: %w", err)
	}
	// 旧库安全升级：补 favorite 列（默认 0），不丢已有任务/笔记/字幕。
	hasFav, err := hasColumn(db, "tasks", "favorite")
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	if !hasFav {
		if _, err := db.Exec(`ALTER TABLE tasks ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0`); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("升级数据库失败: %w", err)
		}
	}
	return &Store{db: db}, nil
}

func hasColumn(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name string
		var ctype sql.NullString
		var notnull, pk sql.NullInt64
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// Ping 检查数据库可用。
func (s *Store) Ping() error {
	var one int
	return s.db.QueryRow(`SELECT 1`).Scan(&one)
}

const selectColumns = `id, url, video_id, title, author, duration, thumbnail, status, stage, progress, error,
  notes, notes_at, transcript_json, transcript_lang, transcript_source, doc_json, quiz_json, meta_json,
  favorite, created_at, updated_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanRow(sc scanner) (*TaskRow, error) {
	var r TaskRow
	err := sc.Scan(
		&r.ID, &r.URL, &r.VideoID, &r.Title, &r.Author, &r.Duration, &r.Thumbnail,
		&r.Status, &r.Stage, &r.Progress, &r.Error,
		&r.Notes, &r.NotesAt, &r.TranscriptJSON, &r.TranscriptLang, &r.TranscriptSource,
		&r.DocJSON, &r.QuizJSON, &r.MetaJSON, &r.Favorite, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func nullStr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

func nullInt(ni sql.NullInt64) *int64 {
	if !ni.Valid {
		return nil
	}
	v := ni.Int64
	return &v
}

func toSummary(r *TaskRow) TaskSummary {
	return TaskSummary{
		ID:        r.ID,
		URL:       r.URL,
		VideoID:   r.VideoID,
		Title:     nullStr(r.Title),
		Author:    nullStr(r.Author),
		Duration:  r.Duration.Int64,
		Thumbnail: nullStr(r.Thumbnail),
		Status:    r.Status,
		Stage:     nullStr(r.Stage),
		Progress:  r.Progress.Int64,
		Error:     nullStr(r.Error),
		NotesAt:   nullInt(r.NotesAt),
		Favorite:  r.Favorite.Valid && r.Favorite.Int64 != 0,
		CreatedAt: r.CreatedAt.Int64,
		UpdatedAt: r.UpdatedAt.Int64,
	}
}

func jsonOrNull(ns sql.NullString) json.RawMessage {
	if !ns.Valid || strings.TrimSpace(ns.String) == "" {
		return json.RawMessage("null")
	}
	if !json.Valid([]byte(ns.String)) {
		return json.RawMessage("null")
	}
	return json.RawMessage(ns.String)
}

func toDetail(r *TaskRow) *TaskDetail {
	d := &TaskDetail{
		TaskSummary: toSummary(r),
		Notes:       r.Notes.String,
		Chapters:    []Chapter{},
		Doc:         jsonOrNull(r.DocJSON),
		Quiz:        jsonOrNull(r.QuizJSON),
	}
	if r.MetaJSON.Valid && r.MetaJSON.String != "" {
		var meta struct {
			Chapters []Chapter `json:"chapters"`
		}
		if err := json.Unmarshal([]byte(r.MetaJSON.String), &meta); err == nil && meta.Chapters != nil {
			d.Chapters = meta.Chapters
		}
	}
	if r.TranscriptJSON.Valid && r.TranscriptJSON.String != "" {
		segments := json.RawMessage("[]")
		if json.Valid([]byte(r.TranscriptJSON.String)) {
			segments = json.RawMessage(r.TranscriptJSON.String)
		}
		d.Transcript = &Transcript{
			Lang:     nullStr(r.TranscriptLang),
			Source:   nullStr(r.TranscriptSource),
			Segments: segments,
		}
	}
	return d
}

// ListTasks 分页查询任务（按创建时间倒序）。
func (s *Store) ListTasks(page, limit int, favorite bool) (ListResult, error) {
	lim := limit
	if lim <= 0 {
		lim = 20
	}
	lim = min(100, max(1, lim))
	p := max(1, page)
	where := ""
	if favorite {
		where = "WHERE favorite = 1"
	}
	res := ListResult{Tasks: []TaskSummary{}, Page: p, Limit: lim}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM tasks ` + where).Scan(&res.Total); err != nil {
		return res, err
	}
	offset := (p - 1) * lim
	rows, err := s.db.Query(`SELECT `+selectColumns+` FROM tasks `+where+` ORDER BY created_at DESC LIMIT ? OFFSET ?`, lim, offset)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanRow(rows)
		if err != nil {
			return res, err
		}
		res.Tasks = append(res.Tasks, toSummary(r))
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	res.TotalPages = max(1, (res.Total+lim-1)/lim)
	return res, nil
}

// GetTask 查询任务详情，不存在返回 nil。
func (s *Store) GetTask(id string) (*TaskDetail, error) {
	r, err := s.GetTaskRow(id)
	if err != nil || r == nil {
		return nil, err
	}
	return toDetail(r), nil
}

// GetTaskRow 查询任务原始行，不存在返回 nil。
func (s *Store) GetTaskRow(id string) (*TaskRow, error) {
	row := s.db.QueryRow(`SELECT `+selectColumns+` FROM tasks WHERE id = ?`, id)
	r, err := scanRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

// ListByStatus 返回指定状态的任务 ID 列表。
func (s *Store) ListByStatus(status string) ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM tasks WHERE status = ?`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// CreateTask 插入排队中的新任务并返回详情。
func (s *Store) CreateTask(id, taskURL, videoID, title, thumbnail string) (*TaskDetail, error) {
	now := time.Now().UnixMilli()
	if title == "" {
		title = "视频 " + videoID
	}
	_, err := s.db.Exec(`INSERT INTO tasks (id, url, video_id, title, thumbnail, status, progress, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'queued', 0, ?, ?)`, id, taskURL, videoID, title, thumbnail, now, now)
	if err != nil {
		return nil, err
	}
	return s.GetTask(id)
}

// buildUpdate 按列白名单生成 SET 子句与参数（值为 nil 表示写入 NULL）。
func buildUpdate(fields map[string]any) (string, []any) {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if updatable[k] {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return "", nil
	}
	sort.Strings(keys)
	sets := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys))
	for _, k := range keys {
		sets = append(sets, k+" = ?")
		args = append(args, fields[k])
	}
	return strings.Join(sets, ", "), args
}

// UpdateTask 更新任务的若干字段（仅白名单列；值为 nil 表示写入 NULL）。
func (s *Store) UpdateTask(id string, fields map[string]any) error {
	setClause, args := buildUpdate(fields)
	if setClause == "" {
		return nil
	}
	args = append(args, id)
	_, err := s.db.Exec(`UPDATE tasks SET `+setClause+` WHERE id = ?`, args...)
	return err
}

// UpdateTaskIfStatus 仅当任务当前状态在 statuses 中时才更新字段，返回是否实际更新。
// 用于取消/完成等并发状态流转，避免已取消或已完成的状态被后到的写入覆盖。
func (s *Store) UpdateTaskIfStatus(id string, statuses []string, fields map[string]any) (bool, error) {
	setClause, args := buildUpdate(fields)
	if setClause == "" || len(statuses) == 0 {
		return false, nil
	}
	args = append(args, id)
	ph := make([]string, len(statuses))
	for i, st := range statuses {
		ph[i] = "?"
		args = append(args, st)
	}
	res, err := s.db.Exec(`UPDATE tasks SET `+setClause+` WHERE id = ? AND status IN (`+strings.Join(ph, ", ")+`)`, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SetFavorite 设置任务收藏状态。
func (s *Store) SetFavorite(id string, favorite bool) (bool, error) {
	v := 0
	if favorite {
		v = 1
	}
	res, err := s.db.Exec(`UPDATE tasks SET favorite = ? WHERE id = ?`, v, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteTask 删除任务。
func (s *Store) DeleteTask(id string) error {
	_, err := s.db.Exec(`DELETE FROM tasks WHERE id = ?`, id)
	return err
}

// GetSetting 读取一项设置，不存在时返回 ("", false, nil)。
func (s *Store) GetSetting(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// SetSettings 在一个事务中写入或更新多项设置。
func (s *Store) SetSettings(kv map[string]string) error {
	if len(kv) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for k, v := range kv {
		if _, err := tx.Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeleteSettings 删除指定设置项。
func (s *Store) DeleteSettings(keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	for _, k := range keys {
		if _, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, k); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
