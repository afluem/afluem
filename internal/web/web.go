// Package web serves the console: the single-page app built from
// apps/console into dist/ and embedded in the binary, and /config.js with
// the values the console reads at runtime.
package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var dist embed.FS

// RuntimeConfig is exposed to the console as window.__AFLUEM__.
type RuntimeConfig struct {
	Version   string `json:"version"`
	PublicURL string `json:"publicUrl"`
	API       string `json:"api"`
}

const notBuilt = `<!doctype html><meta charset="utf-8"><title>afluem</title>
<p>The console is not built into this binary. Run <code>just build</code>, or use <code>just dev</code> for the development server.</p>`

// Handler serves the console. Paths with a file extension are assets and
// 404 when missing; any other path returns index.html, so client routes
// work on reload.
func Handler(cfg RuntimeConfig) http.Handler {
	files, _ := fs.Sub(dist, "dist")
	assets := http.FileServerFS(files)
	index, err := fs.ReadFile(files, "index.html")
	if err != nil {
		index = []byte(notBuilt)
	}
	configJS, _ := json.Marshal(cfg)
	configJS = append(append([]byte("window.__AFLUEM__ = "), configJS...), ";\n"...)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		switch {
		case r.URL.Path == "/config.js":
			h.Set("Content-Type", "text/javascript; charset=utf-8")
			h.Set("Cache-Control", "no-store")
			_, _ = w.Write(configJS)
		case path.Ext(r.URL.Path) != "":
			if strings.HasPrefix(r.URL.Path, "/assets/") {
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			assets.ServeHTTP(w, r)
		default:
			h.Set("Content-Type", "text/html; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
		}
	})
}
