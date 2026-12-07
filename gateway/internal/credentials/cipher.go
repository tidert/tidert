package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	versionByte    = 0x01
	nonceBytes     = 12
	wrappedDEKSize = 32 + 16
	tagBytes       = 16
)

type Cipher struct {
	master []byte
}

func NewCipher(masterRaw string) (*Cipher, error) {
	m, err := decodeMasterKey(masterRaw)
	if err != nil {
		return nil, err
	}
	return &Cipher{master: m}, nil
}

func decodeMasterKey(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("credentials: FLUXRT_GATEWAY_MASTER_KEY is empty")
	}
	candidates := [][]byte{[]byte(raw)}
	if h, err := hex.DecodeString(raw); err == nil {
		candidates = append(candidates, h)
	}
	if b, err := base64.URLEncoding.WithPadding(base64.StdPadding).DecodeString(padB64(raw)); err == nil {
		candidates = append(candidates, b)
	}
	if b, err := base64.RawURLEncoding.DecodeString(raw); err == nil {
		candidates = append(candidates, b)
	}
	if b, err := base64.StdEncoding.WithPadding(base64.StdPadding).DecodeString(padB64(raw)); err == nil {
		candidates = append(candidates, b)
	}
	if b, err := base64.RawStdEncoding.DecodeString(raw); err == nil {
		candidates = append(candidates, b)
	}
	for _, c := range candidates {
		if len(c) == 32 {
			return c, nil
		}
	}
	return nil, errors.New("credentials: master key must decode to exactly 32 bytes (hex / url-b64 / std-b64)")
}

func padB64(s string) string {
	missing := (4 - len(s)%4) % 4
	return s + strings.Repeat("=", missing)
}

func (c *Cipher) Decrypt(blob []byte) (string, error) {
	minSize := 1 + nonceBytes + wrappedDEKSize + nonceBytes + tagBytes
	if len(blob) < minSize {
		return "", fmt.Errorf("credentials: ciphertext too short (%d < %d)", len(blob), minSize)
	}
	if blob[0] != versionByte {
		return "", fmt.Errorf("credentials: unsupported cipher version 0x%x", blob[0])
	}
	p := 1
	nonceMaster := blob[p : p+nonceBytes]
	p += nonceBytes
	wrappedDEK := blob[p : p+wrappedDEKSize]
	p += wrappedDEKSize
	nonceData := blob[p : p+nonceBytes]
	p += nonceBytes
	ciphertext := blob[p:]

	dek, err := aesGcmOpen(c.master, nonceMaster, wrappedDEK)
	if err != nil {
		return "", fmt.Errorf("credentials: unwrap DEK: %w", err)
	}
	plaintext, err := aesGcmOpen(dek, nonceData, ciphertext)
	if err != nil {
		return "", fmt.Errorf("credentials: decrypt payload: %w", err)
	}
	return string(plaintext), nil
}

func aesGcmOpen(key, nonce, blob []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, blob, nil)
}

func (c *Cipher) Encrypt(plaintext string) ([]byte, error) {
	dek := make([]byte, 32)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	nonceMaster := make([]byte, nonceBytes)
	if _, err := rand.Read(nonceMaster); err != nil {
		return nil, err
	}
	nonceData := make([]byte, nonceBytes)
	if _, err := rand.Read(nonceData); err != nil {
		return nil, err
	}
	wrappedDEK, err := aesGcmSeal(c.master, nonceMaster, dek)
	if err != nil {
		return nil, fmt.Errorf("credentials: wrap DEK: %w", err)
	}
	if len(wrappedDEK) != wrappedDEKSize {
		return nil, fmt.Errorf("credentials: unexpected wrapped DEK size %d", len(wrappedDEK))
	}
	ct, err := aesGcmSeal(dek, nonceData, []byte(plaintext))
	if err != nil {
		return nil, fmt.Errorf("credentials: encrypt payload: %w", err)
	}
	out := make([]byte, 0, 1+nonceBytes+wrappedDEKSize+nonceBytes+len(ct))
	out = append(out, versionByte)
	out = append(out, nonceMaster...)
	out = append(out, wrappedDEK...)
	out = append(out, nonceData...)
	out = append(out, ct...)
	return out, nil
}

func aesGcmSeal(key, nonce, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nil
}
