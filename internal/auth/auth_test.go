package auth

import (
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
