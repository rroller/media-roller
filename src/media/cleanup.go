package media

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

// Only generated cache directories are eligible, even if the download volume
// also contains other media or hidden work directories.
var cacheID = regexp.MustCompile("^[0-9a-f]{32}$").MatchString
var activityMu sync.Mutex
var readers = make(map[string]int)

// Hold the ID from cache lookup through the last byte of an HTTP response.
func holdDownload(id string) func() {
	if limits.retention == 0 {
		return func() {}
	}
	activityMu.Lock()
	readers[id]++
	activityMu.Unlock()
	return func() {
		activityMu.Lock()
		defer activityMu.Unlock()
		readers[id]--
		if readers[id] == 0 {
			delete(readers, id)
		}
	}
}

// RunCleanup checks for expired downloads at startup and every 24 hours.
func RunCleanup(ctx context.Context) {
	if limits.retention <= 0 {
		return
	}
	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		cleanupExpired(ctx, time.Now(), limits.retention)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func cleanupExpired(ctx context.Context, now time.Time, retention time.Duration) {
	if retention <= 0 || ctx.Err() != nil {
		return
	}
	entries, err := os.ReadDir(downloadDir)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		log.Warn().Err(err).Msg("Unable to scan downloads for cleanup")
		return
	}
	cutoff := now.Add(-retention)
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		id := entry.Name()
		if !entry.IsDir() || !cacheID(id) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := removeExpired(id, info, cutoff); err != nil && !os.IsNotExist(err) {
			log.Warn().Err(err).Str("id", id).Msg("Unable to clean up expired download")
		}
	}
}

func removeExpired(id string, original fs.FileInfo, cutoff time.Time) error {
	// Recheck age after acquiring the lock. yt-dlp can preserve the source
	// timestamp, so even an old video needs an old directory to qualify.
	activityMu.Lock()
	defer activityMu.Unlock()
	if readers[id] != 0 {
		return nil
	}
	path := filepath.Join(downloadDir, id)
	root, err := os.OpenRoot(path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(original, info) || !info.ModTime().Before(cutoff) {
		return nil
	}
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	hasMedia := false
	for _, file := range files {
		info, err := file.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			return nil
		}
		if isMediaFile(id, file.Name()) {
			if info.Size() == 0 {
				return nil
			}
			hasMedia = true
		} else if !strings.HasSuffix(file.Name(), ".info.json") {
			return nil
		}
	}
	if !hasMedia {
		return nil
	}
	// Never recursively remove unknown contents, even if files were added
	// after the scan.
	for _, file := range files {
		if err := root.Remove(file.Name()); err != nil {
			return err
		}
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	invalidateLibrary()
	log.Info().Str("id", id).Msg("Removed expired download")
	return nil
}
