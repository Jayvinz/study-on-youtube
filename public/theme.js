// 主题与初始界面语言（同步加载，尽早设置 data-theme / lang / dir，避免闪烁）。
(function () {
  var THEME_KEY = 'ytstudy.theme';
  var LANG_KEY = 'ytstudy.lang';
  var THEME_MODES = { system: 1, light: 1, dark: 1 };
  var LANG_TAGS = { zh: 'zh-CN', en: 'en', ja: 'ja', ko: 'ko', ar: 'ar', ru: 'ru', th: 'th', id: 'id' };
  var mode = 'system';
  try {
    var saved = localStorage.getItem(THEME_KEY);
    if (saved && THEME_MODES[saved]) mode = saved;
  } catch (e) {}
  var mq = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null;

  function resolved() {
    if (mode === 'system') return mq && mq.matches ? 'dark' : 'light';
    return mode;
  }
  function apply() {
    var r = resolved();
    var root = document.documentElement;
    root.setAttribute('data-theme', r);
    root.style.colorScheme = r;
  }
  function applyEarlyLang() {
    try {
      var lang = localStorage.getItem(LANG_KEY);
      if (lang && LANG_TAGS[lang]) {
        document.documentElement.lang = LANG_TAGS[lang];
        document.documentElement.dir = lang === 'ar' ? 'rtl' : 'ltr';
      }
    } catch (e) {}
  }

  window.__ytTheme = {
    get: function () { return mode; },
    resolved: resolved,
    set: function (next) {
      if (!THEME_MODES[next]) next = 'system';
      mode = next;
      try { localStorage.setItem(THEME_KEY, next); } catch (e) {}
      apply();
      if (typeof window.__ytTheme.onchange === 'function') {
        try { window.__ytTheme.onchange(next); } catch (e) {}
      }
    },
  };

  if (mq) {
    var handler = function () { if (mode === 'system') apply(); };
    if (mq.addEventListener) mq.addEventListener('change', handler);
    else if (mq.addListener) mq.addListener(handler);
  }
  apply();
  applyEarlyLang();
})();
