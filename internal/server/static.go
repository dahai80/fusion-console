package server

import (
	"embed"
	"io/fs"
	"log"
	"net/http"
	"strings"
)

//go:embed all:webdist
var webFS embed.FS

// serveStatic serves files from the embedded SPA build output.
func serveStatic(w http.ResponseWriter, r *http.Request) {
	sub, err := fs.Sub(webFS, "webdist")
	if err != nil {
		http.Error(w, "web assets missing", http.StatusInternalServerError)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		serveIndex(w)
		return
	}
	if _, err := fs.Stat(sub, name); err != nil {
		serveIndex(w)
		return
	}
	http.FileServerFS(sub).ServeHTTP(w, r)
}

// serveIndex returns the SPA entry point for client-side routes. index.html
// is the only cache-sensitive artifact (it references hashed asset names), so
// it must never be cached: a cached index keeps loading the previous
// deploy's bundle and new features appear to silently not exist.
func serveIndex(w http.ResponseWriter) {
	data, err := webFS.ReadFile("webdist/index.html")
	if err != nil {
		log.Printf("server: embedded webdist/index.html missing: %v", err)
		http.Error(w, "web UI not built; run scripts/build-web.sh", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(data)
}
