import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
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

function probeRuntimeVersion(name) {
  try {
    const r = spawnSync(name, ['--version'], { timeout: 5000, windowsHide: true, encoding: 'utf8' });
    if (r.status !== 0) return '';
    return String(r.stdout || '').trim().split(/\r?\n/)[0] || '';
  } catch {
    return '';
  }
}

// yt-dlp 求解 YouTube n-challenge 需要 JS 运行时：bun / deno 开箱可用；
// node 需 ≥23.5（更早的版本用 --experimental-permission 会拦掉求解脚本读文件）。
function resolveJsRuntime() {
  const explicit = (process.env.YTDLP_JS_RUNTIME || '').trim();
  if (explicit) return explicit;
  for (const name of ['bun', 'deno']) {
    if (probeRuntimeVersion(name)) return name;
  }
  const nodeVer = probeRuntimeVersion('node');
  const m = /^v?(\d+)\.(\d+)/.exec(nodeVer);
  if (m && (Number(m[1]) > 23 || (Number(m[1]) === 23 && Number(m[2]) >= 5))) return 'node';
  return '';
}

const dataDir = process.env.DATA_DIR || path.join(ROOT, 'data');
const localYtdlp = path.join(ROOT, 'bin', process.platform === 'win32' ? 'yt-dlp.exe' : 'yt-dlp');
const proxies = resolveProxies();
const asrPython = process.env.ASR_PYTHON || (process.platform === 'win32' ? 'python' : 'python3');
const asrThreads = Number(process.env.ASR_THREADS || 0);
const asrWorkers = Number(process.env.ASR_WORKERS || 0);
const asrProvider = (process.env.ASR_PROVIDER || 'local').trim().toLowerCase();
const asrModel = process.env.ASR_MODEL || 'small';

export const config = {
  host: process.env.HOST || '127.0.0.1',
  port: Number(process.env.PORT || 8787),
  proxies,
  proxy: proxies[0] || '',
  ffmpeg: process.env.FFMPEG || 'ffmpeg',
  // 优先 YTDLP 环境变量 → 仓库 bin/ 下的可执行文件 → PATH 中的 yt-dlp
  ytdlp: process.env.YTDLP || (fs.existsSync(localYtdlp) ? localYtdlp : 'yt-dlp'),
  // cookies（Netscape 格式）：默认读取 <DATA_DIR>/cookies.txt（存在才传 --cookies）；显式置空则禁用
  cookieFile: process.env.YTDLP_COOKIES !== undefined
    ? String(process.env.YTDLP_COOKIES).trim()
    : path.join(dataDir, 'cookies.txt'),
  // JS 运行时（如 bun / deno / node≥23.5，或自定义 name:path）；空串表示不传 --js-runtimes
  jsRuntime: resolveJsRuntime(),
  dataDir,
  mediaDir: path.join(dataDir, 'media'),
  llm: resolveLlm(),
  auth: resolveAuth(),
  allowInsecureNoAuth: parseBool(process.env.ALLOW_INSECURE_NO_AUTH),
  cookieSecure: parseBool(process.env.COOKIE_SECURE),
  trustProxy: parseBool(process.env.TRUST_PROXY),
  asr: {
    // local（默认，CPU faster-whisper）| modelscope-studio（实验）
    provider: asrProvider,
    python: asrPython,
    script: path.join(ROOT, 'lib', 'asr.py'),
    model: asrModel,
    lang: (process.env.ASR_LANG || '').trim(),
    modelDir: process.env.ASR_MODEL_DIR || path.join(dataDir, 'models'),
    computeType: process.env.ASR_COMPUTE_TYPE || 'int8',
    threads: Number.isFinite(asrThreads) && asrThreads > 0 ? Math.floor(asrThreads) : 0,
    // 本地 ASR 分块并行进程数：0=自动（<60s 单进程，>=180s 最多 4 进程），每进程线程数由 ASR_THREADS 控制
    workers: Number.isFinite(asrWorkers) && asrWorkers > 0 ? Math.floor(asrWorkers) : 0,
    llmFix: parseBool(process.env.ASR_LLM_FIX, true),
    fixBatch: Math.max(5, Number(process.env.ASR_LLM_BATCH || 20) || 20),
    // LLM 修正/翻译的并发批次数（1–4）；并发会成倍提高吞吐，过高可能触发接口限流
    llmConcurrency: Math.min(4, Math.max(1, Number(process.env.LLM_CONCURRENCY || 2) || 2)),
    modelscope: {
      token: process.env.MODELSCOPE_API_TOKEN || '',
      script: path.join(ROOT, 'lib', 'asr_modelscope.py'),
      baseUrl: (process.env.MODELSCOPE_STUDIO_URL || 'https://gswyhq-glm-asr-nano-2512.api-inference.modelscope.net').replace(/\/+$/, ''),
      asrApi: (process.env.MODELSCOPE_ASR_API || '').trim(),
      srtApi: (process.env.MODELSCOPE_SRT_API || '').trim(),
    },
  },
};
