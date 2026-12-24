import fs from 'node:fs';
import path from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { config } from './config.js';

fs.mkdirSync(config.dataDir, { recursive: true });
fs.mkdirSync(config.mediaDir, { recursive: true });

const db = new DatabaseSync(path.join(config.dataDir, 'studytube.db'));
db.exec('PRAGMA journal_mode = WAL;');
db.exec(`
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
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
  );
`);

// 旧库安全升级：补 favorite 列（默认 0），不丢已有任务/笔记/字幕
const taskColumns = new Set(db.prepare('PRAGMA table_info(tasks)').all().map((c) => c.name));
if (!taskColumns.has('favorite')) {
  db.exec('ALTER TABLE tasks ADD COLUMN favorite INTEGER NOT NULL DEFAULT 0');
}

const UPDATABLE = new Set([
  'title', 'author', 'duration', 'thumbnail', 'status', 'stage', 'progress', 'error',
  'notes', 'notes_at', 'transcript_json', 'transcript_lang', 'transcript_source',
  'doc_json', 'quiz_json', 'meta_json', 'updated_at',
]);

const json = (s, fallback = null) => {
  if (!s) return fallback;
  try { return JSON.parse(s); } catch { return fallback; }
};

function toSummary(row) {
  return {
    id: row.id,
    url: row.url,
    videoId: row.video_id,
    title: row.title,
    author: row.author,
    duration: row.duration,
    thumbnail: row.thumbnail,
    status: row.status,
    stage: row.stage,
    progress: row.progress,
    error: row.error,
    notesAt: row.notes_at,
    favorite: !!row.favorite,
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  };
}

function toDetail(row) {
  const meta = json(row.meta_json, {});
  const transcript = row.transcript_json
    ? { lang: row.transcript_lang, source: row.transcript_source, segments: json(row.transcript_json, []) }
    : null;
  return {
    ...toSummary(row),
    notes: row.notes,
    chapters: meta.chapters || [],
    transcript,
    doc: json(row.doc_json),
    quiz: json(row.quiz_json),
  };
}

export function ping() {
  db.prepare('SELECT 1').get();
  return true;
}

export function listTasks({ page = 1, limit = 20, favorite = false } = {}) {
  const lim = Math.min(100, Math.max(1, Math.floor(Number(limit) || 20)));
  const p = Math.max(1, Math.floor(Number(page) || 1));
  const where = favorite ? 'WHERE favorite = 1' : '';
  const total = db.prepare(`SELECT COUNT(*) AS n FROM tasks ${where}`).get().n;
  const offset = (p - 1) * lim;
  const tasks = db.prepare(`SELECT * FROM tasks ${where} ORDER BY created_at DESC LIMIT ? OFFSET ?`).all(lim, offset).map(toSummary);
  return { tasks, page: p, limit: lim, total, totalPages: Math.max(1, Math.ceil(total / lim)) };
}

export function setFavorite(id, favorite) {
  const r = db.prepare('UPDATE tasks SET favorite = ? WHERE id = ?').run(favorite ? 1 : 0, id);
  return r.changes > 0;
}

export function getTask(id) {
  const row = db.prepare('SELECT * FROM tasks WHERE id = ?').get(id);
  return row ? toDetail(row) : null;
}

export function getTaskRow(id) {
  return db.prepare('SELECT * FROM tasks WHERE id = ?').get(id) || null;
}

export function listByStatus(status) {
  return db.prepare('SELECT id FROM tasks WHERE status = ?').all(status).map((r) => r.id);
}

export function createTask({ id, url, videoId, title, thumbnail }) {
  const now = Date.now();
  db.prepare(`
    INSERT INTO tasks (id, url, video_id, title, thumbnail, status, progress, created_at, updated_at)
    VALUES (?, ?, ?, ?, ?, 'queued', 0, ?, ?)
  `).run(id, url, videoId, title || `视频 ${videoId}`, thumbnail || '', now, now);
  return getTask(id);
}

export function updateTask(id, fields) {
  const keys = Object.keys(fields).filter((k) => UPDATABLE.has(k));
  if (!keys.length) return;
  const values = keys.map((k) => (fields[k] === undefined ? null : fields[k]));
  db.prepare(`UPDATE tasks SET ${keys.map((k) => `${k} = ?`).join(', ')} WHERE id = ?`).run(...values, id);
}

export function deleteTask(id) {
  db.prepare('DELETE FROM tasks WHERE id = ?').run(id);
}
