package media

import (
	"context"
	"media-roller/src/utils"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

var cachedYtDlpVersion atomic.Value

// RunYtDlpUpdater preserves the legacy nightly channel only for explicit opt-ins.
func RunYtDlpUpdater(ctx context.Context) {
	if !strings.EqualFold(os.Getenv("MR_YTDLP_AUTO_UPDATE"), "true") {
		return
	}
	log.Warn().Msg("Nightly updates enabled. The running yt-dlp can differ from the verified image.")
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
	cmd := exec.CommandContext(ctx, "yt-dlp", "--update", "--update-to", "nightly")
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
