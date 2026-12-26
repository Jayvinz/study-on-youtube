import { esc, fmt, api, statusText, initPage, t, languageName } from './common.js';

const session = await initPage();
document.title = 'Study on YouTube';
const heroSub = document.getElementById('hero-sub');
if (heroSub) heroSub.textContent = t('home.heroSub', { lang: languageName(session.primaryLanguage || 'zh') });

const LIMIT = 20;
const params = new URLSearchParams(location.search);
const favOnly = params.get('fav') === '1';
let page = Math.max(1, Math.floor(Number(params.get('page')) || 1));

const form = document.getElementById('create-form');
const input = document.getElementById('url-input');
const err = document.getElementById('form-error');
const listEl = document.getElementById('task-list');
const paginationEl = document.getElementById('pagination');
const submitBtn = form.querySelector('button');
let listTimer = null;

document.querySelectorAll('.list-tab').forEach((a) => {
  a.classList.toggle('active', (a.dataset.tab === 'fav') === favOnly);
});

function syncUrl() {
  const q = new URLSearchParams();
  if (favOnly) q.set('fav', '1');
  if (page > 1) q.set('page', String(page));
  const qs = q.toString();
  history.replaceState(null, '', location.pathname + (qs ? `?${qs}` : ''));
}

form.addEventListener('submit', async (e) => {
  e.preventDefault();
  const url = input.value.trim();
  if (!url) return;
  err.textContent = '';
  submitBtn.disabled = true;
  submitBtn.textContent = t('home.creating');
  try {
    const task = await api('/api/tasks', { method: 'POST', body: { url } });
    location.href = `/study/${task.id}`;
  } catch (ex) {
    err.textContent = ex.code === 'invalid_url' ? t('home.invalidUrl') : ex.message;
    submitBtn.disabled = false;
    submitBtn.textContent = t('home.start');
  }
});

listEl.addEventListener('click', async (e) => {
  const fav = e.target.closest('[data-fav]');
  if (fav) {
    e.preventDefault();
    e.stopPropagation();
    if (fav.disabled) return;
    const isFav = fav.classList.contains('active');
    fav.disabled = true;
    try {
      await api(`/api/tasks/${fav.dataset.fav}/favorite`, {
        method: isFav ? 'DELETE' : 'POST',
        body: isFav ? undefined : {},
      });
      await loadList(page);
    } catch (ex) {
      fav.disabled = false;
      alert(ex.message);
    }
    return;
  }
  const cancel = e.target.closest('[data-cancel]');
  if (cancel) {
    e.preventDefault();
    e.stopPropagation();
    try {
      await api(`/api/tasks/${cancel.dataset.cancel}/cancel`, { method: 'POST', body: {} });
      loadList(page);
    } catch (ex) {
      alert(ex.message);
    }
    return;
  }
  const del = e.target.closest('[data-del]');
  if (!del) return;
  e.preventDefault();
  e.stopPropagation();
  if (!confirm(t('home.deleteConfirm'))) return;
  try {
    await api(`/api/tasks/${del.dataset.del}`, { method: 'DELETE' });
    loadList(page);
  } catch (ex) {
    alert(ex.message);
  }
});

paginationEl.addEventListener('click', (e) => {
  const btn = e.target.closest('[data-page]');
  if (!btn || btn.disabled) return;
  loadList(Number(btn.dataset.page));
});

// 缩略图加载失败时隐藏占位（CSP 禁止内联 onerror，改用捕获阶段监听）
listEl.addEventListener('error', (e) => {
  if (e.target?.tagName === 'IMG') e.target.style.visibility = 'hidden';
}, true);

