package media

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestManualNightlyStatus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("MR_YTDLP_AUTO_UPDATE", "true")
	t.Setenv("VERSION", "2026.12.31")
	writeTestFile(t, filepath.Join(dir, "yt-dlp"), `#!/bin/sh
case "$*" in
  "--update --update-to nightly") exit "${FAIL:-0}" ;;
  "--version") echo "$VERSION" ;;
  *) exit 1 ;;
esac
`)
	if err := os.Chmod(filepath.Join(dir, "yt-dlp"), 0700); err != nil {
		t.Fatal(err)
	}
	cachedYtDlpVersion.Store("2026.12.30")
	next := time.Now().UTC().Add(time.Hour)
	nightly.Lock()
	nightly.status = updateStatus{NextCheck: next}
	nightly.Unlock()
	check := func() int {
		w := httptest.NewRecorder()
		CheckNightly(w, httptest.NewRequest("POST", "/about/update", nil))
		return w.Code
	}
	if check() != 303 {
		t.Fatal("did not redirect after check")
	}
	first := currentUpdateStatus()
	if first.LastUpdate.IsZero() || first.LastCheck != first.LastUpdate || first.NextCheck != next || cachedYtDlpVersion.Load() != "2026.12.31" {
		t.Fatalf("incorrect update %+v", first)
	}
	if check() != 303 || currentUpdateStatus().LastUpdate != first.LastUpdate || currentUpdateStatus().Result != "Up to date" {
		t.Fatal("no-op counted as update")
	}
	t.Setenv("FAIL", "1")
	if check() != 303 || currentUpdateStatus().LastUpdate != first.LastUpdate || cachedYtDlpVersion.Load() != "2026.12.31" {
		t.Fatal("lost last success")
	}
	w := httptest.NewRecorder()
	AboutIndex(w, httptest.NewRequest("GET", "/about", nil))
	for _, want := range []string{"2026.12.31", "Check failed", "Last check", "Last update", "Next check", "Check and update now"} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	t.Setenv("MR_YTDLP_AUTO_UPDATE", "false")
	if check() != 403 {
		t.Fatal("disabled updates allowed")
	}
	w = httptest.NewRecorder()
	AboutIndex(w, httptest.NewRequest("GET", "/about", nil))
	if strings.Contains(w.Body.String(), "/about/update") || !strings.Contains(w.Body.String(), "Disabled by server") {
		t.Fatal("expected disabled update controls")
	}
}

func TestManualCheckDoesNotOverlap(t *testing.T) {
	stubDownloader(t)
	t.Setenv("MR_YTDLP_AUTO_UPDATE", "true")
	writeTestTool(t, "yt-dlp", `#!/bin/sh
if [ "$1" = "--version" ]; then echo v2; exit; fi
echo check >> calls
while [ ! -e release ]; do /bin/sleep 0.01; done
`)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); updateNightly(ctx) }()
	for !currentUpdateStatus().Checking {
		if ctx.Err() != nil {
			t.Fatal("check never started")
		}
		time.Sleep(time.Millisecond)
	}
	updateNightly(ctx)
	writeTestFile(t, "release", "")
	<-done
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "check\n" {
		t.Fatalf("unexpected calls %q", data)
	}
}
