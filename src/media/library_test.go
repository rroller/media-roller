package media

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLibraryMetadata(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	older := getMediaDirectory("old")
	writeTestFile(t, older+"first.mp4", "video")
	writeTestFile(t, older+"first.info.json", `{"title":"Birds <script>bad()</script>","webpage_url":"https://www.youtube.com/watch?v=bird&token=SECRET#private"}`)
	setModified(t, older, time.Now().Add(-24*time.Hour))
	newer := getMediaDirectory("new")
	writeTestFile(t, newer+"new.jpg", "photo")
	if err := saveDetails(newer, "https://example.com/lake.jpg?key=SECRET", ""); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(filepath.Join(newer, detailsName))
	if err != nil || strings.Contains(string(saved), "SECRET") {
		t.Fatal("source credentials persisted")
	}
	w := httptest.NewRecorder()
	Index(w, httptest.NewRequest("GET", "/", nil))
	body := w.Body.String()
	for _, want := range []string{"Birds &lt;script&gt;", "https://www.youtube.com/watch?v=bird", "lake.jpg", "poster=1", "<time datetime=", "5 B"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Index(body, "lake.jpg") > strings.Index(body, "Birds") || strings.Contains(body, "SECRET") || strings.Contains(body, "<script>bad") {
		t.Fatal("unsafe metadata or incorrect order")
	}
	for _, link := range []string{"javascript:bad()", "https://user:pass@example.com/", "file:///etc/hosts", "//example.com/"} {
		if sourceLink(link) != "" {
			t.Errorf("accepted %q", link)
		}
	}
}

func TestMP3Preset(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", `#!/bin/sh
printf '%s\n' "$@" > args
`+outputScript+`
printf 'ID3audio' > "$dir/track.mp3"
`)
	const query = "url=https://example.com/video&preset=mp3"
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?"+query, nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "audio/mpeg" || w.Body.String() != "ID3audio" {
		t.Fatalf("unexpected response %d %v", w.Code, w.Header())
	}
	args, err := os.ReadFile("args")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--format\nbestaudio/best", "--extract-audio", "--audio-format\nmp3", "--\nhttps://example.com/video"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(string(args), "--recode-video") {
		t.Fatal("MP3 invoked video conversion")
	}
	w = httptest.NewRecorder()
	FetchMedia(w, httptest.NewRequest("GET", "/fetch?"+query, nil))
	if !strings.Contains(w.Body.String(), "<audio controls") || strings.Contains(w.Body.String(), "<video") {
		t.Fatal("expected an audio player")
	}
	for _, q := range []string{query + "&--audio-format=wav", query + "&--recode-video=mp4", "url=https://example.com/a.jpg&preset=mp3", "url=https://www.reddit.com/gallery/example&preset=mp3"} {
		w = httptest.NewRecorder()
		FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?"+q, nil))
		if w.Code != 400 {
			t.Errorf("accepted %q", q)
		}
	}
}
