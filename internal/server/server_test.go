package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hkaur2525/feelio/internal/api"
	"github.com/hkaur2525/feelio/internal/auth"
	"github.com/hkaur2525/feelio/internal/store"
	"github.com/hkaur2525/feelio/internal/testdb"
)

// Full router: static site + API + health, backed by real PostgreSQL.
func TestRouterServesSiteAndAPI(t *testing.T) {
	pool := testdb.New(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	a := api.New(store.New(pool), auth.NewTokens("0123456789abcdef0123456789abcdef"), log, false)
	h := New(Deps{
		Log:   log,
		API:   a.Routes(nil),
		Ready: func() error { return pool.Ping(t.Context()) },
		Site: fstest.MapFS{
			"index.html":        {Data: []byte("<h1>feelio home</h1>")},
			"signup/index.html": {Data: []byte("<h1>signup page</h1>")},
			"404.html":          {Data: []byte("<h1>not found page</h1>")},
		},
	})

	do := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("GET", "/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "feelio home") {
		t.Fatalf("home: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/signup/", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "signup page") {
		t.Fatalf("signup page: %d", rec.Code)
	}
	if rec := do("GET", "/nope/", ""); rec.Code != 404 || !strings.Contains(rec.Body.String(), "not found page") {
		t.Fatalf("404 page: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("GET", "/healthz", ""); rec.Code != 200 {
		t.Fatalf("healthz: %d", rec.Code)
	}
	if rec := do("GET", "/readyz", ""); rec.Code != 200 {
		t.Fatalf("readyz: %d", rec.Code)
	}

	// Unknown API routes must be JSON, never the SPA's HTML.
	rec := do("GET", "/api/v2/anything", "")
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("api 404: %d %s %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}

	rec = do("POST", "/api/v1/auth/signup", `{"name":"Pat","email":"pat@example.com","password":"password123"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("signup via router: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID")
	}
}
