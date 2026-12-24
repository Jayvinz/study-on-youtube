import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { resolveAuth } from './auth.js';

export const ROOT = path.resolve(import.meta.dirname, '..');

function resolveLlm() {
  const env = {
    baseUrl: process.env.LLM_BASE_URL || '',
    apiKey: process.env.LLM_API_KEY || '',
    model: process.env.LLM_MODEL || '',
  };
  if (env.baseUrl && env.apiKey && env.model) return env;

  // Fallback: reuse the local omp provider config (open-design is OpenAI-compatible).
  try {
    const file = path.join(os.homedir(), '.omp', 'agent', 'models.yml');
    const yml = fs.readFileSync(file, 'utf8');
    const start = yml.indexOf('open-design:');
    if (start >= 0) {
      const block = yml.slice(start);
      const baseUrl = (block.match(/baseUrl:\s*(\S+)/) || [])[1] || '';
      const apiKey = (block.match(/apiKey:\s*(\S+)/) || [])[1] || '';
      const model = (block.match(/- id:\s*(\S+)/) || [])[1] || '';
      if (baseUrl && apiKey && model) return { baseUrl, apiKey, model };
    }
  } catch {}
  return { baseUrl: '', apiKey: '', model: '' };
}

// 代理优先级：PROXY（显式覆盖，置空=直连）→ HTTPS_PROXY → HTTP_PROXY → ALL_PROXY → 历史默认 Clash 端口
function resolveProxy(env = process.env) {
  const explicit = env.PROXY;
  if (explicit !== undefined) return explicit.trim();
  for (const key of ['HTTPS_PROXY', 'https_proxy', 'HTTP_PROXY', 'http_proxy', 'ALL_PROXY', 'all_proxy']) {
    if (env[key] !== undefined) return env[key].trim();
  }
  return 'http://127.0.0.1:7890';
}

function parseBool(v, fallback = false) {
  if (v === undefined || v === '') return fallback;
  return /^(1|true|yes|on)$/i.test(String(v).trim());
}

const dataDir = process.env.DATA_DIR || path.join(ROOT, 'data');

export const config = {
  host: process.env.HOST || '127.0.0.1',
  port: Number(process.env.PORT || 8787),
  proxy: resolveProxy(),
  ytdlp: process.env.YTDLP || path.join(ROOT, 'bin', process.platform === 'win32' ? 'yt-dlp.exe' : 'yt-dlp'),
  ffmpeg: process.env.FFMPEG || 'ffmpeg',
  dataDir,
  mediaDir: path.join(dataDir, 'media'),
  llm: resolveLlm(),
  auth: resolveAuth(),
  allowInsecureNoAuth: parseBool(process.env.ALLOW_INSECURE_NO_AUTH),
  cookieSecure: parseBool(process.env.COOKIE_SECURE),
  trustProxy: parseBool(process.env.TRUST_PROXY),
};
