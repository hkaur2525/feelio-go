package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func site() fstest.MapFS {
	return fstest.MapFS{
		"index.html":                     {Data: []byte("<h1>home</h1>")},
		"404.html":                       {Data: []byte("<h1>nope</h1>")},
		"signin/index.html":              {Data: []byte("<h1>signin</h1>")},
		"dashboard/family/index.html":    {Data: []byte("<h1>family</h1>")},
		"_next/static/chunks/app-abc.js": {Data: []byte("console.log(1)")},
		"favicon.ico":                    {Data: []byte("ico")},
	}
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestServesIndexAndDirectoryPages(t *testing.T) {
	h := Handler(site(), SecurityOptions{})
	for target, want := range map[string]string{
		"/":                  "home",
		"/signin/":           "signin",
		"/dashboard/family/": "family",
	} {
		rec := get(t, h, "GET", target)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: got %d %q", target, rec.Code, rec.Body.String())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: cache-control %q", target, cc)
		}
	}
}

func TestTrailingSlashRedirectPreservesQuery(t *testing.T) {
	rec := get(t, Handler(site(), SecurityOptions{}), "GET", "/dashboard/family?id=42")
	if rec.Code != http.StatusPermanentRedirect {
		t.Fatalf("expected 308, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/dashboard/family/?id=42" {
		t.Fatalf("location %q", loc)
	}
}

func TestStaticAssetsAreImmutable(t *testing.T) {
	rec := get(t, Handler(site(), SecurityOptions{}), "GET", "/_next/static/chunks/app-abc.js")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("got %d, cache %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if rec := get(t, Handler(site(), SecurityOptions{}), "GET", "/favicon.ico"); rec.Code != 200 {
		t.Fatalf("favicon: %d", rec.Code)
	}
}

func TestUnknownPathsReturn404Page(t *testing.T) {
	h := Handler(site(), SecurityOptions{})
	for _, target := range []string{"/nope/", "/dashboard/missing/", "/a/b/c"} {
		rec := get(t, h, "GET", target)
		if rec.Code != 404 || !strings.Contains(rec.Body.String(), "nope") {
			t.Errorf("%s: got %d %q", target, rec.Code, rec.Body.String())
		}
	}
	if rec := get(t, h, "HEAD", "/nope/"); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Errorf("HEAD 404: %d len=%d", rec.Code, rec.Body.Len())
	}
}

func TestPathTraversalAndMethods(t *testing.T) {
	h := Handler(site(), SecurityOptions{})
	if rec := get(t, h, "GET", "/../../etc/passwd"); rec.Code != 404 {
		t.Fatalf("traversal: %d", rec.Code)
	}
	if rec := get(t, h, "POST", "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
}

func TestExplicitIndexHTMLRequest(t *testing.T) {
	// ServeFileFS redirects /index.html to ./; make sure we don't loop.
	rec := get(t, Handler(site(), SecurityOptions{}), "GET", "/signin/index.html")
	if rec.Code != 200 && rec.Code != http.StatusMovedPermanently {
		t.Fatalf("unexpected status %d", rec.Code)
	}
}
