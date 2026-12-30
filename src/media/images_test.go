package media

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func imageFixture(t *testing.T, kind string) []byte {
	t.Helper()
	var buf bytes.Buffer
	var err error
	palette := color.Palette{color.Black, color.White}
	first := image.NewPaletted(image.Rect(0, 0, 2, 2), palette)
	switch kind {
	case "gif":
		second := image.NewPaletted(first.Bounds(), palette)
		second.SetColorIndex(0, 0, 1)
		err = gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{5, 10}, LoopCount: 3})
	case "jpeg":
		err = jpeg.Encode(&buf, first, nil)
	case "png":
		err = png.Encode(&buf, first)
	case "webp":
		// A 4x4 solid blue WebP.
		data, decodeErr := base64.StdEncoding.DecodeString("UklGRjgAAABXRUJQVlA4ICwAAACQAQCdASoEAAQAAgA0JaACdLoAA5gA/vmTb/+QH/+QH/+QH/8gP+IXeyAwAA==")
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		return data
	default:
		t.Fatal("unknown test fixture")
	}
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func stubImageDownload(t *testing.T, data []byte) {
	t.Helper()
	stubDownloader(t)
	writeTestFile(t, "fixture", string(data))
	writeTestTool(t, "curl", `#!/bin/sh
printf '%s\n' "$@" >> curl-args
while [ "$1" != "--output" ]; do
  [ "$#" -gt 0 ] || exit 2
  shift
done
/bin/cat fixture > "$2"
`)
}

func TestImageDownloadAndPreview(t *testing.T) {
	for _, tc := range []struct{ format, source, ext string }{
		{"jpeg", "https://example.com/photo.JPEG?x=1&y=2", ".jpg"},
		{"png", "https://example.com/photo.jpg", ".png"},
		{"webp", "https://example.com/photo?format=webp", ".webp"},
		{"gif", "https://example.com/animation.gif", ".gif"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			data := imageFixture(t, tc.format)
			stubImageDownload(t, data)
			t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
			query := "preset=ios&url=" + url.QueryEscape(tc.source)
			req, err := parseDownloadRequest(query)
			if err != nil {
				t.Fatal(err)
			}
			w := httptest.NewRecorder()
			FetchMediaApi(w, httptest.NewRequest(http.MethodGet, "/api/download?"+query, nil))
			if w.Code != 200 || w.Header().Get("Content-Type") != "image/"+tc.format || !bytes.Equal(w.Body.Bytes(), data) {
				t.Fatalf("unexpected image response %d %s (%d bytes)", w.Code, w.Header().Get("Content-Type"), w.Body.Len())
			}
			if got := w.Header().Get("Content-Disposition"); got != `attachment; filename="`+req.id+tc.ext+`"` {
				t.Errorf("unexpected filename: %s", got)
			}
			if tc.format == "gif" {
				animation, err := gif.DecodeAll(bytes.NewReader(w.Body.Bytes()))
				if err != nil || len(animation.Image) != 2 || animation.Delay[1] != 10 || animation.LoopCount != 3 {
					t.Fatal("animation changed")
				}
			}
			if _, err := os.Stat("args"); !os.IsNotExist(err) {
				t.Fatal("direct image launched yt-dlp")
			}
			for target, handler := range map[string]http.HandlerFunc{"/": Index, "/fetch?" + query: FetchMedia} {
				preview := httptest.NewRecorder()
				handler(preview, httptest.NewRequest("GET", target, nil))
				html := preview.Body.String()
				if !strings.Contains(html, `<img src="/download?id=`+req.id+`&amp;inline=1"`) || strings.Contains(html, "<video") {
					t.Fatalf("unexpected preview: %s", html)
				}
			}
			inline := httptest.NewRecorder()
			ServeMedia(inline, httptest.NewRequest("GET", "/download?id="+req.id+"&inline=1", nil))
			if !bytes.Equal(inline.Body.Bytes(), data) || !strings.HasPrefix(inline.Header().Get("Content-Disposition"), "inline;") {
				t.Fatal("preview was not served inline")
			}
			args, err := os.ReadFile("curl-args")
			if err != nil || strings.Count(string(args), "--output\n") != 1 || !strings.HasSuffix(string(args), "--\n"+tc.source+"\n") {
				t.Fatalf("expected one fetch of the original link: %s %v", args, err)
			}
			cleanupExpired(t.Context(), time.Now().Add(48*time.Hour), 24*time.Hour)
			if _, err := os.Stat(getMediaDirectory(req.id)); !os.IsNotExist(err) {
				t.Fatal("expired image was not removed")
			}
		})
	}
}

