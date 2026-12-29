package auth

import (
	"strings"
	"testing"
	"time"
)

func TestPairingCodeGenerateVerifyAndSingleUse(t *testing.T) {
	mgr := NewPairingCodeManager()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return now }

	entry, err := mgr.Generate("mcp:read", 0)
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(entry.Code) != 9 || entry.Code[4] != '-' {
		t.Fatalf("unexpected pairing code format: %q", entry.Code)
	}
	if entry.Scope != "mcp:read" {
		t.Fatalf("Scope = %q, want mcp:read", entry.Scope)
	}
	if entry.ExpiresAt.Sub(entry.CreatedAt) != DefaultPairingCodeTTL {
		t.Fatalf("TTL = %s, want %s", entry.ExpiresAt.Sub(entry.CreatedAt), DefaultPairingCodeTTL)
	}

	// 支持小写、去连字符和空格归一化输入。
	normalized := strings.ToLower(strings.ReplaceAll(entry.Code, "-", " "))
	matched, ok := mgr.VerifyAndConsume(normalized)
	if !ok || matched.Code != entry.Code {
		t.Fatalf("VerifyAndConsume() = (%+v, %v), want match", matched, ok)
	}
	// 单次使用后立即失效。
	if _, ok := mgr.VerifyAndConsume(entry.Code); ok {
		t.Fatal("pairing code was accepted a second time")
	}
}

func TestPairingCodeExpiryAndFiveFailureLockout(t *testing.T) {
	mgr := NewPairingCodeManager()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	mgr.nowFunc = func() time.Time { return now }

	pin, err := mgr.GeneratePIN("mcp:write", 120*time.Second)
	if err != nil {
		t.Fatalf("GeneratePIN() error = %v", err)
	}
	if len(pin.Code) != 6 {
		t.Fatalf("unexpected PIN length: %q", pin.Code)
	}

	for i := 0; i < 4; i++ {
		if _, ok := mgr.VerifyAndConsume("000000"); ok && pin.Code != "000000" {
			t.Fatal("wrong PIN accepted")
		}
		if mgr.Locked() {
			t.Fatalf("locked too early on attempt %d", i+1)
		}
	}
	wrong := "000000"
	if pin.Code == wrong {
		wrong = "111111"
	}
	if _, ok := mgr.VerifyAndConsume(wrong); ok {
		t.Fatal("wrong PIN accepted on 5th attempt")
	}
	if !mgr.Locked() {
		t.Fatal("expected lockout after 5 consecutive failures")
	}
	if _, ok := mgr.VerifyAndConsume(pin.Code); ok {
		t.Fatal("locked code was still accepted")
	}

	// 重新生成配对码应解除锁定并测试过期。
	fresh, err := mgr.Generate("mcp:write", 30*time.Second)
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if mgr.Locked() {
		t.Fatal("expected new pairing code to clear lockout")
	}
	now = now.Add(31 * time.Second)
	if _, ok := mgr.VerifyAndConsume(fresh.Code); ok {
		t.Fatal("expired pairing code was accepted")
	}
}
