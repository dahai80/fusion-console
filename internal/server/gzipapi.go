// gzipapi compresses JSON API responses (business reads reach ~150KB;
// gzip cuts them to ~20KB, which matters on Tailscale links). SSE streams
// and responses that already carry their own Content-Encoding pass through
// untouched; decisions happen at first write, after the handler has set its
// Content-Type.
package server

import (
	"compress/gzip"
	"net/http"
	"strings"
)

const gzipMinSize = 512

func gzipAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer func() {
			if gw.gz != nil {
				_ = gw.gz.Close()
			}
		}()
		next.ServeHTTP(gw, r)
	})
}

type gzipResponseWriter struct {
	http.ResponseWriter
	gz     *gzip.Writer
	mode   int // 0 undecided, 1 gzip, 2 plain passthrough
	decide bool
}

// stage locks in the encoding once the handler has declared its content
// type (every Write/WriteHeader path funnels through here first).
func (g *gzipResponseWriter) stage() int {
	if g.mode == 0 {
		ct := g.Header().Get("Content-Type")
		encoding := g.Header().Get("Content-Encoding")
		if encoding != "" || strings.HasPrefix(ct, "text/event-stream") || strings.HasPrefix(ct, "multipart/") {
			g.mode = 2
		} else {
			g.Header().Set("Content-Encoding", "gzip")
			g.Header().Add("Vary", "Accept-Encoding")
			g.gz = gzip.NewWriter(g.ResponseWriter)
			g.mode = 1
		}
	}
	return g.mode
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decide {
		return
	}
	g.decide = true
	g.stage()
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	if !g.decide {
		g.decide = true
		g.stage()
	}
	if g.mode == 1 && len(b) >= gzipMinSize {
		return g.gz.Write(b)
	}
	if g.mode == 1 {
		// Small body: compression overhead is not worth it, but the header
		// already claims gzip — compress anyway for wire correctness.
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) Flush() {
	if g.mode == 1 && g.gz != nil {
		_ = g.gz.Flush()
	}
	if flusher, ok := g.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter { return g.ResponseWriter }
