import fs from 'node:fs';
import path from 'node:path';
import http from 'node:http';
import crypto from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { config } from './lib/config.js';
import * as db from './lib/db.js';
import { enqueue, cancelTask, queueStatus } from './lib/pipeline.js';
import { verifyPassword, parseCookies, SessionStore, LoginLimiter } from './lib/auth.js';
import { analyzeCookies, readCookieStatus, writeCookieFile } from './lib/cookies.js';

const PUBLIC_DIR = path.join(import.meta.dirname, 'public');
const SESSION_COOKIE = 'yt_session';
const SESSION_TTL_MS = 7 * 24 * 3600 * 1000;

const sessions = new SessionStore(SESSION_TTL_MS);
const limiter = new LoginLimiter({ maxFails: 5, windowMs: 15 * 60 * 1000, lockMs: 15 * 60 * 1000 });

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.png': 'image/png',
  '.webp': 'image/webp',
  '.svg': 'image/svg+xml',
};

const CSP = [
  "default-src 'self'",
  "script-src 'self' https://www.youtube.com https://s.ytimg.com",
  "style-src 'self' 'unsafe-inline' https://www.youtube.com",
  "img-src 'self' data: https://i.ytimg.com https://*.ytimg.com",
  "frame-src https://www.youtube.com https://www.youtube-nocookie.com",
  "connect-src 'self' https://www.youtube.com",
  "media-src 'self' https://*.googlevideo.com",
  "object-src 'none'",
  "base-uri 'self'",
  "form-action 'self'",
  "frame-ancestors 'none'",
].join('; ');

function maskProxy(proxy) {
  return String(proxy || '').replace(/^([a-z0-9+.-]+:\/\/)[^/@]*@/i, '$1***@');
}

function isHttps(req) {
  if (req.socket.encrypted) return true;
  if (!config.trustProxy) return false;
  const proto = String(req.headers['x-forwarded-proto'] || '').split(',')[0].trim().toLowerCase();
  return proto === 'https';
}

function applySecurityHeaders(req, res) {
  res.setHeader('x-content-type-options', 'nosniff');
  res.setHeader('x-frame-options', 'DENY');
  res.setHeader('referrer-policy', 'strict-origin-when-cross-origin');
  res.setHeader('permissions-policy', 'camera=(), microphone=(), geolocation=()');
  res.setHeader('content-security-policy', CSP);
  if (isHttps(req)) res.setHeader('strict-transport-security', 'max-age=15552000');
}

function sendJson(res, code, data, extraHeaders) {
  const body = JSON.stringify(data);
  res.writeHead(code, {
    'content-type': 'application/json; charset=utf-8',
    'cache-control': 'no-store',
    ...(extraHeaders || {}),
  });
  res.end(body);
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    let size = 0;
    const chunks = [];
    req.on('data', (c) => {
      size += c.length;
      if (size > 1024 * 1024) { reject(new Error('请求体过大')); req.destroy(); return; }
      chunks.push(c);
    });
    req.on('end', () => {
      if (!chunks.length) return resolve({});
      try { resolve(JSON.parse(Buffer.concat(chunks).toString('utf8'))); }
      catch { reject(new Error('无效的 JSON')); }
    });
    req.on('error', reject);
  });
}

