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

function sleep(ms, signal) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(abortError());
    const onAbort = () => { clearTimeout(t); reject(abortError()); };
    const t = setTimeout(() => { signal?.removeEventListener('abort', onAbort); resolve(); }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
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

function run(cmd, args, { timeout = 600000, signal, env, includeStderr = false } = {}) {
  return new Promise((resolve, reject) => {
    if (signal?.aborted) return reject(abortError());
    const p = spawn(cmd, args, { windowsHide: true, ...(env ? { env: { ...process.env, ...env } } : {}) });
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
    const timer = timeout > 0
      ? setTimeout(() => { killTree(p); finish(reject, new Error(`${path.basename(cmd)} 执行超时`)); }, timeout)
      : null;
    signal?.addEventListener('abort', onAbort, { once: true });
    p.stdout.setEncoding('utf8');
    p.stderr.setEncoding('utf8');
    p.stdout.on('data', (d) => { out += d; });
    p.stderr.on('data', (d) => { err += d; });
    p.on('error', (e) => finish(reject, new Error(`无法启动 ${path.basename(cmd)}: ${e.message}`)));
    p.on('close', (code) => {
      if (signal?.aborted) return finish(reject, abortError());
      if (code === 0) return finish(resolve, includeStderr ? out + err : out);
      const lines = (err || out).split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
      const msg = lines.filter((l) => /ERROR/i.test(l)).pop() || lines.pop() || `exit ${code}`;
      finish(reject, new Error(msg));
    });
  });
}

// ── yt-dlp 调用：只取元数据/章节与最佳音轨（不下完整视频）──
function ytdlpBaseArgs() {
  const args = ['--no-warnings', '--no-playlist'];
  // 仅在 cookies 文件真实存在时传参；不存在则明确不传（避免 yt-dlp 报错）
  if (config.cookieFile && fs.existsSync(config.cookieFile)) args.push('--cookies', config.cookieFile);
  // n-challenge 求解需要 JS 运行时（bun / deno / node≥23.5）
  if (config.jsRuntime) args.push('--js-runtimes', config.jsRuntime);
  return args;
}

function isProxyRetryable(e) {
  const m = String(e?.message || e || '');
  return /sign in to confirm|not a bot|login_required|connection reset|connection refused|timed out|timeout|tunnel connection failed|proxy|transporterror|unable to download|failed to resolve|eof occurred|ssl|network is unreachable|broken pipe|unable to connect/i.test(m);
}

// 按候选代理依次尝试；bot-check / 网络错误自动切下一个，AbortSignal 立即终止
async function ytdlp(extraArgs, url, signal) {
  const base = ytdlpBaseArgs();
  const candidates = config.proxies.length ? config.proxies : [''];
  let lastErr;
  for (let i = 0; i < candidates.length; i++) {
    throwIfAborted(signal);
    const proxy = candidates[i];
    const args = [...base];
    if (proxy) args.push('--proxy', proxy);
    args.push(...extraArgs);
    if (url) args.push(url);
    try {
      return await run(config.ytdlp, args, { signal });
    } catch (e) {
      lastErr = e;
      if (e?.name === 'AbortError' || signal?.aborted) throw e;
      if (!isProxyRetryable(e) || i === candidates.length - 1) throw e;
      console.warn(`[yt-dlp] 代理候选 #${i + 1} 失败（${String(e?.message || e).slice(0, 160)}），切换到下一个代理重试`);
    }
  }
  throw lastErr;
}

function pickThumbnail(meta, videoId) {
  if (meta.thumbnail) return meta.thumbnail;
  const thumbs = Array.isArray(meta.thumbnails) ? meta.thumbnails : [];
  const best = thumbs.slice().sort((a, b) => (b.width || 0) - (a.width || 0))[0];
  return best?.url || `https://i.ytimg.com/vi/${videoId}/hqdefault.jpg`;
}

function findAudioSource(dir) {
  if (!fs.existsSync(dir)) return null;
  const f = fs.readdirSync(dir)
    .filter((n) => /^audio-src\.[a-z0-9]{2,5}$/i.test(n))
    .map((n) => path.join(dir, n))
    .filter((p) => { try { return fs.statSync(p).size > 1000; } catch { return false; } })
    .sort((a, b) => fs.statSync(b).size - fs.statSync(a).size)[0];
  return f || null;
}

// ── 语音识别 provider：local（默认 faster-whisper CPU）| siliconflow（Plan B 云端分片）| modelscope-studio ──
function parseAsrOutput(out, fallbackLang) {
  let parsed;
  try {
    const start = out.indexOf('{');
    const end = out.lastIndexOf('}');
    parsed = JSON.parse(start >= 0 && end > start ? out.slice(start, end + 1) : out);
  } catch {
    throw new Error('语音识别输出无法解析');
  }
  const segments = (Array.isArray(parsed.segments) ? parsed.segments : [])
    .map((s) => ({
      start: Math.max(0, Number(s.start) || 0),
      end: Math.max(0, Number(s.end) || 0),
      text: String(s.text || '').trim(),
    }))
    .filter((s) => s.text);
  if (!segments.length) throw new Error('语音识别未得到任何字幕内容');
  for (let i = 0; i < segments.length; i++) {
    if (!(segments[i].end > segments[i].start)) segments[i].end = segments[i + 1]?.start ?? segments[i].start + 3;
  }
  return {
    language: String(parsed.language || fallbackLang || '').trim(),
    duration: Number(parsed.duration) || 0,
    segments,
  };
}

async function runAsrLocal(audioPath, signal) {
  const { python, script, model, lang, modelDir, computeType, threads } = config.asr;
  fs.mkdirSync(modelDir, { recursive: true });
  const args = [script, audioPath, '--model', model, '--model-dir', modelDir, '--compute-type', computeType];
  if (lang && lang.toLowerCase() !== 'auto') args.push('--language', lang);
  if (threads > 0) args.push('--threads', String(threads));
  // 不设固定超时：长视频 CPU 识别耗时不可预估，由取消机制负责终止
  const out = await run(python, args, { timeout: 0, signal });
  return parseAsrOutput(out, lang);
}

// ── Plan B：SiliconFlow 云端 ASR（长音频分片上传；默认 ASR_PROVIDER=local 时不启用）──
function cleanAsrText(value) {
  return String(value || '')
    .replace(/[\p{Extended_Pictographic}\u{FE0F}\u{200D}\u{20E3}]/gu, '')
    .replace(/\s+/g, ' ')
    .trim();
}

// 云端 ASR 返回的语言可能写成 Chinese/English，统一成 zh / en 等，便于 isChineseLang 判断
function normalizeAsrLanguage(value) {
  const v = String(value || '').trim().toLowerCase();
  if (!v || v === 'unknown' || v === 'auto') return '';
  const map = {
    chinese: 'zh', mandarin: 'zh', cantonese: 'yue', english: 'en', japanese: 'ja', korean: 'ko',
    french: 'fr', german: 'de', spanish: 'es', russian: 'ru', italian: 'it', portuguese: 'pt', arabic: 'ar',
  };
  return map[v] || v;
}

// 云端模型通常只返回整块纯文本（没有句级时间戳）：按句切分，超长句在逗号/空格处再切（≤90 字符）
function splitAsrSentences(text) {
  const out = [];
  const sentences = String(text || '')
    .split(/(?<=[.!?。！？；;…])\s*/)
    .map((s) => s.trim())
    .filter(Boolean);
  for (const sentence of sentences) {
    if (sentence.length <= 90) { out.push(sentence); continue; }
    let rest = sentence;
    while (rest.length > 90) {
      const window = rest.slice(0, 90);
      let cut = Math.max(window.lastIndexOf('，'), window.lastIndexOf(','), window.lastIndexOf(' '), window.lastIndexOf('、'));
      if (cut < 30) cut = 90;
      out.push(rest.slice(0, cut).trim());
      rest = rest.slice(cut).trim();
    }
    if (rest) out.push(rest);
  }
  return out;
}

function buildSiliconflowMultipart(chunkPath, audio, fields) {
  const boundary = `----ytstudy${Date.now().toString(16)}${Math.random().toString(16).slice(2)}`;
  const parts = [];
  for (const [name, value] of fields) {
    parts.push(Buffer.from(`--${boundary}\r\nContent-Disposition: form-data; name="${name}"\r\n\r\n${value}\r\n`));
  }
  parts.push(Buffer.from(`--${boundary}\r\nContent-Disposition: form-data; name="file"; filename="${path.basename(chunkPath)}"\r\nContent-Type: audio/mpeg\r\n\r\n`));
  parts.push(audio);
  parts.push(Buffer.from(`\r\n--${boundary}--\r\n`));
  return { boundary, body: Buffer.concat(parts) };
}

async function siliconflowTranscribeChunk(chunk, index, jobSignal, parentSignal) {
  const { apiKey, baseUrl, maxAttempts, timeoutMs, model } = config.asr.siliconflow;
  const audio = fs.readFileSync(chunk.path);
  const fields = [['model', model], ['response_format', 'verbose_json']];
  if (config.asr.lang && config.asr.lang.toLowerCase() !== 'auto') fields.push(['language', config.asr.lang]);
  const { boundary, body } = buildSiliconflowMultipart(chunk.path, audio, fields);
  const request = async () => {
    const res = await fetch(`${baseUrl}/audio/transcriptions`, {
      method: 'POST',
      headers: {
        authorization: `Bearer ${apiKey}`,
        'content-type': `multipart/form-data; boundary=${boundary}`,
      },
      body,
      signal: AbortSignal.any([AbortSignal.timeout(timeoutMs), jobSignal]),
    });
    const text = await res.text();
    if (!res.ok) {
      let msg = text.slice(0, 300);
      try {
        const j = JSON.parse(text);
        msg = j.message || j.error?.message || j.error || msg;
      } catch {}
      const err = new Error(`SiliconFlow ASR HTTP ${res.status}: ${String(msg).slice(0, 300)}`);
      err.retryable = res.status === 429 || res.status >= 500;
      const ra = res.headers.get('retry-after');
      if (ra && /^\d+$/.test(ra.trim())) err.retryAfterMs = Number(ra.trim()) * 1000;
      throw err;
    }
    try {
      return JSON.parse(text);
    } catch {
      const err = new Error('SiliconFlow ASR 返回无法解析');
      err.retryable = true;
      throw err;
    }
  };
  let lastErr;
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    throwIfAborted(parentSignal);
    if (jobSignal?.aborted) throw abortError();
    try {
      return await request();
    } catch (e) {
      lastErr = e;
      if (parentSignal?.aborted || jobSignal?.aborted || e?.name === 'AbortError') throw abortError();
      // 网络错误（fetch 抛 TypeError）按可重试处理；HTTP 错误由 retryable 标记
      const retryable = e?.retryable !== undefined ? e.retryable : true;
      if (!retryable || attempt >= maxAttempts) throw e;
      const waitMs = e?.retryAfterMs || Math.min(8000, 700 * 2 ** (attempt - 1));
      console.warn(`[siliconflow] 第 ${index + 1} 片第 ${attempt} 次请求失败（${String(e?.message || e).slice(0, 120)}），${waitMs}ms 后重试`);
      await sleep(waitMs, jobSignal);
    }
  }
  throw lastErr;
}

