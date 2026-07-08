package auth

import (
	"strings"
	"testing"
)

func TestGenerateKeyFormat(t *testing.T) {
	key, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if !strings.HasPrefix(key, "mg_live_") {
		t.Errorf("key %q missing mg_live_ prefix", key)
	}
	if !LooksLikeKey(key) {
		t.Errorf("LooksLikeKey(%q) = false", key)
	}
}

func TestGenerateKeyUnique(t *testing.T) {
	a, _ := GenerateKey()
	b, _ := GenerateKey()
	if a == b {
		t.Error("two generated keys collided")
	}
}

func TestHashKeyDeterministicAndHidesPlaintext(t *testing.T) {
	key := "mg_live_secret"
	h1 := HashKey(key)
	h2 := HashKey(key)
	if h1 != h2 {
		t.Error("HashKey not deterministic")
	}
	if strings.Contains(h1, key) || strings.Contains(h1, "secret") {
		t.Error("hash leaks plaintext key")
	}
	if len(h1) != 64 {
		t.Errorf("sha-256 hex hash should be 64 chars, got %d", len(h1))
	}
}
