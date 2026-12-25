import { esc, fmt, api, statusText, initSession } from './common.js';
import { renderMarkdown } from './markdown.js';

initSession();

let player = null;
let playerReady = false;
let playing = false;
let syncTimer = null;
let activeSegs = null;
let activeSegEls = null;
let activeIdx = -1;
let segMode = 'both'; // 字幕显示：zh（中文）| en（英文原文）| both（中英对照，默认）
let pendingSeek = null;
let ytApiPromise = null;

document.addEventListener('visibilitychange', () => {
  if (document.hidden) window.__flushNotes?.();
  else window.__resumeNotes?.();
});
window.addEventListener('pagehide', () => window.__flushNotes?.());

function loadYtApi(force = false) {
  if (window.YT && window.YT.Player) return Promise.resolve(window.YT);
  if (ytApiPromise && !force) return ytApiPromise;
  let p = null;
  p = new Promise((resolve) => {
    let done = false;
    const finish = (v) => {
      if (done) return;
      done = true;
      clearInterval(poll);
      clearTimeout(timer);
      if (ytApiPromise === p) ytApiPromise = null;
      resolve(v);
    };
    const prev = window.onYouTubeIframeAPIReady;
    window.onYouTubeIframeAPIReady = () => {
      if (typeof prev === 'function') { try { prev(); } catch {} }
      finish(window.YT && window.YT.Player ? window.YT : null);
    };
    if (force) document.querySelector('script[src="https://www.youtube.com/iframe_api"]')?.remove();
    if (!document.querySelector('script[src="https://www.youtube.com/iframe_api"]')) {
      const s = document.createElement('script');
      s.src = 'https://www.youtube.com/iframe_api';
      s.onerror = () => { s.remove(); finish(null); };
      document.head.appendChild(s);
    }
    const poll = setInterval(() => {
      if (window.YT && window.YT.Player) finish(window.YT);
    }, 300);
    const timer = setTimeout(() => finish(window.YT && window.YT.Player ? window.YT : null), 10000);
  });
  ytApiPromise = p;
  return p;
}

const id = (location.pathname.match(/^\/study\/([a-f0-9]+)\/?$/) || [])[1];
if (!id) {
  document.getElementById('task-title').textContent = '无效的任务链接';
  document.getElementById('panel-doc').innerHTML = '<div class="placeholder">请从 <a href="/">任务列表</a> 进入学习页。</div>';
} else {
  init(id);
}

