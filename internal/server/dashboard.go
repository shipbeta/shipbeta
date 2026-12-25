package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// dashboard serves the web app. Unknown addresses get index.html, because the
// app does its own routing in the browser.
func dashboard(files fs.FS, uploadOrigin string) http.HandlerFunc {
	index, err := fs.ReadFile(files, "index.html")
	csp := "default-src 'self'; connect-src 'self' " + uploadOrigin + "; img-src 'self' data:; style-src 'self' 'unsafe-inline'; " +
		"object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
			return
		}
		if err != nil {
			http.Error(w, "The dashboard isn't built. Run \"make web\" and build the server again.", http.StatusNotFound)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if fi, err := fs.Stat(files, name); err == nil && !fi.IsDir() && name != "index.html" && name != ".gitkeep" {
			if strings.HasPrefix(name, "assets/") { // these names change with their content
				h.Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFileFS(w, r, files, name)
			return
		}
		if strings.HasPrefix(name, "assets/") { // from an older version; a page of HTML would only confuse
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		h.Set("Content-Security-Policy", csp)
		h.Set("Referrer-Policy", "same-origin")
		w.Write(index)
	}
}
