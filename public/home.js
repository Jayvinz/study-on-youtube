import { esc, fmt, api, statusText, initSession } from './common.js';

initSession();

const form = document.getElementById('create-form');
const input = document.getElementById('url-input');
const err = document.getElementById('form-error');
const listEl = document.getElementById('task-list');
let listTimer = null;

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const url = input.value.trim();
  if (!url) return;
  err.textContent = '';
  const btn = form.querySelector('button');
  btn.disabled = true;
  btn.textContent = '创建中…';
  try {
    const task = await api('/api/tasks', { method: 'POST', body: { url } });
    location.href = `/study/${task.id}`;
  } catch (ex) {
    err.textContent = ex.message;
    btn.disabled = false;
    btn.textContent = '开始精学';
  }
});

listEl.addEventListener('click', async (e) => {
  const cancel = e.target.closest('[data-cancel]');
  if (cancel) {
    e.preventDefault();
    e.stopPropagation();
    try {
      await api(`/api/tasks/${cancel.dataset.cancel}/cancel`, { method: 'POST', body: {} });
      loadList();
    } catch (ex) {
      alert(ex.message);
    }
    return;
  }
  const del = e.target.closest('[data-del]');
  if (!del) return;
  e.preventDefault();
  e.stopPropagation();
  if (!confirm('删除这个精学任务及已生成的文稿？')) return;
  try {
    await api(`/api/tasks/${del.dataset.del}`, { method: 'DELETE' });
    loadList();
  } catch (ex) {
    alert(ex.message);
  }
});

// 缩略图加载失败时隐藏占位（CSP 禁止内联 onerror，改用捕获阶段监听）
listEl.addEventListener('error', (e) => {
  if (e.target?.tagName === 'IMG') e.target.style.visibility = 'hidden';
}, true);

function renderList(tasks) {
  if (!tasks.length) {
    listEl.innerHTML = '<div class="empty">还没有精学任务，先创建一个吧。</div>';
    return;
  }
  listEl.innerHTML = tasks.map((t) => {
    const active = t.status === 'queued' || t.status === 'running';
    return `
      <div class="task-card">
        <a class="task-link" href="/study/${t.id}">
          <div class="thumb-wrap"><img src="${esc(t.thumbnail || '')}" alt="" loading="lazy"></div>
          <div class="task-info">
            <div class="task-title">${esc(t.title || t.videoId)}</div>
            <div class="task-meta">${esc(t.author || '')}${t.duration ? ` · ${fmt(t.duration)}` : ''}</div>
            <div class="task-status s-${t.status}">${esc(statusText(t))}</div>
            ${active ? `<div class="bar"><i style="width:${t.progress || 0}%"></i></div>` : ''}
          </div>
        </a>
        <div class="card-actions">
          ${active ? `<button class="icon-btn cancel-btn" type="button" title="停止生成" data-cancel="${t.id}">停止</button>` : ''}
          <button class="icon-btn del-btn" type="button" title="删除" data-del="${t.id}">✕</button>
        </div>
      </div>`;
  }).join('');
}

async function loadList() {
  try {
    const data = await api('/api/tasks');
    renderList(data.tasks || []);
    const active = (data.tasks || []).some((t) => t.status === 'queued' || t.status === 'running');
    if (active && !listTimer) listTimer = setInterval(loadList, 2000);
    if (!active && listTimer) {
      clearInterval(listTimer);
      listTimer = null;
    }
  } catch (ex) {
    listEl.innerHTML = `<div class="empty">加载失败：${esc(ex.message)}</div>`;
  }
}

loadList();