async function init(id) {
  const el = {
    title: document.getElementById('task-title'),
    meta: document.getElementById('task-meta'),
    btnFavorite: document.getElementById('btn-favorite'),
    progressPanel: document.getElementById('progress-panel'),
    stage: document.getElementById('progress-stage'),
    pct: document.getElementById('progress-pct'),
    bar: document.getElementById('progress-bar'),
    error: document.getElementById('task-error'),
    notes: document.getElementById('notes'),
    notesPreview: document.getElementById('notes-preview'),
    notesBody: document.getElementById('notes-body'),
    togglePreview: document.getElementById('toggle-preview'),
    btnSaveNotes: document.getElementById('btn-save-notes'),
    notesStatus: document.getElementById('notes-status'),
    panels: {
      doc: document.getElementById('panel-doc'),
      transcript: document.getElementById('panel-transcript'),
      quiz: document.getElementById('panel-quiz'),
    },
  };

  document.querySelectorAll('.tab').forEach((btn) => btn.addEventListener('click', () => {
    document.querySelectorAll('.tab').forEach((b) => b.classList.toggle('active', b === btn));
    for (const name of ['doc', 'transcript', 'quiz']) el.panels[name].hidden = name !== btn.dataset.tab;
    if (btn.dataset.tab === 'transcript' && activeIdx >= 0) activeSegEls?.[activeIdx]?.scrollIntoView({ block: 'nearest' });
  }));

  // 笔记 Markdown 实时预览 + 显示/隐藏
  function renderPreview() {
    const src = el.notes.value;
    el.notesPreview.innerHTML = src.trim()
      ? renderMarkdown(src)
      : '<p class="preview-empty">预览区：输入 Markdown 后在这里实时渲染。</p>';
  }
  function setPreviewVisible(visible, persist = true) {
    el.notesBody.classList.toggle('hide-preview', !visible);
    el.togglePreview.setAttribute('aria-pressed', String(visible));
    el.togglePreview.classList.toggle('active', visible);
    el.togglePreview.textContent = visible ? '预览' : '预览已隐藏';
    if (persist) { try { localStorage.setItem('ytstudy.notesPreview', visible ? '1' : '0'); } catch {} }
  }
  let previewVisible = true;
  try { previewVisible = localStorage.getItem('ytstudy.notesPreview') !== '0'; } catch {}
  setPreviewVisible(previewVisible, false);
  renderPreview();
  el.togglePreview.addEventListener('click', () => {
    previewVisible = !previewVisible;
    setPreviewVisible(previewVisible);
  });

  // 视频区域：宽屏/标准切换 + 全屏
  const studyEl = document.getElementById('study');
  const playerWrap = document.getElementById('player-wrap');
  const btnTheater = document.getElementById('btn-theater');
  const btnFullscreen = document.getElementById('btn-fullscreen');
  const playerOverlay = document.getElementById('player-overlay');
  const playerSpinner = document.getElementById('player-spinner');
  const playerOverlayText = document.getElementById('player-overlay-text');
  const playerOverlayHint = document.getElementById('player-overlay-hint');
  const playerRetry = document.getElementById('player-retry');
  const playerCaption = document.getElementById('player-caption');
  let playerLoadTimer = null;
  let playerFailed = false;
  let captionText = null;

  function setCaption(text) {
    const next = String(text || '').trim();
    if (next === captionText) return;
    captionText = next;
    playerCaption.textContent = next;
    playerCaption.hidden = !next;
  }

  function setPlayerOverlay(mode, detail = '') {
    playerOverlay.hidden = mode === 'hidden';
    if (mode === 'hidden') return;
    const loading = mode === 'loading';
    playerSpinner.hidden = !loading;
    playerOverlayText.textContent = loading ? '播放器加载中…' : '播放器加载失败';
    playerOverlayHint.textContent = loading ? '' : [detail, '请检查网络能否访问 YouTube，或稍后重试。'].filter(Boolean).join(' ');
    playerRetry.hidden = loading;
  }

  function clearPlayerLoadTimer() {
    clearTimeout(playerLoadTimer);
    playerLoadTimer = null;
  }

  function showPlayerError(detail) {
    playerFailed = true;
    clearPlayerLoadTimer();
    setCaption('');
    setPlayerOverlay('error', detail);
  }

  function markPlayerReady() {
    playerFailed = false;
    playerReady = true;
    clearPlayerLoadTimer();
    setPlayerOverlay('hidden');
    if (pendingSeek != null && player && typeof player.seekTo === 'function') {
      player.seekTo(pendingSeek, true);
      pendingSeek = null;
    }
    syncTime();
  }
  function setTheater(on, persist = true) {
    studyEl.classList.toggle('theater', on);
    btnTheater.textContent = on ? '标准' : '宽屏';
    btnTheater.classList.toggle('active', on);
    if (persist) { try { localStorage.setItem('ytstudy.theater', on ? '1' : '0'); } catch {} }
  }
  let theater = false;
  try { theater = localStorage.getItem('ytstudy.theater') === '1'; } catch {}
  setTheater(theater, false);
  btnTheater.addEventListener('click', () => setTheater(!studyEl.classList.contains('theater')));
  const canFullscreen = !!(playerWrap.requestFullscreen || playerWrap.webkitRequestFullscreen);
  if (!canFullscreen) {
    btnFullscreen.disabled = true;
    btnFullscreen.title = '当前浏览器不支持全屏 API，可使用播放器自带的全屏按钮';
  } else {
    btnFullscreen.addEventListener('click', () => {
      if (document.fullscreenElement) document.exitFullscreen?.();
      else (playerWrap.requestFullscreen || playerWrap.webkitRequestFullscreen).call(playerWrap);
    });
  }

  const st = { notesLoaded: false, notesSaved: '', docDone: false, transcriptDone: false, quizDone: false, videoId: null };
  const AUTOSAVE_MS = 1000;
  const MAX_SAVE_WAIT_MS = 5000;
  let saveTimer = null;
  let maxWaitTimer = null;
  let saving = false;
  let saveQueued = false;
  let savedLabel = '';

  playerRetry.addEventListener('click', () => {
    if (st.videoId) setupPlayer(st.videoId, true);
  });

  function seekTo(t) {
    const target = Math.max(0, Number(t) || 0);
    if (player && playerReady && typeof player.seekTo === 'function') {
      player.seekTo(target, true);
      player.playVideo();
      syncTime();
    } else {
      pendingSeek = target;
    }
  }

  function setupPlayer(videoId, force = false) {
    if (!force && st.videoId === videoId) return;
    if (force) {
      clearPlayerLoadTimer();
      try { player?.destroy?.(); } catch {}
      player = null;
      playerReady = false;
      playing = false;
      const ytEl = document.getElementById('yt-player');
      if (ytEl) ytEl.innerHTML = '';
      activeIdx = -1;
    }
    st.videoId = videoId;
    playerFailed = false;
    setCaption('');
    setPlayerOverlay('loading');
    clearPlayerLoadTimer();
    playerLoadTimer = setTimeout(() => {
      if (!playerReady) showPlayerError('加载超时。');
    }, 20000);
    loadYtApi(force).then((YT) => {
      if (st.videoId !== videoId) return;
      if (!YT) {
        showPlayerError('无法加载 YouTube 播放器脚本。');
        return;
      }
      try {
        player = new YT.Player('yt-player', {
          videoId,
          playerVars: { enablejsapi: 1, origin: location.origin, rel: 0, playsinline: 1 },
          events: {
            onReady: () => {
              if (st.videoId !== videoId) return;
              markPlayerReady();
            },
            onStateChange: (e) => {
              if (st.videoId !== videoId) return;
              playing = e.data === 1;
              if (!playerFailed && !playerReady) markPlayerReady();
              syncTime();
            },
            onError: (e) => {
              if (st.videoId !== videoId) return;
              const code = e?.data;
              const detail = {
                2: '视频参数无效。',
                5: '当前浏览器无法播放该视频。',
                100: '视频不存在或已设为私密。',
                101: '视频不允许嵌入播放。',
                150: '视频不允许嵌入播放。',
              }[code] || (code != null ? `YouTube 播放错误（代码 ${code}）。` : '');
              showPlayerError(detail);
            },
          },
        });
      } catch (err) {
        showPlayerError(`初始化失败：${err?.message || err}。`);
      }
      if (!syncTimer) syncTimer = setInterval(syncTime, 250);
    });
  }

  // 字幕显示文本：按当前语言模式取中文 / 英文原文 / 中英对照
  function segCaption(seg) {
    const zh = String(seg.text || '').trim();
    const orig = String(seg.orig || '').trim();
    if (segMode === 'en') return orig || zh;
    if (segMode === 'both' && orig) return `${zh}\n${orig}`;
    return zh;
  }

  function captionAt(t) {
    const segs = activeSegs;
    if (!segs || !segs.length) return '';
    let lo = 0;
    let hi = segs.length - 1;
    let idx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (Number(segs[mid].start) <= t) { idx = mid; lo = mid + 1; } else hi = mid - 1;
    }
    for (let i = idx; i >= 0; i--) {
      const s = segs[i];
      if (Number(s.start) <= t && t <= Number(s.end)) return segCaption(s);
    }
    return '';
  }

  function syncTime() {
    if (!playerReady || !player || typeof player.getCurrentTime !== 'function') return;
    let t;
    try { t = Number(player.getCurrentTime()); } catch { return; }
    if (!Number.isFinite(t)) return;
    setCaption(captionAt(t));
    if (!activeSegs || !activeSegEls || !activeSegEls.length) return;
    const segs = activeSegs;
    let idx = activeIdx;
    if (idx < 0 || idx >= segs.length) idx = 0;
    while (idx > 0 && segs[idx].start > t) idx--;
    while (idx < segs.length - 1 && segs[idx + 1].start <= t) idx++;
    if (idx >= 0 && (segs[idx].start > t || t > Number(segs[idx].end))) idx = -1;
    if (idx === activeIdx) return;
    if (activeIdx >= 0) activeSegEls[activeIdx]?.classList.remove('active');
    activeIdx = idx;
    if (idx >= 0) {
      const node = activeSegEls[idx];
      node?.classList.add('active');
      if (playing && !el.panels.transcript.hidden) node?.scrollIntoView({ block: 'nearest' });
    }
  }

  function notesDirty() {
    return st.notesLoaded && el.notes.value !== st.notesSaved;
  }
  function savedTimeLabel(ts) {
    return '已保存 ' + new Date(ts || Date.now()).toLocaleTimeString('zh-CN', { hour12: false });
  }
  function clearSaveTimers() {
    clearTimeout(saveTimer);
    saveTimer = null;
    clearTimeout(maxWaitTimer);
    maxWaitTimer = null;
  }
  function scheduleAutoSave() {
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => { saveTimer = null; saveNotes(); }, AUTOSAVE_MS);
    if (!maxWaitTimer) {
      // 持续输入时兜底：从这轮未保存编辑起最多等 5s 必存一次
      maxWaitTimer = setTimeout(() => { maxWaitTimer = null; saveNotes(); }, MAX_SAVE_WAIT_MS);
    }
  }
  function setSaveBusy(busy) {
    el.btnSaveNotes.disabled = busy;
    el.btnSaveNotes.textContent = busy ? '保存中…' : '保存';
    el.btnSaveNotes.setAttribute('aria-busy', String(busy));
  }
  async function saveNotes({ manual = false } = {}) {
    if (!st.notesLoaded) return;
    clearSaveTimers();
    if (saving) { saveQueued = true; return; }
    const notes = el.notes.value;
    if (notes === st.notesSaved) {
      if (manual) el.notesStatus.textContent = savedLabel || '已保存';
      return;
    }
    saving = true;
    setSaveBusy(true);
    el.notesStatus.textContent = '保存中…';
    let ok = false;
    try {
      const r = await api(`/api/tasks/${id}/notes`, { method: 'PATCH', body: { notes } });
      st.notesSaved = notes;
      savedLabel = savedTimeLabel(r.notesAt);
      el.notesStatus.textContent = notesDirty() ? '未保存' : savedLabel;
      ok = true;
    } catch (e) {
      el.notesStatus.textContent = '保存失败：' + e.message;
    } finally {
      saving = false;
      setSaveBusy(false);
      const dirty = notesDirty();
      if (saveQueued) {
        saveQueued = false;
        if (dirty) saveNotes();
        else if (ok) el.notesStatus.textContent = savedLabel;
      } else if (ok && dirty) {
        scheduleAutoSave();
      }
    }
  }
  function flushNotesOnHide() {
    if (!st.notesLoaded) return;
    clearSaveTimers();
    const notes = el.notes.value;
    if (notes === st.notesSaved) return;
    try {
      fetch(`/api/tasks/${id}/notes`, {
        method: 'PATCH',
        keepalive: true,
        headers: { 'content-type': 'application/json' },
        body: JSON.stringify({ notes }),
      }).catch(() => {});
    } catch {}
  }
  window.__flushNotes = flushNotesOnHide;
  window.__resumeNotes = () => { if (notesDirty() && !saving) scheduleAutoSave(); };

  el.notes.addEventListener('input', () => {
    renderPreview();
    if (!st.notesLoaded) return;
    if (!notesDirty()) {
      clearSaveTimers();
      el.notesStatus.textContent = savedLabel || '已保存';
      return;
    }
    el.notesStatus.textContent = saving ? '未保存' : '编辑中…';
    scheduleAutoSave();
  });
  el.notes.addEventListener('blur', () => { clearSaveTimers(); saveNotes(); });
  el.btnSaveNotes.addEventListener('click', () => saveNotes({ manual: true }));
  document.addEventListener('keydown', (e) => {
    if (!(e.ctrlKey || e.metaKey) || e.altKey || e.shiftKey) return;
    if (e.key.toLowerCase() !== 's') return;
    e.preventDefault();
    if (!e.repeat) saveNotes({ manual: true });
  });

  document.getElementById('insert-time').addEventListener('click', () => {
    const t = player && playerReady ? Math.floor(player.getCurrentTime()) : 0;
    const stamp = `[${fmt(t)}] `;
    const start = el.notes.selectionStart ?? el.notes.value.length;
    const end = el.notes.selectionEnd ?? start;
    el.notes.value = el.notes.value.slice(0, start) + stamp + el.notes.value.slice(end);
    const pos = start + stamp.length;
    el.notes.focus();
    el.notes.setSelectionRange(pos, pos);
    el.notes.dispatchEvent(new Event('input'));
  });
  const cancelBtn = document.getElementById('cancel-btn');
  cancelBtn.addEventListener('click', async () => {
    cancelBtn.disabled = true;
    cancelBtn.textContent = '停止中…';
    try {
      await api(`/api/tasks/${id}/cancel`, { method: 'POST', body: {} });
      refresh();
    } catch (e) {
      el.error.hidden = false;
      el.error.textContent = e.message;
    } finally {
      cancelBtn.disabled = false;
      cancelBtn.textContent = '停止生成';
    }
  });

  function renderDoc(container, doc) {
    const hasImage = doc.sections.some((s) => s.image);
    const html = [];
    if (doc.intro) html.push(`<div class="doc-intro"><p>${esc(doc.intro)}</p></div>`);
    if (!hasImage && doc.thumbnail) html.push(`<img class="doc-hero" src="${esc(doc.thumbnail)}" alt="">`);
    for (const s of doc.sections) {
      html.push(`<article class="doc-section">
        ${s.image ? `<img class="doc-img" src="${esc(s.image)}" alt="" loading="lazy">` : ''}
        <h3><button class="time-link" data-seek="${s.time}" type="button">${fmt(s.time)}</button>${esc(s.heading)}</h3>
        ${s.summary ? `<p>${esc(s.summary)}</p>` : ''}
        ${s.points?.length ? `<ul>${s.points.map((p) => `<li>${esc(p)}</li>`).join('')}</ul>` : ''}
        ${s.terms?.length ? `<div class="terms">${s.terms.map((t) => `<div class="term"><b>${esc(t.term)}</b><span>${esc(t.desc)}</span></div>`).join('')}</div>` : ''}
        ${s.question ? `<div class="think"><b>带着问题看：</b>${esc(s.question)}</div>` : ''}
      </article>`);
    }
    container.innerHTML = html.join('');
    container.querySelectorAll('[data-seek]').forEach((b) => b.addEventListener('click', () => seekTo(Number(b.dataset.seek))));
  }

  const SEG_MODES = [['zh', '中文'], ['en', '英文'], ['both', '中英']];

  function transcriptHasOrig(transcript) {
    return !!transcript && Array.isArray(transcript.segments) && transcript.segments.some((s) => s && typeof s.orig === 'string' && s.orig.trim());
  }

  function renderSegList(list, transcript) {
    const hasOrig = transcriptHasOrig(transcript);
    // 未保存原文（中文原声或旧任务）时：英文模式回退中文，中英只显示中文
    const mode = segMode === 'en' && !hasOrig ? 'zh' : segMode;
    activeSegs = transcript.segments;
    list.innerHTML = transcript.segments.map((s, i) => {
      const zh = esc(s.text || '');
      const orig = typeof s.orig === 'string' ? s.orig.trim() : '';
      let textHtml;
      if (mode === 'en') textHtml = esc(orig || s.text || '');
      else if (mode === 'both' && orig) textHtml = `<span class="seg-zh">${zh}</span><span class="seg-en">${esc(orig)}</span>`;
      else textHtml = zh;
      return `<button class="seg" type="button" data-i="${i}" data-start="${s.start}"><span class="seg-time">${fmt(s.start)}</span><span class="seg-text">${textHtml}</span></button>`;
    }).join('');
    activeSegEls = Array.from(list.querySelectorAll('.seg'));
    activeIdx = -1;
    activeSegEls.forEach((node) => node.addEventListener('click', () => seekTo(Number(node.dataset.start))));
    syncTime();
  }

  function renderTranscript(container, transcript) {
    const srcLabel = {
      asr: '本地语音识别',
      'asr+llm': '本地语音识别 + LLM 修正',
      'asr+translated': '本地语音识别 + AI 翻译',
      'asr+llm+translated': '本地语音识别 + LLM 修正 + AI 翻译',
      translated: 'AI 翻译字幕',
      human: '人工字幕',
      auto: '自动字幕',
    }[transcript.source] || '字幕';
    const hasOrig = transcriptHasOrig(transcript);
    if (!hasOrig && segMode === 'en') segMode = 'zh';
    const modesHtml = SEG_MODES.map(([m, label]) => {
      const disabled = m === 'en' && !hasOrig;
      return `<button type="button" class="seg-mode${m === segMode ? ' active' : ''}" data-mode="${m}" aria-pressed="${m === segMode}"${disabled ? ' disabled title="该任务没有原文（原声为中文或为旧任务）"' : ''}>${label}</button>`;
    }).join('');
    container.innerHTML = `<div class="transcript-note">
        <span class="transcript-source">字幕来源：${srcLabel}（${esc(transcript.lang)}）· 点击任意一句跳转到对应位置</span>
        <span class="seg-modes" role="group" aria-label="字幕语言">${modesHtml}</span>
      </div>
      <div class="transcript-list"></div>`;
    const list = container.querySelector('.transcript-list');
    renderSegList(list, transcript);
    container.querySelectorAll('.seg-mode').forEach((btn) => {
      btn.addEventListener('click', () => {
        if (btn.disabled || segMode === btn.dataset.mode) return;
        segMode = btn.dataset.mode;
        container.querySelectorAll('.seg-mode').forEach((b) => {
          const on = b.dataset.mode === segMode;
          b.classList.toggle('active', on);
          b.setAttribute('aria-pressed', String(on));
        });
        renderSegList(list, transcript);
      });
    });
  }

  function renderQuiz(container, quiz) {
    container.innerHTML = `<div class="quiz">${quiz.questions.map((q, qi) => `
      <div class="quiz-q" data-q="${qi}">
        <div class="q-title">${qi + 1}. ${esc(q.question)}</div>
        <div class="opts">${q.options.map((o, oi) => `<label class="opt"><input type="radio" name="q${qi}" value="${oi}"><span>${esc(o)}</span></label>`).join('')}</div>
        <div class="q-explain" hidden></div>
      </div>`).join('')}
      <div class="quiz-actions"><button id="quiz-submit" class="primary" type="button">提交答案</button><span id="quiz-result"></span></div>
    </div>`;
    container.querySelector('#quiz-submit').addEventListener('click', () => {
      let correct = 0;
      let answered = 0;
      quiz.questions.forEach((q, qi) => {
        const box = container.querySelector(`.quiz-q[data-q="${qi}"]`);
        const picked = box.querySelector(`input[name="q${qi}"]:checked`);
        box.querySelectorAll('.opt').forEach((lab, oi) => {
          lab.classList.remove('correct', 'wrong');
          if (oi === q.answer) lab.classList.add('correct');
          if (picked && Number(picked.value) === oi && oi !== q.answer) lab.classList.add('wrong');
        });
        if (picked) {
          answered++;
          if (Number(picked.value) === q.answer) correct++;
        }
        const ex = box.querySelector('.q-explain');
        ex.hidden = false;
        ex.textContent = `正确答案：${q.options[q.answer]}。${q.explanation || ''}`;
      });
      container.querySelector('#quiz-result').textContent = `已答 ${answered}/${quiz.questions.length}，答对 ${correct} 题`;
    });
  }

  function update(task) {
    document.title = `${task.title || 'YT 精学'} · YT 精学`;
    el.title.textContent = task.title || task.videoId;
    if (typeof task.favorite !== 'undefined') {
      favorite = !!task.favorite;
      renderFavorite();
    }
    el.meta.innerHTML = [
      task.author ? esc(task.author) : '',
      task.duration ? fmt(task.duration) : '',
      `<span class="badge s-${task.status}">${esc(statusText(task))}</span>`,
    ].filter(Boolean).join(' · ');

    if (task.status === 'running' || task.status === 'queued') {
      el.progressPanel.hidden = false;
      el.error.hidden = true;
      el.stage.textContent = task.status === 'queued' ? '排队中，等待前一个任务完成…' : (task.stage || '生成中…');
      el.pct.textContent = `${task.progress || 0}%`;
      el.bar.style.width = `${task.progress || 0}%`;
      cancelBtn.hidden = false;
    } else if (task.status === 'error' || task.status === 'cancelled') {
      el.progressPanel.hidden = false;
      el.stage.textContent = task.status === 'cancelled' ? '已取消' : '生成中断';
      el.pct.textContent = '';
      el.bar.style.width = '0%';
      el.error.hidden = false;
      const errText = task.status === 'cancelled' ? '任务已取消' : (task.error || '生成失败');
      const cookieIssue = task.status === 'error' && /Cookie 管理|cookies? 可能已过期|Login required|Sign in to confirm|not a bot/i.test(`${task.error || ''} ${task.stage || ''}`);
      el.error.innerHTML = `<span>${esc(errText)}${cookieIssue ? ' <a class="inline-link" href="/cookies">前往 Cookie 管理 →</a>' : ''}</span><button class="primary" id="retry-btn" type="button">重试</button>`;
      document.getElementById('retry-btn').onclick = async () => {
        const btn = document.getElementById('retry-btn');
        btn.disabled = true;
        btn.textContent = '重试中…';
        try {
          await api(`/api/tasks/${id}/retry`, { method: 'POST', body: {} });
          st.docDone = false;
          st.transcriptDone = false;
          st.quizDone = false;
          activeSegs = null;
          activeSegEls = null;
          activeIdx = -1;
          refresh();
        } catch (e) {
          el.error.querySelector('span').textContent = e.message;
          btn.disabled = false;
          btn.textContent = '重试';
        }
      };
    } else {
      el.progressPanel.hidden = true;
    }
    if (task.status !== 'running' && task.status !== 'queued') {
      cancelBtn.hidden = true;
    }

    if (task.videoId) setupPlayer(task.videoId);
    else if (!st.videoId) showPlayerError('缺少视频 ID。');

    if (!st.notesLoaded) {
      el.notes.value = task.notes || '';
      st.notesSaved = el.notes.value;
      st.notesLoaded = true;
      renderPreview();
      if (task.notesAt) {
        savedLabel = savedTimeLabel(task.notesAt);
        el.notesStatus.textContent = savedLabel;
      }
    }

    const waitText = task.status === 'cancelled' ? '任务已取消，请重试' : task.status === 'error' ? '生成中断，请重试' : task.status === 'ready' ? '暂无内容' : `${task.stage || '生成中'}…`;
    if (task.doc) {
      if (!st.docDone) { renderDoc(el.panels.doc, task.doc); st.docDone = true; }
    } else if (!st.docDone) {
      el.panels.doc.innerHTML = `<div class="placeholder">📝 预习文稿生成中…<br><small>${esc(waitText)}</small></div>`;
    }
    if (task.transcript) {
      if (!st.transcriptDone) { renderTranscript(el.panels.transcript, task.transcript); st.transcriptDone = true; }
    } else if (!st.transcriptDone) {
      el.panels.transcript.innerHTML = `<div class="placeholder">🎧 语音识别字幕生成中…<br><small>${esc(waitText)}</small></div>`;
    }
    if (task.quiz) {
      if (!st.quizDone) { renderQuiz(el.panels.quiz, task.quiz); st.quizDone = true; }
    } else if (!st.quizDone) {
      el.panels.quiz.innerHTML = `<div class="placeholder">🧠 测验题生成中…<br><small>${esc(waitText)}</small></div>`;
    }
  }

  let pollTimer = null;
  async function refresh() {
    let task;
    try {
      task = await api(`/api/tasks/${id}`);
    } catch (e) {
      el.title.textContent = '任务加载失败';
      el.panels.doc.innerHTML = `<div class="placeholder">${esc(e.message)} · <a href="/">返回列表</a></div>`;
      return;
    }
    update(task);
    if (task.status === 'queued' || task.status === 'running') {
      if (!pollTimer) pollTimer = setInterval(refresh, 1500);
    } else if (pollTimer) {
      clearInterval(pollTimer);
      pollTimer = null;
    }
  }

  let favorite = false;
  let favoriteBusy = false;
  function renderFavorite() {
    el.btnFavorite.hidden = false;
    el.btnFavorite.textContent = favorite ? '★ 取消收藏' : '☆ 收藏';
    el.btnFavorite.classList.toggle('active', favorite);
    el.btnFavorite.title = favorite ? '取消收藏' : '收藏';
    el.btnFavorite.setAttribute('aria-pressed', String(favorite));
    el.btnFavorite.setAttribute('aria-label', favorite ? '取消收藏' : '收藏');
  }
  el.btnFavorite.addEventListener('click', async () => {
    if (favoriteBusy) return;
    favoriteBusy = true;
    el.btnFavorite.disabled = true;
    try {
      const r = await api(`/api/tasks/${id}/favorite`, {
        method: favorite ? 'DELETE' : 'POST',
        body: favorite ? undefined : {},
      });
      favorite = !!r.favorite;
      renderFavorite();
    } catch (e) {
      alert('收藏操作失败：' + e.message);
    } finally {
      favoriteBusy = false;
      el.btnFavorite.disabled = false;
    }
  });

  await refresh();
}
