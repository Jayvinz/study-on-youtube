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
// 任意一项可用逗号分隔多个候选，按顺序故障切换。
function resolveProxies(env = process.env) {
  let raw;
  if (env.PROXY !== undefined) {
    raw = env.PROXY.trim();
  } else {
    const key = ['HTTPS_PROXY', 'https_proxy', 'HTTP_PROXY', 'http_proxy', 'ALL_PROXY', 'all_proxy'].find((k) => env[k] !== undefined);
    raw = key ? env[key].trim() : 'http://127.0.0.1:7890';
  }
  if (!raw) return [];
  return raw.split(',').map((s) => s.trim()).filter(Boolean);
}

function parseBool(v, fallback = false) {
  if (v === undefined || v === '') return fallback;
  return /^(1|true|yes|on)$/i.test(String(v).trim());
}

const dataDir = process.env.DATA_DIR || path.join(ROOT, 'data');
const proxies = resolveProxies();
const asrPython = process.env.ASR_PYTHON || (process.platform === 'win32' ? 'python' : 'python3');
const asrThreads = Number(process.env.ASR_THREADS || 0);
const asrProvider = (process.env.ASR_PROVIDER || 'local').trim().toLowerCase();
const asrModel = process.env.ASR_MODEL || (asrProvider === 'siliconflow' ? 'XingChenAGI/XingChenGSR-V1.0' : 'small');

export const config = {
  host: process.env.HOST || '127.0.0.1',
  port: Number(process.env.PORT || 8787),
  proxies,
  proxy: proxies[0] || '',
  ytdlp: process.env.YTDLP || path.join(ROOT, 'bin', process.platform === 'win32' ? 'yt-dlp.exe' : 'yt-dlp'),
  ffmpeg: process.env.FFMPEG || 'ffmpeg',
  cookieFile: process.env.YTDLP_COOKIES !== undefined
    ? String(process.env.YTDLP_COOKIES).trim()
    : path.join(dataDir, 'cookies.txt'),
  // 视频仅用于抽音频与 640 宽抽帧，默认 360p（抽帧尺寸与 1080p 源一致）；可继续调低（240/144，帧会变模糊）
  videoMaxHeight: Math.max(144, Number(process.env.VIDEO_MAX_HEIGHT || 360) || 360),
  dataDir,
  mediaDir: path.join(dataDir, 'media'),
  llm: resolveLlm(),
  auth: resolveAuth(),
  allowInsecureNoAuth: parseBool(process.env.ALLOW_INSECURE_NO_AUTH),
  cookieSecure: parseBool(process.env.COOKIE_SECURE),
  trustProxy: parseBool(process.env.TRUST_PROXY),
  asr: {
    // local（CPU faster-whisper）| siliconflow（云端 API，推荐；需 SILICONFLOW_API_KEY）| modelscope-studio（实验）
    provider: asrProvider,
    python: asrPython,
    script: path.join(ROOT, 'lib', 'asr.py'),
    model: asrModel,
    lang: (process.env.ASR_LANG || '').trim(),
    modelDir: process.env.ASR_MODEL_DIR || path.join(dataDir, 'models'),
    computeType: process.env.ASR_COMPUTE_TYPE || 'int8',
    threads: Number.isFinite(asrThreads) && asrThreads > 0 ? Math.floor(asrThreads) : 0,
    llmFix: parseBool(process.env.ASR_LLM_FIX, true),
    fixBatch: Math.max(5, Number(process.env.ASR_LLM_BATCH || 20) || 20),
    siliconflow: {
      apiKey: process.env.SILICONFLOW_API_KEY || '',
      baseUrl: (process.env.SILICONFLOW_BASE_URL || 'https://api.siliconflow.cn/v1').replace(/\/+$/, ''),
      // 分段窗口（秒）：每块单独调用 API 并加上精确偏移，规避 50MB/1h 限制并支持进度/取消
      chunkSec: Math.max(30, Number(process.env.ASR_CHUNK_SEC || 300) || 300),
      concurrency: Math.min(4, Math.max(1, Number(process.env.ASR_CONCURRENCY || 2) || 2)),
      maxAttempts: Math.max(1, Number(process.env.ASR_MAX_ATTEMPTS || 3) || 3),
      timeoutMs: Math.max(10000, Number(process.env.ASR_API_TIMEOUT_MS || 600000) || 600000),
    },
    modelscope: {
      token: process.env.MODELSCOPE_API_TOKEN || '',
      script: path.join(ROOT, 'lib', 'asr_modelscope.py'),
      baseUrl: (process.env.MODELSCOPE_STUDIO_URL || 'https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net').replace(/\/+$/, ''),
      asrApi: (process.env.MODELSCOPE_ASR_API || '').trim(),
      srtApi: (process.env.MODELSCOPE_SRT_API || '').trim(),
    },
  },
};
