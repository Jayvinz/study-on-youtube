import { initPage, t } from './common.js';

const session = await initPage();
document.title = t('login.pageTitle');

const loginForm = document.getElementById('login-form');
const loginTip = document.getElementById('login-tip');
const userInput = document.getElementById('login-username');
const passInput = document.getElementById('login-password');
const loginErr = document.getElementById('login-error');
const loginBtn = document.getElementById('login-btn');

const setupForm = document.getElementById('setup-form');
const setupUser = document.getElementById('setup-username');
const setupPass = document.getElementById('setup-password');
const setupConfirm = document.getElementById('setup-confirm');
const setupErr = document.getElementById('setup-error');
const setupBtn = document.getElementById('setup-btn');

const DEFAULT_USERNAME = 'admin';
const DEFAULT_PASSWORD = '123abc';

function nextUrl() {
  const next = new URLSearchParams(location.search).get('next') || '/';
  // 仅允许站内路径：解析后必须与当前 origin 相同，避免 `//evil.com`、`/\evil.com` 等开放重定向
  try {
    const u = new URL(next, location.origin);
    if (u.origin !== location.origin) return '/';
    return u.pathname + u.search + u.hash;
  } catch {
    return '/';
  }
}

function showSetup() {
  loginForm.hidden = true;
  setupForm.hidden = false;
  setupUser.focus();
}

async function submitJSON(url, payload) {
  const res = await fetch(url, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify(payload),
  });
  let data = {};
  try { data = await res.json(); } catch {}
  if (!res.ok) {
    const err = new Error(data.error || t('common.requestFailed', { status: res.status }));
    err.code = data.code || '';
    err.data = data;
    throw err;
  }
  return data;
}

function setupErrorText(err) {
  switch (err.code) {
    case 'invalid_username_length': return t('setup.errUsernameLen');
    case 'invalid_username_chars': return t('setup.errUsernameChars');
    case 'invalid_password_length': return t('setup.errPasswordLen');
    case 'password_is_default': return t('setup.errPasswordDefault');
    case 'setup_already_done': return t('setup.errAlready');
    case 'setup_disabled': return t('setup.errDisabled');
    default: return err.message || t('common.requestFailed', { status: 400 });
  }
}

function loginErrorText(err) {
  switch (err.code) {
    case 'login_invalid': return t('login.errInvalid');
    case 'login_rate_limited':
    case 'login_locked': {
      const minutes = (err.data && err.data.retryAfter) || 1;
      return err.code === 'login_locked' ? t('login.errLocked') : t('login.errRateLimited', { minutes });
    }
    case 'login_disabled': return t('login.errDisabled');
    default: return err.message || t('login.errInvalid');
  }
}

// 页面加载时确认是否已登录默认凭据、等待完成一次性设置
if (session.setupRequired) {
  if (session.setupPending) {
    showSetup();
  } else {
    loginTip.textContent = t('login.defaultTip', { user: DEFAULT_USERNAME, pass: DEFAULT_PASSWORD });
    userInput.value = DEFAULT_USERNAME;
    passInput.focus();
  }
} else if (session.authEnabled) {
  passInput.focus();
}

loginForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  const username = userInput.value.trim();
  const password = passInput.value;
  if (!username || !password) return;
  loginErr.textContent = '';
  loginBtn.disabled = true;
  loginBtn.textContent = t('login.submitting');
  try {
    const data = await submitJSON('/api/login', { username, password });
    if (data.needsSetup) {
      loginBtn.disabled = false;
      loginBtn.textContent = t('login.submit');
      showSetup();
      return;
    }
    location.href = nextUrl();
  } catch (ex) {
    loginErr.textContent = loginErrorText(ex);
    passInput.select();
    loginBtn.disabled = false;
    loginBtn.textContent = t('login.submit');
  }
});

setupForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  const username = setupUser.value.trim();
  const password = setupPass.value;
  const confirm = setupConfirm.value;
  setupErr.textContent = '';
  if (username.length < 2 || username.length > 32) {
    setupErr.textContent = t('setup.errUsernameLen');
    setupUser.focus();
    return;
  }
  if (/\s/.test(username)) {
    setupErr.textContent = t('setup.errUsernameChars');
    setupUser.focus();
    return;
  }
  if (password.length < 6 || password.length > 128) {
    setupErr.textContent = t('setup.errPasswordLen');
    setupPass.focus();
    return;
  }
  if (password === DEFAULT_PASSWORD) {
    setupErr.textContent = t('setup.errPasswordDefault');
    setupPass.focus();
    return;
  }
  if (password !== confirm) {
    setupErr.textContent = t('setup.errPasswordMismatch');
    setupConfirm.focus();
    return;
  }
  setupBtn.disabled = true;
  setupBtn.textContent = t('setup.saving');
  try {
    await submitJSON('/api/setup', { username, password });
    location.href = nextUrl();
  } catch (ex) {
    setupErr.textContent = setupErrorText(ex);
    setupBtn.disabled = false;
    setupBtn.textContent = t('setup.submit');
  }
});
