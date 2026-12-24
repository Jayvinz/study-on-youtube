import fs from 'node:fs';
import path from 'node:path';
import { spawn } from 'node:child_process';
import { config } from './config.js';
import * as db from './db.js';
import { chatJson } from './llm.js';

// ── 任务队列：一次只跑一个任务，避免并发请求触发 YouTube 风控 ──
const queue = [];
let busy = false;
let current = null; // { id, controller }

function abortError() {
  const e = new Error('任务已取消');
  e.name = 'AbortError';
  return e;
}

function throwIfAborted(signal) {
  if (signal?.aborted) throw abortError();
}

export function enqueue(id) {
  if (!queue.includes(id)) queue.push(id);
  pump();
}

// 停止任务：排队中直接移出队列；运行中触发 AbortSignal 终止子进程与 LLM 请求
export function cancelTask(id) {
  const qi = queue.indexOf(id);
  if (qi >= 0) queue.splice(qi, 1);
  if (current && current.id === id) {
    current.controller.abort();
    return true;
  }
  return qi >= 0;
}

export function queueStatus() {
  return { running: current ? current.id : null, queued: queue.length };
}

async function pump() {
  if (busy) return;
  const id = queue.shift();
  if (!id) return;
  busy = true;
  const controller = new AbortController();
  current = { id, controller };
  try {
    await runTask(id, controller.signal);
  } catch (e) {
    if (!controller.signal.aborted) console.error('[pipeline] unexpected error', e);
  } finally {
    current = null;
    busy = false;
    pump();
  }
}

// ── 子进程与工具函数 ──
function killTree(p) {
  if (!p || p.exitCode !== null || p.killed) return;
  if (process.platform === 'win32') {
    try {
      spawn('taskkill', ['/pid', String(p.pid), '/T', '/F'], { windowsHide: true, stdio: 'ignore' });
    } catch { try { p.kill(); } catch {} }
    return;
  }
  try { p.kill('SIGTERM'); } catch {}
  const t = setTimeout(() => { try { p.kill('SIGKILL'); } catch {} }, 3000);
  t.unref?.();
}

function run(cmd, args, { timeout = 600000, signal } = {}) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(abortError());
    const p = spawn(cmd, args, { windowsHide: true });
    let out = '';
    let err = '';
    let settled = false;
    const finish = (fn, v) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      signal?.removeEventListener('abort', onAbort);
      fn(v);
    };
    const onAbort = () => { killTree(p); finish(reject, abortError()); };
    const timer = setTimeout(() => { killTree(p); finish(reject, new Error(`${path.basename(cmd)} 执行超时`)); }, timeout);
    signal?.addEventListener('abort', onAbort, { once: true });
    p.stdout.setEncoding('utf8');
    p.stderr.setEncoding('utf8');
    p.stdout.on('data', (d) => { out += d; });
    p.stderr.on('data', (d) => { err += d; });
    p.on('error', (e) => finish(reject, new Error(`无法启动 ${path.basename(cmd)}: ${e.message}`)));
    p.on('close', (code) => {
      if (signal?.aborted) return finish(reject, abortError());
      if (code === 0) return finish(resolve, out);
      const lines = (err || out).split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
      const msg = lines.filter((l) => /ERROR/i.test(l)).pop() || lines.pop() || `exit ${code}`;
      finish(reject, new Error(msg));
    });
  });
}

function ytdlp(extraArgs, url, signal) {
  const args = ['--no-warnings', '--no-playlist'];
  if (config.proxy) args.push('--proxy', config.proxy);
  return run(config.ytdlp, url ? [...args, ...extraArgs, url] : [...args, ...extraArgs], { signal });
}

