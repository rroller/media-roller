package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestVersionedAssets(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "progress.js"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	fileServer(router, "/static", dir)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/static/progress.js?v=2", nil))
	if w.Code != 200 || w.Body.String() != "test" || w.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("unexpected asset response %d %v", w.Code, w.Header())
	}
}