// 读取音频时长（秒）：解析 ffmpeg -i 输出里的 Duration
async function probeAudioDuration(audioPath, signal) {
  try {
    const out = await run(config.ffmpeg, ['-hide_banner', '-i', audioPath, '-f', 'null', '-'], { timeout: 60000, signal, includeStderr: true });
    const m = /Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)/.exec(out);
    if (m) return Number(m[1]) * 3600 + Number(m[2]) * 60 + Number(m[3]);
  } catch (e) {
    if (e?.name === 'AbortError' || signal?.aborted) throw e;
  }
  return 0;
}

// 在每片目标分界点附近找最安静的时刻作为切点，避免把单词从中间切开
async function pickChunkCuts(audioPath, totalDuration, chunkSec, signal) {
  const fixed = [];
  for (let t = chunkSec; t <= totalDuration - 10; t += chunkSec) fixed.push(Number(t.toFixed(3)));
  if (!fixed.length) return fixed;
  const silences = [];
  try {
    const out = await run(config.ffmpeg, [
      '-hide_banner', '-nostats', '-i', audioPath,
      '-af', 'silencedetect=noise=-35dB:d=0.25', '-f', 'null', '-',
    ], { timeout: 300000, signal, includeStderr: true });
    for (const raw of out.split(/\r?\n/)) {
      const line = raw.trim();
      const mStart = /silence_start:\s*(-?[\d.]+)/.exec(line);
      if (mStart) { silences.push({ start: Math.max(0, Number(mStart[1])), end: null }); continue; }
      const mEnd = /silence_end:\s*([\d.]+)/.exec(line);
      if (mEnd && silences.length && silences[silences.length - 1].end === null) silences[silences.length - 1].end = Number(mEnd[1]);
    }
  } catch (e) {
    if (e?.name === 'AbortError' || signal?.aborted) throw e;
    console.warn('[siliconflow] 静音检测失败，改用固定分片：', String(e?.message || e).slice(0, 160));
    return fixed;
  }
  const radius = Math.min(20, chunkSec / 3);
  const cuts = [];
  for (const target of fixed) {
    let best = null;
    for (const s of silences) {
      if (s.end === null) continue;
      const mid = (s.start + s.end) / 2;
      if (Math.abs(mid - target) <= radius && (best === null || Math.abs(mid - target) < Math.abs(best - target))) best = mid;
    }
    const cut = Number((best !== null ? best : target).toFixed(3));
    const prev = cuts.length ? cuts[cuts.length - 1] : 0;
    if (cut - prev >= 15 && totalDuration - cut >= 5) cuts.push(cut);
  }
  return cuts;
}

