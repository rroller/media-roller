package media

import (
	"bytes"
	"image/gif"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPresetRequests(t *testing.T) {
	parse := func(value string) downloadRequest {
		t.Helper()
		req, err := parseDownloadRequest("url=https://example.com/video&preset=" + value)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	for alias, name := range map[string]string{
		"auto": "", "iphone": "ios", "audio": "mp3", "datasaver": "data-saver",
		"GIF&start=00&duration=05": "gif", "auto&start=2&duration=3": "",
	} {
		if parse(alias) != parse(name) {
			t.Errorf("%q should reuse %q", alias, name)
		}
	}
	if parse("gif&start=2&duration=3").id == parse("gif&start=3&duration=2").id {
		t.Fatal("different clips share a cache entry")
	}
	ids := make(map[string]bool)
	for _, preset := range []string{"", "ios", "mp3", "original", "messaging", "gif", "data-saver"} {
		req := parse(preset)
		if ids[req.id] {
			t.Fatalf("%s shares a cached download", preset)
		}
		ids[req.id] = true
		args := req.downloaderArgs("", "", "downloads")
		if preset == "original" && (!slices.Contains(args, "bv*+ba/b/bv/ba") || slices.Contains(args, "--format-sort") ||
			slices.Contains(args, "--merge-output-format") || slices.Contains(args, "--recode-video")) {
			t.Errorf("unexpected original quality options %v", args)
		}
		if req.convertsVideo() && (!slices.Contains(args, "--no-playlist") || slices.Contains(args, "--recode-video")) {
			t.Errorf("unexpected conversion options %v", args)
		}
		if preset == "data-saver" && !slices.Contains(args, "res:480,codec:h264") {
			t.Errorf("missing smaller stream preference %v", args)
		}
	}
}

func TestInvalidPresetsBeforeDownload(t *testing.T) {
	capture := stubDownloader(t)
	for _, query := range []string{
		"gif&start=-1", "gif&start=86401", "gif&start=1&start=2", "gif&duration=NaN",
		"gif&duration=0", "gif&duration=16", "gif&duration=1&duration=2", "gif&start=--help",
		"messaging&-x", "data-saver&--recode-video=mov", "original&--audio-format=mp3",
		"gif&--merge-output-format=mkv", "messaging&url=https://example.com/file.jpg",
		"data-saver&url=https://www.reddit.com/gallery/example",
	} {
		if !strings.Contains(query, "&url=") {
			query += "&url=https://example.com/video"
		}
		w := httptest.NewRecorder()
		FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?preset="+query, nil))
		if w.Code != 400 {
			t.Errorf("unexpected code %d for %q", w.Code, query)
		}
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("invalid request reached downloader")
	}
}

func TestOversizeMessageNeverPublished(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", outputScript+"printf video > \"$dir/movie.mp4\"\n")
	writeTestTool(t, "ffprobe", "#!/bin/sh\necho 120\n")
	output := filepath.Join(t.TempDir(), "large.mp4")
	writeTestFile(t, output, "video")
	if err := os.Truncate(output, messageLimit); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OVERSIZE", output)
	writeTestTool(t, "ffmpeg", "#!/bin/sh\nfor arg do out=$arg; done\n/bin/ln \"$OVERSIZE\" \"$out\"\n")
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest("GET", "/api/download?preset=messaging&url=https://example.com/video", nil))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "25 MB") {
		t.Fatalf("expected size error, got %d %s", w.Code, w.Body.String())
	}
	if entries, err := os.ReadDir(downloadDir); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected leftovers %v %v", entries, err)
	}
}

func TestVideoPresetsWithFFmpeg(t *testing.T) {
	requireFFmpeg(t)
	for _, preset := range []string{"messaging", "data-saver", "gif&start=1&duration=1", "gif&start=10"} {
		t.Run(preset, func(t *testing.T) {
			req, err := parseDownloadRequest("url=https://example.com/video&preset=" + preset)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			input := filepath.Join(dir, "clip.mkv")
			args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=960x540:r=12:d=2"}
			if preset == "messaging" {
				args = append(args, "-f", "lavfi", "-i", "anullsrc=d=2")
			}
			if out, err := exec.Command("ffmpeg", append(args, "-c:v", "mpeg4", input)...).CombinedOutput(); err != nil {
				t.Fatalf("generate fixture: %v %s", err, out)
			}
			message, err := req.convertVideo(t.Context(), dir)
			if req.clipStart == 10 {
				if err == nil || !strings.Contains(message, "start time") {
					t.Fatal("expected out-of-range clip error")
				}
				return
			}
			if err != nil {
				t.Fatalf("%s: %v", message, err)
			}
			files, err := listMedia(dir, req.id)
			if err != nil || len(files) != 1 {
				t.Fatalf("unexpected files: %v %v", files, err)
			}
			path := filepath.Join(dir, files[0].Name)
			if req.preset == "gif" {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				clip, err := gif.DecodeAll(bytes.NewReader(data))
				if err != nil || clip.LoopCount != 0 || len(clip.Image) != 12 || clip.Config.Width != 480 {
					t.Fatalf("expected a looping one-second GIF: %v", err)
				}
				return
			}
			plan := planIOS(t.Context(), path)
			if !plan.skip || (preset == "messaging" && (!plan.copyAudio || files[0].SizeInBytes >= messageLimit)) {
				t.Fatalf("unexpected MP4 output: %+v %+v", plan, files)
			}
			if preset == "data-saver" {
				height, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "stream=height", "-of", "csv=p=0", path).Output()
				if err != nil || strings.TrimSpace(string(height)) != "480" {
					t.Fatalf("unexpected height %q: %v", height, err)
				}
			}
		})
	}
}

func TestGIFFormPreservesSelection(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", "#!/bin/sh\nexit 1\n")
	w := httptest.NewRecorder()
	FetchMedia(w, httptest.NewRequest("GET", "/fetch?preset=gif&start=12&duration=3&url=https://example.com/video", nil))
	for _, want := range []string{`value="gif" selected`, `name="start" min="0" max="86400" value="12"`, `name="duration" min="1" max="15" value="3"`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing form setting %s", want)
		}
	}
}
