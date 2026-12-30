package media

import (
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBrowseDownloads(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	for i := range libraryPageSize*2 + 1 {
		id := fmt.Sprintf("item%02d", i)
		dir := getMediaDirectory(id)
		writeTestFile(t, dir+"movie.mp4", "video")
		writeTestFile(t, dir+"movie.info.json", fmt.Sprintf(`{"title":"Film & clip %02d","webpage_url":"https://example.com/watch"}`, i))
		setModified(t, dir, time.Unix(int64(i), 0))
	}
	writeTestFile(t, getMediaDirectory("unfinished")+"movie.part.mp4", "partial")
	writeTestFile(t, getMediaDirectory(".pending-hidden")+"hidden.mp4", "staging")
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		Index(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	home := get("/")
	if strings.Count(home, `class="media-card"`) != libraryPageSize ||
		!strings.Contains(home, `rel="next" href="/?page=2"`) ||
		strings.Contains(home, `rel="prev"`) || !strings.Contains(home, `data-poster="`) ||
		strings.Contains(home, ` poster="`) || strings.Contains(home, "item00") {
		t.Fatal("expected only the first page with deferred video posters")
	}
	entries, err := libraryEntries(t.Context())
	if err != nil || entries[len(entries)-1].card != nil {
		t.Fatal("loading the first page read metadata for the entire library")
	}
	second := get("/?q=FILM+%26+clip&page=2")
	if !strings.Contains(second, `rel="next" href="/?page=3&amp;q=FILM&#43;%26&#43;clip"`) ||
		!strings.Contains(second, `rel="prev"`) || strings.Contains(second, "item00") {
		t.Fatal("missing filtered navigation")
	}
	last := get("/?page=3&q=example.com")
	if !strings.Contains(last, "item00") || strings.Contains(last, `rel="next"`) || strings.Count(last, `class="media-card"`) != 1 {
		t.Fatal("unexpected final page")
	}
	result := get("/?library=1&q=clip+00")
	if !strings.Contains(result, "item00") || strings.Contains(result, "download-form") || strings.Contains(result, "item01") {
		t.Fatal("search failed to return a matching older download")
	}
	if get("/?page=9999999999999999999999999") != home {
		t.Fatal("invalid page did not fall back to first page")
	}
	t.Setenv("MR_MEDIA_LIST_ENABLED", "false")
	if strings.Contains(get("/?q=mp4"), "media-card") {
		t.Fatal("library disabled but results still visible")
	}
	w := httptest.NewRecorder()
	Index(w, httptest.NewRequest("GET", "/?library=1&q=mp4", nil))
	if w.Code != 404 {
		t.Fatal("library fragment available when disabled")
	}
}

func TestLibrarySnapshotInvalidation(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	dir := getMediaDirectory("existing")
	writeTestFile(t, dir+"video.mp4", "video")
	writeTestFile(t, dir+"video.info.json", `{"title":"Old"}`)
	first, err := browseLibrary(t.Context(), nil)
	if err != nil || len(first.Cards) != 1 || first.Cards[0].Title != "Old" {
		t.Fatal("expected initial download")
	}
	writeTestFile(t, dir+"video.info.json", `{"title":"New"}`)
	again, err := browseLibrary(t.Context(), nil)
	if err != nil || again.Cards[0].Title != "Old" {
		t.Fatal("did not reuse recent metadata")
	}
	homeLibrary.Lock()
	homeLibrary.expires = time.Time{}
	homeLibrary.Unlock()
	updated, err := browseLibrary(t.Context(), nil)
	if err != nil || updated.Cards[0].Title != "New" {
		t.Fatal("did not refresh changed metadata")
	}
	w := httptest.NewRecorder()
	DeleteMedia(w, httptest.NewRequest("POST", "/media/delete?id=existing", nil))
	empty, err := browseLibrary(t.Context(), nil)
	if err != nil || len(empty.Cards) != 0 {
		t.Fatal("deleted download still listed")
	}
}

func TestPosterCache(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "ffmpeg", `#!/bin/sh
echo run >> calls
printf '\377\330\377test'
`)
	path := getMediaDirectory("video") + "video.mp4"
	writeTestFile(t, path, "video")
	request := func() {
		w := httptest.NewRecorder()
		ServeMedia(w, httptest.NewRequest("GET", "/download?id=video&poster=1", nil))
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
			t.Errorf("unexpected poster response %d", w.Code)
		}
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(request)
	}
	wg.Wait()
	request()
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "run\n" {
		t.Fatalf("expected one shared conversion, got %q, %v", data, err)
	}
	writeTestFile(t, path, "changed video")
	request()
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "run\nrun\n" {
		t.Fatalf("expected changed file to generate a fresh preview, got %q, %v", data, err)
	}
}

// Measure the cost of visiting a large library without creating real videos.
func BenchmarkHomeLibrary(b *testing.B) {
	old := downloadDir
	downloadDir = b.TempDir() + "/"
	b.Cleanup(func() { downloadDir = old })
	b.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	metadata := []byte(`{"title":"Clip","description":"` + strings.Repeat("x", 32<<10) + `"}`)
	for i := range 1000 {
		dir := getMediaDirectory(fmt.Sprintf("%032x", i))
		if err := os.Mkdir(dir, 0700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(dir+"video.mp4", []byte("video"), 0600); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(dir+"video.info.json", metadata, 0600); err != nil {
			b.Fatal(err)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	for _, name := range []string{"first", "cached"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if name == "first" {
					invalidateLibrary()
				}
				w := httptest.NewRecorder()
				Index(w, r)
				b.ReportMetric(float64(w.Body.Len()), "B/html")
			}
		})
	}
}
