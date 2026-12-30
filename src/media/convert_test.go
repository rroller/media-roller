package media

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func postConversion(form string, stream bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/media/convert", strings.NewReader(form))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if stream {
		r.Header.Set("Accept", "application/x-ndjson")
	}
	w := httptest.NewRecorder()
	ConvertMedia(w, r)
	return w
}

func TestRejectSavedConversion(t *testing.T) {
	capture := stubDownloader(t)
	writeTestTool(t, "ffmpeg", "#!/bin/sh\necho invoked > ffmpeg-called\n")
	dir := getMediaDirectory("video")
	writeTestFile(t, dir+"one.mp4", "movie")
	writeTestFile(t, getMediaDirectory("image")+"image.jpg", "image")
	writeTestFile(t, getMediaDirectory("audio")+"track.wav", "sound")
	if err := os.Symlink(dir, filepath.Join(downloadDir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{
		"id=../video&preset=ios", "id=link&preset=ios", "id=missing&preset=ios",
		"id=video&item=2&preset=ios", "id=video&item=-1&preset=ios",
		"id=video&preset=ios&preset=mp3", "id=video&preset=auto", "id=video&preset=original",
		"id=video&preset=gif&duration=0", "id=video&preset=gif&start=-1",
		"id=video&preset=ios&url=https://example.com", "id=video&preset=ios&--format=test",
		"id=image&preset=mp3", "id=audio&preset=messaging",
	} {
		if w := postConversion(form, true); w.Code != 400 && w.Code != 404 {
			t.Errorf("accepted %q", form)
		}
	}
	for _, file := range []string{capture, "ffmpeg-called"} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal("invalid input started a tool")
		}
	}
}

func TestConvertSavedPlaylistItem(t *testing.T) {
	capture := stubDownloader(t)
	dir := getMediaDirectory("collection")
	writeTestFile(t, dir+"one.mp4", "first")
	writeTestFile(t, dir+"two.wav", "second")
	writeTestFile(t, dir+"two.info.json", `{"title":"Birds","webpage_url":"https://example.com/post?secret=private"}`)
	writeTestTool(t, "ffmpeg", `#!/bin/sh
echo run >> calls
while [ "$1" != "-i" ]; do shift; done
input=$2
for output do :; done
/bin/cat "$input" > "$output"
`)
	const form = "id=collection&item=2&preset=mp3"
	w := postConversion(form, true)
	dec := json.NewDecoder(w.Body)
	var event progressEvent
	for dec.More() {
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
	}
	if event.Stage != "completed" || !strings.Contains(event.HTML, "MP3 · Birds") || strings.Contains(event.HTML, "secret") || !strings.Contains(event.HTML, "<audio controls") {
		t.Fatalf("unexpected result %+v", event)
	}
	if w := postConversion(form, false); !strings.Contains(w.Body.String(), "MP3 · Birds") {
		t.Fatal("ordinary form response missing result")
	}
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "run\n" {
		t.Fatal("did not reuse converted file")
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("conversion used yt-dlp")
	}
	parsed, _ := url.ParseQuery(form)
	req, err := savedRequest(parsed)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{getMediaDirectory(req.id) + "two.mp3", dir + "two.wav"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "second" {
			t.Fatalf("wrong output or input %s: %v", path, err)
		}
	}
	writeTestFile(t, dir+"two.wav", "changed file")
	replaced, err := savedRequest(parsed)
	if err != nil || replaced.id == req.id {
		t.Fatal("changed file reused conversion")
	}
}

func TestSavedVideoPresetsWithFFmpeg(t *testing.T) {
	requireFFmpeg(t)
	testDownloadDir(t)
	dir := getMediaDirectory("movie")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	input := filepath.Join(dir, "movie.mkv")
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=12:d=2", "-f", "lavfi", "-i", "anullsrc=d=2", "-c:v", "mpeg4", "-c:a", "pcm_s16le", input}
	if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v %s", err, out)
	}
	before, err := os.ReadFile(input)
	if err != nil {
		t.Fatal(err)
	}
	for preset, ext := range map[string]string{"ios": ".mp4", "messaging": ".mp4", "mp3": ".mp3", "gif": ".gif", "data-saver": ".mp4"} {
		t.Run(preset, func(t *testing.T) {
			req, err := savedRequest(url.Values{"id": {"movie"}, "preset": {preset}, "duration": {"1"}})
			if err != nil {
				t.Fatal(err)
			}
			files, message, err := getMediaResults(req)
			if err != nil || len(files) != 1 || files[0].Name != "movie"+ext || files[0].Id == "movie" {
				t.Fatalf("conversion: %v %s %v", err, message, files)
			}
			out := filepath.Join(getMediaDirectory(req.id), files[0].Name)
			if data, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", out).Output(); err != nil || !strings.Contains(string(data), map[string]string{".mp4": "h264", ".mp3": "mp3", ".gif": "gif"}[ext]) {
				t.Fatalf("unexpected output %s: %v", data, err)
			}
			if data, err := os.ReadFile(input); err != nil || !bytes.Equal(data, before) {
				t.Fatal("modified original")
			}
		})
	}
	bad, err := savedRequest(url.Values{"id": {"movie"}, "preset": {"gif"}, "start": {"80"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := getMediaResults(bad); err == nil {
		t.Fatal("accepted empty clip")
	}
	if _, err := os.Stat(getMediaDirectory(bad.id)); !os.IsNotExist(err) {
		t.Fatal("published failed conversion")
	}
	if data, err := os.ReadFile(input); err != nil || !bytes.Equal(data, before) {
		t.Fatal("failed conversion modified original")
	}
}
