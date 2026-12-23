package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"dolphin/internal/config"
	"dolphin/internal/driver"
	"dolphin/internal/driver/builtin"
	"dolphin/internal/httpx"
	"dolphin/internal/media"
	"dolphin/internal/plugin"
	"dolphin/internal/runtime"
	"dolphin/internal/secure"
	"dolphin/internal/store"
	"dolphin/internal/telemetry"
	"dolphin/internal/upstream"
	"dolphin/internal/usage"
	"dolphin/web"
)

type App struct {
	Config     config.Config
	Store      *store.Store
	Keys       *secure.Keys
	Catalog    *driver.CatalogStore
	Registry   *driver.Registry
	Transport  *upstream.Transport
	Tokens     *upstream.TokenManager
	Runtime    *runtime.Manager
	Scheduler  *runtime.Scheduler
	Usage      *usage.Recorder
	Inspector  *media.Inspector
	Transcoder *media.Transcoder
	Traces     *telemetry.Traces
	Plugins    plugin.Controller

	Business http.Handler
	Admin    http.Handler
}

func Open(ctx context.Context, cfg config.Config, plugins plugin.Controller) (*App, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	masterKey, err := secure.MasterKey(cfg.Secret.MasterKeyEnv, cfg.Secret.KeyFile, cfg.Server.Env == "production")
	if err != nil {
		return nil, err
	}
	keys, err := secure.New(masterKey)
	if err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, cfg.Storage.DSN)
	if err != nil {
		return nil, err
	}
	cat, err := driver.NewCatalogStore(cfg.Catalog.Dir)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	tr := upstream.NewTransport()
	traces, err := telemetry.New(ctx)
	if err != nil {
		tr.Close()
		_ = db.Close()
		return nil, err
	}

	tokens := upstream.NewTokenManager()
	reg := driver.NewRegistry()
	builtin.RegisterAll(reg, tr, tokens, cat)

	maxFileBytes := cfg.Limits.MaxFileMiB << 20
	maxAudioDur := time.Duration(cfg.Limits.MaxAudioSec) * time.Second
	transcoder := media.NewTranscoderWithLimits(4, maxAudioDur)
	mgr := runtime.NewManager(db, keys, reg, cat)
	sched := runtime.NewScheduler(mgr)
	sched.Transcoder = transcoder
	rec := usage.NewRecorder(db)

	app := &App{
		Config:     cfg,
		Store:      db,
		Keys:       keys,
		Catalog:    cat,
		Registry:   reg,
		Transport:  tr,
		Tokens:     tokens,
		Runtime:    mgr,
		Scheduler:  sched,
		Usage:      rec,
		Inspector:  media.NewInspectorWithLimits(4, maxFileBytes, maxAudioDur),
		Transcoder: transcoder,
		Traces:     traces,
		Plugins:    plugins,
	}

	if err := app.Runtime.Rebuild(ctx); err != nil {
		app.Close()
		return nil, err
	}

	app.Business = app.buildBusinessRouter()
	app.Admin = app.buildAdminRouter()
	return app, nil
}

func (a *App) SetPlugins(ctx context.Context, plugins plugin.Controller) error {
	a.Plugins = plugins
	if plugins != nil {
		if saved, err := a.Store.ListPlugins(ctx); err == nil && len(saved) > 0 {
			states := make([]plugin.SavedState, 0, len(saved))
			for _, rec := range saved {
				var token string
				if rec.TokenCiphertext != "" {
					if plain, oerr := a.Keys.Open("plugin:"+rec.ID, rec.TokenCiphertext); oerr == nil {
						token = plain
					}
				}
				states = append(states, plugin.SavedState{
					ID:         rec.ID,
					Source:     rec.Source,
					Transport:  rec.Transport,
					Enabled:    rec.Enabled,
					Priority:   rec.Priority,
					Endpoint:   rec.Endpoint,
					Token:      token,
					TimeoutMS:  rec.TimeoutMS,
					FailPolicy: rec.FailPolicy,
					Options:    rec.Options,
				})
			}
			_ = plugins.ApplySavedStates(ctx, states)
		}
		_ = plugins.LoadAll(ctx)
	}
	return a.Runtime.Rebuild(ctx)
}

