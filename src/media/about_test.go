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

func TestBuildDetails(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	oldVersion, oldCommit, oldDate := buildVersion, buildCommit, buildDate
	t.Cleanup(func() { buildVersion, buildCommit, buildDate = oldVersion, oldCommit, oldDate })
	buildVersion = "v2026.12.31-1234567"
	buildCommit = "1234567890abcdef1234567890abcdef12345678"
	buildDate = "2027-01-01T01:02:03+03:00"
	w := httptest.NewRecorder()
	AboutIndex(w, httptest.NewRequest("GET", "/about", nil))
	for _, want := range []string{buildVersion, "/commit/" + buildCommit, ">1234567</a>", "Dec 31, 2026 · 22:02 UTC"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	buildCommit, buildDate = "", ""
	w = httptest.NewRecorder()
	AboutIndex(w, httptest.NewRequest("GET", "/about", nil))
	if strings.Contains(w.Body.String(), "/commit/") || !strings.Contains(w.Body.String(), "Unknown") {
		t.Fatal("expected fallback for unstamped builds")
	}
}
