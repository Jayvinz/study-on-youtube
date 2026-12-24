import crypto from 'node:crypto';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const SCRYPT_KEYLEN = 64;

export function hashPassword(password) {
  const salt = crypto.randomBytes(16);
  const hash = crypto.scryptSync(String(password), salt, SCRYPT_KEYLEN);
  return `scrypt$${salt.toString('hex')}$${hash.toString('hex')}`;
}

export function verifyPassword(password, stored) {
  const parts = String(stored || '').split('$');
  if (parts.length !== 3 || parts[0] !== 'scrypt') return false;
  if (!/^[0-9a-f]+$/.test(parts[1]) || !/^[0-9a-f]+$/.test(parts[2])) return false;
  const salt = Buffer.from(parts[1], 'hex');
  const expected = Buffer.from(parts[2], 'hex');
  if (!salt.length || expected.length < 16) return false;
  let actual;
  try { actual = crypto.scryptSync(String(password), salt, expected.length); } catch { return false; }
  return actual.length === expected.length && crypto.timingSafeEqual(actual, expected);
}

// ADMIN_PASSWORD_HASH 优先；ADMIN_PASSWORD 只在启动时内存哈希，不落盘。
export function resolveAuth(env = process.env) {
  const hash = String(env.ADMIN_PASSWORD_HASH || '').trim();
  const plain = env.ADMIN_PASSWORD || '';
  if (hash) {
    if (!/^scrypt\$[0-9a-f]{32,}\$[0-9a-f]{64,}$/.test(hash)) {
      throw new Error('ADMIN_PASSWORD_HASH 格式无效，应为 scrypt$<saltHex>$<hashHex>（用 npm run hash-password -- <密码> 生成）');
    }
    return { enabled: true, hash };
  }
  if (plain) return { enabled: true, hash: hashPassword(plain) };
  return { enabled: false, hash: '' };
}

export function parseCookies(header) {
  const out = {};
  for (const part of String(header || '').split(';')) {
    const i = part.indexOf('=');
    if (i < 0) continue;
    const k = part.slice(0, i).trim();
    if (!k) continue;
    const v = part.slice(i + 1).trim();
    try { out[k] = decodeURIComponent(v); } catch { out[k] = v; }
  }
  return out;
}

export class SessionStore {
  constructor(ttlMs = 7 * 24 * 3600 * 1000) {
    this.ttlMs = ttlMs;
    this.sessions = new Map();
  }

  prune() {
    const now = Date.now();
    for (const [token, expires] of this.sessions) {
      if (expires <= now) this.sessions.delete(token);
    }
  }

  create() {
    if (this.sessions.size > 500) this.prune();
    const token = crypto.randomBytes(32).toString('hex');
    this.sessions.set(token, Date.now() + this.ttlMs);
    return token;
  }

  get(token) {
    if (!token) return null;
    const expires = this.sessions.get(token);
    if (!expires) return null;
    if (expires <= Date.now()) { this.sessions.delete(token); return null; }
    return { token, expiresAt: expires };
  }

  destroy(token) {
    if (token) this.sessions.delete(token);
  }
}

export class LoginLimiter {
  constructor({ maxFails = 5, windowMs = 15 * 60 * 1000, lockMs = 15 * 60 * 1000 } = {}) {
    this.maxFails = maxFails;
    this.windowMs = windowMs;
    this.lockMs = lockMs;
    this.entries = new Map();
  }

  check(ip) {
    const e = this.entries.get(ip);
    if (!e) return { locked: false, retryAfterSec: 0 };
    const now = Date.now();
    if (e.lockedUntil > now) return { locked: true, retryAfterSec: Math.ceil((e.lockedUntil - now) / 1000) };
    if (e.lockedUntil && e.lockedUntil <= now) this.entries.delete(ip);
    else if (now - e.firstAt > this.windowMs) this.entries.delete(ip);
    return { locked: false, retryAfterSec: 0 };
  }

  fail(ip) {
    const now = Date.now();
    if (this.entries.size > 5000) this.entries.clear();
    let e = this.entries.get(ip);
    if (!e || now - e.firstAt > this.windowMs) e = { fails: 0, firstAt: now, lockedUntil: 0 };
    e.fails += 1;
    if (e.fails >= this.maxFails) {
      e.lockedUntil = now + this.lockMs;
      e.fails = 0;
      e.firstAt = now;
    }
    this.entries.set(ip, e);
  }

  succeed(ip) {
    this.entries.delete(ip);
  }
}

// CLI: node lib/auth.js <password>  → 输出可写入 ADMIN_PASSWORD_HASH 的值
const isMain = (() => {
  try { return process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url); }
  catch { return false; }
})();
if (isMain) {
  const password = process.argv[2];
  if (!password) {
    console.error('用法: npm run hash-password -- <密码>');
    process.exit(2);
  }
  console.log(hashPassword(password));
}
