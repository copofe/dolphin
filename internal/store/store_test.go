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
	if err := db.AddAccount(ctx, Account{
		ID: "k1", ProviderID: "aliyun", SecretCiphertext: "sealed1", Fingerprint: "fp1", AccountSettings: AccountSettings{Name: "生产账号", Priority: 1, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertModelConfig(ctx, ModelConfig{
		ProviderID: "aliyun", ModelID: "cosyvoice-v2", Operation: "tts", DisplayName: "CosyVoice v2",
		PublicID: "aliyun/cosyvoice-v2", Enabled: true, DefaultVoice: "longxiaochun_v2",
		VoicePolicy: "selected", EnabledVoices: []string{"longxiaochun_v2"},
	}); err != nil {
		t.Fatal(err)
	}
	diarizeTrue := true
	if err := db.UpsertRoute(ctx, Route{
		ID: "asr/prod", Type: "asr", Description: "ASR prod route", Strategy: "weight", Enabled: true,
		Targets: []RouteTarget{{ProviderID: "aliyun", ModelID: "fun-asr-realtime", Weight: 3}},
		Rules: []RouteRule{{
			Name:   "diarize-only",
			Match:  RouteRuleMatch{Languages: []string{"zh"}, Diarize: &diarizeTrue},
			Action: "only",
			Target: RouteTarget{ProviderID: "aliyun", ModelID: "fun-asr-realtime"},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetRoutePin(ctx, "asr/prod", "aliyun/fun-asr-realtime"); err != nil {
		t.Fatal(err)
	}
	gotRoute, err := db.GetRoute(ctx, "asr/prod")
	if err != nil || gotRoute.PinnedTarget != "aliyun/fun-asr-realtime" || len(gotRoute.Rules) != 1 || gotRoute.Targets[0].Weight != 3 {
		t.Fatalf("unexpected route: %+v, err=%v", gotRoute, err)
	}
	if err := db.SetRoutePin(ctx, "asr/prod", ""); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateAPIKey(ctx, APIKey{
		ID: "ak1", Name: "App", KeyHash: "h1", KeyPrefix: "sk-dolphin-123456...",
		Scopes: []string{"tts", "asr", "voice:clone"}, AllowedModels: []string{}, MaxVoices: 5, Status: "active",
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := db.LoadSnapshotData(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Providers) != 1 || len(snap.Accounts) != 1 || len(snap.Models) != 1 || len(snap.Routes) != 1 || len(snap.APIKeys) != 1 {
		t.Fatalf("unexpected snapshot counts: %+v", snap)
	}
	if len(snap.APIKeys[0].Scopes) != 3 || snap.APIKeys[0].MaxVoices != 5 {
		t.Fatalf("unexpected api key scopes/max_voices: %+v", snap.APIKeys[0])
	}

	// Usage + Audit
	if err := db.RecordUsageBatch(ctx, []UsageEvent{
		{RequestID: "r1", APIKeyID: "ak1", ProviderID: "aliyun", ModelPublicID: "aliyun/cosyvoice-v2", RouteID: "tts/prod", RouteAttempts: 2, Operation: "tts", Mode: "sync", StatusCode: 200, TTFAMs: 120, DurationMS: 350, Chars: 10, AudioMS: 1200},
		{RequestID: "r2", APIKeyID: "ak1", ProviderID: "aliyun", ModelPublicID: "aliyun/cosyvoice-v2", Operation: "tts", Mode: "sync", StatusCode: 502, DurationMS: 50},
	}); err != nil {
		t.Fatal(err)
	}
	overview, err := db.QueryUsageOverview(ctx, 24)
	if err != nil || overview.Requests != 2 || overview.Errors != 1 || overview.TotalChars != 10 {
		t.Fatalf("unexpected overview: %+v, err=%v", overview, err)
	}
	if len(overview.Recent) != 2 || overview.Recent[1].RouteID != "tts/prod" || overview.Recent[1].RouteAttempts != 2 {
		t.Fatalf("expected route_id/route_attempts in recent usage: %+v", overview.Recent)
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
	if len(snap.Providers) != 0 || len(snap.Accounts) != 0 || len(snap.Models) != 0 {
		t.Fatalf("cascade delete failed: %+v", snap)
	}
	// ModelSpecOverride & RemotePlugin round-trip
	allowUnknown := true
	if err := db.UpsertProvider(ctx, Provider{
		ID: "compat1", DriverID: "openai_compat", Name: "Local Engine", Enabled: true, BaseURL: "http://127.0.0.1:8000/v1",
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpsertModelConfig(ctx, ModelConfig{
		ProviderID: "compat1", ModelID: "my-tts", IsCustom: true, Operation: "tts", DisplayName: "My TTS",
		PublicID: "compat1/my-tts", Enabled: true, VoicePolicy: "all",
		Spec: &ModelSpecOverride{
			Modes: []string{"sync", "stream"},
			Audio: &AudioSpecOverride{
				Formats:     []string{}, // explicitly unrestricted
				SampleRates: []int{},
				Default:     &AudioFormatSpec{Format: "wav", SampleRate: 24000, Channels: 1},
			},
			Params: map[string]ParamSpecOverride{}, // explicitly no standard params
			ExtraParams: map[string]ParamSpecOverride{
				"emotion": {Type: "string", Label: "情绪", Enum: []any{"happy", "calm"}},
			},
			AllowUnknownExtra: &allowUnknown,
		},
	}); err != nil {
		t.Fatal(err)
	}
	gotMC, err := db.GetModelConfig(ctx, "compat1", "my-tts")
	if err != nil || gotMC.Spec == nil || gotMC.Spec.Audio == nil || gotMC.Spec.Audio.Formats == nil || len(gotMC.Spec.Audio.Formats) != 0 {
		t.Fatalf("spec override round-trip failed: %+v err=%v", gotMC, err)
	}
	if gotMC.Spec.Params == nil || len(gotMC.Spec.Params) != 0 || gotMC.Spec.ExtraParams["emotion"].Label != "情绪" {
		t.Fatalf("spec params/extra_params round-trip failed: %+v", gotMC.Spec)
	}

	if err := db.UpsertPlugin(ctx, PluginRecord{
		ID: "rem1", Source: "ui", Transport: "remote", Enabled: false, Priority: 50,
		Endpoint: "http://127.0.0.1:9001", TokenCiphertext: "sealed-tok", TimeoutMS: 15000, FailPolicy: "closed",
		Options: map[string]any{"proxy_url": "http://127.0.0.1:7890"},
	}); err != nil {
		t.Fatal(err)
	}
	rps, err := db.ListPlugins(ctx)
	if err != nil || len(rps) != 1 || rps[0].ID != "rem1" || rps[0].TimeoutMS != 15000 || rps[0].Enabled || rps[0].Priority != 50 || rps[0].FailPolicy != "closed" || rps[0].Options["proxy_url"] != "http://127.0.0.1:7890" {
		t.Fatalf("ListPlugins = %+v, err=%v", rps, err)
	}
	gotP, err := db.GetPlugin(ctx, "rem1")
	if err != nil || gotP.Endpoint != "http://127.0.0.1:9001" {
		t.Fatalf("GetPlugin = %+v, err=%v", gotP, err)
	}
	if err := db.DeletePlugin(ctx, "rem1"); err != nil {
		t.Fatal(err)
	}

	// Managed voices (clone/design) CRUD, upsert overwrite, model-scoped & provider-wide lookup, and cascade delete
	v1, err := db.UpsertVoice(ctx, ManagedVoice{
		ID: "vc_1", ProviderID: "compat1", AccountID: "acct1", ModelID: "", VoiceID: "mm_clone_1",
		Name: "品牌客服", Source: "clone", Status: "ready", CreatorAPIKeyID: "ak1",
		Languages: []string{"zh"}, Metadata: map[string]any{"file_id": "123"},
	})
	if err != nil || v1.ID != "vc_1" || v1.VoiceID != "mm_clone_1" || v1.Metadata["file_id"] != "123" {
		t.Fatalf("UpsertVoice v1 = %+v, err=%v", v1, err)
	}
	v2, err := db.UpsertVoice(ctx, ManagedVoice{
		ID: "vc_2", ProviderID: "compat1", AccountID: "acct1", ModelID: "my-tts", VoiceID: "slot_01",
		Name: "槽位1", Source: "clone", Status: "training", CreatorAPIKeyID: "",
	})
	if err != nil || v2.Status != "training" {
		t.Fatalf("UpsertVoice v2 = %+v, err=%v", v2, err)
	}
	// Upsert same (provider, model, voice_id) overwrites slot cleanly
	v2Updated, err := db.UpsertVoice(ctx, ManagedVoice{
		ID: "vc_2_new", ProviderID: "compat1", AccountID: "acct2", ModelID: "my-tts", VoiceID: "slot_01",
		Name: "槽位1-重训", Source: "clone", Status: "ready", CreatorAPIKeyID: "ak2",
	})
	if err != nil || v2Updated.AccountID != "acct2" || v2Updated.Status != "ready" || v2Updated.Name != "槽位1-重训" {
		t.Fatalf("UpsertVoice overwrite = %+v, err=%v", v2Updated, err)
	}
	// Provider-wide voice (model_id='') is found when querying a specific model
	gotWide, err := db.GetVoice(ctx, "compat1", "my-tts", "mm_clone_1")
	if err != nil || gotWide.VoiceID != "mm_clone_1" {
		t.Fatalf("GetVoice fallback = %+v, err=%v", gotWide, err)
	}
	if err := db.UpdateVoiceStatus(ctx, v1.ID, "ready", "ok", "https://example.com/p.mp3", map[string]any{"checked": true}); err != nil {
		t.Fatalf("UpdateVoiceStatus: %v", err)
	}
	if cnt, err := db.CountVoicesByCreator(ctx, "ak1"); err != nil || cnt != 1 {
		t.Fatalf("CountVoicesByCreator(ak1) = %d, %v", cnt, err)
	}
	vs, err := db.ListVoices(ctx, "compat1", "my-tts")
	if err != nil || len(vs) != 2 {
		t.Fatalf("ListVoices = %+v, err=%v", vs, err)
	}
	if err := db.DeleteVoice(ctx, v1.ID); err != nil {
		t.Fatalf("DeleteVoice: %v", err)
	}
	// Provider cascade deletes remaining voices
	if err := db.DeleteProvider(ctx, "compat1"); err != nil {
		t.Fatalf("DeleteProvider compat1: %v", err)
	}
	vsAfter, err := db.ListVoices(ctx, "compat1", "")
	if err != nil || len(vsAfter) != 0 {
		t.Fatalf("expected cascade delete voices, got %+v, err=%v", vsAfter, err)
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
