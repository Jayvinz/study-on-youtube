import { api, initPage, languageName, nativeName, t } from './common.js';

const session = await initPage();
document.title = t('settings.pageTitle');

const select = document.getElementById('primary-language');
const saveBtn = document.getElementById('save-primary');
const msg = document.getElementById('primary-msg');
const currentEl = document.getElementById('primary-current');

const langs = Array.isArray(session.languages) && session.languages.length ? session.languages : [];
const defaultCode = session.defaultPrimaryLanguage || session.primaryLanguage || 'zh';
let currentPrimary = session.primaryLanguage || defaultCode;

function fill() {
  select.textContent = '';
  const follow = document.createElement('option');
  follow.value = '';
  follow.textContent = t('settings.primaryDefault', { lang: languageName(defaultCode) });
  select.appendChild(follow);
  for (const l of langs) {
    const o = document.createElement('option');
    o.value = l.code;
    o.textContent = l.nativeName || nativeName(l.code);
    select.appendChild(o);
  }
  select.value = currentPrimary;
  currentEl.textContent = t('settings.current', { lang: languageName(currentPrimary) });
}
fill();

function errorText(e) {
  if (e.code === 'invalid_language') return t('settings.invalid');
  return t('settings.failed', { msg: e.message });
}

const asrSelect = document.getElementById('asr-provider');
const saveAsrBtn = document.getElementById('save-asr');
const asrMsg = document.getElementById('asr-msg');
const asrCurrentEl = document.getElementById('asr-current');
const defaultAsr = session.defaultAsrProvider || 'local';
let currentAsr = session.asrProvider || defaultAsr;

function asrName(code) {
  if (code === 'siliconflow') return t('settings.asrCloudName');
  if (code === 'local') return t('settings.asrLocalName');
  return code;
}

function fillAsr() {
  asrSelect.textContent = '';
  const follow = document.createElement('option');
  follow.value = '';
  follow.textContent = t('settings.asrDefault', { provider: asrName(defaultAsr) });
  asrSelect.appendChild(follow);
  for (const code of ['local', 'siliconflow']) {
    const o = document.createElement('option');
    o.value = code;
    o.textContent = asrName(code);
    asrSelect.appendChild(o);
  }
  asrSelect.value = currentAsr;
  asrCurrentEl.textContent = t('settings.asrCurrent', { provider: asrName(currentAsr) });
}
fillAsr();

saveAsrBtn.addEventListener('click', async () => {
  if (saveAsrBtn.disabled) return;
  saveAsrBtn.disabled = true;
  saveAsrBtn.textContent = t('settings.saving');
  asrMsg.className = 'ok-text';
  asrMsg.textContent = '';
  try {
    const r = await api('/api/settings/asr', {
      method: 'POST',
      body: { asrProvider: asrSelect.value },
    });
    currentAsr = r.asrProvider;
    asrCurrentEl.textContent = t('settings.asrCurrent', { provider: asrName(currentAsr) });
    asrMsg.textContent = t('settings.asrSaved', { provider: asrName(currentAsr) });
  } catch (e) {
    asrMsg.className = 'error-text';
    asrMsg.textContent = e.code === 'invalid_asr_provider' ? t('settings.asrInvalid') : t('settings.failed', { msg: e.message });
  } finally {
    saveAsrBtn.disabled = false;
    saveAsrBtn.textContent = t('settings.save');
  }
});

saveBtn.addEventListener('click', async () => {
  if (saveBtn.disabled) return;
  saveBtn.disabled = true;
  saveBtn.textContent = t('settings.saving');
  msg.className = 'ok-text';
  msg.textContent = '';
  try {
    const r = await api('/api/settings/language', {
      method: 'POST',
      body: { primaryLanguage: select.value },
    });
    currentPrimary = r.primaryLanguage;
    currentEl.textContent = t('settings.current', { lang: languageName(currentPrimary) });
    msg.textContent = t('settings.saved', { lang: languageName(currentPrimary) });
    // 未手动指定界面语言时，界面默认语言跟随新的主语言：保存后刷新一次使其生效
    let hasOverride = false;
    try { hasOverride = !!localStorage.getItem('ytstudy.lang'); } catch {}
    if (!hasOverride) setTimeout(() => location.reload(), 700);
  } catch (e) {
    msg.className = 'error-text';
    msg.textContent = errorText(e);
  } finally {
    saveBtn.disabled = false;
    saveBtn.textContent = t('settings.save');
  }
});
