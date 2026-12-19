package server

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
)

func licenseHandler(data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write(data)
	}
}

func fontHandler(data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "font/ttf")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
		w.Write(data)
	}
}

func (s *Server) static() http.Handler {
	files := http.FileServerFS(s.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

func (s *Server) spa(w http.ResponseWriter, r *http.Request) {
	s.servePage(w, r, "index.html")
}

func (s *Server) servePage(w http.ResponseWriter, r *http.Request, name string) {
	data, err := fs.ReadFile(s.UI, name)
	if err != nil {
		http.Error(w, "UI is not available", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; worker-src 'self' blob:; connect-src 'self' https://tile.openstreetmap.org; img-src 'self' data: blob: https://tile.openstreetmap.org; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'")
	w.Write(data)
}

func (s *Server) page(w http.ResponseWriter, r *http.Request, a *access) {
	s.servePage(w, r, "index.html")
}

func (s *Server) javascript(w http.ResponseWriter, r *http.Request, name string, cors bool) {
	data, err := fs.ReadFile(s.UI, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if cors {
		w.Header().Set("Access-Control-Allow-Origin", "*")
	}
	w.Write(data)
}
func (s *Server) embedScript(w http.ResponseWriter, r *http.Request) {
	s.javascript(w, r, "embed.js", true)
}
