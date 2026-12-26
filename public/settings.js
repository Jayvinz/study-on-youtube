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
