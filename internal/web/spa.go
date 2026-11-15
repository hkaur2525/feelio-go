// Package web serves the statically exported Next.js site.
package web

import (
	"bytes"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// Handler serves files from the exported site (trailingSlash: true layout):
//
//	/foo/        -> foo/index.html
//	/foo         -> 308 redirect to /foo/ (when foo/index.html exists)
//	/foo.html    -> only if requested literally
//	anything else -> 404.html with status 404
//
// Hashed assets under /_next/static/ are cached for a year; everything else
// (HTML, RSC payloads) is revalidated on each load.
func Handler(site fs.FS, sec SecurityOptions) http.Handler {
	csp := newPageCSP(sec)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		clean := path.Clean("/" + r.URL.Path)
		name := strings.TrimPrefix(clean, "/")
		if name == "" {
			name = "."
		}

		// Exact file (assets, favicon, *.html requested literally).
		if info, err := fs.Stat(site, name); err == nil && !info.IsDir() {
			serveFile(w, r, site, name, csp)
			return
		}

		// Directory page: foo/ -> foo/index.html
		index := path.Join(name, "index.html")
		if info, err := fs.Stat(site, index); err == nil && !info.IsDir() {
			if clean != "/" && !strings.HasSuffix(r.URL.Path, "/") {
				target := clean + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusPermanentRedirect)
				return
			}
			serveFile(w, r, site, index, csp)
			return
		}

		notFound(w, r, site, csp)
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, site fs.FS, name string, csp *pageCSP) {
	if strings.HasPrefix(name, "_next/static/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	if strings.HasSuffix(name, ".html") {
		// HTML is read once here so its inline scripts can be hashed into the CSP.
		content, err := fs.ReadFile(site, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		csp.apply(w, r, name, content)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(content))
		return
	}
	http.ServeFileFS(w, r, site, name)
}

func notFound(w http.ResponseWriter, r *http.Request, site fs.FS, csp *pageCSP) {
	content, err := fs.ReadFile(site, "404.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	csp.apply(w, r, "404.html", content)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = w.Write(content)
	}
}
