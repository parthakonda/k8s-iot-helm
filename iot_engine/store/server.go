package store

import (
	"crypto/ed25519"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"iot_engine/packages"
)

//go:embed ui
var uiFiles embed.FS

// Server hosts a store folder: the index, the archives and a web page that
// lists them. With a publish token it also accepts new packages.
type Server struct {
	Dir string
	// PublishToken allows POST /publish. Empty disables publishing.
	PublishToken string
	// PrivateKey signs the index each time it is rebuilt.
	PrivateKey ed25519.PrivateKey

	lock sync.Mutex
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/publish":
		s.publish(w, r)
	case r.Method != http.MethodGet && r.Method != http.MethodHead:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	case path == "/"+IndexFile || path == "/"+SignatureFile:
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		http.ServeFile(w, r, filepath.Join(s.Dir, strings.TrimPrefix(path, "/")))
	case strings.HasPrefix(path, "/"+PackagesDir+"/"):
		name := strings.TrimPrefix(path, "/"+PackagesDir+"/")
		if name != filepath.Base(name) || !strings.HasSuffix(name, ".tar.gz") {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(s.Dir, PackagesDir, name))
	default:
		assets, _ := fs.Sub(uiFiles, "ui")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
		http.FileServer(http.FS(assets)).ServeHTTP(w, r)
	}
}

func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, message string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(map[string]string{"message": message})
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.PublishToken == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.PublishToken)) != 1 {
		answer(http.StatusUnauthorized, "a valid publish token is required")
		return
	}
	content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, packages.MaxArchiveBytes))
	if err != nil {
		answer(http.StatusRequestEntityTooLarge, "the archive is too large")
		return
	}
	pkg, err := packages.ReadArchive(content)
	if err != nil {
		answer(http.StatusBadRequest, err.Error())
		return
	}
	s.lock.Lock()
	defer s.lock.Unlock()
	target := filepath.Join(s.Dir, PackagesDir, pkg.FileName())
	// A published version never changes: people may already rely on it.
	if _, err := os.Stat(target); err == nil {
		answer(http.StatusConflict, fmt.Sprintf("%s %s is already published; publish a new version instead", pkg.Name, pkg.Version))
		return
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		answer(http.StatusInternalServerError, err.Error())
		return
	}
	if err := os.WriteFile(target, content, 0o644); err != nil {
		answer(http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := BuildIndex(s.Dir, s.PrivateKey); err != nil {
		os.Remove(target)
		answer(http.StatusInternalServerError, err.Error())
		return
	}
	answer(http.StatusCreated, fmt.Sprintf("published %s %s", pkg.Name, pkg.Version))
}
