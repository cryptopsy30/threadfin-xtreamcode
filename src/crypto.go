package src

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	secretPrefix   = "enc:v1:"
	secretKeyFile  = ".threadfin.key"
	secretKeyEnv   = "THREADFIN_SECRET_KEY"
)

var (
	cryptoMu  sync.RWMutex
	cachedKey []byte
)

// ResetSecretKeyCache clears the in-memory encryption key cache (primarily for tests).
func ResetSecretKeyCache() {
	cryptoMu.Lock()
	defer cryptoMu.Unlock()
	cachedKey = nil
}

// loadOrCreateSecretKey returns a 32-byte AES-256 key from THREADFIN_SECRET_KEY or
// <System.Folder.Config>/.threadfin.key (created with 0600 permissions if absent).
func loadOrCreateSecretKey() ([]byte, error) {
	cryptoMu.RLock()
	if len(cachedKey) == 32 {
		keyCopy := make([]byte, 32)
		copy(keyCopy, cachedKey)
		cryptoMu.RUnlock()
		return keyCopy, nil
	}
	cryptoMu.RUnlock()

	cryptoMu.Lock()
	defer cryptoMu.Unlock()

	if len(cachedKey) == 32 {
		keyCopy := make([]byte, 32)
		copy(keyCopy, cachedKey)
		return keyCopy, nil
	}

	// 1. Check environment variable first
	if envVal := strings.TrimSpace(os.Getenv(secretKeyEnv)); envVal != "" {
		key := deriveKey32(envVal)
		cachedKey = key
		keyCopy := make([]byte, 32)
		copy(keyCopy, key)
		return keyCopy, nil
	}

	// 2. Fallback to config folder key file
	configDir := System.Folder.Config
	if configDir == "" {
		configDir = os.TempDir()
	}
	keyPath := filepath.Join(configDir, secretKeyFile)

	if data, err := os.ReadFile(keyPath); err == nil {
		raw := strings.TrimSpace(string(data))
		if decoded, decErr := hex.DecodeString(raw); decErr == nil && len(decoded) == 32 {
			cachedKey = decoded
			keyCopy := make([]byte, 32)
			copy(keyCopy, decoded)
			return keyCopy, nil
		}
		if len(raw) > 0 {
			key := deriveKey32(raw)
			cachedKey = key
			keyCopy := make([]byte, 32)
			copy(keyCopy, key)
			return keyCopy, nil
		}
	}

	// 3. Generate a new 32-byte random key and persist with 0600 permissions
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return nil, fmt.Errorf("create config directory for key: %w", err)
	}
	newKey := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, newKey); err != nil {
		return nil, fmt.Errorf("generate secret key: %w", err)
	}
	if err := os.WriteFile(keyPath, []byte(hex.EncodeToString(newKey)+"\n"), 0600); err != nil {
		return nil, fmt.Errorf("write secret key file: %w", err)
	}
	_ = os.Chmod(keyPath, 0600)

	cachedKey = newKey
	keyCopy := make([]byte, 32)
	copy(keyCopy, newKey)
	return keyCopy, nil
}

func deriveKey32(input string) []byte {
	if decoded, err := hex.DecodeString(input); err == nil && len(decoded) == 32 {
		return decoded
	}
	if decoded, err := base64.StdEncoding.DecodeString(input); err == nil && len(decoded) == 32 {
		return decoded
	}
	sum := sha256.Sum256([]byte(input))
	return sum[:]
}

// IsEncryptedSecret reports whether s already has the enc:v1: prefix.
func IsEncryptedSecret(s string) bool {
	return strings.HasPrefix(s, secretPrefix)
}

// EncryptSecret encrypts plaintext with AES-256-GCM and returns "enc:v1:<base64>".
// Empty strings return empty string without error. Already-encrypted strings are returned as-is.
func EncryptSecret(plaintext string) (string, error) {
	if plaintext == "" || IsEncryptedSecret(plaintext) {
		return plaintext, nil
	}

	key, err := loadOrCreateSecretKey()
	if err != nil {
		return "", err
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}

	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return secretPrefix + base64.StdEncoding.EncodeToString(ciphertext), nil
}

// DecryptSecret decrypts an "enc:v1:<base64>" string. Plaintext values without
// the prefix are returned unchanged for backward compatibility.
func DecryptSecret(value string) (string, error) {
	if value == "" || !IsEncryptedSecret(value) {
		return value, nil
	}

	key, err := loadOrCreateSecretKey()
	if err != nil {
		return "", err
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, secretPrefix))
	if err != nil {
		return "", fmt.Errorf("decode encrypted secret: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", errors.New("ciphertext too short")
	}

	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}

	return string(plaintext), nil
}
