package media

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWatchPage(t *testing.T) {
	w := httptest.NewRecorder()
	WatchIndex(w, httptest.NewRequest(http.MethodGet, "/watch?url=https://example.org/secret", nil))
	if w.Code != 200 || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing watch page or referrer protection")
	}
	body := w.Body.String()
	for _, want := range []string{`class="masthead"`, `id="watch-page"`, `id="watch-copy"`, `id="watch-share"`, `/static/watch.js`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, unwanted := range []string{"secret", "<dialog", "<video", "/stream?", "download-results"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("unexpected %s in initial player page", unwanted)
		}
	}
}
