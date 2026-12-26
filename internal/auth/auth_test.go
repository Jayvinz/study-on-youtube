package auth

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

// 由旧版 Node（lib/auth.js）生成的哈希必须能被 Go 校验通过。
func TestVerifyPasswordNodeCompat(t *testing.T) {
	nodeHash := "scrypt$f29e8099a3dd4531610470dad9093ae9$5522b70d3efc652ebb9a0492d2a9d2ffde113584d6065e6bbfc4f48ea1eeb88faa88e1f24d141c9715a5df06b3f42ab6686310739f33fcbffbd6abb20d7fccf0"
	if !VerifyPassword("test-password-123", nodeHash) {
		t.Fatal("Go 应能校验 Node 生成的 scrypt 哈希")
	}
	if VerifyPassword("wrong-password", nodeHash) {
		t.Fatal("错误密码不应通过")
	}
}

func TestHashAndVerify(t *testing.T) {
	h, err := HashPassword("s3cret!")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "scrypt$") || len(strings.Split(h, "$")) != 3 {
		t.Fatalf("哈希格式不对: %s", h)
	}
	if !VerifyPassword("s3cret!", h) {
		t.Fatal("明文应校验通过")
	}
	if VerifyPassword("s3cret", h) {
		t.Fatal("不同密码不应通过")
	}
	for _, bad := range []string{"", "scrypt$xx", "md5$aa$bb", "scrypt$zz$" + strings.Repeat("a", 64), "scrypt$" + strings.Repeat("a", 32) + "$abcd"} {
		if VerifyPassword("s3cret!", bad) {
			t.Fatalf("非法哈希不应通过: %q", bad)
		}
	}
}

func TestResolveAuth(t *testing.T) {
	r, err := ResolveAuth(lookupFrom(map[string]string{}))
	if err != nil || r.Enabled {
		t.Fatalf("未配置密码应禁用登录: %+v %v", r, err)
	}
	r, err = ResolveAuth(lookupFrom(map[string]string{"ADMIN_PASSWORD": "plain-pass"}))
	if err != nil || !r.Enabled || !VerifyPassword("plain-pass", r.Hash) {
		t.Fatalf("明文密码应被哈希并启用: %+v %v", r, err)
	}
	if _, err := ResolveAuth(lookupFrom(map[string]string{"ADMIN_PASSWORD_HASH": "bad-format"})); err == nil {
		t.Fatal("非法 ADMIN_PASSWORD_HASH 应报错")
	}
	hash, _ := HashPassword("x")
	r, err = ResolveAuth(lookupFrom(map[string]string{"ADMIN_PASSWORD_HASH": "  " + hash + "  "}))
	if err != nil || !r.Enabled || r.Hash != hash {
		t.Fatalf("合法哈希应直接使用: %+v %v", r, err)
	}
}

func TestParseCookies(t *testing.T) {
	got := ParseCookies("a=1; yt_session=abc%20def; empty=; flag")
	if got["a"] != "1" || got["yt_session"] != "abc def" || got["empty"] != "" {
		t.Fatalf("解析结果异常: %v", got)
	}
	if _, ok := got["flag"]; ok {
		t.Fatal("无等号的片段不应成为 cookie")
	}
}

func TestSessionStore(t *testing.T) {
	s := &SessionStore{ttlMs: 7 * 24 * 3600 * 1000, sessions: map[string]int64{}}
	tok := s.Create()
	if len(tok) != 64 {
		t.Fatalf("令牌应为 64 位十六进制: %q", tok)
	}
	if sess := s.Get(tok); sess == nil || sess.Token != tok {
		t.Fatal("新会话应存在")
	}
	if s.Get("nope") != nil || s.Get("") != nil {
		t.Fatal("不存在的令牌应返回 nil")
	}
	s.sessions[tok] = time.Now().UnixMilli() - 1 // 强制过期
	if s.Get(tok) != nil {
		t.Fatal("过期会话应失效")
	}
	tok2 := s.Create()
	s.Destroy(tok2)
	if s.Get(tok2) != nil {
		t.Fatal("销毁后会话应失效")
	}
}

func TestLoginLimiter(t *testing.T) {
	l := NewLoginLimiter(5, 15*time.Minute, 15*time.Minute)
	for i := 0; i < 4; i++ {
		l.Fail("1.2.3.4")
		if c := l.Check("1.2.3.4"); c.Locked {
			t.Fatalf("第 %d 次失败不应锁定", i+1)
		}
	}
	l.Fail("1.2.3.4") // 第 5 次
	if c := l.Check("1.2.3.4"); !c.Locked || c.RetryAfterSec <= 0 {
		t.Fatalf("第 5 次失败后应锁定: %+v", c)
	}
	if c := l.Check("5.6.7.8"); c.Locked {
		t.Fatal("其他 IP 不应受影响")
	}
	l.Succeed("1.2.3.4")
	if c := l.Check("1.2.3.4"); c.Locked {
		t.Fatal("成功后应解除限制")
	}
}

type memSettings struct {
	data map[string]string
	fail bool
}

