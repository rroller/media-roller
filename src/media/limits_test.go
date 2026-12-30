package media

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func setTestLimits(t *testing.T, count, timeout, days string) {
	t.Helper()
	t.Setenv("MR_MAX_CONCURRENT_DOWNLOADS", count)
	t.Setenv("MR_DOWNLOAD_TIMEOUT", timeout)
	t.Setenv("MR_AUTO_DELETE_DAYS", days)
	old := limits
	limits = readDownloadLimits()
	t.Cleanup(func() { limits = old })
}

func TestDownloadSettings(t *testing.T) {
	for _, tc := range []struct {
		name, count, timeout, days string
		wantCount                  int64
		wantTimeout, wantRetention time.Duration
	}{
		{"defaults", "", "", "", 3, 30 * time.Minute, 0},
		{"configured", " 2 ", " 1h15m ", "7", 2, 75 * time.Minute, 7 * 24 * time.Hour},
		{"invalid", "lots", "30", "never", 3, 30 * time.Minute, 0},
		{"zero", "0", "0", "0", 3, 30 * time.Minute, 0},
		{"negative", "-2", "-5s", "-1", 3, 30 * time.Minute, 0},
		{"overflow", "99999999999999999999", "999999999999h", "106752", 3, 30 * time.Minute, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestLimits(t, tc.count, tc.timeout, tc.days)
			if limits.timeout != tc.wantTimeout || limits.retention != tc.wantRetention ||
				!limits.slots.TryAcquire(tc.wantCount) || limits.slots.TryAcquire(1) {
				t.Fatalf("unexpected download settings: %+v", limits)
			}
		})
	}
}

func TestFullQueueStillServesCache(t *testing.T) {
	capture := stubDownloader(t)
	setTestLimits(t, "1", "100ms", "0")
	if !limits.slots.TryAcquire(1) {
		t.Fatal("unable to occupy slot")
	}
	defer limits.slots.Release(1)
	const cached = "https://example.com/cached"
	writeTestFile(t, getMediaDirectory(GetMD5Hash(cached, nil))+"cached.mp4", "cached video")
	w := httptest.NewRecorder()
	FetchMediaApi(w, httptest.NewRequest(http.MethodGet, "/api/download?url="+cached, nil))
	if w.Code != http.StatusOK || w.Body.String() != "cached video" {
		t.Fatalf("cache hit blocked: %d %s", w.Code, w.Body.String())
	}
	for path, handler := range map[string]http.HandlerFunc{"/fetch": FetchMedia, "/api/download": FetchMediaApi} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodGet, path+"?url=https://example.com/new", nil))
		if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "waiting for a download slot") {
			t.Fatalf("%s returned %d %s", path, w.Code, w.Body.String())
		}
	}
	if _, err := os.Stat(capture); !os.IsNotExist(err) {
		t.Fatal("queued request launched a downloader")
	}
}

func TestTimedOutJobReleasesSlot(t *testing.T) {
	for _, tool := range []string{"yt-dlp", "ffprobe", "ffmpeg", "curl"} {
		t.Run(tool, func(t *testing.T) {
			stubDownloader(t)
			setTestLimits(t, "1", "300ms", "0")
			writeTestTool(t, "yt-dlp", outputScript+`printf 'video' > "$dir/clip.mp4"
`)
			writeTestTool(t, "ffprobe", "#!/bin/sh\necho '{}'\n")
			// Include a child that inherits stderr, just as yt-dlp's FFmpeg can.
			writeTestTool(t, tool, "#!/bin/sh\necho started > started\n/bin/sleep 10 &\nwait\n")
			target := "/api/download?url=https://example.com/video&preset=ios"
			if tool == "curl" {
				target = "/api/download?url=https://example.com/photo.jpg&preset=ios"
			}
			w := httptest.NewRecorder()
			start := time.Now()
			FetchMediaApi(w, httptest.NewRequest(http.MethodGet, target, nil))
			if time.Since(start) > 2*time.Second {
				t.Fatal("timed out process kept its pipes open")
			}
			if _, err := os.Stat("started"); err != nil {
				t.Fatalf("test did not reach %s: %v", tool, err)
			}
			if w.Code != http.StatusGatewayTimeout || !strings.Contains(w.Body.String(), "MR_DOWNLOAD_TIMEOUT") {
				t.Fatalf("got %d %s", w.Code, w.Body.String())
			}
			if entries, err := os.ReadDir(downloadDir); err != nil || len(entries) != 0 {
				t.Fatalf("timeout left files: %v %v", entries, err)
			}
			if !limits.slots.TryAcquire(1) {
				t.Fatal("slot leaked after timeout")
			}
			limits.slots.Release(1)
		})
	}
}

func TestQueuedDownloadStartsAfterConversion(t *testing.T) {
	stubDownloader(t)
	setTestLimits(t, "1", "5s", "0")
	writeTestTool(t, "yt-dlp", outputScript+`
echo start >> events
printf 'video' > "$dir/clip.mp4"
`)
	writeTestTool(t, "ffmpeg", `#!/bin/sh
echo converting >> events
for output do :; done
while [ ! -f proceed ]; do /bin/sleep 0.01; done
printf 'converted' > "$output"
echo done >> events
`)
	start := func(query string) <-chan int {
		done := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			FetchMediaApi(w, httptest.NewRequest(http.MethodGet, "/api/download?url=https://example.com/"+query, nil))
			done <- w.Code
		}()
		return done
	}
	first := start("first&preset=ios")
	deadline := time.Now().Add(4 * time.Second)
	for {
		data, _ := os.ReadFile("events")
		if strings.Contains(string(data), "converting") {
			break
		}
		if time.Now().After(deadline) {
			<-first
			t.Fatal("conversion did not start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if limits.slots.TryAcquire(1) {
		limits.slots.Release(1)
		t.Error("released the download slot before conversion finished")
	}
	second := start("second")
	writeTestFile(t, "proceed", "ready")
	a, b := <-first, <-second
	data, err := os.ReadFile("events")
	if a != 200 || b != 200 || err != nil || string(data) != "start\nconverting\ndone\nstart\n" {
		t.Fatalf("statuses %d %d, events %q, error %v", a, b, data, err)
	}
}