func TestRedditImagePost(t *testing.T) {
	const direct = "https://i.redd.it/example.jpeg"
	const post = "https://www.reddit.com/r/baseball/comments/abc123/post/"
	wrapper := "https://www.reddit.com/media?url=" + url.QueryEscape(direct)
	for _, target := range []string{direct, wrapper} {
		t.Run(target, func(t *testing.T) {
			data := imageFixture(t, "jpeg")
			stubImageDownload(t, data)
			t.Setenv("MR_PROXY", "http://proxy.example:3128")
			t.Setenv("IMAGE_TARGET", target)
			writeTestFile(t, "cookies.txt", testCookies)
			writeTestTool(t, "yt-dlp", `#!/bin/sh
echo "ERROR: Unsupported URL: $IMAGE_TARGET" >&2
exit 1
`)
			w := httptest.NewRecorder()
			FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?url="+url.QueryEscape(post), nil))
			if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
				t.Fatalf("download failed: %d %q", w.Code, w.Body.String())
			}
			args, err := os.ReadFile("curl-args")
			if err != nil {
				t.Fatal(err)
			}
			cookieFile, err := filepath.Abs("cookies.txt")
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"--cookie\n" + cookieFile, "--proxy\nhttp://proxy.example:3128", "--referer\nhttps://www.reddit.com/", "--proto-redir\n=http,https", "--\n" + direct + "\n"} {
				if !strings.Contains(string(args), want) {
					t.Errorf("missing %q in %s", want, args)
				}
			}
		})
	}
}

func TestRejectNonImages(t *testing.T) {
	for _, kind := range []string{"jpeg", "png", "gif", "webp", "html"} {
		t.Run(kind, func(t *testing.T) {
			data := []byte("<html>not a photo</html>")
			if kind != "html" {
				data = imageFixture(t, kind)
				data = data[:len(data)-2]
			}
			stubImageDownload(t, data)
			writeTestFile(t, "cookies.txt", testCookies)
			w := httptest.NewRecorder()
			FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?url=https://example.com/animation.gif&--no-cookies", nil))
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "supported image") {
				t.Fatalf("invalid response %d", w.Code)
			}
			if files, err := os.ReadDir(downloadDir); err != nil || len(files) != 0 {
				t.Fatal("invalid image reached the library")
			}
			args, err := os.ReadFile("curl-args")
			if err != nil || strings.Contains(string(args), "--cookie") {
				t.Fatal("cookie opt-out ignored")
			}
		})
	}
}

func TestRedditFallbackOnlyUsesImageHosts(t *testing.T) {
	u, err := url.Parse("https://www.reddit.com/r/example/comments/abc123")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"https://i.redd.it.example.com/i.jpg", "https://i.redd.it@elsewhere.example/i.jpeg", "file:///image.jpg", "https://i.redd.it/video.mp4", "https://www.reddit.com/media?url=https://example.com/image.gif"} {
		if got := redditImageFallback(u, diagnosticTail("Unsupported URL: "+s)); got != "" {
			t.Errorf("accepted %s", got)
		}
	}
}

func TestDirectGIFBypassesOldConversion(t *testing.T) {
	const source = "https://example.com/animation.gif"
	data := imageFixture(t, "gif")
	stubImageDownload(t, data)
	oldID := GetMD5Hash(source, nil)
	oldPath := filepath.Join(getMediaDirectory(oldID), "broken.mp4")
	writeTestFile(t, oldPath, "old conversion")
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?url="+source, nil))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatal("did not fetch the original GIF")
	}
	if old, err := os.ReadFile(oldPath); err != nil || string(old) != "old conversion" {
		t.Fatal("previous download was modified")
	}
}

func TestExtractedGIFSkipsIOSConversion(t *testing.T) {
	stubDownloader(t)
	data := imageFixture(t, "gif")
	writeTestFile(t, "fixture", string(data))
	writeTestTool(t, "yt-dlp", outputScript+`/bin/cat fixture > "$dir/animation.gif"
`)
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?preset=ios&url=https://example.com/post", nil))
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), data) {
		t.Fatal("extracted GIF changed")
	}
}
