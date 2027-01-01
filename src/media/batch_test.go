package media

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBatchValidation(t *testing.T) {
	form := url.Values{"urls": {"https://example.org/1\r\n \nhttps://example.org/1\nhttps://example.org/2"}, "preset": {"ios"}, "quality": {"720"}}
	reqs, err := parseBatch(form)
	if err != nil || len(reqs) != 2 || reqs[1].preset != "ios" || reqs[1].quality != "720" {
		t.Fatalf("unexpected batch %v %v", reqs, err)
	}
	for _, input := range []string{"\n", "https://example.org/1\n--help", "file:///secret", "https://example.org/1 https://example.org/2", strings.Repeat("https://example.org/1\n", maxBatchLinks+1)} {
		form.Set("urls", input)
		if reqs, err := parseBatch(form); err == nil || len(reqs) != 0 {
			t.Fatal("expected invalid batch to fail atomically")
		}
	}
	form.Set("urls", "https://example.org/1")
	form.Set("--format", "bad")
	if _, err := parseBatch(form); err == nil {
		t.Fatal("accepted raw arguments")
	}
}

func TestBatchQueuesOnce(t *testing.T) {
	queueTest(t)
	writeTestTool(t, "yt-dlp", outputScript+"\nprintf 'video' > \"$dir/movie.mp4\"\n")
	post := func() int {
		r := httptest.NewRequest("POST", "/api/batch", strings.NewReader("urls=https://example.org/1%0Ahttps://example.org/2"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		Batch(w, r)
		return w.Code
	}
	if !limits.slots.TryAcquire(1) {
		t.Fatal("no slot")
	}
	first, second := post(), post()
	var jobs []*downloadJob
	queue.Lock()
	for _, job := range queue.active {
		jobs = append(jobs, job)
	}
	queue.Unlock()
	limits.slots.Release(1)
	for _, job := range jobs {
		<-job.done
		if job.err != nil {
			t.Error(job.err)
		}
	}
	if first != 202 || second != 202 || len(jobs) != 2 {
		t.Fatal("missing or duplicate jobs")
	}
	t.Setenv("MR_MEDIA_LIST_ENABLED", "false")
	if post() != 404 {
		t.Fatal("batch must respect hidden library")
	}
}
