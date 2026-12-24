const form = document.getElementById('login-form');
const input = document.getElementById('login-password');
const err = document.getElementById('login-error');
const btn = document.getElementById('login-btn');

function nextUrl() {
  const next = new URLSearchParams(location.search).get('next') || '/';
  return next.startsWith('/') && !next.startsWith('//') ? next : '/';
}

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const password = input.value;
  if (!password) return;
  err.textContent = '';
  btn.disabled = true;
  btn.textContent = '登录中…';
  try {
    const res = await fetch('/api/login', {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify({ password }),
    });
    let data = {};
    try { data = await res.json(); } catch {}
    if (!res.ok) throw new Error(data.error || `登录失败 (${res.status})`);
    location.href = nextUrl();
  } catch (ex) {
    err.textContent = ex.message;
    input.select();
    btn.disabled = false;
    btn.textContent = '登录';
  }
});
