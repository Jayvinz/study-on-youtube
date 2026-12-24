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

export function listTasks() {
  return db.prepare('SELECT * FROM tasks ORDER BY created_at DESC').all().map(toSummary);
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