async function runAsrSiliconflow(audioPath, signal, onProgress) {
  const { apiKey, chunkSec, concurrency } = config.asr.siliconflow;
  if (!apiKey) throw new Error('ASR_PROVIDER=siliconflow 需要设置 SILICONFLOW_API_KEY（Plan B 云端分片识别）');
  const dir = path.dirname(audioPath);
  for (const f of fs.readdirSync(dir)) {
    if (/^asr-chunk-\d+\.mp3$/.test(f)) fs.rmSync(path.join(dir, f), { force: true });
  }
  const totalDuration = await probeAudioDuration(audioPath, signal);
  const cuts = totalDuration > 0 ? await pickChunkCuts(audioPath, totalDuration, chunkSec, signal) : [];
  const pattern = path.join(dir, 'asr-chunk-%03d.mp3');
  // 分片为 16k mono 32kbps mp3（每分钟约 240KB，远低于接口大小限制）
  const segArgs = cuts.length
    ? ['-f', 'segment', '-segment_times', cuts.join(','), '-reset_timestamps', '1']
    : ['-f', 'segment', '-segment_time', String(chunkSec), '-reset_timestamps', '1'];
  await run(config.ffmpeg, [
    '-y', '-loglevel', 'error', '-i', audioPath,
    ...segArgs,
    '-ac', '1', '-ar', '16000', '-b:a', '32k', pattern,
  ], { timeout: 600000, signal });
  const files = fs.readdirSync(dir).filter((f) => /^asr-chunk-\d+\.mp3$/.test(f)).sort();
  if (!files.length) throw new Error('音频切分失败');
  const offsets = cuts.length ? [0, ...cuts] : files.map((_, i) => i * chunkSec);
  const chunks = files.map((f, i) => ({ path: path.join(dir, f), offset: offsets[i] ?? i * chunkSec }));

  const results = new Array(chunks.length);
  const job = new AbortController();
  const onParentAbort = () => job.abort();
  signal?.addEventListener('abort', onParentAbort, { once: true });
  let next = 0;
  let done = 0;
  let firstErr = null;
  const worker = async () => {
    while (true) {
      if (signal?.aborted) throw abortError();
      if (job.signal.aborted) return;
      const idx = next++;
      if (idx >= chunks.length) return;
      try {
        results[idx] = await siliconflowTranscribeChunk(chunks[idx], idx, job.signal, signal);
        done++;
        onProgress?.(done / chunks.length);
      } catch (e) {
        if (!firstErr) firstErr = e;
        job.abort();
        throw e;
      }
    }
  };
  try {
    await Promise.all(Array.from({ length: Math.min(concurrency, chunks.length) }, () => worker()));
  } catch (e) {
    if (signal?.aborted) throw abortError();
    throw firstErr || e;
  } finally {
    signal?.removeEventListener('abort', onParentAbort);
  }

  const segments = [];
  let detectedLang = '';
  const addRangeSegments = (text, start, end) => {
    const parts = splitAsrSentences(text);
    const range = Math.max(0.05, end - start);
    const total = parts.reduce((n, p) => n + p.length, 0) || 1;
    let consumed = 0;
    let cursor = Number(start.toFixed(2));
    for (let p = 0; p < parts.length; p++) {
      const part = parts[p];
      consumed += part.length;
      const isLast = p === parts.length - 1;
      const rawEnd = isLast ? start + range : start + (consumed / total) * range;
      const segEnd = Number(Math.max(cursor + 0.05, rawEnd).toFixed(2));
      segments.push({ start: cursor, end: segEnd, text: part });
      cursor = segEnd;
    }
  };
  for (let i = 0; i < chunks.length; i++) {
    const data = results[i] || {};
    const offset = chunks[i].offset;
    if (!detectedLang) detectedLang = normalizeAsrLanguage(data.language);
    const chunkEnd = offset + Math.max(1, Math.min(Number(data.duration) || chunkSec, chunkSec));
    const items = Array.isArray(data.segments) ? data.segments : [];
    let added = 0;
    for (const s of items) {
      const text = cleanAsrText(s?.text || s?.refined_text || s?.raw_text);
      if (!text) continue;
      const start = offset + Math.max(0, Number(s.start) || 0);
      const end = offset + Math.max(0, Number(s.end) || 0);
      addRangeSegments(text, start, end > start ? end : Math.min(chunkEnd, start + 1));
      added++;
    }
    if (!added) {
      // 仅有整段 text（没有 segments）：在分片范围内按句切分、按字符占比估算时间戳
      const text = cleanAsrText(data.text);
      if (text) addRangeSegments(text, offset, chunkEnd);
    }
  }
  if (!segments.length) throw new Error('SiliconFlow 语音识别未得到任何字幕内容');
  segments.sort((a, b) => a.start - b.start);
  const lang = config.asr.lang && config.asr.lang.toLowerCase() !== 'auto' ? config.asr.lang : detectedLang;
  return {
    language: lang,
    duration: totalDuration || Math.max(...segments.map((s) => s.end)),
    segments,
  };
}

