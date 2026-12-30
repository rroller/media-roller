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
