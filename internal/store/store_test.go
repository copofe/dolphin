package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	// Admin auth
	has, err := db.HasAdmin(ctx)
	if err != nil || has {
		t.Fatalf("HasAdmin = %v, %v", has, err)
	}
	if err := db.CreateAdmin(ctx, "admin", "hash1"); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateSession(ctx, "tok1", "admin", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if user, err := db.GetSession(ctx, "tok1"); err != nil || user != "admin" {
		t.Fatalf("GetSession = %q, %v", user, err)
	}

	// Providers + multi-keys + models
	if err := db.UpsertProvider(ctx, Provider{
		ID: "aliyun", DriverID: "aliyun", Name: "阿里云百炼", Enabled: true, Region: "cn-beijing",
		Settings: map[string]any{"custom": true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddKey(ctx, ProviderKey{
		ID: "k1", ProviderID: "aliyun", Label: "主密钥", SecretCiphertext: "sealed1", Fingerprint: "fp1", Weight: 100, Priority: 1, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertModelConfig(ctx, ModelConfig{
		ProviderID: "aliyun", ModelID: "cosyvoice-v2", Operation: "tts", DisplayName: "CosyVoice v2",
		PublicID: "aliyun/cosyvoice-v2", Enabled: true, DefaultVoice: "longxiaochun_v2",
		VoicePolicy: "selected", EnabledVoices: []string{"longxiaochun_v2"},
		DefaultExtra: map[string]any{"volume": 60},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertFallbackAlias(ctx, FallbackAlias{
		ID: "asr/prod", Type: "asr", Strategy: "failover", Enabled: true,
		Targets: []FallbackTarget{{ProviderID: "aliyun", ModelID: "fun-asr-realtime"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateAPIKey(ctx, APIKey{
		ID: "ak1", Name: "App", KeyHash: "h1", KeyPrefix: "vg_1234", AllowedModels: []string{}, Status: "active",
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := db.LoadSnapshotData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Providers) != 1 || len(snap.Keys) != 1 || len(snap.Models) != 1 || len(snap.Aliases) != 1 || len(snap.APIKeys) != 1 {
		t.Fatalf("unexpected snapshot counts: %+v", snap)
	}

	// Usage + Audit
	if err := db.RecordUsageBatch(ctx, []UsageEvent{
		{RequestID: "r1", APIKeyID: "ak1", ProviderID: "aliyun", ModelPublicID: "aliyun/cosyvoice-v2", Operation: "tts", Mode: "sync", StatusCode: 200, TTFAMs: 120, DurationMS: 350, Chars: 10, AudioMS: 1200},
		{RequestID: "r2", APIKeyID: "ak1", ProviderID: "aliyun", ModelPublicID: "aliyun/cosyvoice-v2", Operation: "tts", Mode: "sync", StatusCode: 502, DurationMS: 50},
	}); err != nil {
		t.Fatal(err)
	}
	overview, err := db.QueryUsageOverview(ctx, 24)
	if err != nil || overview.Requests != 2 || overview.Errors != 1 || overview.TotalChars != 10 {
		t.Fatalf("unexpected overview: %+v, err=%v", overview, err)
	}
	if err := db.RecordAudit(ctx, "admin", "upsert", "provider", "aliyun", map[string]any{"region": "cn-beijing"}); err != nil {
		t.Fatal(err)
	}
	logs, err := db.ListAuditLogs(ctx, 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs = %+v, err=%v", logs, err)
	}

	// Cascade delete provider removes keys and models
	if err := db.DeleteProvider(ctx, "aliyun"); err != nil {
		t.Fatal(err)
	}
	snap, err = db.LoadSnapshotData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Providers) != 0 || len(snap.Keys) != 0 || len(snap.Models) != 0 {
		t.Fatalf("cascade delete failed: %+v", snap)
	}
	// Re-opening existing DB must be idempotent
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen existing db: %v", err)
	}
	_ = db2.Close()
}
