import { initSession } from './common.js';

const statusEl = document.getElementById('cookie-status');
const dropzone = document.getElementById('dropzone');
const fileInput = document.getElementById('file-input');
const previewEl = document.getElementById('file-preview');
const uploadBtn = document.getElementById('upload-btn');
const msgEl = document.getElementById('upload-msg');

const LOGIN_NAMES = new Set([
  'SID', 'HSID', 'SSID', 'APISID', 'SAPISID',
  'LOGIN_INFO', '__Secure-1PSID', '__Secure-3PSID',
  '__Secure-1PAPISID', '__Secure-3PAPISID', '__Secure-1PSIDTS', '__Secure-3PSIDTS',
]);

let pendingContent = null;

function fmtTime(ms) {
  const d = new Date(Number(ms) || 0);
  if (!Number.isFinite(d.getTime()) || d.getTime() <= 0) return '-';
  const p = (n) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

function fmtSize(n) {
  const v = Number(n) || 0;
  return v >= 1024 ? `${(v / 1024).toFixed(1)} KB` : `${v} B`;
}

function badge(text, kind) {
  const el = document.createElement('span');
  el.className = `cookie-badge ${kind}`;
  el.textContent = text;
  return el;
}

function addRow(key, value, cls) {
  const row = document.createElement('div');
  row.className = 'kv';
  const k = document.createElement('span');
  k.className = 'k';
  k.textContent = key;
  const v = document.createElement('span');
  if (cls) v.className = cls;
  if (typeof value === 'string') v.textContent = value;
  else v.appendChild(value);
  row.append(k, v);
  statusEl.appendChild(row);
}

function renderStatus(s) {
  statusEl.textContent = '';
  if (!s.exists) {
    addRow('状态', badge('未上传 cookies', 'warn'));
    addRow('说明', '尚未检测到 cookies 文件：新增任务会触发 YouTube 登录验证，请按下方指引导出并上传。');
    return;
  }
  const sum = s.summary || {};
  const loginOk = !!(sum.hasLogin && sum.youtube > 0);
  addRow('状态', loginOk ? badge('已加载（含登录态）', 'ok') : badge('已加载，但缺少登录态', 'warn'));
  addRow('更新时间', fmtTime(s.updatedAt));
  addRow('文件大小', fmtSize(s.size));
  if (s.summary) {
    addRow('内容', `共 ${sum.total} 条 cookie，其中 youtube.com ${sum.youtube} 条${sum.hasLogin ? '，含登录态' : '，未检测到登录态'}`);
  }
  if (s.file) addRow('文件路径', s.file, 'cookie-mono');
}

// 本地预检：与后端一致，但只用于尽快给出提示，最终以后端校验为准
function analyzeLocal(text) {
  let total = 0;
  let youtube = 0;
  let hasLogin = false;
  for (const raw of String(text || '').split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    // Netscape 导出里的 HttpOnly cookie 行带 `#HttpOnly_` 前缀，属于有效行而非注释
    let cookieLine = line;
    if (line.startsWith('#HttpOnly_')) cookieLine = line.slice('#HttpOnly_'.length);
    else if (line.startsWith('#')) continue;
    const parts = cookieLine.split('\t');
    if (parts.length < 7) continue;
    const domain = String(parts[0] || '').trim().toLowerCase();
    const name = String(parts[5] || '').trim();
    if (!domain || !name) continue;
    total++;
    if (/(^|\.)youtube\.com$/i.test(domain)) {
      youtube++;
      if (LOGIN_NAMES.has(name)) hasLogin = true;
    }
  }
  return { total, youtube, hasLogin };
}

async function refreshStatus() {
  try {
    const res = await fetch('/api/cookies');
    if (res.status === 401) {
      location.href = `/login?next=${encodeURIComponent('/cookies')}`;
      return;
    }
    const data = await res.json();
    renderStatus(data);
  } catch (e) {
    statusEl.textContent = `读取状态失败：${e.message}`;
  }
}

function showMsg(text, kind) {
  msgEl.className = kind === 'ok' ? 'ok-text' : 'error-text';
  msgEl.textContent = text;
}

async function handleFile(file) {
  if (!file) return;
  pendingContent = null;
  uploadBtn.disabled = true;
  previewEl.hidden = true;
  showMsg('', '');
  if (file.size > 512 * 1024) {
    showMsg('文件过大：cookies.txt 通常只有几 KB，请确认选的是导出的 cookie 文本文件', 'err');
    return;
  }
  let text;
  try {
    text = await file.text();
  } catch {
    showMsg('读取文件失败，请重新选择', 'err');
    return;
  }
  const a = analyzeLocal(text);
  previewEl.hidden = false;
  previewEl.textContent = '';
  const title = document.createElement('div');
  title.textContent = `已选择：${file.name}（${fmtSize(file.size)}）`;
  const detail = document.createElement('div');
  detail.className = 'cookie-mono';
  detail.textContent = `共 ${a.total} 条 cookie，youtube.com ${a.youtube} 条，${a.hasLogin ? '检测到登录态' : '未检测到登录态'}`;
  previewEl.append(title, detail);

  if (!a.youtube) {
    showMsg('文件中没有 youtube.com 的 cookie，请先在浏览器登录 YouTube 后再导出', 'err');
    return;
  }
  if (!a.hasLogin) {
    showMsg('文件中没有 YouTube 登录态 cookie（SID / LOGIN_INFO 等），请确认浏览器已登录 YouTube 后再导出', 'err');
    return;
  }
  pendingContent = text;
  uploadBtn.disabled = false;
  showMsg('预检通过，可以点击「上传并更新」', 'ok');
}

dropzone.addEventListener('click', () => fileInput.click());
dropzone.addEventListener('keydown', (e) => {
  if (e.key === 'Enter' || e.key === ' ') {
    e.preventDefault();
    fileInput.click();
  }
});
fileInput.addEventListener('change', () => {
  if (fileInput.files?.[0]) handleFile(fileInput.files[0]);
});
for (const ev of ['dragenter', 'dragover']) {
  dropzone.addEventListener(ev, (e) => {
    e.preventDefault();
    dropzone.classList.add('dragover');
  });
}
for (const ev of ['dragleave', 'dragend']) {
  dropzone.addEventListener(ev, () => dropzone.classList.remove('dragover'));
}
dropzone.addEventListener('drop', (e) => {
  e.preventDefault();
  dropzone.classList.remove('dragover');
  const f = e.dataTransfer?.files?.[0];
  if (f) handleFile(f);
});
// 防止拖到页面其他位置时浏览器直接打开文件
window.addEventListener('dragover', (e) => e.preventDefault());
window.addEventListener('drop', (e) => e.preventDefault());

uploadBtn.addEventListener('click', async () => {
  if (!pendingContent) return;
  uploadBtn.disabled = true;
  uploadBtn.textContent = '上传中…';
  showMsg('', '');
  try {
    const res = await fetch('/api/cookies', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ content: pendingContent }),
    });
    if (res.status === 401) {
      location.href = `/login?next=${encodeURIComponent('/cookies')}`;
      return;
    }
    let data = {};
    try { data = await res.json(); } catch {}
    if (!res.ok) throw new Error(data.error || `上传失败 (${res.status})`);
    pendingContent = null;
    fileInput.value = '';
    previewEl.hidden = true;
    renderStatus(data);
    showMsg(`已更新 cookies（YouTube ${data.saved?.youtube ?? 0} 条，含登录态）。回到失败的任务点「重试」即可。`, 'ok');
  } catch (e) {
    showMsg(e.message || '上传失败', 'err');
  } finally {
    uploadBtn.textContent = '上传并更新';
    uploadBtn.disabled = !pendingContent;
  }
});

refreshStatus();
initSession();