func (a *App) runBeforeRoute(ctx context.Context, in plugin.BeforeRouteInput) (plugin.BeforeRouteInput, error) {
	if a.Plugins == nil {
		return in, nil
	}
	return a.Plugins.RunBeforeRoute(ctx, in)
}

func (a *App) runAfterASR(ctx context.Context, in plugin.AfterASRInput) (plugin.AfterASRInput, error) {
	if a.Plugins == nil {
		return in, nil
	}
	return a.Plugins.RunAfterASR(ctx, in)
}

func (a *App) emitHookEvent(event string, data any) {
	if a.Plugins == nil {
		return
	}
	a.Plugins.EmitHookEvent(event, data)
}

func (a *App) Close() {
	if a.Plugins != nil {
		a.Plugins.Close()
	}
	if a.Usage != nil {
		a.Usage.Close()
	}
	if a.Traces != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = a.Traces.Close(ctx)
		cancel()
	}
	if a.Transport != nil {
		a.Transport.Close()
	}
	if a.Store != nil {
		_ = a.Store.Close()
	}
}

func (a *App) buildBusinessRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(a.commonHeaders("business"))
	r.Use(a.corsMiddleware())

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r.Group(func(authed chi.Router) {
		authed.Use(a.requireBusinessKey)
		authed.Method("GET", "/v1/models", httpx.Handler(a.handleOpenAIModels))
		authed.Method("GET", "/v1/audio/models", httpx.Handler(a.handleAudioModels))
		authed.Method("GET", "/v1/audio/voices", httpx.Handler(a.handleAudioVoices))
		authed.Method("POST", "/v1/audio/voices/clone", httpx.Handler(a.handleVoiceClone))
		authed.Method("POST", "/v1/audio/voices/design", httpx.Handler(a.handleVoiceDesign))
		authed.Method("GET", "/v1/audio/voices/{voice_id}", httpx.Handler(a.handleVoiceStatus))
		authed.Method("DELETE", "/v1/audio/voices/{voice_id}", httpx.Handler(a.handleVoiceDelete))
		authed.Method("POST", "/v1/audio/speech", httpx.Handler(a.handleSpeech))
		authed.Method("POST", "/v1/audio/transcriptions", httpx.Handler(a.handleTranscriptions))
		authed.Method("GET", "/v1/audio/speech/stream", httpx.Handler(a.handleSpeechStream))
		authed.Method("GET", "/v1/audio/transcriptions/stream", httpx.Handler(a.handleASRStream))
	})
	return r
}

