package media

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Capture argument boundaries without invoking a real downloader or contacting a site.
func stubDownloader(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Chdir(dir)
	capture := filepath.Join(dir, "args")
	t.Setenv("TEST_ARGUMENTS", capture)
	t.Setenv("PATH", dir)
	t.Setenv("MR_COOKIES_DIR", dir)
	t.Setenv("MR_PROXY", "")
	t.Setenv("MR_ALLOWED_PROXIES", "")
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\nprintf '%s\\000' \"$@\" > \"$TEST_ARGUMENTS\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return capture
}

func TestRejectDownloadBeforeExecution(t *testing.T) {
	capture := stubDownloader(t)
	const valid = "url=https://example.com/video&"
	queries := []string{
		"", valid + "url=--exec=test", valid + "preset=ios&preset=other", valid + "preset=unknown",
		valid + "--format=best&--format=worst", valid + "--format=best&-f=worst",
		valid + "--format=", valid + "--format=%20--exec=test", valid + "--format=best%00test",
		valid + "--format-sort=%0Atest", valid + "--format=" + strings.Repeat("x", 4097),
		valid + "--exec=%ZZ", valid + "--exec=test;other=value", valid + "%2D%2Dexec=test",
		valid + "-x&--extract-audio", valid + "--no-cookies=test", valid + "--no-playlist=--exec",
		valid + "--merge-output-format=../mp4", valid + "--recode-video=--output",
		valid + "--audio-format=../mp3", valid + "--audio-quality=--exec", valid + "-I=--exec",
	}
	for _, option := range []string{
		"--exec", "--exec-before-download", "--output", "-o", "--paths", "-P", "--",
		"--config-locations", "--cookies", "--cookies-from-browser", "--alias",
		"--proxy", "--external-downloader", "--postprocessor-args", "--format=best",
	} {
		queries = append(queries, valid+url.QueryEscape(option)+"=test-value", valid+url.QueryEscape(option))
	}
	for _, input := range []string{
		"", "--exec=test-command", " --output=/tmp/unwanted ", "-o /tmp/unwanted https://example.com/video",
		"file:///etc/passwd", "ftp://example.com/video", "/tmp/video.mp4", "//example.com/video",
		"https:///missing-host", "http:--exec=test-command", "https://user:secret@example.com/video",
		"https://example.com/\x00video",
	} {
		queries = append(queries, "url="+url.QueryEscape(input))
	}

	for _, query := range queries {
		for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
			r := httptest.NewRequest(http.MethodGet, path+"?"+query, nil)
			w := httptest.NewRecorder()
			handler(w, r)
			if w.Code != http.StatusBadRequest {
				t.Errorf("%s?%.100s returned %d instead of 400", path, query, w.Code)
			}
			if _, err := os.Stat(capture); !os.IsNotExist(err) {
				t.Fatalf("%s?%.100s launched the downloader", path, query)
			}
		}
	}
}

func TestDownloadRevalidatesBeforeExecution(t *testing.T) {
	capture := stubDownloader(t)
	for _, req := range []downloadRequest{
		{id: "abc", mediaURL: "--exec=test"},
		{id: "abc", mediaURL: "https://example.com", format: "--output"},
		{id: "abc", mediaURL: "https://example.com", audioFormat: "--exec"},
		{id: "../other", mediaURL: "https://example.com"},
	} {
		if _, err := downloadMedia(req); err == nil {
			t.Errorf("accepted invalid request %+v", req)
		}
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("invalid request launched the downloader")
	}
}

func TestSharedURLsAndPreset(t *testing.T) {
	t.Setenv("MR_PROXY", "")
	for input, expected := range map[string]string{
		"https://example.com/video?x=1&y=2":       "https://example.com/video?x=1&y=2",
		"http://example.com/video":                "http://example.com/video",
		"example.com/video":                       "https://example.com/video",
		"www.example.com/video":                   "https://www.example.com/video",
		"Shared video\nhttps://example.com/video": "https://example.com/video",
	} {
		req, err := parseDownloadRequest(url.Values{"url": {input}, "preset": {"ios"}, "tracking": {"1"}}.Encode())
		if err != nil || req.mediaURL != expected || !req.ios || req.id != GetMD5Hash(strings.TrimPrefix(input, "Shared video\n"), map[string]string{"preset": "ios"}) {
			t.Fatalf("unexpected request for %q: %+v, %v", input, req, err)
		}
		args := req.downloaderArgs("")
		if args[0] != "--format" || !strings.Contains(args[1], "avc1") || slices.Contains(args, "preset") {
			t.Fatalf("incorrect iOS preset: %q", args)
		}
	}
}

