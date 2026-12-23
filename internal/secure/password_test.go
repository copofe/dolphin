package secure

import (
	"context"
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	ctx := context.Background()
	if _, err := PasswordHash(ctx, "short"); err == nil {
		t.Fatal("expected error for short password")
	}
	hash, err := PasswordHash(ctx, "correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("PasswordHash: %v", err)
	}
	if !VerifyPassword(ctx, "correct-horse-battery-staple", hash) {
		t.Fatal("VerifyPassword failed for valid password")
	}
	if VerifyPassword(ctx, "wrong-password-12345", hash) {
		t.Fatal("VerifyPassword accepted wrong password")
	}
	if VerifyPassword(ctx, "correct-horse-battery-staple", "not-a-valid-hash") {
		t.Fatal("VerifyPassword accepted invalid hash")
	}
}
