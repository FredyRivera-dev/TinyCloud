// Package secrets encrypts small values at rest. It uses AES-256-GCM and a
// one-byte version prefix so the storage format can evolve without breaking
// existing rows.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	keySize    = 32
	version    = byte(1)
	nonceSize  = 12
	derivation = "tinycloud-secret-encryption-v1:"
)

var ErrInvalidCiphertext = errors.New("invalid encrypted value")

type Cipher struct {
	aead cipher.AEAD
}

// New creates a cipher from exactly 32 key bytes.
func New(key []byte) (*Cipher, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("encryption key must be %d bytes", keySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	return &Cipher{aead: aead}, nil
}

// DeriveFromJWT is the development fallback used when ENCRYPTION_KEY is not
// set. Production deployments should set an explicit key so rotating the JWT
// secret does not make stored Cloudflare tokens unreadable.
func DeriveFromJWT(jwtSecret string) ([]byte, error) {
	if strings.TrimSpace(jwtSecret) == "" {
		return nil, errors.New("JWT secret is empty")
	}
	sum := sha256.Sum256([]byte(derivation + jwtSecret))
	return sum[:], nil
}

// ParseKey accepts a base64 (standard or raw, padded or not) or hex encoded
// 32-byte key. It is used for the ENCRYPTION_KEY environment variable.
func ParseKey(raw string) ([]byte, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errors.New("encryption key is empty")
	}
	if decoded, err := base64.StdEncoding.DecodeString(value); err == nil && len(decoded) == keySize {
		return decoded, nil
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(value); err == nil && len(decoded) == keySize {
		return decoded, nil
	}
	if decoded, err := hex.DecodeString(value); err == nil && len(decoded) == keySize {
		return decoded, nil
	}
	return nil, errors.New("ENCRYPTION_KEY must be a base64 or hex encoded 32-byte key")
}

func (c *Cipher) Encrypt(plaintext string) ([]byte, error) {
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("read nonce: %w", err)
	}
	sealed := c.aead.Seal(nil, nonce, []byte(plaintext), []byte{version})
	out := make([]byte, 0, 1+nonceSize+len(sealed))
	out = append(out, version)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

func (c *Cipher) Decrypt(data []byte) (string, error) {
	if len(data) < 1+nonceSize+1 {
		return "", ErrInvalidCiphertext
	}
	if data[0] != version {
		return "", fmt.Errorf("%w: unsupported version %d", ErrInvalidCiphertext, data[0])
	}
	nonce := data[1 : 1+nonceSize]
	sealed := data[1+nonceSize:]
	plaintext, err := c.aead.Open(nil, nonce, sealed, []byte{version})
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidCiphertext, err)
	}
	return string(plaintext), nil
}
