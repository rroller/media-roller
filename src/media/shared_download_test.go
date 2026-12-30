package media

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentDownloads(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", outputScript+`
echo download >> calls
printf 'source' > "$dir/video.mp4"
`)
	// Missing ffprobe should use the full conversion fallback.
	writeTestTool(t, "ffmpeg", `#!/bin/sh
echo convert >> calls
for output do :; done
printf 'converted' > "$output"
`)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 24 {
		wg.Go(func() {
			<-start
			target := "/api/download?url=https://example.com/video"
			want := "source"
			if i%2 == 0 {
				target += "&preset=ios"
				want = "converted"
			}
			r := httptest.NewRequest(http.MethodGet, target, nil)
			w := httptest.NewRecorder()
			FetchMediaApi(w, r)
			if w.Code != http.StatusOK || w.Body.String() != want {
				t.Errorf("expected %s, got %d %q", want, w.Code, w.Body.String())
			}
		})
	}
	close(start)
	wg.Wait()
	calls, err := os.ReadFile("calls")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(calls), "download") != 2 || strings.Count(string(calls), "convert") != 1 {
		t.Fatalf("expected one download per preset and one conversion, got %s", calls)
	}
}

func TestFailedConversionCanRetry(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", outputScript+`
printf 'source' > "$dir/video.mp4"
`)
	writeTestTool(t, "ffprobe", "#!/bin/sh\necho invalid-json\n")
	writeTestTool(t, "ffmpeg", `#!/bin/sh
echo "$@" >> args
for output do :; done
printf 'converted' > "$output"
exit "$TEST_STATUS"
`)
	req, err := parseDownloadRequest("url=https://example.com/video&preset=ios")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_STATUS", "1")
	if _, message, err := getMediaResults(req); err == nil || !strings.Contains(message, "iOS-compatible") {
		t.Fatalf("expected iOS conversion error, got %s %v", message, err)
	}
	if files, err := getAllFilesForId(req.id); err != nil || len(files) != 0 {
		t.Fatalf("failed conversion reached cache: %v %v", files, err)
	}
	t.Setenv("TEST_STATUS", "0")
	files, _, err := getMediaResults(req)
	if err != nil || len(files) != 1 {
		t.Fatalf("retry failed: %v %v", files, err)
	}
	args, err := os.ReadFile("args")
	if err != nil || strings.Count(string(args), "-c:v libx264 -pix_fmt yuv420p -c:a aac") != 2 {
		t.Fatalf("expected full conversion after invalid probe: %s %v", args, err)
	}
}

func writeTestTool(t *testing.T, name, script string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
}
