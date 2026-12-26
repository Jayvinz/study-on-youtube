// Package auth 实现管理员密码哈希校验、会话存储与登录限流。
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
)

const scryptKeyLen = 64

var (
	reHex      = regexp.MustCompile(`^[0-9a-f]+$`)
	reHash     = regexp.MustCompile(`^scrypt\$[0-9a-f]{32,}\$[0-9a-f]{64,}$`)
	hashParams = [3]int{16384, 8, 1} // N, r, p —— 与 Node crypto.scryptSync 默认参数一致
)

// HashPassword 生成 scrypt$<saltHex>$<hashHex> 格式的哈希。
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash, err := scrypt.Key([]byte(password), salt, hashParams[0], hashParams[1], hashParams[2], scryptKeyLen)
	if err != nil {
		return "", err
	}
	return "scrypt$" + hex.EncodeToString(salt) + "$" + hex.EncodeToString(hash), nil
}

// VerifyPassword 校验明文密码与存储的 scrypt 哈希是否匹配。
func VerifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	if !reHex.MatchString(parts[1]) || !reHex.MatchString(parts[2]) {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) == 0 {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil || len(expected) < 16 {
		return false
	}
	actual, err := scrypt.Key([]byte(password), salt, hashParams[0], hashParams[1], hashParams[2], len(expected))
	if err != nil {
		return false
	}
	return len(actual) == len(expected) && subtle.ConstantTimeCompare(actual, expected) == 1
}

// Resolved 表示登录保护配置解析结果。
type Resolved struct {
	Enabled bool
	Hash    string
}

// ErrInvalidHash 表示 ADMIN_PASSWORD_HASH 格式无效。
var ErrInvalidHash = errors.New("ADMIN_PASSWORD_HASH 格式无效，应为 scrypt$<saltHex>$<hashHex>（用 ./ytstudy hash-password '<密码>' 生成）")

// ResolveAuth 解析登录保护配置：ADMIN_PASSWORD_HASH 优先；ADMIN_PASSWORD 仅内存哈希。
func ResolveAuth(get func(key string) (string, bool)) (Resolved, error) {
	hashRaw, _ := get("ADMIN_PASSWORD_HASH")
	hash := strings.TrimSpace(hashRaw)
	plain, _ := get("ADMIN_PASSWORD")
	if hash != "" {
		if !reHash.MatchString(hash) {
			return Resolved{}, ErrInvalidHash
		}
		return Resolved{Enabled: true, Hash: hash}, nil
	}
	if plain != "" {
		h, err := HashPassword(plain)
		if err != nil {
			return Resolved{}, err
		}
		return Resolved{Enabled: true, Hash: h}, nil
	}
	return Resolved{Enabled: false, Hash: ""}, nil
}

// ParseCookies 解析 HTTP Cookie 请求头。
func ParseCookies(header string) map[string]string {
	out := make(map[string]string)
	for _, part := range strings.Split(header, ";") {
		i := strings.IndexByte(part, '=')
		if i < 0 {
			continue
		}
		k := strings.TrimSpace(part[:i])
		if k == "" {
			continue
		}
		v := strings.TrimSpace(part[i+1:])
		if dec, err := url.QueryUnescape(v); err == nil {
			out[k] = dec
		} else {
			out[k] = v
		}
	}
	return out
}

// SessionStore 内存会话存储（重启后失效）。
type SessionStore struct {
	ttlMs    int64
	mu       sync.Mutex
	sessions map[string]int64
}

type Session struct {
	Token     string
	ExpiresAt int64
}

// NewSessionStore 创建会话存储，ttl 为有效时长。
func NewSessionStore(ttl time.Duration) *SessionStore {
	return &SessionStore{
		ttlMs:    ttl.Milliseconds(),
		sessions: make(map[string]int64),
	}
}

func (s *SessionStore) pruneLocked() {
	now := time.Now().UnixMilli()
	for token, expires := range s.sessions {
		if expires <= now {
			delete(s.sessions, token)
		}
	}
}

// Create 生成新会话令牌。
func (s *SessionStore) Create() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sessions) > 500 {
		s.pruneLocked()
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	token := hex.EncodeToString(buf)
	s.sessions[token] = time.Now().UnixMilli() + s.ttlMs
	return token
}

// Get 查询会话；不存在或已过期返回 nil。
func (s *SessionStore) Get(token string) *Session {
	if token == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	expires, ok := s.sessions[token]
	if !ok {
		return nil
	}
	if expires <= time.Now().UnixMilli() {
		delete(s.sessions, token)
		return nil
	}
	return &Session{Token: token, ExpiresAt: expires}
}

// Destroy 销毁会话。
func (s *SessionStore) Destroy(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

// DestroyAllExcept 销毁除 keep 之外的全部会话（凭据变更后使其他登录失效）。
func (s *SessionStore) DestroyAllExcept(keep string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token := range s.sessions {
		if token != keep {
			delete(s.sessions, token)
		}
	}
}

// LoginLimiter 同一 IP 连续失败达上限后锁定。
type LoginLimiter struct {
	maxFails int
	windowMs int64
	lockMs   int64
	mu       sync.Mutex
	entries  map[string]*limitEntry
}

type limitEntry struct {
	fails       int
	firstAt     int64
	lockedUntil int64
}

// LimitCheck 是限流检查结果。
type LimitCheck struct {
	Locked        bool
	RetryAfterSec int64
}

// NewLoginLimiter 默认 5 次失败 / 15 分钟窗口 / 锁定 15 分钟。
func NewLoginLimiter(maxFails int, window, lock time.Duration) *LoginLimiter {
	return &LoginLimiter{
		maxFails: maxFails,
		windowMs: window.Milliseconds(),
		lockMs:   lock.Milliseconds(),
		entries:  make(map[string]*limitEntry),
	}
}

func (l *LoginLimiter) Check(ip string) LimitCheck {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if !ok {
		return LimitCheck{}
	}
	now := time.Now().UnixMilli()
	if e.lockedUntil > now {
		return LimitCheck{Locked: true, RetryAfterSec: (e.lockedUntil - now + 999) / 1000}
	}
	if e.lockedUntil != 0 && e.lockedUntil <= now {
		delete(l.entries, ip)
	} else if now-e.firstAt > l.windowMs {
		delete(l.entries, ip)
	}
	return LimitCheck{}
}

func (l *LoginLimiter) Fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().UnixMilli()
	if len(l.entries) > 5000 {
		l.entries = make(map[string]*limitEntry)
	}
	e, ok := l.entries[ip]
	if !ok || now-e.firstAt > l.windowMs {
		e = &limitEntry{fails: 0, firstAt: now}
	}
	e.fails++
	if e.fails >= l.maxFails {
		e.lockedUntil = now + l.lockMs
		e.fails = 0
		e.firstAt = now
	}
	l.entries[ip] = e
}

func (l *LoginLimiter) Succeed(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}