async function runAsrModelscope(audioPath, signal) {
  const { python, lang, modelscope } = config.asr;
  if (!modelscope.token) throw new Error('ASR_PROVIDER=modelscope-studio 需要设置 MODELSCOPE_API_TOKEN');
  const args = [modelscope.script, audioPath, '--base-url', modelscope.baseUrl];
  if (lang && lang.toLowerCase() !== 'auto') args.push('--language', lang);
  if (modelscope.asrApi) args.push('--asr-api', modelscope.asrApi);
  if (modelscope.srtApi) args.push('--srt-api', modelscope.srtApi);
  // token 仅通过进程环境传递，不出现在命令行参数/日志里
  const out = await run(python, args, { timeout: 0, signal, env: { MODELSCOPE_API_TOKEN: modelscope.token } });
  return parseAsrOutput(out, lang);
}

async function runAsr(audioPath, signal, onProgress) {
  const provider = config.asr.provider;
  if (provider === 'local') return runAsrLocal(audioPath, signal);
  if (provider === 'siliconflow') {
    try {
      return await runAsrSiliconflow(audioPath, signal, onProgress);
    } catch (e) {
      if (signal?.aborted || e?.name === 'AbortError') throw e;
      if (!config.asr.localFallback) throw e;
      const cloudMsg = String(e?.message || e).slice(0, 300);
      console.warn(`[asr] 云端分片识别失败，自动回退本地 faster-whisper 兜底：${cloudMsg}`);
      onProgress?.(0);
      const started = Date.now();
      try {
        const local = await runAsrLocal(audioPath, signal);
        console.log(`[asr] 本地兜底识别成功（${local.segments.length} 段，耗时 ${((Date.now() - started) / 1000).toFixed(1)}s）`);
        return local;
      } catch (e2) {
        if (signal?.aborted || e2?.name === 'AbortError') throw e2;
        throw new Error(`云端 ASR 失败（${cloudMsg}）；本地 ASR 兜底也失败（${String(e2?.message || e2).slice(0, 200)}）`);
      }
    }
  }
  if (provider === 'modelscope-studio') return runAsrModelscope(audioPath, signal);
  throw new Error(`不支持的 ASR_PROVIDER: ${provider}（可选 siliconflow / local / modelscope-studio）`);
}

