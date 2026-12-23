// Package web serves the built management console on the control listener.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed dist
var assets embed.FS

func Console() http.Handler {
	root, err := fs.Sub(assets, "dist")
	if err != nil {
		panic(err)
	}
	static := http.StripPrefix("/admin/", http.FileServerFS(root))
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/admin/")
		if name == "v1" || strings.HasPrefix(name, "v1/") || name == "api" || strings.HasPrefix(name, "api/") || name == "assets" {
			http.NotFound(w, r)
			return
		}
		trimmed := strings.TrimSuffix(name, "/")
		if name == "" || name == "index.html" || (!strings.HasPrefix(name, "assets/") && fs.ValidPath(trimmed) && path.Ext(trimmed) == "") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
			return
		}
		if !fs.ValidPath(name) {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(name, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		static.ServeHTTP(w, r)
	})
}
