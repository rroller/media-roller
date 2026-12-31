package media

import (
	"cmp"
	"crypto/rand"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"media-roller/templates"

	"github.com/dustin/go-humanize"
)

// Keep request data separate from the snapshot passed to the template.
type queueEntry struct {
	Token, Source, Preset string
	Started               time.Time
	progressEvent
	DownloadID          string
	CanCancel, CanRetry bool
}

type recentJob struct {
	entry  queueEntry
	retry  *downloadRequest
	expiry *time.Timer
}

const historyLimit = 20

var queue = struct {
	sync.Mutex
	active map[string]*downloadJob
	recent []recentJob
}{active: make(map[string]*downloadJob)}

func newQueueEntry(req downloadRequest) queueEntry {
	source := "Saved media"
	if req.saved == nil {
		source = "Download"
		if u, err := url.Parse(req.mediaURL); err == nil && u.Hostname() != "" {
			source = u.Hostname()
		}
	}
	return queueEntry{Token: rand.Text(), Source: source, Preset: cmp.Or(req.preset, "auto"), Started: time.Now().UTC()}
}

func (job *downloadJob) finish(req downloadRequest) {
	queue.Lock()
	defer queue.Unlock()
	delete(queue.active, req.id)
	if job.stopping {
		job.message = "Download canceled."
	}
	if job.cached || !isMediaListEnabled() {
		return
	}
	entry := job.entry
	recent := recentJob{}
	if job.err == nil {
		entry.Stage = "completed"
		entry.DownloadID = req.id
	} else {
		entry.Stage = "failed"
		entry.Message = job.message
		if job.stopping {
			entry.Stage = "canceled"
			entry.Message = ""
		}
		entry.CanRetry = true
		recent.retry = &req
	}
	// A timer releases retry URLs and options even on an idle server.
	token := entry.Token
	recent.entry = entry
	recent.expiry = time.AfterFunc(30*time.Minute, func() {
		queue.Lock()
		defer queue.Unlock()
		removeRecent(token)
	})
	if len(queue.recent) == historyLimit {
		removeRecent(queue.recent[0].entry.Token)
	}
	queue.recent = append(queue.recent, recent)
}

// Called with the queue locked. A token identifies one attempt, even when
// multiple attempts share a download ID.
func removeRecent(token string) {
	for i, job := range queue.recent {
		if job.entry.Token == token {
			job.expiry.Stop()
			queue.recent = slices.Delete(queue.recent, i, i+1)
			return
		}
	}
}

func queueSnapshot() []queueEntry {
	queue.Lock()
	defer queue.Unlock()
	rows := make([]queueEntry, 0, len(queue.active)+len(queue.recent))
	for _, job := range queue.active {
		entry := job.entry
		entry.progressEvent = *job.progress.Load()
		entry.CanCancel = job.cancel != nil && !job.stopping
		if job.stopping {
			entry.progressEvent = progressEvent{Stage: "canceling"}
		}
		rows = append(rows, entry)
	}
	slices.SortFunc(rows, func(a, b queueEntry) int { return a.Started.Compare(b.Started) })
	for _, job := range slices.Backward(queue.recent) {
		rows = append(rows, job.entry)
	}
	return rows
}

var queueTmpl = template.Must(template.New("queue.html").Funcs(template.FuncMap{
	"rate":      func(n int64) string { return humanize.IBytes(uint64(n)) + "/s" },
	"remaining": func(n int) string { return (time.Duration(n) * time.Second).String() },
}).ParseFS(templates.Files, "media/queue.html"))

func QueueIndex(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isMediaListEnabled() {
		http.NotFound(w, r)
		return
	}
	name := "queue.html"
	if r.URL.Query().Get("partial") == "1" {
		name = "jobs"
	}
	_ = queueTmpl.ExecuteTemplate(w, name, queueSnapshot())
}

func QueueAction(w http.ResponseWriter, r *http.Request) {
	if !isMediaListEnabled() {
		http.NotFound(w, r)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid queue request.", http.StatusBadRequest)
		return
	}
	token := r.PostForm.Get("id")
	switch r.PostForm.Get("action") {
	case "cancel":
		queue.Lock()
		for _, job := range queue.active {
			if job.entry.Token == token && job.cancel != nil {
				job.stopping = true
				job.cancel()
				break
			}
		}
		queue.Unlock()
	case "retry":
		var retry *downloadRequest
		queue.Lock()
		for _, job := range queue.recent {
			if job.entry.Token == token && job.retry != nil {
				retry = job.retry
				removeRecent(token)
				break
			}
		}
		queue.Unlock()
		if retry != nil {
			startDownload(*retry)
		}
	default:
		http.Error(w, "Invalid queue action.", http.StatusBadRequest)
		return
	}
	// A stale action simply reloads the latest state.
	http.Redirect(w, r, "/queue", http.StatusSeeOther)
}
