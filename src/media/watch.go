package media

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A watch session contains only short-lived source references, never media.
// Clients can choose a track by index but cannot supply a relay destination.
type watchTrack struct {
	source   sourceFormat
	readyAt  time.Time
	Quality  int    `json:"quality"`
	Type     string `json:"type"`
	mu       sync.Mutex
	playlist []byte
	segments []string
}

type watchSession struct {
	ID     string        `json:"id"`
	Title  string        `json:"title"`
	Tracks []*watchTrack `json:"tracks"`
	ctx    context.Context
	cancel context.CancelFunc
	timer  *time.Timer
}

var watches = struct {
	sync.Mutex
	active map[string]*watchSession
}{active: make(map[string]*watchSession)}

const hlsType = "application/vnd.apple.mpegurl"

// yt-dlp can report fractional Unix seconds. A signed URL may reject
// requests made before this instant, even if extraction already succeeded.
func availableAt(timestamp float64) time.Time {
	if timestamp <= 0 {
		return time.Time{}
	}
	sec, fraction := math.Modf(timestamp)
	return time.Unix(int64(sec), int64(fraction*float64(time.Second)))
}

func watchTracks(info sourceInfo) []*watchTrack {
	if info.Live || bool(info.DRM) {
		return nil
	}
	var tracks []*watchTrack
	formats := info.Formats
	if len(formats) == 0 {
		formats = []sourceFormat{info.sourceFormat}
	}
	hasAudio := false
	for _, f := range formats {
		if f.Audio != "" && f.Audio != "none" {
			hasAudio = true
		}
	}
	// yt-dlp orders formats worst to best. Keep the best of each kind
	// at each resolution. Never present the silent half of an A/V pair.
	seen := make(map[string]bool)
	for _, f := range slices.Backward(formats) {
		if bool(f.DRM) || f.Video == "none" || f.Audio == "none" && hasAudio || !validStreamURL(f.URL) {
			continue
		}
		var kind string
		switch f.Protocol {
		case "http", "https":
			switch f.Ext {
			case "mp4":
				if f.Video != "" && f.Video != "unknown" && !strings.HasPrefix(f.Video, "avc") && !strings.HasPrefix(f.Video, "h264") {
					continue
				}
				kind = "video/mp4"
			case "webm":
				kind = "video/webm"
			}
		case "m3u8", "m3u8_native":
			kind = hlsType
		}
		if kind == "" {
			continue
		}
		readyAt := availableAt(f.ReadyAt)
		if f.ReadyAt == 0 {
			readyAt = availableAt(info.ReadyAt)
		}
		// Watch is for on-demand media. Do not tie up relay slots for
		// scheduled streams or unreasonable timestamps.
		if time.Until(readyAt) > time.Minute {
			continue
		}
		quality := f.resolution()
		key := kind + strconv.Itoa(quality)
		if seen[key] {
			continue
		}
		seen[key] = true
		if f.Headers == nil {
			f.Headers = info.Headers
		}
		tracks = append(tracks, &watchTrack{source: f, readyAt: readyAt, Quality: quality, Type: kind})
		if len(tracks) >= 32 {
			break
		}
	}
	return tracks
}

func storeWatch(s *watchSession) bool {
	watches.Lock()
	defer watches.Unlock()
	if len(watches.active) >= 32 {
		return false
	}
	s.ID = rand.Text()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	watches.active[s.ID] = s
	s.timer = time.AfterFunc(4*time.Hour, func() { closeWatch(s.ID) })
	return true
}

func closeWatch(id string) {
	watches.Lock()
	defer watches.Unlock()
	if s := watches.active[id]; s != nil {
		delete(watches.active, id)
		s.timer.Stop()
		s.cancel()
	}
}

func StartWatch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	req, err := previewRequest(w, r)
	if err != nil {
		http.Error(w, "Enter a valid video URL.", http.StatusBadRequest)
		return
	}
	if !limits.slots.TryAcquire(1) {
		http.Error(w, "All download slots are busy. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	defer limits.slots.Release(1)
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	info, err := inspectLink(ctx, req)
	if err != nil {
		http.Error(w, lookupMessage(err, "Unable to find a playable video at this link."), http.StatusUnprocessableEntity)
		return
	}
	s := &watchSession{Title: info.Title, Tracks: watchTracks(info)}
	if len(s.Tracks) == 0 {
		http.Error(w, "No browser-ready stream was found. Try downloading with the iPhone preset.", http.StatusUnprocessableEntity)
		return
	}
	if ctx.Err() != nil {
		return
	}
	if !storeWatch(s) {
		http.Error(w, "Too many players are open. Close a player and retry.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(s); err != nil {
		closeWatch(s.ID)
	}
}

func StopWatch(w http.ResponseWriter, r *http.Request) {
	closeWatch(r.URL.Query().Get("id"))
	w.WriteHeader(http.StatusNoContent)
}
