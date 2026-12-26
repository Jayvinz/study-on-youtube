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
  if (!res.ok) throw new Error(data.error || `请求失败 (${res.status})`);
  return data;
}

// 页面加载时确认是否已登录默认凭据、等待完成一次性设置
(async () => {
  try {
    const res = await fetch('/api/session');
    if (!res.ok) return;
    const s = await res.json();
    if (s.setupRequired) {
      if (s.setupPending) {
        showSetup();
      } else {
        loginTip.textContent = `首次使用：默认账号 ${DEFAULT_USERNAME}，默认密码 ${DEFAULT_PASSWORD}，登录后需设置新的账号和密码。`;
        userInput.value = DEFAULT_USERNAME;
        passInput.focus();
      }
    } else if (s.authEnabled) {
      passInput.focus();
    }
  } catch {}
})();

loginForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  const username = userInput.value.trim();
  const password = passInput.value;
  if (!username || !password) return;
  loginErr.textContent = '';
  loginBtn.disabled = true;
  loginBtn.textContent = '登录中…';
  try {
    const data = await submitJSON('/api/login', { username, password });
    if (data.needsSetup) {
      loginBtn.disabled = false;
      loginBtn.textContent = '登录';
      showSetup();
      return;
    }
    location.href = nextUrl();
  } catch (ex) {
    loginErr.textContent = ex.message;
    passInput.select();
    loginBtn.disabled = false;
    loginBtn.textContent = '登录';
  }
});

setupForm.addEventListener('submit', async (e) => {
  e.preventDefault();
  const username = setupUser.value.trim();
  const password = setupPass.value;
  const confirm = setupConfirm.value;
  setupErr.textContent = '';
  if (username.length < 2 || username.length > 32) {
    setupErr.textContent = '账号长度需为 2–32 个字符';
    setupUser.focus();
    return;
  }
  if (/\s/.test(username)) {
    setupErr.textContent = '账号不能包含空白字符';
    setupUser.focus();
    return;
  }
  if (password.length < 6 || password.length > 128) {
    setupErr.textContent = '密码长度需为 6–128 个字符';
    setupPass.focus();
    return;
  }
  if (password === DEFAULT_PASSWORD) {
    setupErr.textContent = '新密码不能与默认密码相同';
    setupPass.focus();
    return;
  }
  if (password !== confirm) {
    setupErr.textContent = '两次输入的密码不一致';
    setupConfirm.focus();
    return;
  }
  setupBtn.disabled = true;
  setupBtn.textContent = '保存中…';
  try {
    await submitJSON('/api/setup', { username, password });
    location.href = nextUrl();
  } catch (ex) {
    setupErr.textContent = ex.message;
    setupBtn.disabled = false;
    setupBtn.textContent = '保存并进入';
  }
});
