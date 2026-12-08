package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const signingKeyPEMType = "PRIVATE KEY"

// loadOrCreateSigningKey reads the daemon's ES256 signing key, creating it on
// first start. A file that exists but cannot be read as a key is an error: a
// new key would silently invalidate every token in use.
func loadOrCreateSigningKey(path string) (*ecdsa.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createSigningKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != signingKeyPEMType {
		return nil, fmt.Errorf("signing key: %s is not a PEM private key", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("signing key: %s: %w", path, err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, fmt.Errorf("signing key: %s is not a P-256 key", path)
	}
	return key, nil
}

func createSigningKey(path string) (*ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	// O_EXCL: never replaces a key another process just created.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return loadOrCreateSigningKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	err = errors.Join(pem.Encode(f, &pem.Block{Type: signingKeyPEMType, Bytes: der}), f.Sync(), f.Close())
	if err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("signing key: %w", err)
	}
	return key, nil
}

// publicJWK is the public half of a P-256 key as a JWK. Its kid is the key's
// RFC 7638 thumbprint.
func publicJWK(pub *ecdsa.PublicKey) (map[string]string, error) {
	point, err := pub.Bytes()
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	x := base64.RawURLEncoding.EncodeToString(point[1:33])
	y := base64.RawURLEncoding.EncodeToString(point[33:])
	thumbprint := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + x + `","y":"` + y + `"}`))
	return map[string]string{
		"kty": "EC", "crv": "P-256", "alg": "ES256", "use": "sig", "x": x, "y": y,
		"kid": base64.RawURLEncoding.EncodeToString(thumbprint[:]),
	}, nil
}
