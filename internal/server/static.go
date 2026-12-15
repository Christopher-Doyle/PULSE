package server

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

const notBuilt = `<!doctype html><meta charset="utf-8"><title>PULSE</title>
<p>The dashboard has not been built. Run <code>npm ci &amp;&amp; npm run build</code> in <code>web/</code>,
then rebuild pulse-server. The API is available under <code>/api/v1</code>.</p>`

// static serves the embedded dashboard. Unknown paths fall back to
// index.html so client-side routes deep-link correctly; paths are cleaned
// and resolved only inside the embedded file system.
func (s *Server) static() http.Handler {
	var files http.Handler
	if s.d.Static != nil {
		files = http.FileServerFS(s.d.Static)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.d.Static == nil {
			s.serveNotBuilt(w)
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean != "" && clean != "index.html" {
			if st, err := fs.Stat(s.d.Static, clean); err == nil && !st.IsDir() {
				if strings.HasPrefix(clean, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				files.ServeHTTP(w, r)
				return
			}
			// Missing asset files are real 404s, not the SPA shell.
			if strings.HasPrefix(clean, "assets/") || path.Ext(clean) != "" {
				http.NotFound(w, r)
				return
			}
		}
		index, err := fs.ReadFile(s.d.Static, "index.html")
		if err != nil {
			s.serveNotBuilt(w)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	})
}

func (s *Server) serveNotBuilt(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(notBuilt))
}
