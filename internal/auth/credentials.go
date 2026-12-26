package auth

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// 默认管理员账号与密码：仅在数据库尚无管理员凭据且未通过环境变量指定密码时使用。
const (
	DefaultUsername = "admin"
	DefaultPassword = "123abc"
)

// settings 表中保存管理员凭据的键名。
const (
	SettingUsername     = "admin_username"
	SettingPasswordHash = "admin_password_hash"
	SettingInitialized  = "admin_initialized"
)

// ErrAlreadyInitialized 表示已完成首次账号密码设置，不能重复设置。
var ErrAlreadyInitialized = errors.New("已完成初始设置，无需重复设置")

// ValidationError 表示初始设置的账号或密码不合规。
type ValidationError struct {
	Msg  string
	Code string
}

func (e *ValidationError) Error() string { return e.Msg }

// SettingsStore 是凭据持久化所需的存储接口（由 internal/store 实现）。
type SettingsStore interface {
	GetSetting(key string) (string, bool, error)
	SetSettings(kv map[string]string) error
}

// Credentials 管理管理员账号密码与首次设置状态。
type Credentials struct {
	mu           sync.RWMutex
	store        SettingsStore
	username     string
	passwordHash string
	initialized  bool
}

// LoadCredentials 读取已保存的管理员凭据；首次启动时写入初始凭据。
// 环境变量显式配置了管理员密码时以其作为初始凭据并视为已完成设置；
// 否则使用默认账号 admin / 默认密码 123abc，首次登录后必须完成一次性设置。
func LoadCredentials(st SettingsStore, env Resolved) (*Credentials, error) {
	username, hasUser, err := st.GetSetting(SettingUsername)
	if err != nil {
		return nil, fmt.Errorf("读取管理员账号失败: %w", err)
	}
	hash, hasHash, err := st.GetSetting(SettingPasswordHash)
	if err != nil {
		return nil, fmt.Errorf("读取管理员密码失败: %w", err)
	}
	initRaw, hasInit, err := st.GetSetting(SettingInitialized)
	if err != nil {
		return nil, fmt.Errorf("读取管理员设置状态失败: %w", err)
	}
	username = strings.TrimSpace(username)
	hash = strings.TrimSpace(hash)
	if hasUser && username != "" && hasHash && hash != "" {
		if !reHash.MatchString(hash) {
			return nil, errors.New("存储的管理员密码哈希格式无效")
		}
		return &Credentials{
			store:        st,
			username:     username,
			passwordHash: hash,
			initialized:  hasInit && initRaw == "1",
		}, nil
	}

	c := &Credentials{store: st, username: DefaultUsername}
	if env.Enabled && env.Hash != "" {
		c.passwordHash = env.Hash
		c.initialized = true
	} else {
		h, err := HashPassword(DefaultPassword)
		if err != nil {
			return nil, err
		}
		c.passwordHash = h
		c.initialized = false
	}
	if err := c.persist(); err != nil {
		return nil, fmt.Errorf("保存初始管理员凭据失败: %w", err)
	}
	return c, nil
}

func (c *Credentials) persist() error {
	initVal := "0"
	if c.initialized {
		initVal = "1"
	}
	return c.store.SetSettings(map[string]string{
		SettingUsername:     c.username,
		SettingPasswordHash: c.passwordHash,
		SettingInitialized:  initVal,
	})
}

// NeedsSetup 报告是否仍需完成首次账号密码设置。
func (c *Credentials) NeedsSetup() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.initialized
}

// Username 返回当前管理员账号。
func (c *Credentials) Username() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.username
}

// Verify 校验账号与密码。
func (c *Credentials) Verify(username, password string) bool {
	c.mu.RLock()
	storedUser := c.username
	storedHash := c.passwordHash
	c.mu.RUnlock()
	userOK := subtle.ConstantTimeCompare([]byte(strings.TrimSpace(username)), []byte(storedUser)) == 1
	passOK := VerifyPassword(password, storedHash)
	return userOK && passOK
}

// Setup 完成一次性账号密码设置，更新并持久化新凭据。
func (c *Credentials) Setup(username, password string) error {
	username = strings.TrimSpace(username)
	if err := validateSetup(username, password); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initialized {
		return ErrAlreadyInitialized
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	prevUser, prevHash, prevInit := c.username, c.passwordHash, c.initialized
	c.username = username
	c.passwordHash = hash
	c.initialized = true
	if err := c.persist(); err != nil {
		c.username, c.passwordHash, c.initialized = prevUser, prevHash, prevInit
		return fmt.Errorf("保存账号密码失败: %w", err)
	}
	return nil
}

func validateSetup(username, password string) error {
	n := utf8.RuneCountInString(username)
	if n < 2 || n > 32 {
		return &ValidationError{Msg: "账号长度需为 2–32 个字符", Code: "invalid_username_length"}
	}
	for _, r := range username {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return &ValidationError{Msg: "账号不能包含空白或控制字符", Code: "invalid_username_chars"}
		}
	}
	pn := utf8.RuneCountInString(password)
	if pn < 6 || pn > 128 {
		return &ValidationError{Msg: "密码长度需为 6–128 个字符", Code: "invalid_password_length"}
	}
	if password == DefaultPassword {
		return &ValidationError{Msg: "新密码不能与默认密码相同", Code: "password_is_default"}
	}
	return nil
}