function fmtTime(sec) {
  const s = Math.max(0, Math.floor(sec || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

function friendlyError(e) {
  const m = String(e?.message || e || '');
  if (/not a bot|Sign in to confirm|LOGIN_REQUIRED/i.test(m)) {
    return 'YouTube 判定当前代理 IP 需要登录验证。请把 Clash 的「🎬媒体解锁」分组切到可用节点（如 美国洛杉矶08）后点击重试。';
  }
  return m.slice(0, 500);
}

function pickThumbnail(meta, videoId) {
  if (meta.thumbnail) return meta.thumbnail;
  const thumbs = Array.isArray(meta.thumbnails) ? meta.thumbnails : [];
  const best = thumbs.slice().sort((a, b) => (b.width || 0) - (a.width || 0))[0];
  return best?.url || `https://i.ytimg.com/vi/${videoId}/hqdefault.jpg`;
}

// ── 字幕解析 ──
function parseJson3(text) {
  const j = JSON.parse(text);
  const events = (j.events || []).filter((e) => Array.isArray(e.segs));
  const segs = [];
  for (const e of events) {
    const t = e.segs.map((s) => s.utf8 || '').join('').replace(/\s+/g, ' ').trim();
    if (!t || /^\n+$/.test(t)) continue;
    const start = (e.tStartMs || 0) / 1000;
    const end = (e.tStartMs + (e.dDurationMs || 0)) / 1000;
    const prev = segs[segs.length - 1];
    if (prev && prev.text === t && start - prev.start < 1.5) continue;
    segs.push({ start, end, text: t });
  }
  for (let i = 0; i < segs.length; i++) {
    if (!(segs[i].end > segs[i].start)) segs[i].end = segs[i + 1]?.start ?? segs[i].start + 3;
  }
  return segs;
}

async function translateSegments(segments, onProgress, signal) {
  const BATCH = 50;
  const out = new Array(segments.length);
  for (let off = 0; off < segments.length; off += BATCH) {
    const batch = segments.slice(off, off + BATCH);
    const lines = batch.map((s, i) => ({ i, t: s.text }));
    const res = await chatJson([
      {
        role: 'system',
        content: '你是专业字幕翻译。把给出的每条英文字幕翻译成自然、准确、口语化的简体中文。不要合并、拆分或省略任何一条。只输出 JSON：{"lines":[{"i":编号,"zh":"译文"}]}。',
      },
      { role: 'user', content: JSON.stringify({ lines }) },
    ], { maxTokens: 16000, temperature: 0.2, signal });
    const map = new Map((res.lines || []).map((l) => [Number(l.i), String(l.zh || '').trim()]));
    batch.forEach((s, i) => {
      const zh = map.get(i);
      out[off + i] = { start: s.start, end: s.end, text: zh || s.text };
    });
    throwIfAborted(signal);
    onProgress?.((off + batch.length) / segments.length);
  }
  return out;
}

function langCandidates(meta) {
  const human = Object.keys(meta.subtitles || {});
  const autos = Object.keys(meta.automatic_captions || {});
  const zhOrder = ['zh-Hans', 'zh-CN', 'zh', 'zh-TW', 'zh-Hant'];
  const enOrder = ['en', 'en-US', 'en-GB', 'en-orig'];
  const orderZh = (arr) => [...zhOrder.filter((l) => arr.includes(l)), ...arr.filter((l) => /^zh/i.test(l) && !zhOrder.includes(l))];
  const orderEn = (arr) => [...enOrder.filter((l) => arr.includes(l)), ...arr.filter((l) => /^en/i.test(l) && !enOrder.includes(l))];
  const out = [];
  const add = (lang, source, zh) => {
    if (!out.some((c) => c.lang === lang)) out.push({ lang, source, zh });
  };
  for (const l of orderZh(human)) add(l, 'human', true);
  for (const l of orderZh(autos)) add(l, 'auto', true);
  for (const l of orderEn(human)) add(l, 'human', false);
  for (const l of orderEn(autos)) add(l, 'auto', false);
  for (const l of human) add(l, 'human', /^zh/i.test(l));
  for (const l of autos) add(l, 'auto', /^zh/i.test(l));
  return out;
}

async function fetchOneSubtitle(dir, metaFile, lang, signal) {
  const target = path.join(dir, `sub.${lang}.json3`);
  try { fs.rmSync(target, { force: true }); } catch {}
  try {
    await ytdlp([
      '--load-info-json', metaFile,
      '--skip-download', '--write-subs', '--write-auto-subs',
      '--sub-langs', lang, '--sub-format', 'json3', '--sleep-subtitles', '1',
      '-o', path.join(dir, 'sub.%(ext)s'),
    ], null, signal);
  } catch (e) { if (e?.name === 'AbortError') throw e; }
  try {
    if (fs.statSync(target).size > 20) return target;
  } catch {}
  return null;
}

async function fetchSubtitles(id, dir, metaFile, meta, onProgress, signal) {
  // 清掉旧字幕文件，避免重试时误用
  for (const f of fs.readdirSync(dir)) {
    if (/^sub\..+\.json3$/.test(f)) fs.rmSync(path.join(dir, f), { force: true });
  }
  const candidates = langCandidates(meta);
  let pick = null;
  for (const c of candidates.slice(0, 8)) {
    const file = await fetchOneSubtitle(dir, metaFile, c.lang, signal);
    if (file) { pick = { ...c, file }; break; }
  }
  // 429 偶尔是瞬时的：稍等后重试第一顺位
  if (!pick && candidates.length) {
    await new Promise((r) => setTimeout(r, 3000));
    for (const c of candidates.slice(0, 2)) {
      const file = await fetchOneSubtitle(dir, metaFile, c.lang, signal);
      if (file) { pick = { ...c, file }; break; }
    }
  }
  if (!pick) throw new Error('该视频没有可用字幕（人工/自动字幕均获取失败）');

  const segments = parseJson3(fs.readFileSync(pick.file, 'utf8'));
  if (!segments.length) throw new Error(`字幕文件为空：${pick.lang}`);
  if (pick.zh) {
    return { lang: pick.lang, source: pick.source, segments };
  }
  const translated = await translateSegments(segments, onProgress, signal);
  return { lang: 'zh-Hans', source: 'translated', originalLang: pick.lang, segments: translated };
}

// ── 预习文稿 / 测验 ──
function transcriptText(segments) {
  const text = segments.map((s) => `[${fmtTime(s.start)}] ${s.text}`).join('\n');
  if (text.length <= 45000) return text;
  return text.slice(0, 25000) + '\n[...中间部分省略...]\n' + text.slice(-20000);
}

async function generateDoc({ title, author, duration, chapters, segments }, signal) {
  const chapterLines = chapters.length
    ? chapters.map((c) => `${fmtTime(c.time)} ${c.title}`).join('\n')
    : '（无章节信息，请依据字幕内容自行划分）';
  const want = Math.min(Math.max(chapters.length || 6, 4), 8);
  const res = await chatJson([
    {
      role: 'system',
      content: '你是资深视频学习教练，擅长把长视频浓缩成高质量的课前预习材料。只输出 JSON 对象，不要 markdown 代码块。',
    },
    {
      role: 'user',
      content: `根据下面的 YouTube 视频信息和带时间戳的中文字幕稿，写一份中文「预习文稿」：学习者在看视频前阅读，就能抓住主线、关键概念与看点，并带着问题观看。

视频标题：${title}
作者：${author}
时长：${fmtTime(duration)}
章节：
${chapterLines}

字幕稿：
${transcriptText(segments)}

输出 JSON 结构：
{"intro":"2-3 句总览：视频讲什么、为什么值得看","sections":[{"heading":"小标题","time":起始秒数(整数),"summary":"3-5 句：这一部分讲了什么、逻辑如何推进","points":["要点1","要点2","要点3"],"terms":[{"term":"术语/概念","desc":"一句话解释"}],"question":"观看这一部分时可以思考的问题"}]}

要求：
1. 共 ${want} 个 section，严格按视频时间顺序；time 必须是秒数（整数），尽量对齐上面给出的章节起点或字幕时间。
2. 每个 section 的 points 给 2-4 条；terms 给 1-4 个该部分最值得先认识的概念（没有可不给）；question 给 1 个思考题。
3. 全部用简体中文；专业术语可保留英文原名并附中文。
4. 只总结字幕稿里出现的内容，不要编造视频之外的事实。`,
    },
  ], { maxTokens: 12000, temperature: 0.4, signal });

  const durationCap = Math.max(10, duration || 10);
  const sections = (Array.isArray(res.sections) ? res.sections : []).map((s) => ({
    heading: String(s.heading || '').trim() || '要点',
    time: Math.min(Math.max(0, Math.round(Number(s.time) || 0)), durationCap),
    summary: String(s.summary || '').trim(),
    points: (Array.isArray(s.points) ? s.points : []).map((p) => String(p).trim()).filter(Boolean).slice(0, 8),
    terms: (Array.isArray(s.terms) ? s.terms : [])
      .map((t) => ({ term: String(t?.term || '').trim(), desc: String(t?.desc || '').trim() }))
      .filter((t) => t.term).slice(0, 8),
    question: String(s.question || '').trim(),
  })).filter((s) => s.summary || s.points.length);

  if (!sections.length) throw new Error('预习文稿生成失败：模型未返回有效章节');
  sections.sort((a, b) => a.time - b.time);
  return { intro: String(res.intro || '').trim(), sections };
}

async function generateQuiz(segments, signal) {
  const res = await chatJson([
    {
      role: 'system',
      content: '你是严谨的测验出题人。只输出 JSON 对象，不要 markdown 代码块。',
    },
    {
      role: 'user',
      content: `根据下面的视频字幕稿，出 6 道中文单选题（若字幕内容确实很少，可少出几道），考查对核心概念、原理和逻辑的理解，不要考细枝末节，不要照抄原句。

输出 JSON 结构：
{"questions":[{"question":"题干","options":["选项A","选项B","选项C","选项D"],"answer":正确选项下标(0-3 的整数),"explanation":"为什么选这个、其他选项错在哪"}]}

字幕稿：
${transcriptText(segments)}`,
    },
  ], { maxTokens: 10000, temperature: 0.4, signal });

  const questions = (Array.isArray(res.questions) ? res.questions : []).map((q) => {
    const options = (Array.isArray(q.options) ? q.options : []).map((o) => String(o).trim()).filter(Boolean).slice(0, 6);
    let answer = Number(q.answer);
    if (!Number.isInteger(answer) || answer < 0 || answer >= options.length) answer = 0;
    return {
      question: String(q.question || '').trim(),
      options,
      answer,
      explanation: String(q.explanation || '').trim(),
    };
  }).filter((q) => q.question && q.options.length >= 2).slice(0, 8);

  if (!questions.length) throw new Error('测验题生成失败：题目数量不足');
  return { questions };
}

// ── 配图：按预习文稿每个 section 的起始时间抽帧 ──
async function extractFrames(id, dir, videoPath, sections, duration, signal) {
  const frames = [];
  if (!videoPath || !fs.existsSync(videoPath) || fs.statSync(videoPath).size < 10000) return frames;
  for (let i = 0; i < sections.length && frames.length < 8; i++) {
    const t = Math.max(0, sections[i].time || 0);
    const end = Math.max(0.5, (duration || t + 2) - 0.5);
    let image = null;
    // 开头可能是黑场，首帧太小就往后挪 2 秒再取
    for (const at of [t, Math.min(t + 2, end)]) {
      const out = path.join(dir, `frame-${frames.length}.jpg`);
      try {
        await run(config.ffmpeg, [
          '-y', '-loglevel', 'error', '-ss', String(at), '-i', videoPath,
          '-frames:v', '1', '-vf', 'scale=640:-2', '-q:v', '4', out,
        ], { timeout: 60000, signal });
        if (fs.existsSync(out) && fs.statSync(out).size > 2000) {
          image = `/media/${id}/frame-${frames.length}.jpg`;
          break;
        }
      } catch (e) {
        if (e?.name === 'AbortError') throw e;
        console.warn('[frames]', e.message);
      }
      try { fs.rmSync(out, { force: true }); } catch {}
    }
    if (image) {
      frames.push({ time: t, image });
      sections[i].image = image;
    }
  }
  return frames;
}

// ── 主流程 ──
async function runTask(id, signal) {
  const row = db.getTaskRow(id);
  if (!row) return;
  const dir = path.join(config.mediaDir, id);
  fs.mkdirSync(dir, { recursive: true });
  const videoPath = path.join(dir, 'video.mp4');
  const url = row.url;

  try {
    throwIfAborted(signal);
    db.updateTask(id, { status: 'running', stage: '获取视频信息', progress: 5, error: null });

    const rawMeta = await ytdlp(['-J'], url, signal);
    throwIfAborted(signal);
    let meta;
    try { meta = JSON.parse(rawMeta); } catch { throw new Error('无法解析 yt-dlp 返回的视频信息'); }

    const metaFile = path.join(dir, 'meta.json');
    fs.writeFileSync(metaFile, rawMeta);
    const duration = Math.round(meta.duration || 0);
    const chapters = (meta.chapters || [])
      .map((c) => ({ time: Math.round(c.start_time), title: String(c.title || '').trim() }))
      .filter((c) => c.time >= 0 && c.time < Math.max(duration, 1));
    const thumbnail = pickThumbnail(meta, row.video_id);
    const metaOut = {
      chapters,
      description: String(meta.description || '').slice(0, 4000),
      subtitles: Object.keys(meta.subtitles || {}),
      automaticCaptions: Object.keys(meta.automatic_captions || {}),
    };
    db.updateTask(id, {
      title: meta.title || row.title,
      author: meta.uploader || meta.channel || '',
      duration,
      thumbnail,
      meta_json: JSON.stringify(metaOut),
      stage: '下载字幕',
      progress: 15,
    });

    // 字幕：优先中文字幕，没有则把英文字幕翻译成中文
    db.updateTask(id, { stage: '下载字幕', progress: 15 });
    const transcript = await fetchSubtitles(id, dir, metaFile, meta, (ratio) => {
      db.updateTask(id, { stage: '翻译字幕为中文', progress: 15 + Math.round(ratio * 25) });
    }, signal);
    throwIfAborted(signal);
    db.updateTask(id, {
      transcript_json: JSON.stringify(transcript.segments),
      transcript_lang: transcript.lang,
      transcript_source: transcript.source,
      stage: '下载视频用于抽帧',
      progress: 45,
    });

    // 下载低清视频用于抽帧（失败不阻塞文稿生成）
    if (!fs.existsSync(videoPath) || fs.statSync(videoPath).size < 10000) {
      try {
        await ytdlp([
          '-f', 'bestvideo[height<=360][ext=mp4][vcodec^=avc1]+bestaudio[ext=m4a]/bv*[height<=360][ext=mp4]+ba[ext=m4a]/b[height<=360]',
          '--merge-output-format', 'mp4',
          '-o', videoPath,
        ], url, signal);
      } catch (e) {
        if (e?.name === 'AbortError') throw e;
        console.warn('[video] 下载失败，跳过抽帧：', e.message);
      }
    }
    throwIfAborted(signal);

    db.updateTask(id, { stage: '生成预习文稿', progress: 55 });
    const doc = await generateDoc({
      title: meta.title || row.title,
      author: meta.uploader || '',
      duration,
      chapters,
      segments: transcript.segments,
    }, signal);
    throwIfAborted(signal);
    db.updateTask(id, { stage: '抽取配图', progress: 72 });
    doc.frames = await extractFrames(id, dir, videoPath, doc.sections, duration, signal);
    throwIfAborted(signal);
    doc.thumbnail = thumbnail;
    db.updateTask(id, { doc_json: JSON.stringify(doc), stage: '生成测验题', progress: 82 });

    const quiz = await generateQuiz(transcript.segments, signal);
    throwIfAborted(signal);
    db.updateTask(id, {
      quiz_json: JSON.stringify(quiz),
      status: 'ready',
      stage: '完成',
      progress: 100,
      error: null,
    });
  } catch (e) {
    if (signal?.aborted || e?.name === 'AbortError') {
      console.log('[pipeline] task cancelled', id);
      const latest = db.getTaskRow(id);
      if (latest && (latest.status === 'running' || latest.status === 'queued')) {
        db.updateTask(id, { status: 'cancelled', stage: '已取消', error: null });
      }
      return;
    }
    console.error('[pipeline] task failed', id, e?.message);
    db.updateTask(id, { status: 'error', error: friendlyError(e) });
  }
}
