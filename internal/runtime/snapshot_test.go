package runtime

import (
	"testing"

	"dolphin/internal/store"
)

func TestAuthKeyAllowsPatterns(t *testing.T) {
	aliyunFlash := &ResolvedModel{PublicID: "aliyun/cosyvoice-v3-flash", ProviderID: "aliyun"}
	aliyunPlus := &ResolvedModel{PublicID: "aliyun/cosyvoice-v3-plus", ProviderID: "aliyun"}
	aliyunCustomPub := &ResolvedModel{PublicID: "custom-narrator", ProviderID: "aliyun"}
	aliyunSG := &ResolvedModel{PublicID: "aliyun-sg/cosyvoice-v3-flash", ProviderID: "aliyun-sg"}
	volcTTS := &ResolvedModel{PublicID: "volcengine/seed-tts", ProviderID: "volcengine"}

	snap := &Snapshot{
		Models: map[string]*ResolvedModel{
			aliyunFlash.PublicID:     aliyunFlash,
			aliyunPlus.PublicID:      aliyunPlus,
			aliyunCustomPub.PublicID: aliyunCustomPub,
			aliyunSG.PublicID:        aliyunSG,
			volcTTS.PublicID:         volcTTS,
		},
		Routes: map[string]*ResolvedRoute{
			"aliyun/prod": {ID: "aliyun/prod", Type: "tts"},
			"tts/default": {ID: "tts/default", Type: "tts"},
		},
	}

	t.Run("empty list allows all for backward compatibility", func(t *testing.T) {
		k := &AuthKey{}
		if !k.AllowsModel(aliyunFlash) || !k.AllowsModel(volcTTS) || !k.AllowsRoute("tts/default") {
			t.Fatal("expected empty allowed_models to allow everything")
		}
	})

	t.Run("star allows all models and routes", func(t *testing.T) {
		k := &AuthKey{AllowedModels: []string{"*"}}
		if !k.AllowsModel(aliyunFlash) || !k.AllowsModel(volcTTS) || !k.AllowsRoute("tts/default") {
			t.Fatal("expected * to allow all models and routes")
		}
		if !k.AllowsTarget(snap, "aliyun/cosyvoice-v3-flash") || !k.AllowsTarget(snap, "tts/default") {
			t.Fatal("expected * to allow all targets")
		}
	})

	t.Run("provider wildcard matches only exact provider_id", func(t *testing.T) {
		k := &AuthKey{AllowedModels: []string{"aliyun/*"}}
		if !k.AllowsModel(aliyunFlash) || !k.AllowsModel(aliyunPlus) {
			t.Fatal("expected aliyun/* to allow all aliyun models")
		}
		if !k.AllowsModel(aliyunCustomPub) || !k.AllowsTarget(snap, "custom-narrator") {
			t.Fatal("expected aliyun/* to match custom public_id belonging to provider aliyun")
		}
		if k.AllowsModel(aliyunSG) || k.AllowsTarget(snap, "aliyun-sg/cosyvoice-v3-flash") {
			t.Fatal("aliyun/* must NOT match provider aliyun-sg")
		}
		if k.AllowsModel(volcTTS) || k.AllowsTarget(snap, "volcengine/seed-tts") {
			t.Fatal("aliyun/* must NOT match volcengine")
		}
		if k.AllowsRoute("aliyun/prod") || k.AllowsTarget(snap, "aliyun/prod") {
			t.Fatal("aliyun/* must NOT match route even if its ID starts with aliyun/")
		}
	})

	t.Run("multi-select mix of provider wildcard, single model, and route", func(t *testing.T) {
		k := &AuthKey{AllowedModels: []string{"aliyun/cosyvoice-v3-flash", "volcengine/*", "tts/default"}}
		if !k.AllowsTarget(snap, "aliyun/cosyvoice-v3-flash") {
			t.Fatal("expected exact model aliyun/cosyvoice-v3-flash to be allowed")
		}
		if k.AllowsTarget(snap, "aliyun/cosyvoice-v3-plus") {
			t.Fatal("expected aliyun/cosyvoice-v3-plus to be denied")
		}
		if !k.AllowsTarget(snap, "volcengine/seed-tts") {
			t.Fatal("expected volcengine/* to allow volcengine/seed-tts")
		}
		if !k.AllowsTarget(snap, "tts/default") {
			t.Fatal("expected explicit route tts/default to be allowed")
		}
		if k.AllowsTarget(snap, "aliyun/prod") {
			t.Fatal("expected unlisted route aliyun/prod to be denied")
		}
	})
}