func (a *App) buildAdminRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(a.commonHeaders("admin"))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r.Method("GET", "/readyz", httpx.Handler(func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := a.Store.Ping(ctx); err != nil {
			return httpx.Fail(503, "NOT_READY", "storage unavailable")
		}
		snap := a.Runtime.Current()
		return httpx.JSON(w, 200, map[string]any{
			"status":           "ready",
			"snapshot_version": snap.Version,
			"models":           len(snap.Models),
		})
	}))

	r.Route("/admin/api", func(api chi.Router) {
		api.Method("GET", "/auth/me", httpx.Handler(a.handleAdminMe))
		api.Method("POST", "/auth/setup", httpx.Handler(a.handleAdminSetup))
		api.Method("POST", "/auth/login", httpx.Handler(a.handleAdminLogin))
		api.Method("POST", "/auth/logout", httpx.Handler(a.handleAdminLogout))

		api.Group(func(authed chi.Router) {
			authed.Use(a.requireAdmin)

			authed.Method("GET", "/drivers", httpx.Handler(a.handleListDrivers))
			authed.Method("GET", "/providers", httpx.Handler(a.handleListProviders))
			authed.Method("POST", "/providers/verify", httpx.Handler(a.handleVerifyProvider))
			authed.Method("POST", "/providers/setup", httpx.Handler(a.handleSetupProvider))
			authed.Method("GET", "/providers/{id}", httpx.Handler(a.handleGetProvider))
			authed.Method("PUT", "/providers/{id}", httpx.Handler(a.handleUpsertProvider))
			authed.Method("DELETE", "/providers/{id}", httpx.Handler(a.handleDeleteProvider))
			authed.Method("POST", "/providers/{id}/accounts", httpx.Handler(a.handleSaveAccount))
			authed.Method("PATCH", "/providers/{id}/accounts/{account_id}", httpx.Handler(a.handleSaveAccount))
			authed.Method("DELETE", "/providers/{id}/accounts/{account_id}", httpx.Handler(a.handleDeleteAccount))
			authed.Method("POST", "/providers/{id}/accounts/{account_id}/test", httpx.Handler(a.handleTestAccount))

			authed.Method("PUT", "/providers/{id}/models", httpx.Handler(a.handleUpsertModelConfig))
			authed.Method("DELETE", "/providers/{id}/models", httpx.Handler(a.handleDeleteModelConfig))
			authed.Method("POST", "/providers/{id}/models/sync", httpx.Handler(a.handleSyncModels))
			authed.Method("POST", "/providers/{id}/models/probe", httpx.Handler(a.handleProbeModels))
			authed.Method("POST", "/providers/{id}/voices/sync", httpx.Handler(a.handleSyncVoices))

			// Zero-prerequisite Admin Playground endpoints (mount business handlers directly; nil businessKey = admin playground mode)
			authed.Method("GET", "/playground/models", httpx.Handler(a.handleAudioModels))
			authed.Method("GET", "/playground/voices", httpx.Handler(a.handleAudioVoices))
			authed.Method("GET", "/playground/voices/catalog", httpx.Handler(a.handlePlaygroundVoicesCatalog))
			authed.Method("GET", "/playground/voice-capabilities", httpx.Handler(a.handlePlaygroundVoiceCapabilities))
			authed.Method("POST", "/playground/voices/clone", httpx.Handler(a.handleVoiceClone))
			authed.Method("POST", "/playground/voices/design", httpx.Handler(a.handleVoiceDesign))
			authed.Method("GET", "/playground/voices/{voice_id}", httpx.Handler(a.handleVoiceStatus))
			authed.Method("DELETE", "/playground/voices/{voice_id}", httpx.Handler(a.handleVoiceDelete))
			authed.Method("POST", "/playground/speech", httpx.Handler(a.handleSpeech))
			authed.Method("POST", "/playground/transcriptions", httpx.Handler(a.handleTranscriptions))
			authed.Method("GET", "/playground/speech/stream", httpx.Handler(a.handleSpeechStream))
			authed.Method("GET", "/playground/transcriptions/stream", httpx.Handler(a.handleASRStream))

			authed.Method("GET", "/api-keys", httpx.Handler(a.handleListAPIKeys))
			authed.Method("POST", "/api-keys", httpx.Handler(a.handleCreateAPIKey))
			authed.Method("GET", "/api-keys/{id}/secret", httpx.Handler(a.handleRevealAPIKey))
			authed.Method("PATCH", "/api-keys/{id}", httpx.Handler(a.handleUpdateAPIKey))
			authed.Method("DELETE", "/api-keys/{id}", httpx.Handler(a.handleDeleteAPIKey))

			authed.Method("GET", "/routes", httpx.Handler(a.handleListRoutes))
			authed.Method("PUT", "/routes", httpx.Handler(a.handleUpsertRoute))
			authed.Method("POST", "/routes/simulate", httpx.Handler(a.handleSimulateRoute))
			authed.Method("PATCH", "/routes/pin", httpx.Handler(a.handlePinRoute))
			authed.Method("DELETE", "/routes/*", httpx.Handler(a.handleDeleteRoute))

			authed.Method("GET", "/concurrency", httpx.Handler(a.handleConcurrency))
			authed.Method("GET", "/usage", httpx.Handler(a.handleUsageOverview))
			authed.Method("GET", "/audit", httpx.Handler(a.handleAuditLogs))
			authed.Method("POST", "/catalog/reload", httpx.Handler(a.handleReloadCatalog))

			authed.Method("GET", "/plugins", httpx.Handler(a.handleListPlugins))
			authed.Method("POST", "/plugins/reload", httpx.Handler(a.handleReloadPlugins))
			authed.Method("POST", "/plugins/remote", httpx.Handler(a.handleAddRemotePlugin))
			authed.Method("PATCH", "/plugins/{id}", httpx.Handler(a.handleUpdatePlugin))
			authed.Method("DELETE", "/plugins/remote/{id}", httpx.Handler(a.handleRemoveRemotePlugin))
		})
	})

	if a.Config.Server.AdminUI {
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin/", http.StatusTemporaryRedirect)
		})
		r.Get("/admin", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/admin/", http.StatusTemporaryRedirect)
		})
		r.Get("/admin/*", web.Console().ServeHTTP)
	}

	return r
}

