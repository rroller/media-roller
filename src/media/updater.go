package media

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

var cachedYtDlpVersion atomic.Value

const updateInterval = 12 * time.Hour

type updateStatus struct {
	Checking                         bool
	LastCheck, LastUpdate, NextCheck time.Time
	Result                           string
}

var nightly struct {
	sync.Mutex
	status updateStatus
}

func updatesEnabled() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("MR_YTDLP_AUTO_UPDATE")), "false")
}

func currentUpdateStatus() updateStatus {
	nightly.Lock()
	defer nightly.Unlock()
	return nightly.status
}

// Manual checks leave the startup-based schedule unchanged.
func RunYtDlpUpdater(ctx context.Context) {
	if !updatesEnabled() {
		return
	}
	log.Info().Msg("Checking for yt-dlp nightly updates on startup and every 12 hours")
	next := time.Now().UTC()
	ticker := time.NewTicker(updateInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		nightly.Lock()
		nightly.status.NextCheck = next.Add(updateInterval)
		nightly.Unlock()
		updateNightly(ctx)
		select {
		case <-ctx.Done():
			return
		case tick := <-ticker.C:
			next = tick.UTC()
		}
	}
}

// CheckNightly uses the same fixed, verified update path as the timer.
func CheckNightly(w http.ResponseWriter, r *http.Request) {
	if !updatesEnabled() {
		http.Error(w, "Nightly updates are disabled by MR_YTDLP_AUTO_UPDATE.", http.StatusForbidden)
		return
	}
	updateNightly(r.Context())
	http.Redirect(w, r, "/about", http.StatusSeeOther)
}

func updateNightly(ctx context.Context) {
	nightly.Lock()
	if nightly.status.Checking {
		nightly.Unlock()
		return
	}
	nightly.status.Checking = true
	nightly.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	before, _ := cachedYtDlpVersion.Load().(string)
	result := "Check failed. See the server log."
	updated := false
	if err := mediaCommand(ctx, "yt-dlp", "--update", "--update-to", "nightly").Run(); err != nil {
		log.Error().Err(err).Msg("Failed to update yt-dlp")
	} else if version, err := installedVersion(ctx); err != nil || version == "" {
		log.Error().Err(err).Msg("Could not confirm the installed yt-dlp version")
		result = "Could not verify the installed version."
	} else {
		cachedYtDlpVersion.Store(version)
		log.Info().Msgf("yt-dlp version: %s", version)
		updated = before != "" && before != "unknown" && before != version
		if updated {
			result = "Updated to " + version
		} else {
			result = "Up to date"
		}
	}
	nightly.Lock()
	defer nightly.Unlock()
	nightly.status.Checking = false
	nightly.status.Result = result
	nightly.status.LastCheck = time.Now().UTC()
	if updated {
		nightly.status.LastUpdate = nightly.status.LastCheck
	}
}

func installedVersion(ctx context.Context) (string, error) {
	out, err := mediaCommand(ctx, "yt-dlp", "--version").Output()
	return strings.TrimSpace(string(out)), err
}

func GetInstalledVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	version, err := installedVersion(ctx)
	if err != nil || version == "" {
		version = "unknown"
	}
	cachedYtDlpVersion.Store(version)
	return version
}
