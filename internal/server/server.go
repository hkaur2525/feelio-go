// Package server wires Feelio's HTTP routes and middleware.
package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/hkaur2525/feelio/internal/config"
	"github.com/hkaur2525/feelio/internal/httpx"
	"github.com/hkaur2525/feelio/internal/web"
)

// Deps are the collaborators the router needs. Fields are added as features land.
type Deps struct {
	Config *config.Config
	Log    *slog.Logger
	// Ready reports whether dependencies (e.g. the database) are reachable.
	// nil means always ready.
	Ready func() error
	// API is mounted at /api/v1 when non-nil.
	API http.Handler
	// WS is mounted at /ws/call when non-nil (live voice calls).
	WS http.Handler
	// Security configures response headers and the page Content-Security-Policy.
	Security web.SecurityOptions
	// Site is the exported frontend served for every other path (nil in API-only tests).
	Site fs.FS
}

// New builds the root handler.
func New(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.RequestIDMiddleware)
	r.Use(httpx.Recoverer(d.Log))
	r.Use(httpx.AccessLog(d.Log))
	r.Use(web.SecurityHeaders(d.Security))
	r.Use(skipWebSocket(middleware.Compress(5, "text/html", "text/css", "application/javascript", "application/json", "image/svg+xml")))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if d.Ready != nil {
			if err := d.Ready(); err != nil {
				httpx.Error(w, http.StatusServiceUnavailable, "not_ready", "Dependencies are not ready.")
				return
			}
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})
	if d.API != nil {
		r.Mount("/api/v1", d.API)
	}
	if d.WS != nil {
		r.Handle("/ws/call", d.WS)
	}
	// Unknown API paths get a JSON 404, never the SPA's HTML.
	r.HandleFunc("/api/*", func(w http.ResponseWriter, _ *http.Request) {
		httpx.Error(w, http.StatusNotFound, "not_found", "No such API route.")
	})
	if d.Site != nil {
		spa := web.Handler(d.Site, d.Security)
		r.NotFound(spa.ServeHTTP)
		r.MethodNotAllowed(spa.ServeHTTP)
	}
	return r
}

// skipWebSocket bypasses mw for WebSocket upgrade requests. chi's compressor wraps
// the ResponseWriter without http.Hijacker support, which would make every upgrade fail.
func skipWebSocket(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		wrapped := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
				next.ServeHTTP(w, r)
				return
			}
			wrapped.ServeHTTP(w, r)
		})
	}
}
