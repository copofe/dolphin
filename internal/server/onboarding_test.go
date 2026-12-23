package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOnboardingVerifySetupAndVoicesCatalog(t *testing.T) {
	app := newTestApp(t)
	cookies := setupAdmin(t, app)

	// 1. Mock OpenAI-compatible server for verify + model probing
	mockUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			if r.Header.Get("Authorization") == "Bearer bad-key" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[{"id":"kokoro-v1"},{"id":"whisper-large-v3"}]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockUpstream.Close()

	// Verify failure must return 502 and not create provider
	failRes := doJSON(t, app.Admin, "POST", "/admin/api/providers/setup", map[string]any{
		"id":             "bad-compat",
		"driver_id":      "openai_compat",
		"base_url":       mockUpstream.URL + "/v1",
		"account_config": map[string]any{"api_key": "bad-key"},
	}, cookies, "")
	if failRes.Code != 502 {
		t.Fatalf("expected 502 on failed verify, got %d: %s", failRes.Code, failRes.Body.String())
	}
	if listRes := doJSON(t, app.Admin, "GET", "/admin/api/providers", nil, cookies, ""); listRes.Code != 200 || len(listRes.Body.String()) == 0 {
		t.Fatalf("list providers failed: %d", listRes.Code)
	} else {
		var payload struct {
			Data []any `json:"data"`
		}
		_ = json.Unmarshal(listRes.Body.Bytes(), &payload)
		if len(payload.Data) != 0 {
			t.Fatalf("failed setup must not create orphan providers, got %d", len(payload.Data))
		}
	}

	// Verify dry-run probes /models without saving
	verifyRes := doJSON(t, app.Admin, "POST", "/admin/api/providers/verify", map[string]any{
		"driver_id":      "openai_compat",
		"base_url":       mockUpstream.URL + "/v1",
		"account_config": map[string]any{"api_key": "good-key"},
		"probe_models":   true,
	}, cookies, "")
	if verifyRes.Code != 200 {
		t.Fatalf("verify failed: %d %s", verifyRes.Code, verifyRes.Body.String())
	}
	var verifyOut struct {
		OK               bool `json:"ok"`
		Probed           bool `json:"probed"`
		DiscoveredModels []struct {
			ID                 string `json:"id"`
			SuggestedOperation string `json:"suggested_operation"`
		} `json:"discovered_models"`
	}
	if err := json.Unmarshal(verifyRes.Body.Bytes(), &verifyOut); err != nil {
		t.Fatal(err)
	}
	if !verifyOut.OK || !verifyOut.Probed || len(verifyOut.DiscoveredModels) != 2 {
		t.Fatalf("unexpected verify response: %+v", verifyOut)
	}

	// 2. Setup cloud provider (aliyun, skip_verify) -> does not auto-enable models by default
	setupRes := doJSON(t, app.Admin, "POST", "/admin/api/providers/setup", map[string]any{
		"id":             "aliyun",
		"driver_id":      "aliyun",
		"region":         "cn-beijing",
		"account_config": map[string]any{"api_key": "sk-aliyun-test"},
		"skip_verify":    true,
	}, cookies, "")
	if setupRes.Code != 201 {
		t.Fatalf("aliyun setup failed: %d %s", setupRes.Code, setupRes.Body.String())
	}
	var setupOut struct {
		EnabledModels []struct {
			ModelID      string `json:"model_id"`
			PublicID     string `json:"public_id"`
			Operation    string `json:"operation"`
			DefaultVoice string `json:"default_voice"`
		} `json:"enabled_models"`
	}
	if err := json.Unmarshal(setupRes.Body.Bytes(), &setupOut); err != nil {
		t.Fatal(err)
	}
	if len(setupOut.EnabledModels) != 0 {
		t.Fatalf("expected 0 auto-enabled models by default, got %d: %+v", len(setupOut.EnabledModels), setupOut.EnabledModels)
	}

	// Playground voices catalog stays empty until a TTS model is explicitly enabled
	catResEmpty := doJSON(t, app.Admin, "GET", "/admin/api/playground/voices/catalog", nil, cookies, "")
	if catResEmpty.Code != 200 {
		t.Fatalf("voices catalog failed: %d %s", catResEmpty.Code, catResEmpty.Body.String())
	}
	var catEmptyOut struct {
		Data []struct {
			ID    string `json:"id"`
			Model string `json:"model"`
		} `json:"data"`
	}
	if err := json.Unmarshal(catResEmpty.Body.Bytes(), &catEmptyOut); err != nil {
		t.Fatal(err)
	}
	if len(catEmptyOut.Data) != 0 {
		t.Fatalf("expected empty voices catalog before enabling models, got %d", len(catEmptyOut.Data))
	}

	// Voice capabilities also stay empty until a supporting model is explicitly enabled
	capResEmpty := doJSON(t, app.Admin, "GET", "/admin/api/playground/voice-capabilities", nil, cookies, "")
	if capResEmpty.Code != 200 {
		t.Fatalf("voice-capabilities (empty) failed: %d %s", capResEmpty.Code, capResEmpty.Body.String())
	}
	var capEmptyOut struct {
		Clone  []map[string]any `json:"clone"`
		Design []map[string]any `json:"design"`
	}
	if err := json.Unmarshal(capResEmpty.Body.Bytes(), &capEmptyOut); err != nil {
		t.Fatal(err)
	}
	if len(capEmptyOut.Clone) != 0 || len(capEmptyOut.Design) != 0 {
		t.Fatalf("expected empty voice capabilities before enabling models, got clone=%d design=%d", len(capEmptyOut.Clone), len(capEmptyOut.Design))
	}

	// 3. Explicitly enable a TTS model -> cross-provider playground voices catalog has aliyun voices
	enableRes := doJSON(t, app.Admin, "PUT", "/admin/api/providers/aliyun/models", map[string]any{
		"model_id":     "cosyvoice-v2",
		"operation":    "tts",
		"enabled":      true,
		"voice_policy": "all",
	}, cookies, "")
	if enableRes.Code != 200 {
		t.Fatalf("enable model failed: %d %s", enableRes.Code, enableRes.Body.String())
	}
	catRes := doJSON(t, app.Admin, "GET", "/admin/api/playground/voices/catalog", nil, cookies, "")
	if catRes.Code != 200 {
		t.Fatalf("voices catalog failed: %d %s", catRes.Code, catRes.Body.String())
	}
	var catOut struct {
		Total      int  `json:"total"`
		HasMore    bool `json:"has_more"`
		NextOffset int  `json:"next_offset"`
		Facets     struct {
			Providers []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"providers"`
			Models []struct {
				ID       string `json:"id"`
				Provider string `json:"provider"`
			} `json:"models"`
		} `json:"facets"`
		Data []struct {
			ID       string `json:"id"`
			Model    string `json:"model"`
			Provider string `json:"provider"`
		} `json:"data"`
	}
	if err := json.Unmarshal(catRes.Body.Bytes(), &catOut); err != nil {
		t.Fatal(err)
	}
	if len(catOut.Data) == 0 || catOut.Total != len(catOut.Data) || catOut.HasMore {
		t.Fatalf("expected full voices catalog after enabling TTS model, got len=%d total=%d has_more=%v", len(catOut.Data), catOut.Total, catOut.HasMore)
	}
	if len(catOut.Facets.Providers) == 0 || len(catOut.Facets.Models) == 0 {
		t.Fatalf("expected non-empty catalog facets, got %+v", catOut.Facets)
	}

	// Verify server-side incremental paging & filtering on voices catalog
	if catOut.Total > 2 {
		page1Res := doJSON(t, app.Admin, "GET", "/admin/api/playground/voices/catalog?provider=aliyun&offset=0&limit=2", nil, cookies, "")
		if page1Res.Code != 200 {
			t.Fatalf("paged catalog failed: %d %s", page1Res.Code, page1Res.Body.String())
		}
		var page1 struct {
			Total      int `json:"total"`
			HasMore    bool `json:"has_more"`
			NextOffset int `json:"next_offset"`
			Data       []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(page1Res.Body.Bytes(), &page1); err != nil {
			t.Fatal(err)
		}
		if len(page1.Data) != 2 || !page1.HasMore || page1.NextOffset != 2 || page1.Total != catOut.Total {
			t.Fatalf("unexpected page1 result: %+v", page1)
		}

		// Search query narrows results cleanly
		firstID := page1.Data[0].ID
		searchRes := doJSON(t, app.Admin, "GET", "/admin/api/playground/voices/catalog?q="+firstID, nil, cookies, "")
		var searchOut struct {
			Total int `json:"total"`
			Data  []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(searchRes.Body.Bytes(), &searchOut); err != nil {
			t.Fatal(err)
		}
		if searchOut.Total == 0 || searchOut.Data[0].ID != firstID {
			t.Fatalf("expected search for %q to match first voice, got %+v", firstID, searchOut)
		}
	}

	// 4. Voice capabilities lists ONLY enabled asset clone/design models
	capRes := doJSON(t, app.Admin, "GET", "/admin/api/playground/voice-capabilities", nil, cookies, "")
	if capRes.Code != 200 {
		t.Fatalf("voice-capabilities failed: %d %s", capRes.Code, capRes.Body.String())
	}
	var capOut struct {
		Clone  []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"clone"`
		Design []struct {
			ID      string `json:"id"`
			Enabled bool   `json:"enabled"`
		} `json:"design"`
	}
	if err := json.Unmarshal(capRes.Body.Bytes(), &capOut); err != nil {
		t.Fatal(err)
	}
	if len(capOut.Clone) != 1 || capOut.Clone[0].ID != "aliyun/cosyvoice-v2" || !capOut.Clone[0].Enabled {
		t.Fatalf("expected only enabled cosyvoice-v2 in clone targets, got %+v", capOut.Clone)
	}
	if len(capOut.Design) != 0 {
		t.Fatalf("expected no disabled design models to leak when only cosyvoice-v2 is enabled, got %+v", capOut.Design)
	}

	// 5. Account runtime cooldown exposure and reset on PATCH
	detailRes := doJSON(t, app.Admin, "GET", "/admin/api/providers/aliyun", nil, cookies, "")
	var detail struct {
		Accounts []struct {
			ID      string `json:"id"`
			Runtime struct {
				Cooling bool `json:"cooling"`
			} `json:"runtime"`
		} `json:"accounts"`
	}
	_ = json.Unmarshal(detailRes.Body.Bytes(), &detail)
	if len(detail.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(detail.Accounts))
	}
	acctID := detail.Accounts[0].ID
	app.Scheduler.MarkKeyCooldown(acctID, 30*time.Second)

	detailRes2 := doJSON(t, app.Admin, "GET", "/admin/api/providers/aliyun", nil, cookies, "")
	_ = json.Unmarshal(detailRes2.Body.Bytes(), &detail)
	if !detail.Accounts[0].Runtime.Cooling {
		t.Fatalf("expected account runtime.cooling = true after MarkKeyCooldown")
	}

	// Updating credentials clears cooldown
	patchRes := doJSON(t, app.Admin, "PATCH", "/admin/api/providers/aliyun/accounts/"+acctID, map[string]any{
		"name":   "主账号",
		"config": map[string]any{"api_key": "sk-aliyun-rotated"},
	}, cookies, "")
	if patchRes.Code != 200 {
		t.Fatalf("patch account failed: %d %s", patchRes.Code, patchRes.Body.String())
	}
	detailRes3 := doJSON(t, app.Admin, "GET", "/admin/api/providers/aliyun", nil, cookies, "")
	_ = json.Unmarshal(detailRes3.Body.Bytes(), &detail)
	if detail.Accounts[0].Runtime.Cooling {
		t.Fatalf("expected account cooldown cleared after PATCH")
	}
}
