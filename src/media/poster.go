package media

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"
)

// Keep previews out of download folders. Writing a thumbnail there would
// change the download's age for both sorting and retention.
type cachedPoster struct {
	file os.FileInfo
	data []byte
	used time.Time
}

var (
	posterSlots = semaphore.NewWeighted(2)
	posterJobs  singleflight.Group
	posterMu    sync.Mutex
	posters     = make(map[string]cachedPoster)
)

func loadPoster(ctx context.Context, filename string) ([]byte, error) {
	info, err := os.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	posterMu.Lock()
	p, ok := posters[filename]
	if ok && os.SameFile(p.file, info) && p.file.Size() == info.Size() && p.file.ModTime().Equal(info.ModTime()) {
		p.used = time.Now()
		posters[filename] = p
		posterMu.Unlock()
		return p.data, nil
	}
	posterMu.Unlock()
	if err := posterSlots.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer posterSlots.Release(1)
	cmd := mediaCommand(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-threads", "1", "-filter_threads", "1", "-i", filename, "-frames:v", "1", "-an", "-vf", "scale=640:360:force_original_aspect_ratio=decrease",
		"-threads", "1", "-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	data, err := cmd.Output()
	if err != nil || http.DetectContentType(data) != "image/jpeg" {
		return nil, errors.New("could not generate a video preview")
	}
	// At most 16 MiB of JPEG buffers, evicting the least recently used.
	if cap(data) <= 128<<10 {
		posterMu.Lock()
		defer posterMu.Unlock()
		if len(posters) >= 128 {
			var oldest string
			for name, candidate := range posters {
				if oldest == "" || candidate.used.Before(posters[oldest].used) {
					oldest = name
				}
			}
			delete(posters, oldest)
		}
		posters[filename] = cachedPoster{info, data, time.Now()}
	}
	return data, nil
}

func servePoster(w http.ResponseWriter, r *http.Request, file Media) {
	if file.IsImage() || file.IsAudio() {
		http.NotFound(w, r)
		return
	}
	filename := filepath.Join(getMediaDirectory(file.Id), file.Name)
	value, err, _ := posterJobs.Do(filename, func() (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		return loadPoster(ctx, filename)
	})
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "preview.jpg", time.Time{}, bytes.NewReader(value.([]byte)))
}