func TestDownloaderArguments(t *testing.T) {
	capture := stubDownloader(t)
	filename := filepath.Join(filepath.Dir(capture), "cookies.txt")
	if err := os.WriteFile(filename, []byte(testCookies), 0600); err != nil {
		t.Fatal(err)
	}
	const proxy = "http://proxy.example:8080"
	t.Setenv("MR_PROXY", proxy)
	const mediaURL = "https://example.com/video?query=--exec=test&x=1"
	const format = "bestvideo[height<=720]+bestaudio/best"
	for _, tc := range []struct {
		name    string
		options map[string]string
		extra   []string
	}{
		{"long", map[string]string{"--format": format, "--format-sort": "res:720", "--no-playlist": ""}, []string{"--recode-video", "mp4", "--no-playlist"}},
		{"short", map[string]string{"-f": format, "-S": "res:720", "-I": "-2:-1", "--embed-thumbnail": "", "--add-metadata": ""}, []string{"--recode-video", "mp4", "--playlist-items=-2:-1", "--embed-metadata", "--embed-thumbnail"}},
		{"audio", map[string]string{"-f": format, "-S": "res:720", "-x": "", "--audio-format": "mp3", "--audio-quality": "192K", "--no-cookies": ""}, []string{"--extract-audio", "--audio-format", "mp3", "--audio-quality", "192K"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{"url": {mediaURL}}
			for key, value := range tc.options {
				query.Set(key, value)
			}
			req, err := parseDownloadRequest(query.Encode())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := downloadMedia(req); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(capture)
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
			want := []string{"--cookies", filename}
			if _, ok := tc.options["--no-cookies"]; ok {
				want = []string{"--no-cookies"}
			}
			want = append(want, "--proxy", proxy, "--format", format, "--format-sort", "res:720",
				"--merge-output-format", "mp4", "--trim-filenames", "100", "--restrict-filenames", "--write-info-json",
				"--output", getMediaDirectory(GetMD5Hash(mediaURL, tc.options))+"%(id)s.%(ext)s")
			want = append(want, tc.extra...)
			want = append(want, "--", mediaURL)
			if !slices.Equal(args, want) {
				t.Fatalf("got %q, want %q", args, want)
			}
		})
	}
}

func TestProxySelection(t *testing.T) {
	capture := stubDownloader(t)
	const approved = "http://proxy.example:8080"
	const query = "url=https://example.com&--proxy="
	t.Setenv("MR_PROXY", "http://default.example:8080")
	if _, err := parseDownloadRequest(query + approved); err == nil {
		t.Fatal("accepted proxy without explicit approval")
	}
	t.Setenv("MR_ALLOWED_PROXIES", "socks5://proxy.example:1080, "+approved+",http://user:secret@example.com")
	for _, address := range []string{"", "http://proxy.example:80", "https://proxy.example:8080", "http://proxy.example:8080@other.example", approved + "/other", "http://user:secret@example.com"} {
		if _, err := parseDownloadRequest(query + url.QueryEscape(address)); err == nil {
			t.Fatalf("accepted invalid proxy %q", address)
		}
	}
	req, err := parseDownloadRequest(query + url.QueryEscape(approved))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := downloadMedia(req); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(string(data), "\x00")
	if len(args) < 2 || args[0] != "--proxy" || args[1] != approved || slices.Contains(args[2:], "--proxy") {
		t.Fatalf("expected exactly one approved proxy: %q", args)
	}
	t.Setenv("MR_ALLOWED_PROXIES", "")
	if _, err := downloadMedia(req); err == nil {
		t.Fatal("proxy approval was not checked before execution")
	}
}

func TestExistingDownloads(t *testing.T) {
	capture := stubDownloader(t)
	originalDir := downloadDir
	downloadDir = t.TempDir() + "/"
	t.Cleanup(func() { downloadDir = originalDir })
	const input = "www.example.com/video"
	id := GetMD5Hash(input, map[string]string{"-f": "best", "--no-playlist": ""})
	if err := os.Mkdir(getMediaDirectory(id), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(getMediaDirectory(id)+"video.mp4", []byte("cached video"), 0600); err != nil {
		t.Fatal(err)
	}
	for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
		r := httptest.NewRequest(http.MethodGet, path+"?url="+input+"&-f=best&--no-playlist", nil)
		w := httptest.NewRecorder()
		handler(w, r)
		if w.Code != http.StatusOK || (path == "/api/download" && w.Body.String() != "cached video") || (path == "/fetch" && !strings.Contains(w.Body.String(), id)) {
			t.Fatalf("%s failed to return cached media: %d", path, w.Code)
		}
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("cached media was downloaded again")
	}
}
