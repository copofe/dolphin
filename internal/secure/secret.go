package secure

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MasterKey persists a development key using link(2) so simultaneous starts
// see either a complete key or no key. Production must supply it explicitly.
func MasterKey(env, file string, production bool) ([]byte, error) {
	raw := os.Getenv(env)
	if raw != "" {
		k, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(k) != 32 {
			return nil, errors.New("master key must be 32 bytes in base64")
		}
		return k, nil
	}
	if production {
		return nil, errors.New("missing production master key")
	}
	read := func() ([]byte, error) {
		k, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if len(k) != 32 {
			return nil, errors.New("invalid local master key")
		}
		return k, nil
	}
	if k, err := read(); !errors.Is(err, os.ErrNotExist) {
		return k, err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".master-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	k := make([]byte, 32)
	rand.Read(k)
	_, err = f.Write(k)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err = os.Link(f.Name(), file); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	return read()
}

type Keys struct {
	aead   cipher.AEAD
	pepper []byte
}

func (k *Keys) SealCredential(_ context.Context, id, value string) (string, error) {
	return k.Seal(id, value), nil
}

func New(master []byte) (*Keys, error) {
	if len(master) != 32 {
		return nil, errors.New("master key must be 32 bytes")
	}
	derive := func(label string) []byte {
		h := hmac.New(sha256.New, master)
		h.Write([]byte("voice-gateway/v1/" + label))
		return h.Sum(nil)
	}
	block, err := aes.NewCipher(derive("credentials"))
	if err != nil {
		return nil, err
	}
	a, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Keys{aead: a, pepper: derive("authentication")}, nil
}
func (k *Keys) Hash(raw string) string {
	h := hmac.New(sha256.New, k.pepper)
	h.Write([]byte(raw))
	return hex.EncodeToString(h.Sum(nil))
}
func Random(prefix string) string {
	b := make([]byte, 32)
	rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}
func (k *Keys) Seal(id, secret string) string {
	nonce := make([]byte, k.aead.NonceSize())
	rand.Read(nonce)
	sealed := k.aead.Seal(nonce, nonce, []byte(secret), []byte(id))
	return "local:v1:" + base64.RawURLEncoding.EncodeToString(sealed)
}
func (k *Keys) Open(id, ref string) (string, error) {
	raw, ok := strings.CutPrefix(ref, "local:v1:")
	if !ok {
		return "", errors.New("invalid local secret reference")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(raw)
	n := k.aead.NonceSize()
	if err != nil || len(sealed) < n+k.aead.Overhead() {
		return "", errors.New("invalid encrypted secret")
	}
	secret, err := k.aead.Open(nil, sealed[:n], sealed[n:], []byte(id))
	if err != nil {
		return "", fmt.Errorf("decrypt credential: %w", err)
	}
	return string(secret), nil
}
