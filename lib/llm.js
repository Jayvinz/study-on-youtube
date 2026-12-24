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

export async function chat(messages, { json = false, maxTokens = 8000, temperature = 0.3, signal } = {}) {
  const { baseUrl, apiKey, model } = config.llm;
  if (!baseUrl || !apiKey || !model) {
    throw new Error('未配置 LLM：设置 LLM_BASE_URL/LLM_API_KEY/LLM_MODEL，或在 ~/.omp/agent/models.yml 配置 open-design');
  }
  const body = { model, messages, temperature, max_tokens: maxTokens };
  if (json) body.response_format = { type: 'json_object' };

  const timeout = AbortSignal.timeout(300000);
  const res = await fetch(baseUrl.replace(/\/$/, '') + '/chat/completions', {
    method: 'POST',
    headers: { 'content-type': 'application/json', authorization: `Bearer ${apiKey}` },
    body: JSON.stringify(body),
    signal: signal ? AbortSignal.any([timeout, signal]) : timeout,
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`LLM 请求失败 ${res.status}: ${text.slice(0, 200)}`);
  let data;
  try { data = JSON.parse(text); } catch { throw new Error('LLM 返回无法解析'); }
  const content = data.choices?.[0]?.message?.content;
  if (typeof content !== 'string' || !content.trim()) throw new Error('LLM 未返回内容');
  return content;
}

export async function chatJson(messages, opts = {}) {
  return parseLooseJson(await chat(messages, { ...opts, json: true }));
}
