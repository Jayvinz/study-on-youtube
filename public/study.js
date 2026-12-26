import { esc, fmt, api, statusText, stageText, initPage, t, nativeName } from './common.js';
import { renderMarkdown } from './markdown.js';

const session = await initPage();
const primaryLang = session.primaryLanguage || 'zh';
document.title = t('study.pageTitle');

let player = null;
let playerReady = false;
let playing = false;
let syncTimer = null;
let activeSegs = null;
let activeSegEls = null;
let activeIdx = -1;
let segMode = 'both'; // 字幕显示：primary（主语言）| orig（原文）| both（双语对照，默认）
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
  document.getElementById('task-title').textContent = t('study.invalidLink');
  document.getElementById('panel-doc').innerHTML = `<div class="placeholder"><a href="/">${esc(t('study.invalidLinkHint'))}</a></div>`;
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
      : `<p class="preview-empty">${esc(t('notes.previewEmpty'))}</p>`;
  }
  function setPreviewVisible(visible, persist = true) {
    el.notesBody.classList.toggle('hide-preview', !visible);
    el.togglePreview.setAttribute('aria-pressed', String(visible));
    el.togglePreview.classList.toggle('active', visible);
    el.togglePreview.textContent = visible ? t('notes.preview') : t('notes.previewHidden');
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
    playerOverlayText.textContent = loading ? t('player.loading') : t('player.failed');
    playerOverlayHint.textContent = loading ? '' : [detail, t('player.hint')].filter(Boolean).join(' ');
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
    btnTheater.textContent = on ? t('player.standard') : t('player.theater');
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
    btnFullscreen.title = t('player.unsupportedFullscreen');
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

  function seekTo(time) {
    const target = Math.max(0, Number(time) || 0);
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
      if (!playerReady) showPlayerError(t('player.timeout'));
    }, 20000);
    loadYtApi(force).then((YT) => {
      if (st.videoId !== videoId) return;
      if (!YT) {
        showPlayerError(t('player.scriptFailed'));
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
                2: t('player.err2'),
                5: t('player.err5'),
                100: t('player.err100'),
                101: t('player.err101'),
                150: t('player.err150'),
              }[code] || (code != null ? t('player.errGeneric', { code }) : '');
              showPlayerError(detail);
            },
          },
        });
      } catch (err) {
        showPlayerError(t('player.initFailed', { msg: err?.message || err }));
      }
      if (!syncTimer) syncTimer = setInterval(syncTime, 250);
    });
  }

  // 字幕显示文本：按当前语言模式取主语言译文 / 原文 / 双语对照
  function segCaption(seg) {
    const primaryText = String(seg.text || '').trim();
    const orig = String(seg.orig || '').trim();
    if (segMode === 'orig') return orig || primaryText;
    if (segMode === 'both' && orig) return `${primaryText}\n${orig}`;
    return primaryText;
  }

  function captionAt(time) {
    const segs = activeSegs;
    if (!segs || !segs.length) return '';
    let lo = 0;
    let hi = segs.length - 1;
    let idx = -1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (Number(segs[mid].start) <= time) { idx = mid; lo = mid + 1; } else hi = mid - 1;
    }
    for (let i = idx; i >= 0; i--) {
      const s = segs[i];
      if (Number(s.start) <= time && time <= Number(s.end)) return segCaption(s);
    }
    return '';
  }

  function syncTime() {
    if (!playerReady || !player || typeof player.getCurrentTime !== 'function') return;
    let time;
    try { time = Number(player.getCurrentTime()); } catch { return; }
    if (!Number.isFinite(time)) return;
    setCaption(captionAt(time));
    if (!activeSegs || !activeSegEls || !activeSegEls.length) return;
    const segs = activeSegs;
    let idx = activeIdx;
    if (idx < 0 || idx >= segs.length) idx = 0;
    while (idx > 0 && segs[idx].start > time) idx--;
    while (idx < segs.length - 1 && segs[idx + 1].start <= time) idx++;
    if (idx >= 0 && (segs[idx].start > time || time > Number(segs[idx].end))) idx = -1;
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
    const locale = document.documentElement.lang || 'zh-CN';
    return t('notes.savedAt', { time: new Date(ts || Date.now()).toLocaleTimeString(locale, { hour12: false }) });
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
    el.btnSaveNotes.textContent = busy ? t('notes.saving') : t('notes.save');
    el.btnSaveNotes.setAttribute('aria-busy', String(busy));
  }
  async function saveNotes({ manual = false } = {}) {
    if (!st.notesLoaded) return;
    clearSaveTimers();
    if (saving) { saveQueued = true; return; }
    const notes = el.notes.value;
    if (notes === st.notesSaved) {
      if (manual) el.notesStatus.textContent = savedLabel || t('notes.saved');
      return;
    }
    saving = true;
    setSaveBusy(true);
    el.notesStatus.textContent = t('notes.saving');
    let ok = false;
    try {
      const r = await api(`/api/tasks/${id}/notes`, { method: 'PATCH', body: { notes } });
      st.notesSaved = notes;
      savedLabel = savedTimeLabel(r.notesAt);
      el.notesStatus.textContent = notesDirty() ? t('notes.unsaved') : savedLabel;
      ok = true;
    } catch (e) {
      el.notesStatus.textContent = t('notes.saveFailed', { msg: e.message });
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
      el.notesStatus.textContent = savedLabel || t('notes.saved');
      return;
    }
    el.notesStatus.textContent = saving ? t('notes.unsaved') : t('notes.editing');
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
    const timeValue = player && playerReady ? Math.floor(player.getCurrentTime()) : 0;
    const stamp = `[${fmt(timeValue)}] `;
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
    cancelBtn.textContent = t('study.stopping');
    try {
      await api(`/api/tasks/${id}/cancel`, { method: 'POST', body: {} });
      refresh();
    } catch (e) {
      el.error.hidden = false;
      el.error.textContent = e.message;
    } finally {
      cancelBtn.disabled = false;
      cancelBtn.textContent = t('study.stop');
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
        ${s.terms?.length ? `<div class="terms">${s.terms.map((term) => `<div class="term"><b>${esc(term.term)}</b><span>${esc(term.desc)}</span></div>`).join('')}</div>` : ''}
        ${s.question ? `<div class="think"><b>${esc(t('doc.think'))}</b>${esc(s.question)}</div>` : ''}
      </article>`);
    }
    container.innerHTML = html.join('');
    container.querySelectorAll('[data-seek]').forEach((b) => b.addEventListener('click', () => seekTo(Number(b.dataset.seek))));
  }

  function segModes() {
    return [['primary', nativeName(primaryLang)], ['orig', t('seg.orig')], ['both', t('seg.both')]];
  }

  function transcriptHasOrig(transcript) {
    return !!transcript && Array.isArray(transcript.segments) && transcript.segments.some((s) => s && typeof s.orig === 'string' && s.orig.trim());
  }

  function renderSegList(list, transcript) {
    const hasOrig = transcriptHasOrig(transcript);
    // 未保存原文（原声与主语言相同或旧任务）时：原文模式回退主语言，双语只显示主语言
    const mode = segMode === 'orig' && !hasOrig ? 'primary' : segMode;
    activeSegs = transcript.segments;
    list.innerHTML = transcript.segments.map((s, i) => {
      const primaryText = esc(s.text || '');
      const orig = typeof s.orig === 'string' ? s.orig.trim() : '';
      let textHtml;
      if (mode === 'orig') textHtml = esc(orig || s.text || '');
      else if (mode === 'both' && orig) textHtml = `<span class="seg-zh">${primaryText}</span><span class="seg-en">${esc(orig)}</span>`;
      else textHtml = primaryText;
      return `<button class="seg" type="button" data-i="${i}" data-start="${s.start}"><span class="seg-time">${fmt(s.start)}</span><span class="seg-text">${textHtml}</span></button>`;
    }).join('');
    activeSegEls = Array.from(list.querySelectorAll('.seg'));
    activeIdx = -1;
    activeSegEls.forEach((node) => node.addEventListener('click', () => seekTo(Number(node.dataset.start))));
    syncTime();
  }

  function renderTranscript(container, transcript) {
    const srcKey = {
      asr: 'transcript.srcAsr',
      'asr+llm': 'transcript.srcAsrLlm',
      'asr+translated': 'transcript.srcAsrTranslated',
      'asr+llm+translated': 'transcript.srcAsrLlmTranslated',
      translated: 'transcript.srcTranslated',
      human: 'transcript.srcHuman',
      auto: 'transcript.srcAuto',
    }[transcript.source] || 'transcript.srcDefault';
    const srcLabel = t(srcKey);
    const hasOrig = transcriptHasOrig(transcript);
    if (!hasOrig && segMode === 'orig') segMode = 'primary';
    const modesHtml = segModes().map(([m, label]) => {
      const disabled = m === 'orig' && !hasOrig;
      return `<button type="button" class="seg-mode${m === segMode ? ' active' : ''}" data-mode="${m}" aria-pressed="${m === segMode}"${disabled ? ` disabled title="${esc(t('transcript.noOrigTip'))}"` : ''}>${esc(label)}</button>`;
    }).join('');
    container.innerHTML = `<div class="transcript-note">
        <span class="transcript-source">${esc(t('transcript.source', { src: srcLabel, lang: transcript.lang || '' }))}</span>
        <span class="seg-modes" role="group" aria-label="${esc(t('transcript.modesAria'))}">${modesHtml}</span>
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
      <div class="quiz-actions"><button id="quiz-submit" class="primary" type="button">${esc(t('quiz.submit'))}</button><span id="quiz-result"></span></div>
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
        ex.textContent = t('quiz.correct', { answer: q.options[q.answer], explanation: q.explanation || '' });
      });
      container.querySelector('#quiz-result').textContent = t('quiz.result', {
        answered,
        total: quiz.questions.length,
        correct,
      });
    });
  }

  function update(task) {
    document.title = `${task.title || 'Study on YouTube'} · Study on YouTube`;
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
      el.stage.textContent = task.status === 'queued' ? t('study.progressQueued') : (stageText(task.stage) || t('study.progressGenerating'));
      el.pct.textContent = `${task.progress || 0}%`;
      el.bar.style.width = `${task.progress || 0}%`;
      cancelBtn.hidden = false;
    } else if (task.status === 'error' || task.status === 'cancelled') {
      el.progressPanel.hidden = false;
      el.stage.textContent = task.status === 'cancelled' ? t('study.cancelled') : t('study.interrupted');
      el.pct.textContent = '';
      el.bar.style.width = '0%';
      el.error.hidden = false;
      const rawError = task.error || '';
      const cookieIssue = task.status === 'error' && /Cookie|cookies? 可能已过期|Login required|Sign in to confirm|not a bot/i.test(`${rawError} ${task.stage || ''}`);
      let errText;
      if (task.status === 'cancelled') errText = t('study.taskCancelled');
      else if (rawError === '服务重启导致生成中断，请点击重试') errText = t('study.interruptedError');
      else if (cookieIssue) errText = t('study.errorCookie');
      else errText = rawError || t('study.genFailed');
      el.error.innerHTML = `<span>${esc(errText)}${cookieIssue ? ` <a class="inline-link" href="/cookies">${esc(t('study.goCookies'))}</a>` : ''}</span><button class="primary" id="retry-btn" type="button">${esc(t('study.retry'))}</button>`;
      document.getElementById('retry-btn').onclick = async () => {
        const btn = document.getElementById('retry-btn');
        btn.disabled = true;
        btn.textContent = t('study.retrying');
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
          btn.textContent = t('study.retry');
        }
      };
    } else {
      el.progressPanel.hidden = true;
    }
    if (task.status !== 'running' && task.status !== 'queued') {
      cancelBtn.hidden = true;
    }

    if (task.videoId) setupPlayer(task.videoId);
    else if (!st.videoId) showPlayerError(t('study.missingVideoId'));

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

    const waitText = task.status === 'cancelled' ? t('wait.cancelled') : task.status === 'error' ? t('wait.error') : task.status === 'ready' ? t('wait.readyEmpty') : t('wait.generating', { stage: stageText(task.stage) || t('status.generating') });
    if (task.doc) {
      if (!st.docDone) { renderDoc(el.panels.doc, task.doc); st.docDone = true; }
    } else if (!st.docDone) {
      el.panels.doc.innerHTML = `<div class="placeholder">${esc(t('wait.doc'))}<br><small>${esc(waitText)}</small></div>`;
    }
    if (task.transcript) {
      if (!st.transcriptDone) { renderTranscript(el.panels.transcript, task.transcript); st.transcriptDone = true; }
    } else if (!st.transcriptDone) {
      el.panels.transcript.innerHTML = `<div class="placeholder">${esc(t('wait.transcript'))}<br><small>${esc(waitText)}</small></div>`;
    }
    if (task.quiz) {
      if (!st.quizDone) { renderQuiz(el.panels.quiz, task.quiz); st.quizDone = true; }
    } else if (!st.quizDone) {
      el.panels.quiz.innerHTML = `<div class="placeholder">${esc(t('wait.quiz'))}<br><small>${esc(waitText)}</small></div>`;
    }
  }

  let pollTimer = null;
  async function refresh() {
    let task;
    try {
      task = await api(`/api/tasks/${id}`);
    } catch (e) {
      el.title.textContent = t('study.loadFailed');
      el.panels.doc.innerHTML = `<div class="placeholder">${esc(e.message)} · <a href="/">${esc(t('study.backList'))}</a></div>`;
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
    el.btnFavorite.textContent = favorite ? t('study.favoriteRemove') : t('study.favoriteAdd');
    el.btnFavorite.classList.toggle('active', favorite);
    el.btnFavorite.title = favorite ? t('study.favoriteRemove') : t('study.favoriteAdd');
    el.btnFavorite.setAttribute('aria-pressed', String(favorite));
    el.btnFavorite.setAttribute('aria-label', favorite ? t('study.favoriteRemove') : t('study.favoriteAdd'));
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
      alert(t('fav.failed', { msg: e.message }));
    } finally {
      favoriteBusy = false;
      el.btnFavorite.disabled = false;
    }
  });

  await refresh();
}
