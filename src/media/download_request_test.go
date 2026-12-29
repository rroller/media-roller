package media

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRejectDownloaderOptionsBeforeExecution(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	t.Setenv("TEST_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\ntouch \"$TEST_MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, option := range []string{
		"--exec", "--exec-before-download", "--output", "-o", "--paths", "-P",
		"--config-locations", "--cookies", "--cookies-from-browser", "--no-cookies",
		"--proxy", "--external-downloader", "--postprocessor-args", "--format=best",
	} {
		t.Run(option, func(t *testing.T) {
			args := map[string]string{option: "test-value"}
			if _, _, err := downloadMedia("https://example.com/video", args); err == nil {
				t.Fatal("downloadMedia accepted an unsupported option")
			}
			if _, _, err := getMediaResults("https://example.com/video", args); err == nil {
				t.Fatal("getMediaResults accepted an unsupported option")
			}
			for _, path := range []string{"/fetch", "/api/download"} {
				query := url.Values{"url": {"https://example.com/video"}, option: {"test-value"}}
				r := httptest.NewRequest(http.MethodGet, path+"?"+query.Encode(), nil)
				w := httptest.NewRecorder()
				if path == "/fetch" {
					FetchMedia(w, r)
				} else {
					FetchMediaApi(w, r)
				}
				if w.Code != http.StatusBadRequest {
					t.Fatalf("%s returned %d instead of 400", path, w.Code)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("rejected request launched the downloader")
			}
		})
	}
}

func TestRejectInvalidMediaURLs(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "executed")
	t.Setenv("TEST_MARKER", marker)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\ntouch \"$TEST_MARKER\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{
		"", "--exec=test-command", " --output=/tmp/unwanted ", "-o /tmp/unwanted https://example.com/video",
		"file:///etc/passwd", "ftp://example.com/video", "/tmp/video.mp4", "//example.com/video",
		"https:///missing-host", "http:--exec=test-command", "https://user:secret@example.com/video",
		"https://example.com/\x00video",
	} {
		t.Run(input, func(t *testing.T) {
			if _, _, err := downloadMedia(input, nil); err == nil {
				t.Fatal("downloadMedia accepted an invalid URL")
			}
			query := url.Values{"url": {input}}
			if _, _, err := getUrl(httptest.NewRequest(http.MethodGet, "/fetch?"+query.Encode(), nil)); err == nil {
				t.Fatal("getUrl accepted an invalid URL")
			}
		})
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("invalid URL launched the downloader")
	}
}

func TestRejectAmbiguousAndMalformedDownloadQueries(t *testing.T) {
	for _, query := range []string{
		"url=https://example.com/video&url=--exec=test",
		"url=https://example.com/video&preset=ios&preset=other",
		"url=https://example.com/video&--format=best&--format=worst",
		"url=https://example.com/video&--format=",
		"url=https://example.com/video&--format=%20--exec=test",
		"url=https://example.com/video&--format=best%00test",
		"url=https://example.com/video&preset=unknown",
		"url=https://example.com/video&--exec=%ZZ",
		"url=https://example.com/video&--exec=test;other=value",
	} {
		t.Run(query, func(t *testing.T) {
			if _, _, err := getUrl(httptest.NewRequest(http.MethodGet, "/fetch?"+query, nil)); err == nil {
				t.Fatal("accepted malformed or ambiguous download query")
			}
		})
	}
	if _, err := validateDownloadRequest("https://example.com/video", map[string]string{"--format": strings.Repeat("x", 4097)}); err == nil {
		t.Fatal("accepted oversized option")
	}
}

func TestAcceptSafeURLAndMediaOptions(t *testing.T) {
	for input, expected := range map[string]string{
		"https://example.com/video?x=1&y=2":      "https://example.com/video?x=1&y=2",
		"http://example.com/video":               "http://example.com/video",
		"www.example.com/video":                  "https://www.example.com/video",
		"Shared video https://example.com/video": "https://example.com/video",
	} {
		query := url.Values{"url": {input}, "preset": {"ios"}, "--format": {"best[ext=mp4]"}, "--format-sort": {"codec:h264"}}
		got, args, err := getUrl(httptest.NewRequest(http.MethodGet, "/fetch?"+query.Encode(), nil))
		if err != nil || got != expected || args["preset"] != "ios" || args["--format"] != "best[ext=mp4]" {
			t.Fatalf("safe input rejected or changed: %q %v %v", got, args, err)
		}
	}
}

func TestDownloaderUsesTerminatorAndServerConfiguration(t *testing.T) {
	dir := t.TempDir()
	capture := filepath.Join(dir, "args")
	t.Setenv("TEST_ARGUMENTS", capture)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("MR_COOKIES_DIR", dir)
	t.Setenv("MR_PROXY", "http://proxy.example:8080")
	if err := os.WriteFile(filepath.Join(dir, "cookies.txt"), []byte(testCookies), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte("#!/bin/sh\nprintf '%s\\000' \"$@\" > \"$TEST_ARGUMENTS\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	mediaURL := "https://example.com/video?query=--exec=test"
	_, _, err := downloadMedia(mediaURL, map[string]string{"--format": "best[ext=mp4]", "--format-sort": "codec:h264"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(capture)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != mediaURL {
		t.Fatalf("URL must follow an option terminator: %q", args)
	}
	options := make(map[string]string)
	for i := 0; i < len(args)-2; i++ {
		if strings.HasPrefix(args[i], "--") && i+1 < len(args)-2 {
			options[args[i]] = args[i+1]
		}
	}
	for key, value := range map[string]string{
		"--cookies": filepath.Join(dir, "cookies.txt"), "--proxy": "http://proxy.example:8080",
		"--format": "best[ext=mp4]", "--format-sort": "codec:h264",
		"--output": getMediaDirectory(GetMD5Hash(mediaURL, map[string]string{"--format": "best[ext=mp4]", "--format-sort": "codec:h264"})) + "%(id)s.%(ext)s",
	} {
		if options[key] != value {
			t.Fatalf("server-controlled or safe option %s changed: %q", key, options[key])
		}
	}
}