function isChineseLang(lang, segments) {
  const l = String(lang || '').toLowerCase();
  if (l === 'zh' || l.startsWith('zh-') || l.startsWith('zh_') || l === 'chinese' || l === 'yue' || l.startsWith('yue-')) return true;
  if (l) return false;
  const text = segments.map((s) => s.text).join('');
  const cjk = (text.match(/[\u4e00-\u9fff]/g) || []).length;
  return text.length > 0 && cjk / text.length > 0.25;
}

// 分批并发：按 batchSize 切分，最多 llmConcurrency 批同时在途；结果按批序返回，进度按完成比例回调
async function runBatches(items, batchSize, worker, onProgress, signal) {
  const batches = [];
  for (let off = 0; off < items.length; off += batchSize) {
    batches.push({ off, items: items.slice(off, off + batchSize) });
  }
  const results = new Array(batches.length);
  const concurrency = Math.min(Math.max(1, config.asr.llmConcurrency || 1), batches.length);
  let next = 0;
  let done = 0;
  const runner = async () => {
    while (true) {
      throwIfAborted(signal);
      const idx = next++;
      if (idx >= batches.length) return;
      results[idx] = await worker(batches[idx], idx);
      done += 1;
      onProgress?.(done / batches.length);
    }
  };
  await Promise.all(Array.from({ length: concurrency }, () => runner()));
  return results;
}

