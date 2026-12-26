import { initPage, t } from './common.js';

const session = await initPage();
document.title = t('cookies.pageTitle');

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
    addRow(t('cookies.statusLabel'), badge(t('cookies.badgeMissing'), 'warn'));
    addRow(t('cookies.descLabel'), t('cookies.descMissing'));
    return;
  }
  const sum = s.summary || {};
  const loginOk = !!(sum.hasLogin && sum.youtube > 0);
  addRow(t('cookies.statusLabel'), loginOk ? badge(t('cookies.badgeOk'), 'ok') : badge(t('cookies.badgeWarn'), 'warn'));
  addRow(t('cookies.updatedAt'), fmtTime(s.updatedAt));
  addRow(t('cookies.fileSize'), fmtSize(s.size));
  if (s.summary) {
    addRow(t('cookies.content'), t('cookies.summary', {
      total: sum.total,
      youtube: sum.youtube,
      login: sum.hasLogin ? t('cookies.hasLogin') : t('cookies.noLogin'),
    }));
  }
  if (s.file) addRow(t('cookies.filePath'), s.file, 'cookie-mono');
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
    statusEl.textContent = t('cookies.readFailed', { msg: e.message });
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
    showMsg(t('cookies.tooBig'), 'err');
    return;
  }
  let text;
  try {
    text = await file.text();
  } catch {
    showMsg(t('cookies.readFileFailed'), 'err');
    return;
  }
  const a = analyzeLocal(text);
  previewEl.hidden = false;
  previewEl.textContent = '';
  const title = document.createElement('div');
  title.textContent = t('cookies.selected', { name: file.name, size: fmtSize(file.size) });
  const detail = document.createElement('div');
  detail.className = 'cookie-mono';
  detail.textContent = t('cookies.localSummary', {
    total: a.total,
    youtube: a.youtube,
    login: a.hasLogin ? t('cookies.detectedLogin') : t('cookies.notDetectedLogin'),
  });
  previewEl.append(title, detail);

  if (!a.youtube) {
    showMsg(t('cookies.noYoutube'), 'err');
    return;
  }
  if (!a.hasLogin) {
    showMsg(t('cookies.noLoginCookie'), 'err');
    return;
  }
  pendingContent = text;
  uploadBtn.disabled = false;
  showMsg(t('cookies.precheckOk'), 'ok');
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
  uploadBtn.textContent = t('cookies.uploading');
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
    if (!res.ok) throw new Error(data.error || t('cookies.uploadFailed', { status: res.status }));
    pendingContent = null;
    fileInput.value = '';
    previewEl.hidden = true;
    renderStatus(data);
    showMsg(t('cookies.updated', { count: data.saved?.youtube ?? 0 }), 'ok');
  } catch (e) {
    showMsg(e.message || t('cookies.uploadFailedGeneric'), 'err');
  } finally {
    uploadBtn.textContent = t('cookies.upload');
    uploadBtn.disabled = !pendingContent;
  }
});

refreshStatus();
