package media

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func queueTest(t *testing.T) {
	t.Helper()
	stubDownloader(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	setTestLimits(t, "1", "6s", "1")
	clearHistory := func() {
		queue.Lock()
		defer queue.Unlock()
		for _, job := range queue.recent {
			job.expiry.Stop()
		}
		queue.recent = nil
	}
	clearHistory()
	t.Cleanup(clearHistory)
}

func postQueue(action, token string) int {
	r := httptest.NewRequest("POST", "/queue", strings.NewReader("id="+token+"&action="+action))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	QueueAction(w, r)
	return w.Code
}

func TestQueueCancelAndRetry(t *testing.T) {
	queueTest(t)
	writeTestTool(t, "yt-dlp", outputScript+`
echo run >> calls
printf data > "$dir/video.mp4"
`)
	req, err := parseDownloadRequest("url=https://example.org/private?secret=123")
	if err != nil {
		t.Fatal(err)
	}
	if !limits.slots.TryAcquire(1) {
		t.Fatal("missing slot")
	}
	first := startDownload(req)
	token := first.entry.Token
	postQueue("cancel", token)
	<-first.done
	if !errors.Is(first.err, context.Canceled) || first.message != "Download canceled." {
		t.Fatalf("unexpected result %v %s", first.err, first.message)
	}
	if rows := queueSnapshot(); len(rows) != 1 || !rows[0].CanRetry || rows[0].Stage != "canceled" {
		t.Fatal("canceled job not available for retry")
	}
	postQueue("retry", token)
	postQueue("retry", token)
	postQueue("cancel", token)
	queue.Lock()
	retry := queue.active[req.id]
	queue.Unlock()
	limits.slots.Release(1)
	if retry == nil {
		t.Fatal("missing retry")
	}
	<-retry.done
	if retry.entry.Token == token || retry.err != nil {
		t.Fatalf("stale cancel affected retry: %v", retry.err)
	}
	cached := startDownload(req)
	<-cached.done
	if calls, err := os.ReadFile("calls"); err != nil || string(calls) != "run\n" {
		t.Fatal("expected exactly one transfer")
	}
	if rows := queueSnapshot(); len(rows) != 1 || rows[0].DownloadID != req.id || rows[0].CanRetry {
		t.Fatal("expected only the completed download")
	}
}

func TestQueueStopsRunningJob(t *testing.T) {
	queueTest(t)
	writeTestTool(t, "yt-dlp", outputScript+`
printf data > "$dir/video.mp4"
echo 'mr-download 25.7 65 1048576.8'
/bin/sleep 10
`)
	req, err := parseDownloadRequest("url=https://example.org/hidden-path?secret=123")
	if err != nil {
		t.Fatal(err)
	}
	job := startDownload(req)
	for deadline := time.Now().Add(3 * time.Second); job.progress.Load().Speed == 0 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	w := httptest.NewRecorder()
	QueueIndex(w, httptest.NewRequest("GET", "/queue", nil))
	postQueue("cancel", job.entry.Token)
	<-job.done
	if !errors.Is(job.err, context.Canceled) {
		t.Fatalf("active job: %v", job.err)
	}
	body := w.Body.String()
	for _, want := range []string{"example.org", "25%", "MiB/s", "1m5s left", "Cancel"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(body, "hidden-path") || strings.Contains(body, "secret") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("private request data exposed or cached")
	}
	if entries, err := os.ReadDir(downloadDir); err != nil || len(entries) != 0 {
		t.Fatal("canceled job left files behind")
	}
}

func TestQueueHistoryAndVisibility(t *testing.T) {
	queueTest(t)
	req := downloadRequest{mediaURL: "https://example.org/hidden?secret=1", proxy: "https://private:password@example.org"}
	for range historyLimit + 1 {
		job := &downloadJob{entry: newQueueEntry(req), err: errors.New("secret diagnostics"), message: "Try again."}
		job.finish(req)
	}
	if len(queueSnapshot()) != historyLimit {
		t.Fatal("unexpected queue history size")
	}
	w := httptest.NewRecorder()
	QueueIndex(w, httptest.NewRequest("GET", "/queue?partial=1", nil))
	body := w.Body.String()
	if !strings.Contains(body, "Try again.") || !strings.Contains(body, "Retry") || strings.Contains(body, "secret") || strings.Contains(body, "password") {
		t.Fatal("incorrect failure details")
	}
	if postQueue("unknown", "") == http.StatusSeeOther {
		t.Fatal("accepted unknown action")
	}
	t.Setenv("MR_MEDIA_LIST_ENABLED", "false")
	w = httptest.NewRecorder()
	QueueIndex(w, httptest.NewRequest("GET", "/queue", nil))
	if w.Code != http.StatusNotFound || postQueue("retry", queueSnapshot()[0].Token) != http.StatusNotFound {
		t.Fatal("queue should be disabled")
	}
	w = httptest.NewRecorder()
	Index(w, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(w.Body.String(), "/queue") {
		t.Fatal("queue link visible")
	}
}
