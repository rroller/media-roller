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
	testDownloadDir(t)
	dir := t.TempDir()
	t.Chdir(dir)
	capture := filepath.Join(dir, "args")
	t.Setenv("TEST_ARGUMENTS", capture)
	t.Setenv("PATH", dir)
	t.Setenv("MR_COOKIES_DIR", dir)
	t.Setenv("MR_PROXY", "")
	t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "")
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
		if _, err := new(downloadJob).downloadMedia(t.Context(), req, getMediaDirectory(req.id)); err == nil {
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
		if err != nil || req.mediaURL != expected || req.preset != "ios" || req.id != GetMD5Hash(strings.TrimPrefix(input, "Shared video\n"), map[string]string{"preset": "ios"}) {
			t.Fatalf("unexpected request for %q: %+v, %v", input, req, err)
		}
		args := req.downloaderArgs("", "", getMediaDirectory(req.id))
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
		{"long", map[string]string{"--format": format, "--format-sort": "res:720", "--no-playlist": ""}, []string{"--recode-video", "gif>gif/mp4", "--no-playlist"}},
		{"short", map[string]string{"-f": format, "-S": "res:720", "-I": "-2:-1", "--embed-thumbnail": "", "--add-metadata": ""}, []string{"--recode-video", "gif>gif/mp4", "--playlist-items=-2:-1", "--embed-metadata", "--embed-thumbnail"}},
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
			if _, err := new(downloadJob).downloadMedia(t.Context(), req, getMediaDirectory(req.id)); err != nil {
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
			want = append(want, progressArgs...)
			want = append(want, "--", mediaURL)
			if !slices.Equal(args, want) {
				t.Fatalf("got %q, want %q", args, want)
			}
		})
	}
}

func TestProxySelection(t *testing.T) {
	capture := stubDownloader(t)
	const server = "http://default.example:8080"
	const query = "url=https://example.com"
	const override = "&--proxy="
	t.Setenv("MR_PROXY", server)
	for _, setting := range []string{"", "false", "0", "invalid"} {
		t.Setenv("MR_ALLOW_PROXY_OVERRIDE", setting)
		if _, err := parseDownloadRequest(query + override + "http://proxy.example:8080"); err == nil {
			t.Fatalf("accepted proxy override with setting %q", setting)
		}
	}
	for _, tc := range []struct{ setting, address, want string }{
		{"false", "", server},
		{"true", "", server},
		{"true", "http://proxy.example:8080", "http://proxy.example:8080"},
		{"1", "socks5://user:pass@proxy.example:1080/", "socks5://user:pass@proxy.example:1080/"},
		{"true", "proxy.example:8080", "proxy.example:8080"},
	} {
		t.Setenv("MR_ALLOW_PROXY_OVERRIDE", tc.setting)
		raw := query
		if tc.address != "" {
			raw += override + url.QueryEscape(tc.address)
		}
		req, err := parseDownloadRequest(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := new(downloadJob).downloadMedia(t.Context(), req, getMediaDirectory(req.id)); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(capture)
		if err != nil {
			t.Fatal(err)
		}
		args := strings.Split(string(data), "\x00")
		if len(args) < 2 || args[0] != "--proxy" || args[1] != tc.want || slices.Contains(args[2:], "--proxy") {
			t.Fatal("expected exactly one proxy with correct precedence")
		}
		if tc.address != "" {
			t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "false")
			if _, err := new(downloadJob).downloadMedia(t.Context(), req, getMediaDirectory(req.id)); err == nil {
				t.Fatal("proxy setting was not checked before execution")
			}
		}
	}
	t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "true")
	for _, address := range []string{"", "--exec", " --output", "file:///tmp/path", "http://", "example.com\n", "http://example.com/path"} {
		if _, err := parseDownloadRequest(query + override + url.QueryEscape(address)); err == nil {
			t.Fatalf("accepted invalid proxy %q", address)
		}
	}
	for _, extra := range []string{"&--proxy=http://other.example", "&--exec=value", "&--output=value", "&--cookies=value"} {
		if _, err := parseDownloadRequest(query + override + "http://proxy.example" + extra); err == nil {
			t.Fatalf("enabling proxy overrides also allowed %q", extra)
		}
	}
}

