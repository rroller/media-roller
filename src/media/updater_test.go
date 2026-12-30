package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNightlyUpdates(t *testing.T) {
	for _, setting := range []string{"", "true", "false", "FALSE"} {
		t.Run("setting="+setting, func(t *testing.T) {
			t.Setenv("MR_YTDLP_AUTO_UPDATE", setting)
			checkNightlyUpdate(t, setting == "" || setting == "true")
		})
	}
}

func checkNightlyUpdate(t *testing.T, enabled bool) {
	t.Helper()
	dir := t.TempDir()
	marker := filepath.Join(dir, "updated")
	t.Setenv("PATH", dir)
	t.Setenv("MARKER", marker)
	if err := os.WriteFile(filepath.Join(dir, "yt-dlp"), []byte(`#!/bin/sh
if [ "$*" = "--update --update-to nightly" ]; then
    echo updated > "$MARKER"
fi
`), 0700); err != nil {
		t.Fatal(err)
	}
	if !enabled {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		RunYtDlpUpdater(ctx)
		cancel()
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("unexpected update when disabled")
		}
		return
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		RunYtDlpUpdater(ctx)
	}()
	timeout := time.After(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		select {
		case <-timeout:
			t.Fatal("no nightly update on startup")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-timeout:
		t.Fatal("updater did not shut down")
	}
}
