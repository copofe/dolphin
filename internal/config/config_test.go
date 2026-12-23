package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultsAndEnvOverride(t *testing.T) {
	c := Defaults()
	if err := c.Validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.yaml")
	if err := os.WriteFile(path, []byte("server:\n  listen_business: 127.0.0.1:9080\n  listen_admin: 127.0.0.1:9081\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOLPHIN_STORAGE_DSN", filepath.Join(dir, "custom.db"))
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("load failed: %v", err)
	}
	if loaded.Server.Business != "127.0.0.1:9080" {
		t.Fatalf("business = %q", loaded.Server.Business)
	}
	if loaded.Storage.DSN != filepath.Join(dir, "custom.db") {
		t.Fatalf("dsn = %q", loaded.Storage.DSN)
	}
}
