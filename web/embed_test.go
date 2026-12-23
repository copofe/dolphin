package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleSPAFallback(t *testing.T) {
	handler := Console()

	jsAssets, err := fs.Glob(assets, "dist/assets/*.js")
	if err != nil || len(jsAssets) == 0 {
		t.Fatalf("expected built js assets in web/dist/assets, err=%v", err)
	}
	assetPath := "/admin/" + strings.TrimPrefix(jsAssets[0], "dist/")

	spaRoutes := []string{
		"/admin/",
		"/admin/index.html",
		"/admin/providers",
		"/admin/voices",
		"/admin/voices/new",
		"/admin/voices/new/",
	}
	for _, p := range spaRoutes {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want 200", p, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s: Content-Type = %q, want text/html", p, ct)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("GET %s: Cache-Control = %q, want no-cache", p, cc)
		}
	}

	// Static files still served directly with expected caching.
	for _, tc := range []struct {
		path      string
		immutable bool
	}{
		{"/admin/favicon.svg", false},
		{assetPath, true},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: status = %d, want 200", tc.path, rec.Code)
		}
		if tc.immutable && !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Errorf("GET %s: Cache-Control = %q, want immutable", tc.path, rec.Header().Get("Cache-Control"))
		}
	}

	// API/v1 prefixes, missing static files, assets dir, and invalid paths stay 404.
	notFoundPaths := []string{
		"/admin/api",
		"/admin/api/unknown",
		"/admin/v1",
		"/admin/v1/models",
		"/admin/assets",
		"/admin/assets/",
		"/admin/assets/missing",
		"/admin/assets/missing.js",
		"/admin/missing.js",
		"/admin/voices/missing.png",
		"/admin//",
		"/admin/voices//new",
		"/admin/../etc/passwd",
	}
	for _, p := range notFoundPaths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status = %d, want 404", p, rec.Code)
		}
	}
}
