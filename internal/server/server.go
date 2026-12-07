package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"voice-gateway/internal/config"
	"voice-gateway/internal/driver"
	"voice-gateway/internal/driver/builtin"
	"voice-gateway/internal/httpx"
	"voice-gateway/internal/media"
	"voice-gateway/internal/runtime"
	"voice-gateway/internal/secure"
	"voice-gateway/internal/store"
	"voice-gateway/internal/telemetry"
	"voice-gateway/internal/upstream"
	"voice-gateway/internal/usage"
	"voice-gateway/web"
)

type PluginInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"` // process | remote
	Status   string `json:"status"`
	Endpoint string `json:"endpoint,omitempty"`
	Error    string `json:"error,omitempty"`
}

type PluginController interface {
	List() []PluginInfo
	Reload(ctx context.Context) error
	AddRemote(ctx context.Context, cfg config.RemotePluginConfig) error
	RemoveRemote(ctx context.Context, id string) error
	Close()
}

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
	Plugins    PluginController

	Business http.Handler
	Admin    http.Handler
}

func Open(ctx context.Context, cfg config.Config, plugins PluginController) (*App, error) {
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
	tr, err := upstream.NewTransport(cfg.Server.Env, "production", "")
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	traces, err := telemetry.New(ctx)
	if err != nil {
		_ = db.Close()
		return nil, err
	}

	tokens := upstream.NewTokenManager()
	reg := driver.NewRegistry()
	builtin.RegisterAll(reg, tr, tokens, cat)

	transcoder := media.NewTranscoder(4)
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
		Inspector:  media.NewInspector(4),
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

func (a *App) SetPlugins(ctx context.Context, plugins PluginController) error {
	a.Plugins = plugins
	return a.Runtime.Rebuild(ctx)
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
	if a.Store != nil {
		_ = a.Store.Close()
	}
}

func (a *App) buildBusinessRouter() http.Handler {
	r := chi.NewRouter()
	r.Use(a.commonHeaders("business"))
	r.Use(a.corsMiddleware())

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	r.Method("GET", "/v1/models", httpx.Handler(a.handleOpenAIModels))
	r.Method("GET", "/v1/audio/models", httpx.Handler(a.handleAudioModels))
	r.Method("GET", "/v1/audio/voices", httpx.Handler(a.handleAudioVoices))
	r.Method("POST", "/v1/audio/speech", httpx.Handler(a.handleSpeech))
	r.Method("POST", "/v1/audio/transcriptions", httpx.Handler(a.handleTranscriptions))
	r.Method("GET", "/v1/audio/speech/stream", httpx.Handler(a.handleSpeechStream))
	r.Method("GET", "/v1/audio/transcriptions/stream", httpx.Handler(a.handleASRStream))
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
			authed.Method("GET", "/providers/{id}", httpx.Handler(a.handleGetProvider))
			authed.Method("PUT", "/providers/{id}", httpx.Handler(a.handleUpsertProvider))
			authed.Method("DELETE", "/providers/{id}", httpx.Handler(a.handleDeleteProvider))
			authed.Method("POST", "/providers/{id}/test", httpx.Handler(a.handleTestProvider))

			authed.Method("POST", "/providers/{id}/keys", httpx.Handler(a.handleAddProviderKey))
			authed.Method("PATCH", "/providers/{id}/keys/{key_id}", httpx.Handler(a.handleUpdateProviderKey))
			authed.Method("DELETE", "/providers/{id}/keys/{key_id}", httpx.Handler(a.handleDeleteProviderKey))

			authed.Method("PUT", "/providers/{id}/models", httpx.Handler(a.handleUpsertModelConfig))
			authed.Method("DELETE", "/providers/{id}/models", httpx.Handler(a.handleDeleteModelConfig))
			authed.Method("POST", "/providers/{id}/models/sync", httpx.Handler(a.handleSyncModels))
			authed.Method("POST", "/providers/{id}/voices/sync", httpx.Handler(a.handleSyncVoices))
			authed.Method("POST", "/providers/{id}/voices/preview", httpx.Handler(a.handlePreviewVoice))

			// Zero-prerequisite Admin Playground endpoints (reuse business handlers directly)
			authed.Method("GET", "/playground/models", httpx.Handler(a.handleAdminPlaygroundModels))
			authed.Method("GET", "/playground/voices", httpx.Handler(a.handleAdminPlaygroundVoices))
			authed.Method("POST", "/playground/speech", httpx.Handler(a.handleAdminPlaygroundSpeech))
			authed.Method("POST", "/playground/transcriptions", httpx.Handler(a.handleAdminPlaygroundTranscribe))
			authed.Method("GET", "/playground/speech/stream", httpx.Handler(a.handleAdminSpeechStream))
			authed.Method("GET", "/playground/transcriptions/stream", httpx.Handler(a.handleAdminASRStream))

			authed.Method("GET", "/api-keys", httpx.Handler(a.handleListAPIKeys))
			authed.Method("POST", "/api-keys", httpx.Handler(a.handleCreateAPIKey))
			authed.Method("PATCH", "/api-keys/{id}", httpx.Handler(a.handleUpdateAPIKey))
			authed.Method("DELETE", "/api-keys/{id}", httpx.Handler(a.handleDeleteAPIKey))

			authed.Method("GET", "/aliases", httpx.Handler(a.handleListAliases))
			authed.Method("PUT", "/aliases", httpx.Handler(a.handleUpsertAlias))
			authed.Method("DELETE", "/aliases/*", httpx.Handler(a.handleDeleteAlias))

			authed.Method("GET", "/usage", httpx.Handler(a.handleUsageOverview))
			authed.Method("GET", "/audit", httpx.Handler(a.handleAuditLogs))
			authed.Method("POST", "/catalog/reload", httpx.Handler(a.handleReloadCatalog))

			authed.Method("GET", "/plugins", httpx.Handler(a.handleListPlugins))
			authed.Method("POST", "/plugins/reload", httpx.Handler(a.handleReloadPlugins))
			authed.Method("POST", "/plugins/remote", httpx.Handler(a.handleAddRemotePlugin))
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
				w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id, X-Voice-Model, X-Voice-Provider, X-Voice-TTFA-MS, X-Voice-Ignored-Params")
				if r.Method == http.MethodOptions {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func (a *App) authenticateBusiness(r *http.Request) (*runtime.AuthKey, error) {
	token := bearerToken(r)
	if token == "" {
		return nil, httpx.Unauthorized()
	}
	snap := a.Runtime.Current()
	k, ok := snap.APIKeys[a.Keys.Hash(token)]
	if !ok {
		return nil, httpx.Unauthorized()
	}
	if k.ExpiresAt != nil && time.Now().UTC().After(*k.ExpiresAt) {
		return nil, httpx.Unauthorized()
	}
	return k, nil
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

func decodeLooseJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20))
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			return httpx.Fail(413, "PAYLOAD_TOO_LARGE", "请求体超出大小限制")
		}
		return httpx.Fail(400, "INVALID_JSON", err.Error())
	}
	return nil
}
