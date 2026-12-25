import fs from 'node:fs';
import path from 'node:path';

// 登录态关键 cookie 名（出现任一即认为带 YouTube 登录态）
const LOGIN_COOKIE_NAMES = new Set([
  'SID', 'HSID', 'SSID', 'APISID', 'SAPISID',
  'LOGIN_INFO', '__Secure-1PSID', '__Secure-3PSID',
  '__Secure-1PAPISID', '__Secure-3PAPISID', '__Secure-1PSIDTS', '__Secure-3PSIDTS',
]);

const YOUTUBE_DOMAIN = /(^|\.)youtube\.com$/i;

// 解析并校验 Netscape 格式 cookies 文本（不返回任何 cookie 值，避免敏感信息进入响应/日志）
export function analyzeCookies(text) {
  const lines = String(text || '').split(/\r?\n/);
  let total = 0;
  let youtube = 0;
  let hasLogin = false;
  let badLines = 0;
  const domains = new Map();

  for (const raw of lines) {
    const line = raw.trim();
    if (!line || line.startsWith('#')) continue;
    const parts = raw.split('\t');
    if (parts.length < 7) { badLines++; continue; }
    const domain = String(parts[0] || '').trim().toLowerCase();
    const name = String(parts[5] || '').trim();
    if (!domain || !name) { badLines++; continue; }
    total++;
    domains.set(domain, (domains.get(domain) || 0) + 1);
    if (YOUTUBE_DOMAIN.test(domain)) {
      youtube++;
      if (LOGIN_COOKIE_NAMES.has(name)) hasLogin = true;
    }
  }

  const base = {
    total,
    youtube,
    hasLogin,
    badLines,
    domains: [...domains.entries()].sort((a, b) => b[1] - a[1]).slice(0, 6).map(([domain, count]) => ({ domain, count })),
  };

  if (!total) {
    return { ...base, ok: false, error: '未识别到任何 cookie：请导出 Netscape 格式的 cookies.txt（Tab 分隔的 7 列文本）' };
  }
  if (!youtube) {
    return { ...base, ok: false, error: '文件中没有 youtube.com 的 cookie，请先在浏览器登录 YouTube 后再导出' };
  }
  if (!hasLogin) {
    return { ...base, ok: false, error: '文件中没有 YouTube 登录态 cookie（SID / LOGIN_INFO 等），请确认浏览器已登录 YouTube 后再导出' };
  }
  return { ...base, ok: true };
}

export function readCookieStatus(cookieFile) {
  if (!cookieFile) return { configured: false, exists: false, summary: null };
  let stat;
  try { stat = fs.statSync(cookieFile); } catch { return { configured: true, exists: false, summary: null }; }
  if (!stat.isFile()) return { configured: true, exists: false, summary: null };
  let summary = null;
  try { summary = analyzeCookies(fs.readFileSync(cookieFile, 'utf8')); } catch { summary = null; }
  if (summary) {
    // 对外的状态里不需要 ok/error 文案，但保留解析结论
    delete summary.error;
  }
  return {
    configured: true,
    exists: true,
    file: cookieFile,
    size: stat.size,
    updatedAt: stat.mtimeMs,
    summary,
  };
}

// 原子写入：先写临时文件再 rename，避免写入中途失败把现有 cookies 弄坏
export function writeCookieFile(cookieFile, text) {
  if (!cookieFile) throw new Error('未配置 cookie 文件路径（YTDLP_COOKIES 为空）');
  const dir = path.dirname(cookieFile);
  fs.mkdirSync(dir, { recursive: true });
  const tmp = `${cookieFile}.${process.pid}.tmp`;
  const content = String(text).endsWith('\n') ? String(text) : `${text}\n`;
  try {
    fs.writeFileSync(tmp, content, { mode: 0o600 });
    fs.renameSync(tmp, cookieFile);
    try { fs.chmodSync(cookieFile, 0o600); } catch {}
  } catch (e) {
    try { fs.rmSync(tmp, { force: true }); } catch {}
    throw e;
  }
}
