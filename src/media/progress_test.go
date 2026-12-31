package media

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestProgressOutput(t *testing.T) {
	job := new(downloadJob)
	writer := &progressWriter{job: job}
	for _, chunk := range []string{strings.Repeat("x", 4096), "\nsecret\nmr-down", "load 42.9 8", "2\r\n"} {
		_, _ = writer.Write([]byte(chunk))
	}
	got := job.progress.Load()
	if got == nil || got.Stage != "downloading" || got.Percent == nil || *got.Percent != 42 || got.ETA == nil || *got.ETA != 82 {
		t.Fatalf("unexpected progress: %+v", got)
	}
	for _, input := range []string{"NA NA", "NaN -5", "150 secret", "-10 +Inf"} {
		writer.parse("mr-download " + input)
		if got := job.progress.Load(); got.Percent != nil || got.ETA != nil {
			t.Fatalf("invalid measurement for %q", input)
		}
	}
	writer.parse("mr-process VideoConvertor started")
	if got := job.progress.Load(); got.Stage != "converting" || got.Percent != nil || got.ETA != nil {
		t.Fatal("conversion should clear download measurements")
	}
}

func TestSharedProgressAfterDisconnect(t *testing.T) {
	stubDownloader(t)
	setTestLimits(t, "1", "5s", "1")
	writeTestTool(t, "yt-dlp", outputScript+`
echo run >> calls
echo 'mr-download 65 12'
printf 'video' > "$dir/movie.mp4"
`)
	const query = "url=https://example.com/watch"
	req, err := parseDownloadRequest(query)
	if err != nil {
		t.Fatal(err)
	}
	if !limits.slots.TryAcquire(1) {
		t.Fatal("expected a free slot")
	}
	job := startDownload(req)
	same := startDownload(req)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	streamProgress(w, httptest.NewRequestWithContext(ctx, "GET", "/fetch?"+query, nil), same)
	limits.slots.Release(1)
	select {
	case <-job.done:
	case <-time.After(6 * time.Second):
		t.Fatal("shared download did not finish")
	}
	if job != same || !strings.Contains(w.Body.String(), `"stage":"queued"`) || job.err != nil {
		t.Fatalf("lost shared job: %s %v", w.Body.String(), job.err)
	}
	queue.Lock()
	_, ok := queue.active[req.id]
	queue.Unlock()
	if ok {
		t.Fatal("completed job retained")
	}
	w = httptest.NewRecorder()
	streamProgress(w, httptest.NewRequest("GET", "/fetch?"+query, nil), job)
	if !strings.Contains(w.Body.String(), `"percent":65,"eta":12`) || !strings.Contains(w.Body.String(), `"stage":"completed"`) {
		t.Fatal("missing progress or completion")
	}
	api := httptest.NewRecorder()
	FetchMediaApi(api, httptest.NewRequest("GET", "/api/download?"+query, nil))
	if calls, err := os.ReadFile("calls"); err != nil || string(calls) != "run\n" || api.Body.String() != "video" {
		t.Fatal("expected the API to return the cached media")
	}
}

func TestProgressResponse(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", outputScript+`
echo 'sensitive stdout'
echo 'sensitive stderr' >&2
if [ "$FAIL" = 1 ]; then exit 1; fi
printf 'video' > "$dir/movie.mp4"
`)
	const target = "/fetch?url=https://example.com/post"
	for _, stage := range []string{"failed", "completed"} {
		if stage == "failed" {
			t.Setenv("FAIL", "1")
		} else {
			t.Setenv("FAIL", "0")
		}
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, target, nil)
		r.Header.Set("Accept", "application/x-ndjson")
		FetchMedia(w, r)
		if !w.Flushed || w.Header().Get("Content-Type") != "application/x-ndjson" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected stream headers: %v", w.Header())
		}
		if strings.Contains(w.Body.String(), "sensitive") {
			t.Fatal("raw output reached the client")
		}
		var last progressEvent
		for line := range strings.Lines(w.Body.String()) {
			last = progressEvent{}
			if err := json.Unmarshal([]byte(line), &last); err != nil {
				t.Fatal(err)
			}
		}
		if last.Stage != stage || (stage == "failed" && last.Message == "") || (stage == "completed" && !strings.Contains(last.HTML, "movie.mp4")) {
			t.Fatalf("unexpected final event: %+v", last)
		}
	}
	w := httptest.NewRecorder()
	FetchMedia(w, httptest.NewRequest(http.MethodGet, target, nil))
	if !strings.Contains(w.Body.String(), "<!doctype html>") || !strings.Contains(w.Body.String(), "movie.mp4") {
		t.Fatal("ordinary HTML fallback failed")
	}
}
