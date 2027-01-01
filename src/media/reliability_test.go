package media

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testDownloadDir(t *testing.T) {
	t.Helper()
	old := downloadDir
	downloadDir = t.TempDir() + "/"
	t.Cleanup(func() { downloadDir = old })
}

func writeTestFile(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

// The downloader writes wherever the application directs it. This also checks
// that no incomplete output becomes visible in the final directory.
const outputScript = `#!/bin/sh
while [ "$1" != "--output" ]; do
  [ "$#" -gt 0 ] || exit 2
  shift
done
dir=${2%/*}
`

func TestCompletedFilesOnly(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	if err := os.Mkdir(getMediaDirectory("empty"), 0700); err != nil {
		t.Fatal(err)
	}
	root := getMediaDirectory("unfinished")
	for _, name := range []string{"video.mp4.part", "video.mp4.part-Frag12", "video.mp4.ytdl", "video.info.json", "video.f137.mp4", "video.temp.mp4", "video.ios.tmp.mp4", "video.jpg", ".pending-123/video.mp4"} {
		writeTestFile(t, root+name, "unfinished")
	}
	writeTestFile(t, root+"empty.mp4", "")
	writeTestFile(t, getMediaDirectory("ready")+"done.mp4", "finished video")
	if err := os.Symlink(getMediaDirectory("ready")+"done.mp4", root+"link.mp4"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"empty", "unfinished", "missing"} {
		w := httptest.NewRecorder()
		ServeMedia(w, httptest.NewRequest(http.MethodGet, "/download?id="+id, nil))
		if w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "unfinished") {
			t.Fatalf("%s returned %d %q", id, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	Index(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.Contains(w.Body.String(), "done.mp4") || strings.Contains(w.Body.String(), "unfinished") {
		t.Fatalf("unexpected library: %s", w.Body.String())
	}
}

func TestPartialDownloadRetriesAndPreservesMetadata(t *testing.T) {
	stubDownloader(t)
	writeTestFile(t, "yt-dlp", outputScript+`
printf 'ready' > "$dir/video.mp4"
printf '{}' > "$dir/video.info.json"
printf 'partial' > "$dir/video.webm.part"
exit "$TEST_STATUS"
`)
	req, err := parseDownloadRequest("url=https://example.com/video")
	if err != nil {
		t.Fatal(err)
	}
	root := getMediaDirectory(req.id)
	writeTestFile(t, root+"old.mp4.part", "incomplete")
	t.Setenv("TEST_STATUS", "1")
	if _, _, err := getMediaResults(req); err == nil {
		t.Fatal("accepted failed output")
	}
	if staged, err := filepath.Glob(filepath.Join(downloadDir, ".pending-*")); err != nil || len(staged) != 0 {
		t.Fatalf("failed download left staging files behind: %v %v", staged, err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "old.mp4.part" {
		t.Fatalf("unexpected leftovers: %v %v", entries, err)
	}
	t.Setenv("TEST_STATUS", "0")
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest(http.MethodGet, "/api/download?url=https://example.com/video", nil))
	if w.Code != http.StatusOK || w.Body.String() != "ready" {
		t.Fatalf("retry failed: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(root + "video.info.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root + "video.webm.part"); !os.IsNotExist(err) {
		t.Fatal("published partial output")
	}
}

func TestSafeFailureMessagesWithCookies(t *testing.T) {
	stubDownloader(t)
	writeTestFile(t, "cookies.txt", testCookies)
	writeTestFile(t, "yt-dlp", `#!/bin/sh
echo "ERROR: $TEST_DIAGNOSTIC test-secret" >&2
exit 1
`)
	for diagnostic, want := range map[string]string{
		"[TikTok] 123: Video not available, status code 10231;":         "server’s region (10231)",
		"Unsupported URL: https://i.redd.it/example.jpg":                "No supported video",
		"ERROR: Sign in to confirm":                                     "requires sign-in",
		"HTTP Error 403":                                                "denied access",
		"cookies.txt does not look like a Netscape format cookies file": "Netscape format",
		"Permission denied: cookies.txt":                                "writable",
		"unknown error":                                                 "The download failed",
	} {
		t.Setenv("TEST_DIAGNOSTIC", diagnostic)
		for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodGet, path+"?url=https://example.com/video", nil))
			body := w.Body.String()
			if !strings.Contains(body, want) || strings.Contains(body, "test-secret") || (path == "/api/download" && w.Code != http.StatusBadRequest) {
				t.Fatalf("%s: expected %q, got %d %q", path, want, w.Code, body)
			}
		}
	}
}

func TestNoPlayableOutput(t *testing.T) {
	stubDownloader(t)
	writeTestFile(t, "yt-dlp", outputScript+`printf '{}' > "$dir/video.info.json"
`)
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest(http.MethodGet, "/api/download?url=https://example.com/video", nil))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "No playable media") {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
}