func TestExistingDownloads(t *testing.T) {
	capture := stubDownloader(t)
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

func TestProxyOverrideHTTP(t *testing.T) {
	capture := stubDownloader(t)
	const proxy = "http://proxy.example:3128"
	for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
		query := url.Values{"url": {"https://example.com/video"}, "--proxy": {proxy}}
		r := httptest.NewRequest(http.MethodGet, path+"?"+query.Encode(), nil)
		t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "false")
		w := httptest.NewRecorder()
		handler(w, r)
		message := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(message, "MR_ALLOW_PROXY_OVERRIDE=true") ||
			!strings.Contains(message, "restart media-roller") || strings.Contains(message, proxy) {
			t.Fatalf("%s should explain how to enable --proxy, got %d %q", path, w.Code, message)
		}

		t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "true")
		handler(httptest.NewRecorder(), r)
		data, err := os.ReadFile(capture)
		if err != nil || !strings.HasPrefix(string(data), "--proxy\x00"+proxy+"\x00") {
			t.Fatalf("%s did not forward the enabled proxy override: %v", path, err)
		}
		if err := os.Remove(capture); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProxyCredentialsHiddenOnFailure(t *testing.T) {
	capture := stubDownloader(t)
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(filepath.Dir(capture), "yt-dlp"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "true")
	query := url.Values{"url": {"https://example.com/video"}, "--proxy": {"http://user:test-secret@proxy.example:8080"}}
	w := httptest.NewRecorder()
	FetchMedia(w, httptest.NewRequest(http.MethodGet, "/fetch?"+query.Encode(), nil))
	if strings.Contains(w.Body.String(), "test-secret") || !strings.Contains(w.Body.String(), "authenticated proxy") {
		t.Fatal("expected a generic proxy error without credentials")
	}
}

func TestBadOptionErrorsNameOnlyTheOption(t *testing.T) {
	stubDownloader(t)
	t.Setenv("MR_ALLOW_PROXY_OVERRIDE", "true")
	for _, option := range []string{
		"--merge-output-format", "--recode-video", "--audio-format", "--audio-quality",
		"--playlist-items", "-I", "--format", "-f", "--format-sort", "-S", "--proxy", "-x",
	} {
		query := url.Values{"url": {"https://example.com/video"}, option: {"--private-value"}}
		for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodGet, path+"?"+query.Encode(), nil))
			message := w.Body.String()
			if w.Code != http.StatusBadRequest || !strings.Contains(message, option) || strings.Contains(message, "private-value") {
				t.Errorf("%s should name %s without exposing its value, got %d %q", path, option, w.Code, message)
			}
		}
	}
}

func TestMuseShareUsesBrowserHTTP(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   bool
	}{
		{"muse.ai/share/m/Example123", true},
		{"https://MUSE.AI/share/m/Example123/?ref=test", true},
		{"https://www.muse.ai/share/m/Example123", true},
		{"https://muse.ai/share/m/", false},
		{"https://muse.ai/other", false},
		{"https://muse.ai.example.com/share/m/Example123", false},
		{"https://example.com/?next=https://muse.ai/share/m/Example123", false},
	} {
		for _, preset := range []string{"", "ios", "mp3"} {
			req, err := parseDownloadRequest("url=" + url.QueryEscape(tc.source) + "&preset=" + preset)
			if err != nil {
				t.Fatal(err)
			}
			args := req.downloaderArgs("", "", "downloads")
			if !slices.Equal(args[len(args)-2:], []string{"--", req.mediaURL}) {
				t.Fatalf("missing URL boundary for %s", tc.source)
			}
			i := slices.Index(args, "--extractor-args")
			if (i >= 0) != tc.want || (i >= 0 && args[i+1] != "generic:impersonate") {
				t.Errorf("%s preset %q: incorrect extractor options %q", tc.source, preset, args)
			}
		}
	}
}
