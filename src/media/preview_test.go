package media

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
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
	if strings.Contains(string(args), "--dump-json") || !strings.Contains(string(args), "--print\n"+linkMetadata+"\n") {
		t.Fatal("expected a bounded field selection instead of the full metadata dump")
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

// Exercise yt-dlp's template syntax offline with a caption catalog larger
// than the lookup limit. No site or user cookies are needed.
func TestLinkMetadataOmitsLargeCaptionCatalog(t *testing.T) {
	if _, err := exec.LookPath("yt-dlp"); err != nil {
		t.Skip("yt-dlp is not installed")
	}
	t.Chdir(t.TempDir())
	const format = `{"format_id":"18","url":"https://example.org/clip.mp4","ext":"mp4","width":640,"height":360,"vcodec":"avc1","acodec":"mp4a","available_at":12345}`
	input := `{"id":"clip","title":"Test clip","extractor":"generic","webpage_url":"https://example.org/clip","duration":60,"formats":[` + format + `],"automatic_captions":{"en":[{"url":"https://example.org/` + strings.Repeat("x", 8<<20) + `"}]}}`
	if err := os.WriteFile("clip.info.json", []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := readTool(t.Context(), 8<<20, "yt-dlp", "--ignore-config", "--no-cache-dir", "--skip-download", "--print", linkMetadata, "--load-info-json", "clip.info.json")
	if err != nil {
		t.Fatal(err)
	}
	var info sourceInfo
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "automatic_captions") || info.Title != "Test clip" || info.Duration != 60 || info.Height != 360 {
		t.Fatal("unexpected preview metadata")
	}
	if tracks := watchTracks(info); len(tracks) != 1 || tracks[0].Quality != 360 || tracks[0].source.ReadyAt != 12345 {
		t.Fatal("missing playback metadata")
	}
}

func TestTikTokRegionFailure(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", `#!/bin/sh
echo "ERROR: [$SITE] 123: Video not available, status code $CODE; secret-token" >&2
exit 1
`)
	t.Setenv("SITE", "TikTok")
	t.Setenv("CODE", "10231")
	values := url.Values{"url": {"https://www.tiktok.com/@example/video/123"}}
	r := httptest.NewRequest("POST", "/api/watch", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	watch := httptest.NewRecorder()
	StartWatch(watch, r)
	for _, w := range []*httptest.ResponseRecorder{previewPost(values), watch} {
		if w.Code != 422 || strings.TrimSpace(w.Body.String()) != tikTokRegionMessage {
			t.Fatalf("unexpected response: %d %s", w.Code, w.Body)
		}
	}
	t.Setenv("CODE", "102310")
	if w := previewPost(values); strings.Contains(w.Body.String(), "TikTok") || strings.Contains(w.Body.String(), "secret-token") {
		t.Fatal("misidentified another status or exposed diagnostics")
	}
	t.Setenv("CODE", "10231")
	t.Setenv("SITE", "example")
	if w := previewPost(values); strings.Contains(w.Body.String(), "TikTok") || strings.Contains(w.Body.String(), "secret-token") {
		t.Fatal("misidentified another site or exposed diagnostics")
	}
}