export function extractVideoId(input) {
  const s = String(input || '').trim();
  const m = s.match(/(?:youtu\.be\/|[?&]v=|\/shorts\/|\/embed\/|\/live\/)([A-Za-z0-9_-]{11})(?:[?&#\/]|$)/);
  if (m) return m[1];
  if (/^[A-Za-z0-9_-]{11}$/.test(s)) return s;
  return null;
}

function serveFile(req, res, file, cache = false) {
  let stat;
  try { stat = fs.statSync(file); } catch { sendJson(res, 404, { error: 'not found' }); return; }
  if (!stat.isFile()) { sendJson(res, 404, { error: 'not found' }); return; }
  res.writeHead(200, {
    'content-type': MIME[path.extname(file).toLowerCase()] || 'application/octet-stream',
    'content-length': stat.size,
    'cache-control': cache ? 'private, max-age=86400' : 'no-cache',
  });
  if (req.method === 'HEAD') return res.end();
  fs.createReadStream(file).pipe(res);
}

function clientIp(req) {
  if (config.trustProxy) {
    const fwd = String(req.headers['x-forwarded-for'] || '').split(',')[0].trim();
    if (fwd) return fwd;
  }
  return String(req.socket.remoteAddress || '').replace(/^::ffff:/, '');
}

function cookieAttrs(req) {
  const secure = config.cookieSecure || isHttps(req);
  return `Path=/; HttpOnly; SameSite=Lax${secure ? '; Secure' : ''}`;
}

function getSession(req) {
  const token = parseCookies(req.headers.cookie)[SESSION_COOKIE];
  const session = sessions.get(token);
  return session ? { token, session } : null;
}

function isLoopbackHost(host) {
  const h = String(host || '').replace(/^\[|\]$/g, '').toLowerCase();
  return h === 'localhost' || h === '::1' || /^127\./.test(h);
}

function isPublicRoute(pathname, method) {
  const read = method === 'GET' || method === 'HEAD';
  if (pathname === '/healthz' && read) return true;
  if ((pathname === '/login' || pathname === '/login.html') && read) return true;
  if (pathname === '/api/session' && read) return true;
  if (pathname === '/api/login' && method === 'POST') return true;
  if (pathname === '/api/logout' && method === 'POST') return true;
  if (read && (pathname === '/style.css' || pathname === '/common.js' || pathname === '/login.js')) return true;
  return false;
}

// 健康检查：进程存活（能响应即端口正常）+ 数据库 + 媒体目录 + yt-dlp/ffmpeg 可用性
const execCache = new Map();
function checkExecutable(cmd, args) {
  const now = Date.now();
  const hit = execCache.get(cmd);
  if (hit && now - hit.at < 60000) return hit.ok;
  let ok = false;
  try {
    const r = spawnSync(cmd, args, { timeout: 5000, windowsHide: true, stdio: 'ignore' });
    ok = r.status === 0;
  } catch {}
  execCache.set(cmd, { at: now, ok });
  return ok;
}

function healthPayload() {
  const checks = {};
  try { db.ping(); checks.db = { ok: true }; } catch (e) { checks.db = { ok: false, error: String(e?.message || e) }; }
  try { fs.accessSync(config.mediaDir, fs.constants.W_OK); checks.mediaDir = { ok: true }; } catch { checks.mediaDir = { ok: false }; }
  checks.ytdlp = { ok: checkExecutable(config.ytdlp, ['--version']) };
  checks.ffmpeg = { ok: checkExecutable(config.ffmpeg, ['-version']) };
  const ok = Object.values(checks).every((c) => c.ok);
  return {
    ok,
    uptimeSec: Math.round(process.uptime()),
    checks,
    proxy: { configured: !!config.proxy },
    auth: { enabled: config.auth.enabled },
    queue: queueStatus(),
  };
}

function sendStatic(req, res, name) {
  if (!/^[A-Za-z0-9][A-Za-z0-9._-]*$/.test(name) || name.includes('..')) {
    return sendJson(res, 404, { error: 'not found' });
  }
  return serveFile(req, res, path.join(PUBLIC_DIR, name));
}

const server = http.createServer(async (req, res) => {
  try {
    const url = new URL(req.url, `http://${req.headers.host || 'localhost'}`);
    let pathname;
    try { pathname = decodeURIComponent(url.pathname); }
    catch { return sendJson(res, 400, { error: '无效的请求路径' }); }

    applySecurityHeaders(req, res);

    const sess = getSession(req);
    const authed = !config.auth.enabled || !!sess;
    if (!authed && !isPublicRoute(pathname, req.method)) {
      if (pathname.startsWith('/api/') || pathname.startsWith('/media/')) {
        return sendJson(res, 401, { error: '未登录' });
      }
      if (req.method === 'GET' || req.method === 'HEAD') {
        res.writeHead(302, { location: `/login?next=${encodeURIComponent(url.pathname + url.search)}` });
        return res.end();
      }
      return sendJson(res, 401, { error: '未登录' });
    }

    // ── 健康检查 ──
    if (pathname === '/healthz' && (req.method === 'GET' || req.method === 'HEAD')) {
      const payload = healthPayload();
      return sendJson(res, payload.ok ? 200 : 503, payload);
    }

    // ── 登录 / 会话 ──
    if (pathname === '/api/session' && req.method === 'GET') {
      return sendJson(res, 200, { authEnabled: config.auth.enabled, authed });
    }

    if (pathname === '/api/login' && req.method === 'POST') {
      if (!config.auth.enabled) return sendJson(res, 400, { error: '未启用管理员密码，无需登录' });
      const ip = clientIp(req);
      const lim = limiter.check(ip);
      if (lim.locked) {
        res.setHeader('retry-after', String(lim.retryAfterSec));
        return sendJson(res, 429, { error: `尝试次数过多，请 ${Math.ceil(lim.retryAfterSec / 60)} 分钟后再试` });
      }
      let body;
      try { body = await readBody(req); } catch (e) { return sendJson(res, 400, { error: e.message }); }
      const password = typeof body.password === 'string' ? body.password : '';
      if (!password || !verifyPassword(password, config.auth.hash)) {
        limiter.fail(ip);
        const after = limiter.check(ip);
        if (after.locked) {
          res.setHeader('retry-after', String(after.retryAfterSec));
          return sendJson(res, 429, { error: '密码错误次数过多，已暂时锁定，请稍后再试' });
        }
        return sendJson(res, 401, { error: '密码错误' });
      }
      limiter.succeed(ip);
      const token = sessions.create();
      res.setHeader('set-cookie', `${SESSION_COOKIE}=${token}; Max-Age=${Math.floor(SESSION_TTL_MS / 1000)}; ${cookieAttrs(req)}`);
      return sendJson(res, 200, { ok: true });
    }

    if (pathname === '/api/logout' && req.method === 'POST') {
      const token = parseCookies(req.headers.cookie)[SESSION_COOKIE];
      sessions.destroy(token);
      res.setHeader('set-cookie', `${SESSION_COOKIE}=; Max-Age=0; ${cookieAttrs(req)}`);
      return sendJson(res, 200, { ok: true });
    }

    if ((pathname === '/login' || pathname === '/login.html') && (req.method === 'GET' || req.method === 'HEAD')) {
      if (!config.auth.enabled || sess) {
        res.writeHead(302, { location: '/' });
        return res.end();
      }
      return serveFile(req, res, path.join(PUBLIC_DIR, 'login.html'));
    }

    // ── Cookie 管理（管理员更新 YouTube cookies.txt）──
    if (pathname === '/cookies' && (req.method === 'GET' || req.method === 'HEAD')) {
      return serveFile(req, res, path.join(PUBLIC_DIR, 'cookies.html'));
    }

    if (pathname === '/api/cookies' && req.method === 'GET') {
      return sendJson(res, 200, readCookieStatus(config.cookieFile));
    }

    if (pathname === '/api/cookies' && req.method === 'POST') {
      let body;
      try { body = await readBody(req); } catch (e) { return sendJson(res, 400, { error: e.message }); }
      const content = typeof body.content === 'string' ? body.content : '';
      if (!content.trim()) return sendJson(res, 400, { error: 'cookies 内容为空，请选择导出的 cookies.txt 文件' });
      const parsed = analyzeCookies(content);
      if (!parsed.ok) return sendJson(res, 400, { error: parsed.error });
      try {
        writeCookieFile(config.cookieFile, content);
      } catch (e) {
        return sendJson(res, 500, { error: `写入 cookies 文件失败：${String(e?.message || e)}` });
      }
      console.log(`[cookies] 已由管理员更新 cookies 文件（youtube=${parsed.youtube} 条，登录态=${parsed.hasLogin ? '是' : '否'}）`);
      return sendJson(res, 200, {
        ok: true,
        ...readCookieStatus(config.cookieFile),
        saved: { total: parsed.total, youtube: parsed.youtube, hasLogin: parsed.hasLogin },
      });
    }

    // ── API ──
    if (pathname === '/api/tasks' && req.method === 'GET') {
      const favorite = ['1', 'true'].includes(String(url.searchParams.get('favorite') || '').toLowerCase());
      const result = db.listTasks({
        page: url.searchParams.get('page'),
        limit: url.searchParams.get('limit'),
        favorite,
      });
      // items 为规范字段，tasks 保留兼容旧前端/调用方
      return sendJson(res, 200, { ...result, items: result.tasks });
    }

    if (pathname === '/api/tasks' && req.method === 'POST') {
      const body = await readBody(req);
      const videoId = extractVideoId(body.url);
      if (!videoId) return sendJson(res, 400, { error: '无法识别 YouTube 链接，请输入视频 URL 或 11 位视频 ID' });
      const id = crypto.randomBytes(5).toString('hex');
      const task = db.createTask({
        id,
        url: `https://www.youtube.com/watch?v=${videoId}`,
        videoId,
        title: `视频 ${videoId}`,
        thumbnail: `https://i.ytimg.com/vi/${videoId}/hqdefault.jpg`,
      });
      enqueue(id);
      return sendJson(res, 201, task);
    }

    let m = pathname.match(/^\/api\/tasks\/([a-f0-9]+)$/);
    if (m && req.method === 'GET') {
      const task = db.getTask(m[1]);
      return task ? sendJson(res, 200, task) : sendJson(res, 404, { error: '任务不存在' });
    }
    if (m && req.method === 'DELETE') {
      const task = db.getTask(m[1]);
      if (!task) return sendJson(res, 404, { error: '任务不存在' });
      // 运行中的任务必须同时终止后台管线/子进程
      cancelTask(m[1]);
      db.deleteTask(m[1]);
      try { fs.rmSync(path.join(config.mediaDir, m[1]), { recursive: true, force: true }); } catch {}
      return sendJson(res, 200, { ok: true });
    }

    m = pathname.match(/^\/api\/tasks\/([a-f0-9]+)\/cancel$/);
    if (m && req.method === 'POST') {
      const row = db.getTaskRow(m[1]);
      if (!row) return sendJson(res, 404, { error: '任务不存在' });
      const wasActive = row.status === 'running' || row.status === 'queued';
      cancelTask(m[1]);
      if (wasActive) db.updateTask(m[1], { status: 'cancelled', stage: '已取消', error: null });
      return sendJson(res, 200, db.getTask(m[1]));
    }

    m = pathname.match(/^\/api\/tasks\/([a-f0-9]+)\/favorite$/);
    if (m && (req.method === 'POST' || req.method === 'DELETE')) {
      const row = db.getTaskRow(m[1]);
      if (!row) return sendJson(res, 404, { error: '任务不存在' });
      if (req.method === 'POST') {
        let body = {};
        try { body = await readBody(req); } catch (e) { return sendJson(res, 400, { error: e.message }); }
        const fav = body.favorite === undefined ? true : !!body.favorite;
        db.setFavorite(m[1], fav);
        return sendJson(res, 200, { ok: true, id: m[1], favorite: fav });
      }
      db.setFavorite(m[1], false);
      return sendJson(res, 200, { ok: true, id: m[1], favorite: false });
    }

    m = pathname.match(/^\/api\/tasks\/([a-f0-9]+)\/notes$/);
    if (m && req.method === 'PATCH') {
      const task = db.getTask(m[1]);
      if (!task) return sendJson(res, 404, { error: '任务不存在' });
      const body = await readBody(req);
      const notes = String(body.notes ?? '');
      const notesAt = Date.now();
      db.updateTask(m[1], { notes, notes_at: notesAt });
      return sendJson(res, 200, { notesAt });
    }

    m = pathname.match(/^\/api\/tasks\/([a-f0-9]+)\/retry$/);
    if (m && req.method === 'POST') {
      const row = db.getTaskRow(m[1]);
      if (!row) return sendJson(res, 404, { error: '任务不存在' });
      if (row.status === 'running' || row.status === 'queued') {
        return sendJson(res, 409, { error: '任务正在执行，请先停止' });
      }
      db.updateTask(m[1], { status: 'queued', stage: '排队中', progress: 0, error: null });
      enqueue(m[1]);
      return sendJson(res, 200, db.getTask(m[1]));
    }

    // ── 媒体文件（抽帧图片） ──
    if (pathname.startsWith('/media/')) {
      if (req.method !== 'GET' && req.method !== 'HEAD') return sendJson(res, 405, { error: 'method not allowed' });
      const rel = pathname.slice('/media/'.length);
      if (!rel || rel.includes('\0')) return sendJson(res, 403, { error: 'forbidden' });
      const root = path.resolve(config.mediaDir) + path.sep;
      const file = path.resolve(config.mediaDir, rel);
      if (!file.startsWith(root)) return sendJson(res, 403, { error: 'forbidden' });
      if (!/\.(jpe?g|png|webp)$/i.test(file)) return sendJson(res, 403, { error: 'forbidden' });
      return serveFile(req, res, file, true);
    }

    // ── 学习页（独立页面） ──
    if (/^\/study\/[a-f0-9]+\/?$/.test(pathname) && (req.method === 'GET' || req.method === 'HEAD')) {
      return serveFile(req, res, path.join(PUBLIC_DIR, 'study.html'));
    }

    // ── 静态前端（仅 public 目录白名单文件） ──
    if (req.method === 'GET' || req.method === 'HEAD') {
      const file = pathname === '/' ? 'index.html' : pathname.replace(/^\/+/, '');
      return sendStatic(req, res, file);
    }

    sendJson(res, 404, { error: 'not found' });
  } catch (e) {
    const msg = String(e?.message || e);
    if (!res.headersSent) sendJson(res, /请求体|JSON/.test(msg) ? 400 : 500, { error: msg });
    else try { res.end(); } catch {}
  }
});

// 启动前安全校验：非本机监听必须配置管理员密码
if (!config.auth.enabled && !isLoopbackHost(config.host) && !config.allowInsecureNoAuth) {
  console.error(`[security] 拒绝启动：HOST=${config.host} 不是本机回环地址且未配置管理员密码。请设置 ADMIN_PASSWORD 或 ADMIN_PASSWORD_HASH；或改回 HOST=127.0.0.1；或显式设置 ALLOW_INSECURE_NO_AUTH=1（不推荐，公网暴露无认证）。`);
  process.exit(1);
}

// 服务重启恢复：中断中的任务标记失败；排队中的重新入队
for (const id of db.listByStatus('running')) {
  db.updateTask(id, { status: 'error', error: '服务重启导致生成中断，请点击重试' });
}
for (const id of db.listByStatus('queued')) enqueue(id);

server.listen(config.port, config.host, () => {
  console.log(`YT 精学已启动: http://${config.host}:${config.port}`);
  console.log(`LLM: ${config.llm.model || '(未配置)'} @ ${config.llm.baseUrl || '-'}`);
  console.log(`代理: ${config.proxies.length ? config.proxies.map(maskProxy).join(', ') : '(直连)'}`);
  const asrDesc = config.asr.provider === 'modelscope-studio'
    ? `ModelScope Studio (${config.asr.model})`
    : config.asr.provider === 'siliconflow'
      ? `SiliconFlow 云端 ASR (${config.asr.siliconflow.model} @ ${config.asr.siliconflow.baseUrl}，分片 ${config.asr.siliconflow.chunkSec}s × 并发 ${config.asr.siliconflow.concurrency}${config.asr.localFallback ? `，失败回退本地 ${config.asr.model}` : ''})`
      : `本地 ASR (${config.asr.model}${config.asr.lang ? `, lang=${config.asr.lang}` : ', 自动检测语言'})`;
  console.log(`字幕管线: ${asrDesc} (provider=${config.asr.provider}) + LLM 修正${config.asr.llmFix ? '开' : '关'}`);
  const cookieReady = config.cookieFile && fs.existsSync(config.cookieFile);
  console.log(`音频源: yt-dlp 最佳音轨（cookies: ${cookieReady ? '已加载' : '未配置'}，JS 运行时: ${config.jsRuntime || '未检测到'}）`);
  console.log(`登录保护: ${config.auth.enabled ? '已启用' : '未启用（仅适合本机使用）'}`);
  if (!config.auth.enabled && !isLoopbackHost(config.host)) {
    console.warn('[security] 警告：ALLOW_INSECURE_NO_AUTH=1 已启用，无密码监听非本机地址，请勿暴露到公网');
  }
  if (!isLoopbackHost(config.host)) {
    console.warn('[security] 注意：当前监听非本机地址。若面向公网，请通过 HTTPS 反向代理暴露并设置 COOKIE_SECURE=1（见 README 部署说明）');
  }
});

function shutdown() {
  server.close(() => process.exit(0));
  setTimeout(() => process.exit(0), 3000).unref();
}
process.on('SIGTERM', shutdown);
process.on('SIGINT', shutdown);
