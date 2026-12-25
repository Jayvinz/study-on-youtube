import { config } from './config.js';

export function parseLooseJson(raw) {
  let s = String(raw || '').trim();
  s = s.replace(/^```(?:json)?\s*/i, '').replace(/```\s*$/, '').trim();
  try { return JSON.parse(s); } catch {}
  const start = s.indexOf('{');
  const end = s.lastIndexOf('}');
  if (start >= 0 && end > start) {
    try { return JSON.parse(s.slice(start, end + 1)); } catch {}
  }
  throw new Error('LLM 返回的不是有效 JSON: ' + s.slice(0, 120));
}

// Node fetch 的网络错误顶层只有 "fetch failed"，真正原因在 cause（可能是 AggregateError）
function describeFetchError(err, url) {
  const parts = [];
  if (err?.name && err.name !== 'Error') parts.push(err.name);
  const cause = err?.cause;
  if (cause) {
    if (cause.code) parts.push(cause.code);
    if (cause.message && !parts.includes(cause.message)) parts.push(cause.message);
    if (Array.isArray(cause.errors)) {
      const subs = cause.errors.map((e) => e?.code || e?.message).filter(Boolean);
      if (subs.length) parts.push([...new Set(subs)].join(','));
    }
  }
  return `LLM 请求网络失败（${url}）: ${err?.message || 'fetch failed'}${parts.length ? ' — ' + parts.join(' / ') : ''}`;
}

function sleep(ms, signal) {
  return new Promise((resolve, reject) => {
    const onAbort = () => { clearTimeout(t); reject(signal.reason || new Error('已取消')); };
    const t = setTimeout(() => { if (signal) signal.removeEventListener('abort', onAbort); resolve(); }, ms);
    if (signal) {
      if (signal.aborted) return onAbort();
      signal.addEventListener('abort', onAbort, { once: true });
    }
  });
}

export async function chat(messages, { json = false, maxTokens = 8000, temperature = 0.3, signal } = {}) {
  const { baseUrl, apiKey, model } = config.llm;
  if (!baseUrl || !apiKey || !model) {
    throw new Error('未配置 LLM：设置 LLM_BASE_URL/LLM_API_KEY/LLM_MODEL，或在 ~/.omp/agent/models.yml 配置 open-design');
  }
  const body = { model, messages, temperature, max_tokens: maxTokens };
  if (json) body.response_format = { type: 'json_object' };
  const url = baseUrl.replace(/\/$/, '') + '/chat/completions';

  const maxAttempts = 3;
  let lastErr;
  for (let attempt = 1; attempt <= maxAttempts; attempt++) {
    if (signal?.aborted) throw signal.reason || new Error('已取消');
    let res, text;
    try {
      const timeout = AbortSignal.timeout(300000);
      res = await fetch(url, {
        method: 'POST',
        headers: { 'content-type': 'application/json', authorization: `Bearer ${apiKey}` },
        body: JSON.stringify(body),
        signal: signal ? AbortSignal.any([timeout, signal]) : timeout,
      });
      text = await res.text();
    } catch (err) {
      if (signal?.aborted) throw err;
      const timeoutHit = err?.name === 'TimeoutError';
      lastErr = timeoutHit ? new Error(`LLM 请求超时（${url}，300s）`) : new Error(describeFetchError(err, url));
      if (timeoutHit || attempt >= maxAttempts) throw lastErr;
      console.warn(`[llm] ${lastErr.message}；${attempt}/${maxAttempts} 次，重试中`);
      await sleep(attempt * 1500, signal);
      continue;
    }
    if (res.status === 429 || res.status >= 500) {
      lastErr = new Error(`LLM 请求失败 ${res.status}: ${text.slice(0, 200)}`);
      if (attempt >= maxAttempts) throw lastErr;
      console.warn(`[llm] ${lastErr.message}；${attempt}/${maxAttempts} 次，重试中`);
      await sleep(attempt * 1500, signal);
      continue;
    }
    if (!res.ok) throw new Error(`LLM 请求失败 ${res.status}: ${text.slice(0, 200)}`);
    let data;
    try { data = JSON.parse(text); } catch { throw new Error('LLM 返回无法解析'); }
    const content = data.choices?.[0]?.message?.content;
    if (typeof content !== 'string' || !content.trim()) throw new Error('LLM 未返回内容');
    return content;
  }
  throw lastErr || new Error('LLM 请求失败');
}

export async function chatJson(messages, opts = {}) {
  return parseLooseJson(await chat(messages, { ...opts, json: true }));
}
