package media

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIOSConversionPlan(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "ffprobe", "#!/bin/sh\nprintf '%s' \"$PROBE\"\n")
	const video = `{"codec_type":"video","codec_name":"h264","pix_fmt":"yuv420p","profile":"High","codec_tag_string":"avc1"}`
	const audio = `{"codec_type":"audio","codec_name":"aac","profile":"LC","codec_tag_string":"mp4a"}`
	const compatible = video + "," + audio
	writeTestFile(t, "fast.mp4", "\x00\x00\x00\x08ftyp\x00\x00\x00\x08moov\x00\x00\x00\x08mdat")
	writeTestFile(t, "slow.mp4", "\x00\x00\x00\x08ftyp\x00\x00\x00\x08mdat\x00\x00\x00\x08moov")
	for _, tc := range []struct {
		name, input, streams string
		want                 iosPlan
	}{
		{"compatible", "fast.mp4", compatible, iosPlan{true, true, true}},
		{"silent", "fast.mp4", video, iosPlan{true, false, true}},
		{"remux", "slow.mp4", compatible, iosPlan{true, true, false}},
		{"other container", "clip.mkv", compatible, iosPlan{true, true, false}},
		{"incompatible audio", "fast.mp4", strings.Replace(compatible, "aac", "opus", 1), iosPlan{true, false, false}},
		{"incompatible video", "fast.mp4", strings.Replace(compatible, "h264", "vp9", 1), iosPlan{false, true, false}},
		{"10-bit", "fast.mp4", strings.Replace(compatible, "yuv420p", "yuv420p10le", 1), iosPlan{false, true, false}},
		{"unknown", "fast.mp4", "", iosPlan{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PROBE", `{"format":{"tags":{"major_brand":"isom"}},"streams":[`+tc.streams+`]}`)
			if plan := planIOS(t.Context(), tc.input); plan != tc.want {
				t.Fatalf("got %+v, want %+v", plan, tc.want)
			}
		})
	}
}

func TestIOSPresetControlsConversion(t *testing.T) {
	for _, option := range []string{"", "&--recode-video=mp4"} {
		req, err := parseDownloadRequest("url=https://example.com/video&preset=ios" + option)
		if err != nil {
			t.Fatal(err)
		}
		args := req.downloaderArgs("", "", "downloads")
		if slices.Contains(args, "--recode-video") != (option != "") {
			t.Fatalf("unexpected yt-dlp conversion: %v", args)
		}
	}
}

// Exercise real codecs when installed. All input is synthesized locally.
func requireFFmpeg(t *testing.T) {
	t.Helper()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("%s unavailable", name)
		}
	}
	encoders, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output()
	if err != nil || !bytes.Contains(encoders, []byte("libx264 ")) {
		t.Skip("libx264 unavailable")
	}
}

func TestIOSWithFFmpeg(t *testing.T) {
	requireFFmpeg(t)
	for _, tc := range []struct {
		name, ext, video, audio string
		fast                    bool
		want                    iosPlan
	}{
		{"already compatible", "mp4", "libx264", "aac", true, iosPlan{true, true, true}},
		{"move index", "mp4", "libx264", "aac", false, iosPlan{true, true, false}},
		{"change audio", "mkv", "libx264", "pcm_s16le", false, iosPlan{true, false, false}},
		{"change video", "mp4", "mpeg4", "aac", true, iosPlan{false, true, false}},
		{"full conversion", "mkv", "mpeg4", "pcm_s16le", false, iosPlan{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			input := filepath.Join(dir, "clip."+tc.ext)
			args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x120:d=0.4", "-f", "lavfi", "-i", "sine=d=0.4", "-c:v", tc.video, "-pix_fmt", "yuv420p", "-c:a", tc.audio}
			if tc.fast {
				args = append(args, "-movflags", "+faststart")
			}
			if out, err := exec.Command("ffmpeg", append(args, input)...).CombinedOutput(); err != nil {
				t.Fatalf("generate fixture: %v %s", err, out)
			}
			if got := planIOS(t.Context(), input); got != tc.want {
				t.Fatalf("unexpected plan: %+v, want %+v", got, tc.want)
			}
			var video, audio []byte
			if tc.want.copyVideo {
				video = encodedStream(t, input, "0:v:0", "h264")
			}
			if tc.want.copyAudio {
				audio = encodedStream(t, input, "0:a:0", "adts")
			}
			before, err := os.Stat(input)
			if err != nil {
				t.Fatal(err)
			}
			if err := ensureIosCompatible(t.Context(), dir, "test"); err != nil {
				t.Fatal(err)
			}
			output := filepath.Join(dir, "clip.mp4")
			if !planIOS(t.Context(), output).skip {
				t.Fatal("output still requires conversion")
			}
			if video != nil && !bytes.Equal(video, encodedStream(t, output, "0:v:0", "h264")) {
				t.Fatal("compatible video was re-encoded")
			}
			if audio != nil && !bytes.Equal(audio, encodedStream(t, output, "0:a:0", "adts")) {
				t.Fatal("compatible audio was re-encoded")
			}
			after, err := os.Stat(output)
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(before, after) != tc.want.skip {
				t.Fatal("unexpected file replacement")
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatalf("unexpected conversion leftovers: %v %v", entries, err)
			}
		})
	}
}

func encodedStream(t *testing.T, path, stream, format string) []byte {
	t.Helper()
	data, err := exec.Command("ffmpeg", "-v", "error", "-i", path, "-map", stream, "-c", "copy", "-f", format, "pipe:1").Output()
	if err != nil || len(data) == 0 {
		t.Fatalf("unable to extract %s: %v", stream, err)
	}
	return data
}
