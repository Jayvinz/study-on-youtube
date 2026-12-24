export const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

export function fmt(sec) {
  const s = Math.max(0, Math.floor(Number(sec) || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const ss = String(s % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

export async function api(path, { method = 'GET', body } = {}) {
  const res = await fetch(path, {
    method,
    headers: body !== undefined ? { 'content-type': 'application/json' } : {},
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  let data = {};
  try { data = await res.json(); } catch {}
  if (res.status === 401 && path !== '/api/login') {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    throw new Error(data.error || '未登录');
  }
  if (!res.ok) throw new Error(data.error || `请求失败 (${res.status})`);
  return data;
}

export function statusText(t) {
  if (t.status === 'ready') return '已完成';
  if (t.status === 'error') return '出错';
  if (t.status === 'cancelled') return '已取消';
  if (t.status === 'queued') return '排队中';
  return `${t.stage || '生成中'} · ${t.progress || 0}%`;
}

// 顶栏登录状态：启用密码时显示“退出登录”
export async function initSession() {
  try {
    const res = await fetch('/api/session');
    if (!res.ok) return;
    const s = await res.json();
    if (!s.authEnabled || !s.authed) return;
    const slot = document.getElementById('auth-slot');
    if (!slot) return;
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'small-btn';
    btn.textContent = '退出登录';
    btn.addEventListener('click', async () => {
      try { await fetch('/api/logout', { method: 'POST' }); } catch {}
      location.href = '/login';
    });
    slot.appendChild(btn);
  } catch {}
}
