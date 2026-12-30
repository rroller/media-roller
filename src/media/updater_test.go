package media

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNightlyRequiresExplicitOptIn(t *testing.T) {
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
	for _, setting := range []string{"", "false", "typo"} {
		t.Setenv("MR_YTDLP_AUTO_UPDATE", setting)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		RunYtDlpUpdater(ctx)
		cancel()
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("unexpected update for setting %q", setting)
		}
	}

	t.Setenv("MR_YTDLP_AUTO_UPDATE", "true")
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
