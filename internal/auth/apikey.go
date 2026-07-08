// Package auth handles agent API keys. Keys are shown once at creation and
// never stored in plaintext; only their SHA-256 hash is persisted.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// keyPrefix marks Memgate live API keys. The full form is "mg_live_<random>".
const keyPrefix = "mg_live_"

// randomBytes is the number of random bytes in the secret portion of a key.
const randomBytes = 24

// GenerateKey returns a fresh API key in the form "mg_live_<hex>".
// The returned value is the plaintext key; hash it with HashKey before storing.
func GenerateKey() (string, error) {
	buf := make([]byte, randomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate api key: %w", err)
	}
	return keyPrefix + hex.EncodeToString(buf), nil
}

// HashKey returns the hex-encoded SHA-256 hash of an API key. This is what
// Memgate stores and compares against; the plaintext key is never persisted.
func HashKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// LooksLikeKey reports whether a token has the expected Memgate key prefix.
// It is a cheap sanity check, not authentication.
func LooksLikeKey(token string) bool {
	return strings.HasPrefix(token, keyPrefix)
}