// LLM 逐批修正 ASR 识别错误；严格校验编号/数量/长度，异常批次保留原文
async function fixSegments(segments, language, onProgress, signal) {
  const BATCH = config.asr.fixBatch;
  let applied = false;
  const results = await runBatches(segments, BATCH, async (batch) => {
    let fixed = null;
    try {
      const res = await chatJson([
        {
          role: 'system',
          content: '你是严谨的字幕校对员。只修正语音识别文本中的识别错误、同音字、专有名词、标点和大小写；保持原语言，不要翻译，不要改写或增删内容，不要合并或拆分段落。只输出 JSON 对象，不要 markdown 代码块。',
        },
        {
          role: 'user',
          content: `以下是语音识别得到的字幕分段（语言：${language || '未知'}）。请逐条校对，返回数量相同、编号 i 一一对应的 JSON：{"segments":[{"i":0,"text":"校对后的文本"}]}\n${JSON.stringify({ segments: batch.items.map((s, i) => ({ i, text: s.text })) })}`,
        },
      ], { maxTokens: 12000, temperature: 0.1, signal });
      const list = Array.isArray(res?.segments) ? res.segments : Array.isArray(res?.lines) ? res.lines : null;
      if (list && list.length === batch.items.length) {
        const map = new Map();
        for (const item of list) {
          const idx = Number(item?.i ?? item?.index);
          const text = String(item?.text ?? item?.fixed ?? '').trim();
          if (!Number.isInteger(idx) || idx < 0 || idx >= batch.items.length || map.has(idx) || !text) { map.clear(); break; }
          map.set(idx, text);
        }
        if (map.size === batch.items.length) {
          const cand = batch.items.map((s, i) => ({ ...s, text: map.get(i) }));
          // 防止模型翻译/扩写：单段长度异常则整批保留原文
          if (cand.every((s, i) => s.text.length <= Math.max(120, batch.items[i].text.length * 3 + 60))) fixed = cand;
        }
      }
      if (!fixed) console.warn(`[asr-fix] 批次 ${batch.off}-${batch.off + batch.items.length} 校验失败，保留 ASR 原文`);
    } catch (e) {
      if (signal?.aborted || e?.name === 'AbortError') throw abortError();
      console.warn('[asr-fix] LLM 修正失败，保留原文：', String(e?.message || e).slice(0, 200));
    }
    if (fixed) { applied = true; return fixed; }
    return batch.items;
  }, onProgress, signal);
  return { segments: results.flat(), applied };
}

