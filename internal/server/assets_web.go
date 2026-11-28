package server

import (
	"embed"
	"net/http"
)

// Asset URLs are immutable. Rename a file (and its reference) when its bytes change.
//
//go:embed assets/geist-sans.woff2 assets/geist-mono.woff2 assets/geist-OFL.txt
var assetFiles embed.FS

func (s *Server) assetsPage(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	switch name {
	case "geist-sans.woff2", "geist-mono.woff2":
		w.Header().Set("Content-Type", "font/woff2")
	case "geist-OFL.txt":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	default:
		w.Header().Set("Cache-Control", "no-store")
		if err := renderNotFound(w, r, ""); err != nil {
			writeError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, assetFiles, "assets/"+name)
}