type reqIDKey struct{}

func requestID(ctx context.Context) string {
	if s, ok := ctx.Value(reqIDKey{}).(string); ok {
		return s
	}
	return ""
}

func (a *App) commonHeaders(plane string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return a.Traces.Handler(plane, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := secure.Random("req_")
			w.Header().Set("X-Request-Id", id)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reqIDKey{}, id)))
		}))
	}
}

func (a *App) corsMiddleware() func(http.Handler) http.Handler {
	origins := a.Config.BrowserOrigins()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && (a.Config.Server.Env != "production" || slices.Contains(origins, origin)) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id, X-Voice-Model, X-Voice-Provider, X-Voice-Mode, X-Voice-TTFA-MS, X-Voice-Ignored-Params, X-Voice-Route, X-Voice-Route-Rule, X-Voice-Route-Attempts")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

type businessKeyCtxKey struct{}

func businessKey(ctx context.Context) *runtime.AuthKey {
	if k, ok := ctx.Value(businessKeyCtxKey{}).(*runtime.AuthKey); ok {
		return k
	}
	return nil
}

func (a *App) requireBusinessKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			httpx.RespondError(w, httpx.Unauthorized())
			return
		}
		snap := a.Runtime.Current()
		k, ok := snap.APIKeys[a.Keys.Hash(token)]
		if !ok || (k.ExpiresAt != nil && time.Now().UTC().After(*k.ExpiresAt)) {
			httpx.RespondError(w, httpx.Unauthorized())
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), businessKeyCtxKey{}, k)))
	})
}

func (a *App) rebuildRuntime(ctx context.Context) {
	if err := a.Runtime.Rebuild(ctx); err != nil {
		slog.Warn("runtime snapshot rebuild failed", "error", err)
	}
}

func (a *App) audit(ctx context.Context, actor, action, resource, targetID string, details map[string]any) {
	if err := a.Store.RecordAudit(ctx, actor, action, resource, targetID, details); err != nil {
		slog.Warn("record audit log failed", "action", action, "resource", resource, "target_id", targetID, "error", err)
	}
}

func bearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if tok, ok := strings.CutPrefix(auth, "Bearer "); ok {
		return strings.TrimSpace(tok)
	}
	if tok, ok := strings.CutPrefix(auth, "bearer "); ok {
		return strings.TrimSpace(tok)
	}
	// Browser WebSocket fallback subprotocol: bearer.<key>
	for _, proto := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
		proto = strings.TrimSpace(proto)
		if tok, ok := strings.CutPrefix(proto, "bearer."); ok && tok != "" {
			return tok
		}
	}
	return ""
}

func secretFingerprint(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:6])
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, limit int64, strict bool) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.UseNumber()
	if strict {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(dst); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "请求体超出大小限制")
		}
		return httpx.Fail(400, "INVALID_JSON", err.Error())
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return httpx.Fail(400, "INVALID_JSON", "请求体包含多余的 JSON 数据")
	}
	return nil
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSON(w, r, dst, 4<<20, true)
}

func decodeStrictJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	return decodeJSON(w, r, dst, limit, true)
}

func decodeLooseJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeJSON(w, r, dst, 4<<20, false)
}
