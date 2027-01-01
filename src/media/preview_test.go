package media

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func previewPost(values url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/api/preview", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	Preview(w, r)
	return w
}

func TestPreview(t *testing.T) {
	stubDownloader(t)
	setTestLimits(t, "1", "10s", "1")
	writeTestTool(t, "yt-dlp", `#!/bin/sh
printf '%s\n' "$@" > args
echo '{"title":"A <clip>","duration":75.2,"thumbnail":"https://example.org/private","width":1920,"height":1080,"requested_formats":[{"filesize":100},{"filesize_approx":21}],"url":"https://secret","http_headers":{"Cookie":"secret"}}'
`)
	writeTestTool(t, "curl", `#!/bin/sh
printf '\211PNG\r\n\032\n'
`)
	values := url.Values{"url": {"https://example.org/post"}}
	w := previewPost(values)
	var got preview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Title != "A <clip>" || got.Size != 121 || got.Duration != 75 || got.Width != 1920 || !strings.HasPrefix(got.Thumbnail, "data:image/png;") {
		t.Fatalf("bad summary: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "private") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("leaked metadata")
	}
	args, _ := os.ReadFile("args")
	if !strings.Contains(string(args), "--skip-download") || !strings.HasSuffix(string(args), "--\nhttps://example.org/post\n") || strings.Contains(string(args), "--output") {
		t.Fatal("unsafe preview arguments")
	}
	if files, err := os.ReadDir(downloadDir); err != nil || len(files) != 0 {
		t.Fatal("preview wrote library files")
	}
	if !limits.slots.TryAcquire(1) {
		t.Fatal("slot not released")
	}
	defer limits.slots.Release(1)
	if previewPost(values).Code != 503 {
		t.Fatal("expected busy response")
	}
}

func TestPreviewRejectsBadInputAndOutput(t *testing.T) {
	stubDownloader(t)
	for _, v := range []url.Values{{"url": {"file:///tmp/test"}}, {"url": {"--help"}}, {"url": {"https://example.com", "https://example.org"}}, {"url": {"https://example.org"}, "--output": {"oops"}}} {
		if previewPost(v).Code != 400 {
			t.Fatal("expected invalid link to fail")
		}
	}
	writeTestTool(t, "yt-dlp", "#!/bin/sh\necho private >&2\nexit 1\n")
	w := previewPost(url.Values{"url": {"https://example.org"}})
	if w.Code != 422 || strings.Contains(w.Body.String(), "private") {
		t.Fatal("unexpected failure response")
	}
	writeTestTool(t, "curl", "#!/bin/sh\necho '<html></html>'\n")
	if previewImage(t.Context(), "https://example.org/image") != "" {
		t.Fatal("accepted HTML thumbnail")
	}
	if _, err := readTool(t.Context(), 3, "curl"); err == nil {
		t.Fatal("accepted oversized output")
	}
}
