package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	cipher, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := cipher.Encrypt("cloudflare-api-token")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte("cloudflare-api-token")) {
		t.Fatal("ciphertext contains plaintext")
	}
	decrypted, err := cipher.Decrypt(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if decrypted != "cloudflare-api-token" {
		t.Fatalf("decrypted = %q", decrypted)
	}
}

func TestRejectsTamperedCiphertext(t *testing.T) {
	key := make([]byte, 32)
	cipher, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := cipher.Encrypt("secret")
	if err != nil {
		t.Fatal(err)
	}
	encrypted[len(encrypted)-1] ^= 0xff
	if _, err := cipher.Decrypt(encrypted); err == nil {
		t.Fatal("expected tampered ciphertext to fail")
	}
}

func TestParseKey(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	for _, encoded := range []string{
		base64.StdEncoding.EncodeToString(key),
		base64.RawStdEncoding.EncodeToString(key),
	} {
		parsed, err := ParseKey(encoded)
		if err != nil {
			t.Fatalf("ParseKey(%q): %v", encoded, err)
		}
		if !bytes.Equal(parsed, key) {
			t.Fatal("parsed key differs")
		}
	}
}
