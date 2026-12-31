package media

import (
	"html"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestAboutShowsGoVersionWithoutToolchain(t *testing.T) {
	// The runtime image contains the compiled server but no Go executable.
	t.Setenv("PATH", t.TempDir())
	w := httptest.NewRecorder()
	AboutIndex(w, httptest.NewRequest(http.MethodGet, "/about", nil))

	want := "<td>" + strings.TrimPrefix(runtime.Version(), "go") + "</td>"
	if w.Code != http.StatusOK || !strings.Contains(html.UnescapeString(w.Body.String()), want) {
		t.Fatalf("GET /about returned %d, expected Go version cell %s", w.Code, want)
	}
}

func TestPageNavigation(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		path      string
		handler   http.HandlerFunc
		enabled   string
		wantQueue bool
	}{
		{"/", Index, "true", true},
		{"/about", AboutIndex, "true", true},
		{"/about", AboutIndex, "false", false},
		{"/queue", QueueIndex, "true", false},
	} {
		t.Setenv("MR_MEDIA_LIST_ENABLED", tc.enabled)
		w := httptest.NewRecorder()
		tc.handler(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		header, _, ok := strings.Cut(w.Body.String(), "</header>")
		if w.Code != http.StatusOK || !ok || !strings.Contains(header, `class="brand" href="/"`) || !strings.Contains(header, `href="/about"`) {
			t.Errorf("%s missing shared navigation", tc.path)
		}
		if strings.Contains(header, `href="/queue"`) != tc.wantQueue {
			t.Errorf("%s incorrect Queue link with MR_MEDIA_LIST_ENABLED=%s", tc.path, tc.enabled)
		}
		if tc.path == "/queue" && !strings.Contains(header, `href="/">Downloads`) {
			t.Error("queue missing Downloads link")
		}
	}
}
