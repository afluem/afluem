// Package docsite serves the documentation under /docs/: the static site
// built from docs/ into dist/ and embedded in the binary, so every instance
// serves the docs of its own version.
package docsite

import (
	"embed"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// Prefix is the path the docs are served under.
const Prefix = "/docs/"

const notBuilt = `<!doctype html><meta charset="utf-8"><title>Afluem docs</title>
<p>The docs are not built into this binary. Run <code>just build</code>, or use <code>just docs</code> for the development server.</p>`

// csp complements the policy each page carries in a meta element, with the
// directives a meta element cannot set.
const csp = "frame-ancestors 'none'; base-uri 'none'; object-src 'none'"

// Handler serves the embedded docs.
func Handler() http.Handler {
	files, _ := fs.Sub(dist, "dist")
	return handler(files)
}

// handler serves files under Prefix: a directory answers its index.html,
// a missing page the site's 404.html with status 404, and the hashed
// assets under _astro/ are cached for a year.
func handler(files fs.FS) http.Handler {
	if _, err := fs.Stat(files, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			setHeaders(w.Header())
			if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
				http.Redirect(w, r, Prefix, http.StatusMovedPermanently)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(notBuilt))
		})
	}
	notFound, _ := fs.ReadFile(files, "404.html")
	server := http.StripPrefix(strings.TrimSuffix(Prefix, "/"), http.FileServerFS(files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		setHeaders(h)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == strings.TrimSuffix(Prefix, "/") {
			http.Redirect(w, r, Prefix, http.StatusMovedPermanently)
			return
		}
		name := strings.TrimPrefix(path.Clean(strings.TrimPrefix(r.URL.Path, strings.TrimSuffix(Prefix, "/"))), "/")
		if !exists(files, name) {
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write(notFound)
			return
		}
		if strings.HasPrefix(name, "_astro/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		server.ServeHTTP(w, r)
	})
}

func setHeaders(h http.Header) {
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Content-Security-Policy", csp)
}

// exists reports whether name is a file, or a directory with an index.html.
func exists(files fs.FS, name string) bool {
	if name == "" || name == "." {
		name = "index.html"
	}
	info, err := fs.Stat(files, name)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return false
	}
	if info.IsDir() {
		_, err = fs.Stat(files, path.Join(name, "index.html"))
		return err == nil
	}
	return true
}
