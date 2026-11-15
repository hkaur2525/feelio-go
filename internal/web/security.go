package web

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// CSPMode controls the Content-Security-Policy header.
type CSPMode string

const (
	CSPEnforce    CSPMode = "enforce"
	CSPReportOnly CSPMode = "report-only" // violations are logged in the browser console, nothing is blocked
	CSPOff        CSPMode = "off"
)

// SecurityOptions configure SecurityHeaders and the page CSP.
type SecurityOptions struct {
	CSP CSPMode
	// HSTS adds Strict-Transport-Security (only behind HTTPS, i.e. in production).
	HSTS bool
	// ConnectOrigins are extra origins the page may connect to (connect-src), for
	// example the WebRTC provider the browser talks to directly. Entries that are
	// not plain https origins are ignored.
	ConnectOrigins []string
}

// SecurityHeaders sets headers that are safe for every response.
func SecurityHeaders(o SecurityOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			// The microphone is core to the product, but only for our own pages.
			h.Set("Permissions-Policy", "microphone=(self), camera=(), geolocation=(), payment=(), usb=()")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("X-Frame-Options", "DENY")
			if o.HSTS {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			// API responses carry private data and tokens: never cache them.
			if strings.HasPrefix(r.URL.Path, "/api/") {
				h.Set("Cache-Control", "no-store")
			}
			next.ServeHTTP(w, r)
		})
	}
}

var inlineScript = regexp.MustCompile(`(?s)<script([^>]*)>(.*?)</script>`)

// inlineScriptHashes returns CSP source expressions ('sha256-...') for every
// inline <script> in html. A static Next.js export contains inline bootstrap and
// hydration scripts; hashing them lets us avoid 'unsafe-inline' in script-src
// without needing per-request nonces (impossible for static files).
func inlineScriptHashes(html []byte) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range inlineScript.FindAllSubmatch(html, -1) {
		attrs, body := string(m[1]), m[2]
		if strings.Contains(attrs, " src=") || len(body) == 0 {
			continue
		}
		sum := sha256.Sum256(body)
		src := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
		if !seen[src] {
			seen[src] = true
			out = append(out, src)
		}
	}
	sort.Strings(out)
	return out
}

var safeHost = regexp.MustCompile(`^[A-Za-z0-9.\-:\[\]]+$`)

var safeOrigin = regexp.MustCompile(`^https://[A-Za-z0-9.\-]+(:[0-9]{1,5})?$`)

// cleanOrigins keeps only plain https origins, so configuration can never inject policy text.
func cleanOrigins(in []string) []string {
	var out []string
	for _, o := range in {
		if o = strings.TrimRight(o, "/"); safeOrigin.MatchString(o) {
			out = append(out, o)
		}
	}
	return out
}

// buildCSP assembles the policy for one HTML page.
func buildCSP(hashes []string, host string, secure bool, extraConnect ...string) string {
	// Older Safari does not treat 'self' as covering WebSockets, so list our host explicitly.
	connect := []string{"'self'", "blob:", "data:"}
	if safeHost.MatchString(host) {
		connect = append(connect, "wss://"+host, "ws://"+host)
	}
	connect = append(connect, cleanOrigins(extraConnect)...)
	script := append([]string{"'self'", "'wasm-unsafe-eval'"}, hashes...) // wasm: three.js mesh decoder
	d := []string{
		"default-src 'self'",
		"script-src " + strings.Join(script, " "),
		// React and Radix set inline style attributes; style attributes can't carry hashes.
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob:", // glTF textures are loaded through blob: URLs
		"font-src 'self' data:",
		"connect-src " + strings.Join(connect, " "),
		"media-src 'self' blob:",
		"worker-src 'self' blob:",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}
	if secure {
		d = append(d, "upgrade-insecure-requests")
	}
	return strings.Join(d, "; ")
}

// pageCSP caches inline-script hashes per HTML file.
type pageCSP struct {
	mode   CSPMode
	secure bool
	extra  []string
	mu     sync.Mutex
	hashes map[string][]string
}

func newPageCSP(o SecurityOptions) *pageCSP {
	return &pageCSP{mode: o.CSP, secure: o.HSTS, extra: o.ConnectOrigins, hashes: map[string][]string{}}
}

// apply sets the CSP header for the HTML page `name` with the given content.
func (p *pageCSP) apply(w http.ResponseWriter, r *http.Request, name string, content []byte) {
	if p == nil || p.mode == CSPOff || p.mode == "" {
		return
	}
	p.mu.Lock()
	hashes, ok := p.hashes[name]
	if !ok {
		hashes = inlineScriptHashes(content)
		p.hashes[name] = hashes
	}
	p.mu.Unlock()

	header := "Content-Security-Policy"
	if p.mode == CSPReportOnly {
		header = "Content-Security-Policy-Report-Only"
	}
	w.Header().Set(header, buildCSP(hashes, r.Host, p.secure, p.extra...))
}