async function translateSegments(segments, srcLang, onProgress, signal) {
  const BATCH = 50;
  const results = await runBatches(segments, BATCH, async (batch) => {
    const lines = batch.items.map((s, i) => ({ i, t: s.text }));
    const res = await chatJson([
      {
        role: 'system',
        content: `你是专业字幕翻译。把给出的每条字幕（源语言：${srcLang || '未知'}）翻译成自然、准确、口语化的简体中文。不要合并、拆分或省略任何一条。只输出 JSON：{"lines":[{"i":编号,"zh":"译文"}]}。`,
      },
      { role: 'user', content: JSON.stringify({ lines }) },
    ], { maxTokens: 16000, temperature: 0.2, signal });
    const map = new Map((res.lines || []).map((l) => [Number(l.i), String(l.zh || '').trim()]));
    return batch.items.map((s, i) => {
      const zh = map.get(i);
      // orig 保留原文（LLM 修正后、翻译前），供学习页「英文/中英」字幕切换使用
      return { start: s.start, end: s.end, text: zh || s.text, orig: s.text };
    });
  }, onProgress, signal);
  return results.flat();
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
    return 'YouTube 要求登录验证：cookies 可能已过期。请联系管理员在「Cookie 管理」页面（/cookies）更新 cookies，然后点击「重试」。';
  }
  if (/n challenge|JS runtime|EJS|challenge solver|No video formats/i.test(m)) {
    return 'yt-dlp 求解 JS 挑战失败：请安装 bun 或 deno，并安装 yt-dlp-ejs（pip install yt-dlp-ejs），或通过 YTDLP_JS_RUNTIME 指定运行时后重试。';
  }
  return m.slice(0, 500);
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

