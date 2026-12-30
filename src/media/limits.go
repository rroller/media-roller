package media

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/semaphore"
)

type downloadLimits struct {
	slots     *semaphore.Weighted
	timeout   time.Duration
	retention time.Duration
}

var limits = readDownloadLimits()

func readDownloadLimits() downloadLimits {
	count := int64(3)
	if raw := strings.TrimSpace(os.Getenv("MR_MAX_CONCURRENT_DOWNLOADS")); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 32); err == nil && n > 0 {
			count = n
		} else {
			log.Warn().Msg("Invalid MR_MAX_CONCURRENT_DOWNLOADS, using 3")
		}
	}
	timeout := 30 * time.Minute
	if raw := strings.TrimSpace(os.Getenv("MR_DOWNLOAD_TIMEOUT")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			timeout = d
		} else {
			log.Warn().Msg("Invalid MR_DOWNLOAD_TIMEOUT, using 30m")
		}
	}
	var retention time.Duration
	if raw := strings.TrimSpace(os.Getenv("MR_AUTO_DELETE_DAYS")); raw != "" {
		const day = 24 * time.Hour
		if n, err := strconv.ParseUint(raw, 10, 32); err == nil && n <= uint64((1<<63-1)/day) {
			retention = time.Duration(n) * day
		} else {
			log.Warn().Msg("Invalid MR_AUTO_DELETE_DAYS, automatic cleanup disabled")
		}
	}
	return downloadLimits{slots: semaphore.NewWeighted(count), timeout: timeout, retention: retention}
}

func mediaCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	configureProcessGroup(cmd)
	return cmd
}
