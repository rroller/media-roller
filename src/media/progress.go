package media

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// Only the latest snapshot is needed. A slow or disconnected browser must
// never block yt-dlp or cancel another client's download.
type progressEvent struct {
	Item    int    `json:"item,omitempty"`
	Total   int    `json:"total,omitempty"`
	Stage   string `json:"stage"`
	Percent *int   `json:"percent,omitempty"`
	ETA     *int   `json:"eta,omitempty"`
	Speed   int64  `json:"speed,omitempty"`
	HTML    string `json:"html,omitempty"`
	Message string `json:"message,omitempty"`
}

type downloadJob struct {
	entry queueEntry
	// Changes to cancel and stopping are serialized with queue actions.
	cancel       context.CancelFunc
	stopping     bool
	cached       bool
	galleryReady bool
	progress     atomic.Pointer[progressEvent]
	done         chan struct{}
	// Read these fields only after done closes.
	files   []Media
	message string
	title   string
	err     error
}

func startDownload(req downloadRequest) *downloadJob {
	queue.Lock()
	if active := queue.active[req.id]; active != nil {
		queue.Unlock()
		return active
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &downloadJob{done: make(chan struct{}), entry: newQueueEntry(req), cancel: cancel}
	job.update("queued")
	queue.active[req.id] = job
	queue.Unlock()
	release := holdDownload(req.id)
	releaseInput := func() {}
	if req.saved != nil {
		releaseInput = holdDownload(req.saved.file.Id)
	}
	go func() {
		defer cancel()
		defer release()
		defer releaseInput()
		job.files, job.message, job.err = job.loadOrDownload(ctx, req)
		job.finish(req)
		close(job.done)
	}()
	return job
}

func (job *downloadJob) update(stage string) {
	job.progress.Store(&progressEvent{Stage: stage})
}

var progressArgs = []string{
	"--newline", "--progress",
	"--progress-template", "download:mr-download %(progress._percent)s %(progress.eta)s %(progress.speed)s",
	"--progress-template", "postprocess:mr-process %(progress.postprocessor)s %(progress.status)s",
}

// yt-dlp output also contains arbitrary site text. Bound partial lines and
// accept only numeric fields and known stages, never forwarding raw output.
type progressWriter struct {
	job  *downloadJob
	line []byte
}

func (p *progressWriter) Write(data []byte) (int, error) {
	for _, b := range data {
		if b == '\n' {
			p.parse(string(p.line))
			p.line = p.line[:0]
		} else if len(p.line) < 256 {
			p.line = append(p.line, b)
		}
	}
	return len(data), nil
}

func (p *progressWriter) parse(line string) {
	fields := strings.Fields(line)
	if len(fields) < 3 || len(fields) > 4 {
		return
	}
	switch fields[0] {
	case "mr-process":
		if len(fields) == 3 && fields[2] == "started" {
			switch fields[1] {
			case "Merger", "VideoConvertor", "VideoRemuxer", "ExtractAudio", "FixupM4a", "FixupM3u8":
				p.job.update("converting")
			}
		}
	case "mr-download":
		event := &progressEvent{Stage: "downloading"}
		if n, err := strconv.ParseFloat(fields[1], 64); err == nil && n >= 0 && n <= 100 {
			value := int(n)
			event.Percent = &value
		}
		if n, err := strconv.Atoi(fields[2]); err == nil && n >= 0 {
			event.ETA = &n
		}
		if len(fields) == 4 {
			if n, err := strconv.ParseFloat(fields[3], 64); err == nil && n > 0 && n < 1<<63 {
				event.Speed = int64(n)
			}
		}
		p.job.progress.Store(event)
	}
}

func streamProgress(w http.ResponseWriter, r *http.Request, job *downloadJob) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	encoder := json.NewEncoder(w)
	controller := http.NewResponseController(w)
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	var previous *progressEvent
	var lastSent time.Time
	for {
		// Keep idle connections alive during long waits and conversions.
		if event := job.progress.Load(); event != previous || time.Since(lastSent) >= 15*time.Second {
			if err := encoder.Encode(event); err != nil || controller.Flush() != nil {
				return
			}
			previous, lastSent = event, time.Now()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-job.done:
			if job.err != nil {
				_ = encoder.Encode(progressEvent{Stage: "failed", Message: job.message})
				return
			}
			var html bytes.Buffer
			if err := fetchIndexTmpl.ExecuteTemplate(&html, "library", map[string]any{"cards": library(job.files)}); err != nil {
				_ = encoder.Encode(progressEvent{Stage: "failed", Message: "Could not display the download. Refresh to see the library."})
				return
			}
			_ = encoder.Encode(progressEvent{Stage: "completed", HTML: html.String()})
			return
		}
	}
}