func newMemSettings() *memSettings { return &memSettings{data: map[string]string{}} }

func (m *memSettings) GetSetting(key string) (string, bool, error) {
	v, ok := m.data[key]
	return v, ok, nil
}

func (m *memSettings) SetSettings(kv map[string]string) error {
	if m.fail {
		return errString("disk full")
	}
	for k, v := range kv {
		m.data[k] = v
	}
	return nil
}

type errString string

func (e errString) Error() string { return string(e) }

func TestCredentialsDefaultSetupFlow(t *testing.T) {
	st := newMemSettings()
	c, err := LoadCredentials(st, Resolved{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Username() != "admin" || !c.NeedsSetup() {
		t.Fatalf("首次启动应为默认账号 admin 且待设置: user=%q setup=%v", c.Username(), c.NeedsSetup())
	}
	if !c.Verify("admin", "123abc") || c.Verify("admin", "wrong") || c.Verify("root", "123abc") {
		t.Fatal("默认凭据校验不对")
	}

	// 非法设置输入
	if err := c.Setup("a", "newpass123"); err == nil {
		t.Fatal("过短账号应拒绝")
	}
	if err := c.Setup("a b", "newpass123"); err == nil {
		t.Fatal("含空白账号应拒绝")
	}
	if err := c.Setup("ab", "short"); err == nil {
		t.Fatal("过短密码应拒绝")
	}
	if err := c.Setup("ab", "123abc"); err == nil {
		t.Fatal("默认密码不能作为新密码")
	}
	var ve *ValidationError
	if err := c.Setup("ab", "123abc"); !errors.As(err, &ve) {
		t.Fatalf("校验错误应为 ValidationError: %v", err)
	}

	// 存储失败时不改变内存状态
	st.fail = true
	if err := c.Setup("teacher", "newpass123"); err == nil {
		t.Fatal("存储失败应返回错误")
	}
	if c.Username() != "admin" || !c.NeedsSetup() || !c.Verify("admin", "123abc") {
		t.Fatal("存储失败后内存凭据不应变化")
	}
	st.fail = false

	if err := c.Setup("teacher", "newpass123"); err != nil {
		t.Fatalf("合法设置失败: %v", err)
	}
	if c.NeedsSetup() || c.Username() != "teacher" {
		t.Fatalf("设置后状态不对: user=%q setup=%v", c.Username(), c.NeedsSetup())
	}
	if !c.Verify("teacher", "newpass123") || c.Verify("admin", "123abc") {
		t.Fatal("设置后应只接受新凭据")
	}
	if err := c.Setup("other", "otherpass"); !errors.Is(err, ErrAlreadyInitialized) {
		t.Fatalf("重复设置应返回 ErrAlreadyInitialized: %v", err)
	}

	// 重新加载（模拟重启）应保留新凭据且不再要求设置
	c2, err := LoadCredentials(st, Resolved{})
	if err != nil {
		t.Fatal(err)
	}
	if c2.NeedsSetup() || c2.Username() != "teacher" || !c2.Verify("teacher", "newpass123") {
		t.Fatalf("重启后凭据未持久化: user=%q setup=%v", c2.Username(), c2.NeedsSetup())
	}
	// 已完成设置后，环境变量不再覆盖已保存凭据
	envHash, _ := HashPassword("envpass")
	c3, err := LoadCredentials(st, Resolved{Enabled: true, Hash: envHash})
	if err != nil {
		t.Fatal(err)
	}
	if !c3.Verify("teacher", "newpass123") || c3.Verify("admin", "envpass") {
		t.Fatal("已保存凭据应优先于环境变量")
	}
}

func TestCredentialsEnvSeed(t *testing.T) {
	hash, err := HashPassword("envpass")
	if err != nil {
		t.Fatal(err)
	}
	c, err := LoadCredentials(newMemSettings(), Resolved{Enabled: true, Hash: hash})
	if err != nil {
		t.Fatal(err)
	}
	if c.NeedsSetup() {
		t.Fatal("环境变量显式配置密码时应视为已完成设置")
	}
	if c.Username() != "admin" || !c.Verify("admin", "envpass") {
		t.Fatal("环境变量初始凭据不对")
	}
}

func TestCredentialsStoredHashInvalid(t *testing.T) {
	st := newMemSettings()
	st.data[SettingUsername] = "admin"
	st.data[SettingPasswordHash] = "not-a-hash"
	st.data[SettingInitialized] = "1"
	if _, err := LoadCredentials(st, Resolved{}); err == nil {
		t.Fatal("存储的非法哈希应报错")
	}
}

func TestSessionStoreDestroyAllExcept(t *testing.T) {
	s := &SessionStore{ttlMs: 60_000, sessions: map[string]int64{}}
	a := s.Create()
	b := s.Create()
	s.DestroyAllExcept(a)
	if s.Get(a) == nil {
		t.Fatal("保留的会话不应被销毁")
	}
	if s.Get(b) != nil {
		t.Fatal("其他会话应被销毁")
	}
}
