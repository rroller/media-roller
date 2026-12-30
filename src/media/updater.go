package media

import (
	"context"
	"media-roller/src/utils"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

var cachedYtDlpVersion atomic.Value

// RunYtDlpUpdater checks on startup and every twelve hours unless explicitly disabled.
func RunYtDlpUpdater(ctx context.Context) {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("MR_YTDLP_AUTO_UPDATE")), "false") {
		return
	}
	log.Info().Msg("Checking for yt-dlp nightly updates on startup and every 12 hours")
	ticker := time.NewTicker(12 * time.Hour)
	defer ticker.Stop()
	for ctx.Err() == nil {
		updateNightly(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func updateNightly(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := mediaCommand(ctx, "yt-dlp", "--update", "--update-to", "nightly")
	if err := cmd.Run(); err != nil {
		log.Error().Err(err).Msg("Failed to update yt-dlp")
		return
	}
	log.Info().Msgf("yt-dlp version: %s", GetInstalledVersion())
}

func GetInstalledVersion() string {
	version := utils.RunCommand("yt-dlp", "--version")
	if version == "" {
		version = "unknown"
	}
	cachedYtDlpVersion.Store(version)
	return version
}
