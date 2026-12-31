package media

import (
	"bytes"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrimRequest(t *testing.T) {
	testDownloadDir(t)
	writeTestFile(t, getMediaDirectory("set")+"a.mp4", "first")
	writeTestFile(t, getMediaDirectory("set")+"b.mp4", "second")
	writeTestFile(t, getMediaDirectory("set")+"c.wav", "audio")
	const prefix = "id=set&preset=trim&"
	for _, args := range []string{"", "start=1", "end=3", "start=-1&end=3", "start=NaN&end=4", "start=1&end=Infinity", "start=1&end=1", "start=2&end=1", "start=0.1234&end=1", "start=0&end=1&duration=1", "start=1&end=3&end=4", "item=3&start=1&end=3"} {
		if w := postConversion(prefix+args, false); w.Code != 400 {
			t.Errorf("accepted %q", args)
		}
	}
	parse := func(args string) downloadRequest {
		t.Helper()
		form, _ := url.ParseQuery(prefix + args)
		req, err := savedRequest(form)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	key := parse("start=1.25&end=2").id
	if key != parse("start=1.250&end=2.0").id || key == parse("start=1&end=2").id || key == parse("start=1.25&end=3").id || key == parse("item=2&start=1.25&end=2").id {
		t.Fatal("clip identity must include the item and normalized start and end")
	}
}

func TestAccurateTrim(t *testing.T) {
	requireFFmpeg(t)
	for _, kind := range []string{"silent", "audio"} {
		t.Run(kind, func(t *testing.T) {
			testDownloadDir(t)
			dir := getMediaDirectory("video")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(dir, "movie.mp4")
			args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=24:d=4"}
			if kind == "audio" {
				args = append(args, "-f", "lavfi", "-i", "anullsrc=d=4", "-c:a", "aac")
			}
			args = append(args, "-c:v", "libx264", "-g", "100", input)
			if out, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
				t.Fatalf("fixture %v %s", err, out)
			}
			before, err := os.ReadFile(input)
			if err != nil {
				t.Fatal(err)
			}
			params := url.Values{"id": {"video"}, "preset": {"trim"}, "start": {"1.25"}, "end": {"3.75"}}
			req, err := savedRequest(params)
			if err != nil {
				t.Fatal(err)
			}
			files, message, err := getMediaResults(req)
			if err != nil || len(files) != 1 || files[0].Name != "movie-clip.mp4" {
				t.Fatalf("trim %v %s %v", err, message, files)
			}
			path := filepath.Join(getMediaDirectory(req.id), files[0].Name)
			length, err := mediaDuration(t.Context(), path)
			if err != nil || length < 2.45 || length > 2.55 {
				t.Fatalf("got %fs %v", length, err)
			}
			plan := planIOS(t.Context(), path)
			if !plan.skip || plan.copyAudio != (kind == "audio") {
				t.Fatalf("unexpected MP4 streams %+v", plan)
			}
			params.Set("end", "10")
			bad, err := savedRequest(params)
			if err != nil {
				t.Fatal(err)
			}
			if _, msg, err := getMediaResults(bad); err == nil || !strings.Contains(msg, "inside") {
				t.Fatalf("out of bounds %s %v", msg, err)
			}
			if _, err := os.Stat(getMediaDirectory(bad.id)); !os.IsNotExist(err) {
				t.Fatal("published failed trim")
			}
			if after, err := os.ReadFile(input); err != nil || !bytes.Equal(before, after) {
				t.Fatal("modified source")
			}
		})
	}
}
