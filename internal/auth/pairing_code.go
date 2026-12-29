package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"
)

const (
	DefaultPairingCodeTTL    = 120 * time.Second
	maxPairingFailedAttempts = 5
	// 去除 0/O、1/I/L 等易混淆字符，方便人工核对和输入。
	pairingCodeAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
)

type PairingCode struct {
	Code      string    `json:"code"`
	Scope     string    `json:"scope"`
	Format    string    `json:"format"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PairingCodeManager 管理用于 OAuth 浏览器授权页的一次性配对码与 6 位 PIN。
// 每个配对码默认 120 秒过期、单次使用即失效，连续验证失败 5 次自动锁定并清除。
type PairingCodeManager struct {
	mu             sync.Mutex
	active         *PairingCode
	failedAttempts int
	locked         bool
	nowFunc        func() time.Time
}

func NewPairingCodeManager() *PairingCodeManager {
	return &PairingCodeManager{
		nowFunc: time.Now,
	}
}

func (m *PairingCodeManager) now() time.Time {
	if m != nil && m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

// Generate 生成 8 位 XXXX-XXXX 格式一次性配对码，替换旧配对码并解除锁定。
func (m *PairingCodeManager) Generate(scope string, ttl time.Duration) (PairingCode, error) {
	raw, err := randomFromAlphabet(pairingCodeAlphabet, 8)
	if err != nil {
		return PairingCode{}, fmt.Errorf("generate pairing code: %w", err)
	}
	formatted := raw[:4] + "-" + raw[4:]
	return m.storeCode(formatted, "alphanumeric", scope, ttl), nil
}

// GeneratePIN 生成 6 位数字一次性 PIN，替换旧配对码并解除锁定。
func (m *PairingCodeManager) GeneratePIN(scope string, ttl time.Duration) (PairingCode, error) {
	raw, err := randomFromAlphabet("0123456789", 6)
	if err != nil {
		return PairingCode{}, fmt.Errorf("generate pairing PIN: %w", err)
	}
	return m.storeCode(raw, "pin", scope, ttl), nil
}

func (m *PairingCodeManager) storeCode(code, format, scope string, ttl time.Duration) PairingCode {
	if ttl <= 0 {
		ttl = DefaultPairingCodeTTL
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "mcp:write"
	}
	now := m.now().UTC()
	entry := PairingCode{
		Code:      code,
		Scope:     scope,
		Format:    format,
		CreatedAt: now,
		ExpiresAt: now.Add(ttl),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active = &entry
	m.failedAttempts = 0
	m.locked = false
	return entry
}

// Active 返回当前未过期的有效配对码快照。
func (m *PairingCodeManager) Active() (PairingCode, bool) {
	if m == nil {
		return PairingCode{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil || !m.active.ExpiresAt.After(m.now().UTC()) {
		m.active = nil
		return PairingCode{}, false
	}
	return *m.active, true
}

// Locked 返回当前是否因连续 5 次校验失败而处于锁定状态。
func (m *PairingCodeManager) Locked() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.locked
}

// VerifyAndConsume 常量时间校验配对码，成功后立即作废；连续 5 次失败则自动锁定并清除。
func (m *PairingCodeManager) VerifyAndConsume(input string) (PairingCode, bool) {
	if m == nil {
		return PairingCode{}, false
	}
	normalizedInput := normalizePairingCode(input)
	if normalizedInput == "" {
		return PairingCode{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	if m.active == nil || !m.active.ExpiresAt.After(now) {
		m.active = nil
		return PairingCode{}, false
	}
	expected := normalizePairingCode(m.active.Code)
	if subtle.ConstantTimeCompare([]byte(normalizedInput), []byte(expected)) == 1 {
		matched := *m.active
		m.active = nil
		m.failedAttempts = 0
		m.locked = false
		return matched, true
	}
	m.failedAttempts++
	if m.failedAttempts >= maxPairingFailedAttempts {
		m.active = nil
		m.locked = true
	}
	return PairingCode{}, false
}

func normalizePairingCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r == '-' || r == ' ' || r == '\t' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func randomFromAlphabet(alphabet string, length int) (string, error) {
	maxVal := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, maxVal)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}
