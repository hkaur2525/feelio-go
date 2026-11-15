package web

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/hkaur2525/feelio/frontend"
)

const page = `<html><head>
<script src="/_next/static/a.js" async></script>
<script>self.__next_f=[]</script>
<script id="x">window.a=1</script>
<script>self.__next_f=[]</script>
<script type="application/json">{"a":1}</script>
</head><body></body></html>`

func TestInlineScriptHashesCoverEveryInlineScriptOnce(t *testing.T) {
	h := inlineScriptHashes([]byte(page))
	if len(h) != 3 { // duplicates collapse; external script skipped
		t.Fatalf("hashes = %v", h)
	}
	for _, x := range h {
		if !strings.HasPrefix(x, "'sha256-") || !strings.HasSuffix(x, "'") {
			t.Fatalf("bad source expression %q", x)
		}
	}
	if len(inlineScriptHashes([]byte("<p>no scripts</p>"))) != 0 {
		t.Fatal("expected no hashes")
	}
}

func TestCSPContents(t *testing.T) {
	csp := buildCSP([]string{"'sha256-abc='"}, "app.example.com", true)
	for _, want := range []string{
		"default-src 'self'", "script-src 'self' 'wasm-unsafe-eval' 'sha256-abc='",
		"connect-src 'self' blob: data: wss://app.example.com ws://app.example.com",
		"img-src 'self' data: blob:", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'self'", "upgrade-insecure-requests",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("CSP missing %q:\n%s", want, csp)
		}
	}
	if strings.Contains(csp, "script-src 'self' 'unsafe-inline'") || strings.Contains(csp, "'unsafe-eval'") {
		t.Errorf("scripts must not allow unsafe-inline/unsafe-eval:\n%s", csp)
	}
	// A hostile Host header must not be able to inject policy text.
	if bad := buildCSP(nil, "evil.com; script-src *", false); strings.Contains(bad, "evil.com") {
		t.Errorf("unsafe host leaked into CSP: %s", bad)
	}
	if strings.Contains(buildCSP(nil, "localhost:8080", false), "upgrade-insecure-requests") {
		t.Error("upgrade-insecure-requests only belongs on HTTPS deployments")
	}
}

func TestHandlerSetsCSPPerMode(t *testing.T) {
	site := fstest.MapFS{"index.html": {Data: []byte(page)}, "404.html": {Data: []byte("<p>404</p>")}, "app.js": {Data: []byte("1")}}
	get := func(mode CSPMode, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		Handler(site, SecurityOptions{CSP: mode}).ServeHTTP(rec, httptest.NewRequest("GET", target, nil))
		return rec
	}

	rec := get(CSPEnforce, "/")
	if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Fatalf("enforce: %v", rec.Header())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("content-type %q", ct)
	}
	if !strings.Contains(rec.Body.String(), "self.__next_f") {
		t.Fatal("page body missing")
	}
	rec = get(CSPReportOnly, "/")
	if rec.Header().Get("Content-Security-Policy-Report-Only") == "" || rec.Header().Get("Content-Security-Policy") != "" {
		t.Fatalf("report-only: %v", rec.Header())
	}
	if rec := get(CSPOff, "/"); rec.Header().Get("Content-Security-Policy") != "" || rec.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Fatal("off must send no CSP")
	}
	// 404 pages are HTML too; assets are not.
	if rec := get(CSPEnforce, "/nope/"); rec.Code != 404 || rec.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("404 page: %d %v", rec.Code, rec.Header())
	}
	if rec := get(CSPEnforce, "/app.js"); rec.Header().Get("Content-Security-Policy") != "" {
		t.Fatal("non-HTML assets don't need a CSP")
	}
}

func TestBaselineSecurityHeaders(t *testing.T) {
	h := SecurityHeaders(SecurityOptions{HSTS: true})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/me", nil))
	for k, want := range map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
		"Cache-Control":             "no-store",
		"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
	} {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if pp := rec.Header().Get("Permissions-Policy"); !strings.Contains(pp, "microphone=(self)") {
		t.Errorf("microphone must stay allowed for our own origin: %q", pp)
	}
	rec = httptest.NewRecorder()
	SecurityHeaders(SecurityOptions{})(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Header().Get("Strict-Transport-Security") != "" || rec.Header().Get("Cache-Control") != "" {
		t.Error("HSTS only in production; no-store only for the API")
	}
}

var (
	inlineHandler = regexp.MustCompile(`(?i)\son[a-z]+\s*=\s*["']`)
	jsURL         = regexp.MustCompile(`(?i)(href|src|action)\s*=\s*["']\s*javascript:`)
)

// The real exported site must be compatible with the strict script-src: no
// inline event handlers or javascript: URLs (hashes can't cover those).
func TestExportedPagesWorkWithStrictScriptPolicy(t *testing.T) {
	site := frontend.Dist()
	n := 0
	_ = fs.WalkDir(site, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return nil
		}
		b, _ := fs.ReadFile(site, p)
		n++
		if m := inlineHandler.Find(b); m != nil {
			t.Errorf("%s has an inline event handler (%q) that the CSP would block", p, m)
		}
		if jsURL.Match(b) {
			t.Errorf("%s has a javascript: URL", p)
		}
		return nil
	})
	if n == 0 {
		t.Skip("frontend not built (run `make frontend-build`)")
	}
}

func TestCSPExtraConnectOrigins(t *testing.T) {
	csp := buildCSP(nil, "app.example.com", true, "https://api.openai.com", "https://res.openai.azure.com/", "http://plain.example.com", "https://x.com; script-src *")
	for _, want := range []string{"https://api.openai.com", "https://res.openai.azure.com"} {
		if !strings.Contains(csp, want) {
			t.Errorf("missing %s: %s", want, csp)
		}
	}
	for _, bad := range []string{"plain.example.com", "x.com", "script-src *"} {
		if strings.Contains(csp, bad) {
			t.Errorf("unsafe origin %q leaked: %s", bad, csp)
		}
	}
	if strings.Contains(buildCSP(nil, "localhost", false), "openai") {
		t.Error("no extra origins by default")
	}
}
