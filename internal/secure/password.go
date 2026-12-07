package secure

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"golang.org/x/crypto/argon2"
	"strings"
)

// Bound memory used by independent, deliberately expensive password operations.
var passwordWorkers = make(chan struct{}, 2)

func derivePassword(ctx context.Context, password string, salt []byte) ([]byte, error) {
	select {
	case passwordWorkers <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-passwordWorkers }()
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32), nil
}

const prefix = "$argon2id$v=19$m=65536,t=3,p=2$"

func PasswordHash(ctx context.Context, password string) (string, error) {
	if len(password) < 12 || len(password) > 1024 {
		return "", errors.New("password must be 12 to 1024 bytes")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := derivePassword(ctx, password, salt)
	if err != nil {
		return "", err
	}
	return prefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}
func VerifyPassword(ctx context.Context, password, hash string) bool {
	if len(password) > 1024 {
		return false
	}
	value, ok := strings.CutPrefix(hash, prefix)
	if !ok {
		return false
	}
	a, b, ok := strings.Cut(value, "$")
	if !ok {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(a)
	want, e2 := base64.RawStdEncoding.DecodeString(b)
	if e1 != nil || e2 != nil || len(salt) != 16 || len(want) != 32 {
		return false
	}
	got, err := derivePassword(ctx, password, salt)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}