function renderList(tasks) {
  if (!tasks.length) {
    listEl.innerHTML = `<div class="empty">${esc(favOnly ? t('home.emptyFav') : t('home.emptyAll'))}</div>`;
    return;
  }
  listEl.innerHTML = tasks.map((task) => {
    const active = task.status === 'queued' || task.status === 'running';
    const favTitle = t(task.favorite ? 'home.favRemove' : 'home.favAdd');
    return `
      <div class="task-card">
        <a class="task-link" href="/study/${task.id}">
          <div class="thumb-wrap"><img src="${esc(task.thumbnail || '')}" alt="" loading="lazy"></div>
          <div class="task-info">
            <div class="task-title">${esc(task.title || task.videoId)}</div>
            <div class="task-meta">${esc(task.author || '')}${task.duration ? ` · ${fmt(task.duration)}` : ''}</div>
            <div class="task-status s-${task.status}">${esc(statusText(task))}</div>
            ${active ? `<div class="bar"><i style="width:${task.progress || 0}%"></i></div>` : ''}
          </div>
        </a>
        <div class="card-actions">
          <button class="icon-btn fav-btn${task.favorite ? ' active' : ''}" type="button" title="${esc(favTitle)}" aria-label="${esc(favTitle)}" aria-pressed="${task.favorite ? 'true' : 'false'}" data-fav="${task.id}">${task.favorite ? '★' : '☆'}</button>
          ${active ? `<button class="icon-btn cancel-btn" type="button" title="${esc(t('study.stop'))}" data-cancel="${task.id}">${esc(t('home.stop'))}</button>` : ''}
          <button class="icon-btn del-btn" type="button" title="${esc(t('home.delete'))}" aria-label="${esc(t('home.delete'))}" data-del="${task.id}">✕</button>
        </div>
      </div>`;
  }).join('');
}

function pageNumbers(cur, totalPages) {
  if (totalPages <= 7) return Array.from({ length: totalPages }, (_, i) => i + 1);
  const start = Math.max(2, cur - 1);
  const end = Math.min(totalPages - 1, cur + 1);
  const out = [1];
  if (start > 2) out.push('…');
  for (let i = start; i <= end; i++) out.push(i);
  if (end < totalPages - 1) out.push('…');
  out.push(totalPages);
  return out;
}

function renderPagination(total, cur, totalPages) {
  if (!total) {
    paginationEl.hidden = true;
    paginationEl.innerHTML = '';
    return;
  }
  paginationEl.hidden = false;
  paginationEl.innerHTML = `<span class="page-info">${esc(t('home.pageInfo', { total, cur, totalPages }))}</span>
    <button class="page-btn" type="button" data-page="${cur - 1}" ${cur <= 1 ? 'disabled' : ''}>${esc(t('home.prev'))}</button>
    ${pageNumbers(cur, totalPages).map((p) => (p === '…'
      ? '<span class="page-info">…</span>'
      : `<button class="page-btn${p === cur ? ' active' : ''}" type="button" data-page="${p}"${p === cur ? ' aria-current="page"' : ''}>${p}</button>`)).join('')}
    <button class="page-btn" type="button" data-page="${cur + 1}" ${cur >= totalPages ? 'disabled' : ''}>${esc(t('home.next'))}</button>`;
}

async function loadList(targetPage = page) {
  page = Math.max(1, Math.floor(Number(targetPage) || 1));
  const q = new URLSearchParams({ page: String(page), limit: String(LIMIT) });
  if (favOnly) q.set('favorite', '1');
  try {
    const data = await api(`/api/tasks?${q.toString()}`);
    const tasks = data.tasks || data.items || [];
    const total = Number(data.total) || 0;
    const totalPages = Number(data.totalPages) || Math.max(1, Math.ceil(total / LIMIT));
    if (!tasks.length && page > 1 && page > totalPages) return loadList(totalPages);
    page = Number(data.page) || page;
    syncUrl();
    renderList(tasks);
    renderPagination(total, page, totalPages);
    const active = tasks.some((task) => task.status === 'queued' || task.status === 'running');
    if (active && !listTimer) listTimer = setInterval(() => loadList(page), 2000);
    if (!active && listTimer) {
      clearInterval(listTimer);
      listTimer = null;
    }
  } catch (ex) {
    listEl.innerHTML = `<div class="empty">${esc(t('home.loadFailed', { msg: ex.message }))}</div>`;
    paginationEl.hidden = true;
  }
}

loadList(page);