// ── 主流程：yt-dlp 取元数据/章节 + 只下最佳音轨 → ffmpeg 抽 16k WAV → ASR → LLM 修正 → 中文翻译 → 文稿/测验 ──
async function runTask(id, signal) {
  const row = db.getTaskRow(id);
  if (!row) return;
  const dir = path.join(config.mediaDir, id);
  fs.mkdirSync(dir, { recursive: true });
  const audioPath = path.join(dir, 'audio.wav');
  const url = row.url;

  // 阶段耗时统计：每次进入新阶段时结算上一阶段，任务结束统一输出
  const totalStart = Date.now();
  let stageName = '';
  let stageStart = totalStart;
  const stageLog = [];
  const secStr = (ms) => (ms / 1000).toFixed(1) + 's';
  const enterStage = (name) => {
    const now = Date.now();
    if (stageName) {
      const ms = now - stageStart;
      stageLog.push(`${stageName} ${secStr(ms)}`);
      console.log(`[pipeline] ${id} 阶段「${stageName}」完成，耗时 ${secStr(ms)}`);
    }
    stageName = name;
    stageStart = now;
  };

  try {
    throwIfAborted(signal);
    enterStage('获取视频信息');
    db.updateTask(id, { status: 'running', stage: '获取视频信息', progress: 5, error: null });

    // 元数据/章节由 yt-dlp 获取（走 cookies + JS 运行时）；失败时用最少信息继续
    let meta = null;
    try {
      const rawMeta = await ytdlp(['-J'], url, signal);
      try { meta = JSON.parse(rawMeta); } catch { throw new Error('无法解析 yt-dlp 返回的视频信息'); }
      fs.writeFileSync(path.join(dir, 'meta.json'), rawMeta);
    } catch (e) {
      if (e?.name === 'AbortError' || signal?.aborted) throw e;
      console.warn('[meta] 获取视频信息失败，使用最少信息继续：', String(e?.message || e).slice(0, 200));
    }
    throwIfAborted(signal);

    let duration = Math.round(Number(meta?.duration) || 0);
    const chapters = (meta?.chapters || [])
      .map((c) => ({ time: Math.round(c.start_time), title: String(c.title || '').trim() }))
      .filter((c) => c.time >= 0 && c.time < Math.max(duration, 1));
    const metaOut = {
      chapters,
      description: String(meta?.description || '').slice(0, 4000),
      subtitles: Object.keys(meta?.subtitles || {}),
      automaticCaptions: Object.keys(meta?.automatic_captions || {}),
    };
    const title = meta?.title || row.title;
    const author = meta?.uploader || meta?.channel || '';
    const thumbnail = meta ? pickThumbnail(meta, row.video_id) : row.thumbnail;
    enterStage('下载音频');
    db.updateTask(id, {
      title,
      author,
      duration,
      thumbnail,
      meta_json: JSON.stringify(metaOut),
      stage: '下载音频',
      progress: 10,
    });

    // 仅下载最佳音轨（m4a 优先），不下载视频；已下载过则复用
    let audioSrc = findAudioSource(dir);
    if (!audioSrc) {
      await ytdlp([
        '-f', 'bestaudio[ext=m4a]/bestaudio',
        '-o', path.join(dir, 'audio-src.%(ext)s'),
      ], url, signal);
      audioSrc = findAudioSource(dir);
      if (!audioSrc) throw new Error('音频下载失败或文件为空');
    }
    throwIfAborted(signal);

    enterStage('提取音频');
    db.updateTask(id, { stage: '提取音频', progress: 32 });
    await run(config.ffmpeg, [
      '-y', '-loglevel', 'error', '-i', audioSrc,
      '-vn', '-ac', '1', '-ar', '16000', '-c:a', 'pcm_s16le', audioPath,
    ], { timeout: 600000, signal });
    try {
      if (fs.statSync(audioPath).size < 1000) throw new Error('empty');
    } catch {
      throw new Error('音频抽取失败');
    }
    throwIfAborted(signal);

    enterStage('语音识别');
    db.updateTask(id, { stage: '语音识别', progress: 38 });
    const asr = await runAsr(audioPath, signal, (ratio) => {
      db.updateTask(id, { progress: 38 + Math.round(ratio * 20) });
    });
    throwIfAborted(signal);
    if (!duration && asr.duration) duration = Math.round(asr.duration);
    let segments = asr.segments;
    let llmFixed = false;

    if (config.asr.llmFix) {
      enterStage('修正字幕');
      db.updateTask(id, { stage: '修正字幕', progress: 58 });
      const fixed = await fixSegments(segments, asr.language, (ratio) => {
        db.updateTask(id, { progress: 58 + Math.round(ratio * 12) });
      }, signal);
      segments = fixed.segments;
      llmFixed = fixed.applied;
      throwIfAborted(signal);
    }

    let translated = false;
    if (!isChineseLang(asr.language, segments)) {
      enterStage('翻译字幕为中文');
      db.updateTask(id, { stage: '翻译字幕为中文', progress: 72 });
      segments = await translateSegments(segments, asr.language, (ratio) => {
        db.updateTask(id, { progress: 72 + Math.round(ratio * 10) });
      }, signal);
      translated = true;
      throwIfAborted(signal);
    }

    const source = ['asr', llmFixed && 'llm', translated && 'translated'].filter(Boolean).join('+');
    enterStage('生成预习文稿');
    db.updateTask(id, {
      transcript_json: JSON.stringify(segments),
      transcript_lang: 'zh-Hans',
      transcript_source: source,
      stage: '生成预习文稿',
      progress: 84,
    });

    const doc = await generateDoc({
      title,
      author,
      duration,
      chapters,
      segments,
    }, signal);
    throwIfAborted(signal);

    // 预习文稿不再从原视频抽帧配图（不依赖视频下载），只保留文字与时间点
    doc.frames = [];
    doc.thumbnail = thumbnail;
    enterStage('生成测验题');
    db.updateTask(id, { doc_json: JSON.stringify(doc), stage: '生成测验题', progress: 95 });

    const quiz = await generateQuiz(segments, signal);
    throwIfAborted(signal);
    db.updateTask(id, {
      quiz_json: JSON.stringify(quiz),
      status: 'ready',
      stage: '完成',
      progress: 100,
      error: null,
    });
    {
      const ms = Date.now() - stageStart;
      stageLog.push(`${stageName} ${secStr(ms)}`);
      console.log(`[pipeline] ${id} 完成，总耗时 ${secStr(Date.now() - totalStart)}：${stageLog.join(' | ')}`);
    }
  } catch (e) {
    if (signal?.aborted || e?.name === 'AbortError') {
      console.log('[pipeline] task cancelled', id, `（阶段「${stageName}」已运行 ${secStr(Date.now() - stageStart)}，总耗时 ${secStr(Date.now() - totalStart)}）`);
      const latest = db.getTaskRow(id);
      if (latest && (latest.status === 'running' || latest.status === 'queued')) {
        db.updateTask(id, { status: 'cancelled', stage: '已取消', error: null });
      }
      return;
    }
    console.error('[pipeline] task failed', id, e?.message, `（阶段「${stageName}」已运行 ${secStr(Date.now() - stageStart)}，总耗时 ${secStr(Date.now() - totalStart)}）`);
    db.updateTask(id, { status: 'error', error: friendlyError(e) });
  }
}
