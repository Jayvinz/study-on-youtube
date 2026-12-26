import { LANGUAGES, applyI18n, getLang, getPrimaryLanguage, initI18n, languageName, nativeName, setLang, t } from './i18n.js';

export const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

export function fmt(sec) {
  const s = Math.max(0, Math.floor(Number(sec) || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

let sessionPromise = null;

// 读取 /api/session（含登录状态、主语言与受支持语言列表），同一页面只请求一次。
export async function getSession(force = false) {
  if (!sessionPromise || force) {
    sessionPromise = fetch('/api/session')
      .then((res) => (res.ok ? res.json() : {}))
      .catch(() => ({}));
  }
  return sessionPromise;
}

export async function api(path, { method = 'GET', body } = {}) {
  const res = await fetch(path, {
    method,
    headers: body !== undefined ? { 'content-type': 'application/json' } : {},
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  let data = {};
  try { data = await res.json(); } catch {}
  if (res.status === 401 && path !== '/api/login' && path !== '/api/setup') {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    const err = new Error(data.error || t('common.requestFailed', { status: res.status }));
    err.code = data.code || 'unauthorized';
    throw err;
  }
  if (!res.ok) {
    const err = new Error(data.error || t('common.requestFailed', { status: res.status }));
    err.code = data.code || '';
    err.status = res.status;
    err.data = data;
    throw err;
  }
  return data;
}

const STAGE_KEYS = {
  '排队中': 'stage.queued',
  '获取视频信息': 'stage.meta',
  '下载音频': 'stage.download',
  '提取音频': 'stage.extract',
  '语音识别': 'stage.asr',
  '修正字幕': 'stage.fix',
  '生成预习文稿': 'stage.doc',
  '生成测验题': 'stage.quiz',
  '完成': 'stage.done',
};

// 把服务端写入数据库的中文阶段名映射为当前界面语言（动态「翻译字幕为X」按主语言展示）。
export function stageText(stage) {
  const raw = String(stage || '').trim();
  if (!raw) return '';
  if (STAGE_KEYS[raw]) return t(STAGE_KEYS[raw]);
  if (raw.startsWith('翻译字幕')) return t('stage.translate', { lang: languageName(getPrimaryLanguage()) });
  return raw;
}

export function statusText(task) {
  const status = task && task.status;
  if (status === 'ready') return t('status.ready');
  if (status === 'error') return t('status.error');
  if (status === 'cancelled') return t('status.cancelled');
  if (status === 'queued') return t('status.queued');
  const stage = stageText(task?.stage);
  return `${stage || t('status.generating')} · ${task?.progress || 0}%`;
}

function makeSelect(className, labelText, options, value, onChange) {
  const sel = document.createElement('select');
  sel.className = `nav-select ${className}`;
  sel.setAttribute('aria-label', labelText);
  sel.title = labelText;
  for (const [val, text] of options) {
    const o = document.createElement('option');
    o.value = val;
    o.textContent = text;
    sel.appendChild(o);
  }
  sel.value = value;
  sel.addEventListener('change', () => onChange(sel.value));
  return sel;
}

// 在顶栏注入界面语言与外观（白天/黑夜/系统）切换。
function buildTopbar(session) {
  const slot = document.getElementById('topbar-controls');
  if (!slot) return;
  slot.textContent = '';

  const langs = Array.isArray(session.languages) && session.languages.length
    ? session.languages.map((l) => [l.code, l.nativeName || nativeName(l.code)])
    : LANGUAGES.map((l) => [l.code, l.native]);
  const langSel = makeSelect('lang-select', t('chrome.uiLang'), langs, getLang(), (next) => {
    if (next === getLang()) return;
    setLang(next);
    location.reload();
  });
  slot.appendChild(langSel);

  const theme = window.__ytTheme;
  const themeSel = makeSelect(
    'theme-select',
    t('chrome.theme'),
    [['system', t('theme.system')], ['light', t('theme.light')], ['dark', t('theme.dark')]],
    theme ? theme.get() : 'system',
    (next) => { if (theme) theme.set(next); },
  );
  if (theme) {
    theme.onchange = (next) => { if (themeSel.value !== next) themeSel.value = next; };
  }
  slot.appendChild(themeSel);
}

async function bindAuth(session) {
  try {
    const s = session && Object.keys(session).length ? session : await getSession();
    if (!s || !s.authEnabled || !s.authed) return;
    const slot = document.getElementById('auth-slot');
    if (!slot) return;
    slot.textContent = '';
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'small-btn';
    btn.textContent = t('nav.logout');
    btn.addEventListener('click', async () => {
      try { await fetch('/api/logout', { method: 'POST' }); } catch {}
      location.href = '/login';
    });
    slot.appendChild(btn);
  } catch {}
}

// 页面初始化：拉取会话配置 → 应用界面语言（默认跟随主语言）→ 注入顶栏切换控件与登录状态。
export async function initPage() {
  const session = await getSession();
  const primary = session.primaryLanguage || 'zh';
  initI18n(primary, session.languages);
  buildTopbar(session);
  await bindAuth(session);
  return session;
}

// 兼容旧调用：仅刷新登录态按钮。
export async function initSession() {
  await bindAuth();
}

export { applyI18n, languageName, nativeName, t };
