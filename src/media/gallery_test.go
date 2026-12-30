package media

import (
	"archive/zip"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const galleryJSON = `[{"data":{"children":[{"data":{
	"title":"Two photos & a story",
	"gallery_data":{"items":[{"media_id":"b"},{"media_id":"a"}]},
	"media_metadata":{
		"a":{"s":{"gif":"https://preview.redd.it/second.gif?width=640&amp;s=signed","u":"https://i.redd.it/still.jpg"}},
		"b":{"s":{"u":"https://i.redd.it/first.png"}}
	}
}}]}}]`

func stubGallery(t *testing.T) [][]byte {
	t.Helper()
	stubDownloader(t)
	images := [][]byte{imageFixture(t, "png"), imageFixture(t, "gif")}
	writeTestFile(t, "post", galleryJSON)
	writeTestFile(t, "first", string(images[0]))
	writeTestFile(t, "second", string(images[1]))
	writeTestTool(t, "yt-dlp", outputScript+`
echo "ERROR: Unsupported URL: https://www.reddit.com/gallery/xyz123" >&2
echo partial > "$dir/wrong.mp4"
exit 1
`)
	writeTestTool(t, "curl", `#!/bin/sh
printf '%s\n' "$@" >> curl-args
while [ "$1" != "--output" ]; do
  [ "$#" -gt 0 ] || exit 2
  shift
done
out="$2"
for link do :; done
case "$link" in
  'https://www.reddit.com/comments/xyz123/.json?raw_json=1&limit=1') /bin/cat post > "$out";;
  'https://i.redd.it/first.png') /bin/cat first > "$out";;
  'https://preview.redd.it/second.gif?width=640&s=signed') /bin/cat second > "$out";;
  *) exit 3;;
esac
`)
	return images
}

func TestGalleryDownload(t *testing.T) {
	for _, source := range []string{"https://www.reddit.com/gallery/xyz123", "https://www.reddit.com/r/pics/comments/xyz123/a_post/", "https://redd.it/xyz123"} {
		t.Run(source, func(t *testing.T) {
			images := stubGallery(t)
			writeTestFile(t, "cookies.txt", testCookies)
			t.Setenv("MR_PROXY", "http://proxy.example:3128")
			query := "url=" + url.QueryEscape(source)
			request := func(options string) *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?"+query+options, nil))
				return w
			}
			w := request("")
			if w.Code != 200 || w.Header().Get("Content-Type") != "application/zip" {
				t.Fatalf("archive: %d %v", w.Code, w.Header())
			}
			z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
			if err != nil || len(z.File) != 2 {
				t.Fatalf("bad archive: %v", err)
			}
			for i, f := range z.File {
				item, err := f.Open()
				if err != nil {
					t.Fatal(err)
				}
				got, err := io.ReadAll(item)
				_ = item.Close()
				if err != nil || !bytes.Equal(got, images[i]) {
					t.Fatalf("image %d missing or out of order", i+1)
				}
			}
			req, err := parseDownloadRequest(query)
			if err != nil {
				t.Fatal(err)
			}
			w = httptest.NewRecorder()
			ServeMedia(w, httptest.NewRequest("GET", "/download?id="+req.id+"&item=2&inline=1", nil))
			if !bytes.Equal(w.Body.Bytes(), images[1]) || w.Header().Get("Content-Type") != "image/gif" {
				t.Fatal("wrong inline item")
			}
			if got := request("&item=1"); !bytes.Equal(got.Body.Bytes(), images[0]) {
				t.Fatal("wrong API item")
			}
			for _, bad := range []string{"0", "-1", "3", "../../post"} {
				if got := request("&item=" + bad); got.Code != http.StatusBadRequest {
					t.Errorf("accepted item %q", bad)
				}
			}
			w = httptest.NewRecorder()
			FetchMedia(w, httptest.NewRequest("GET", "/fetch?"+query, nil))
			page := w.Body.String()
			for _, want := range []string{"Two photos &amp; a story", "item=1", "item=2", "Download ZIP"} {
				if !strings.Contains(page, want) {
					t.Errorf("missing %q", want)
				}
			}
			if strings.Count(page, "class=\"media-card\"") != 1 || strings.Contains(page, "signed") {
				t.Fatal("wrong gallery grouping or leaked source")
			}
			args, err := os.ReadFile("curl-args")
			if err != nil || strings.Count(string(args), "--cookie\n") != 3 || strings.Count(string(args), "--proxy\n") != 3 {
				t.Fatal("proxy, cookie or cache not respected")
			}
			if got := request("&preset=ios"); !bytes.Equal(got.Body.Bytes(), images[0]) {
				t.Fatal("iOS shortcut must receive the first image")
			}
			if got := request("&preset=ios&archive=zip"); got.Header().Get("Content-Type") != "application/zip" {
				t.Fatal("missing explicit archive")
			}
			cleanupExpired(t.Context(), time.Now().Add(48*time.Hour), 24*time.Hour)
			if files, err := os.ReadDir(downloadDir); err != nil || len(files) != 0 {
				t.Fatal("gallery or metadata survived cleanup")
			}
		})
	}
}

func TestGalleryFailureLeavesNoCache(t *testing.T) {
	stubGallery(t)
	writeTestFile(t, "second", "not an image")
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?url=https://reddit.com/gallery/xyz123", nil))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "Image 2 of 2") {
		t.Fatalf("unexpected result: %d", w.Code)
	}
	if entries, err := os.ReadDir(downloadDir); err != nil || len(entries) != 0 {
		t.Fatal("partial output became visible")
	}
	for _, link := range []string{"https://elsewhere.invalid/a.png", "http://i.redd.it/a.png", "file:///a.png", "https://i.redd.it:8443/a.png"} {
		if _, _, err := parseGallery([]byte(strings.ReplaceAll(galleryJSON, "https://i.redd.it/first.png", link))); err == nil {
			t.Errorf("accepted %s", link)
		}
	}
}