func TestEvaluateRouteWeightPinAndRules(t *testing.T) {
	mTurbo := &ResolvedModel{PublicID: "minimax/speech-2.8-turbo", ProviderID: "minimax", ModelID: "speech-2.8-turbo", Operation: "tts"}
	mHD := &ResolvedModel{PublicID: "minimax/speech-2.8-hd", ProviderID: "minimax", ModelID: "speech-2.8-hd", Operation: "tts"}
	mEN := &ResolvedModel{PublicID: "openai/gpt-4o-mini-tts", ProviderID: "openai", ModelID: "gpt-4o-mini-tts", Operation: "tts"}

	sched := NewScheduler(&Manager{})
	rt := &ResolvedRoute{
		ID:       "tts/smart",
		Type:     "tts",
		Strategy: "weight",
		Targets: []ResolvedRouteTarget{
			{Model: mTurbo, Weight: 3},
			{Model: mHD, Weight: 1},
		},
		Rules: []ResolvedRouteRule{
			{
				Name:   "en-only",
				Match:  store.RouteRuleMatch{Languages: []string{"en"}},
				Action: "only",
				Target: ResolvedRouteTarget{Model: mEN, VoiceID: "alloy"},
			},
			{
				Name:   "long-hd",
				Match:  store.RouteRuleMatch{MinChars: 200},
				Action: "prefer",
				Target: ResolvedRouteTarget{Model: mHD},
			},
		},
	}

	// 1. Smooth weighted round-robin 3:1 over 4 calls
	counts := map[string]int{}
	for range 4 {
		cands, rule, _, err := sched.evaluateRoute(rt, "v1", RouteContext{Language: "zh-CN", Chars: 20}, true)
		if err != nil || rule != "" || len(cands) != 2 {
			t.Fatalf("unexpected weight eval: cands=%v rule=%q err=%v", cands, rule, err)
		}
		counts[cands[0].model.PublicID]++
	}
	if counts[mTurbo.PublicID] != 3 || counts[mHD.PublicID] != 1 {
		t.Fatalf("expected 3:1 weighted distribution, got %v", counts)
	}

	// 2. Language prefix rule ("en" matches "en-US") with action="only" returns single candidate with mapped voice
	cands, rule, action, err := sched.evaluateRoute(rt, "zh_voice", RouteContext{Language: "en-US", Chars: 10}, true)
	if err != nil || rule != "en-only" || action != "only" || len(cands) != 1 || cands[0].model != mEN || cands[0].voiceID != "alloy" {
		t.Fatalf("unexpected en-only result: cands=%+v rule=%q action=%q err=%v", cands, rule, action, err)
	}

	// 3. MinChars rule with action="prefer" puts HD first and keeps Turbo as fallback (deduplicated)
	cands, rule, action, err = sched.evaluateRoute(rt, "v1", RouteContext{Language: "zh", Chars: 300}, true)
	if err != nil || rule != "long-hd" || action != "prefer" || len(cands) != 2 || cands[0].model != mHD || cands[1].model != mTurbo {
		t.Fatalf("unexpected long-hd result: cands=%+v rule=%q action=%q err=%v", cands, rule, action, err)
	}

	// 4. PinnedTarget overrides rules and auto strategy, returning only pinned target
	rt.PinnedTarget = "minimax/speech-2.8-turbo"
	cands, rule, action, err = sched.evaluateRoute(rt, "v1", RouteContext{Language: "en-US", Chars: 300}, true)
	if err != nil || rule != "manual_pin" || action != "only" || len(cands) != 1 || cands[0].model != mTurbo {
		t.Fatalf("unexpected manual_pin result: cands=%+v rule=%q action=%q err=%v", cands, rule, action, err)
	}
}
