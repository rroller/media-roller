package media

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDependencyWarnings(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", "#!/bin/sh\necho 'private failure details'\nexit 1\n")
	writeTestTool(t, "python", "#!/bin/sh\necho 'Python 3.15.3'\n")
	writeTestTool(t, "deno", "#!/bin/sh\necho '  '\n")
	writeTestTool(t, "ffmpeg", "#!/bin/sh\nprintf 'ffmpeg version 9.1\\r\\nconfiguration'\n")
	status := checkDependencies(t.Context(), false, true)
	warnings := strings.Join(status.Warnings, " ")
	if status.YtDlp != "" || status.Python != "3.15.3" || len(status.FFmpeg) != 2 || status.FFmpeg[0] != "ffmpeg version 9.1" {
		t.Fatalf("incorrect tool versions: %+v", status)
	}
	for _, want := range []string{"yt-dlp", "Deno", "FFprobe", "curl"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("missing warning for %s", want)
		}
	}
	if len(status.Warnings) != 4 {
		t.Fatalf("unexpected warnings: %s", warnings)
	}
}

func TestContainerDependencies(t *testing.T) {
	stubDownloader(t)
	for _, name := range []string{"yt-dlp", "ffprobe", "ffmpeg", "deno", "curl"} {
		writeTestTool(t, name, "#!/bin/sh\necho 1.2.3\n")
	}
	writeTestTool(t, "python3", `#!/bin/sh
if [ "$1" = "--version" ]; then echo 'Python 3.15.3'; else echo "$MODULES"; fi
`)
	t.Setenv("MODULES", "curl_cffi yt_dlp_ejs")
	if status := checkDependencies(t.Context(), true, false); len(status.Warnings) != 0 {
		t.Fatalf("unexpected warning: %v", status.Warnings)
	}
	t.Setenv("MODULES", "")
	warnings := strings.Join(checkDependencies(t.Context(), true, true).Warnings, " ")
	for _, name := range []string{"curl_cffi", "yt-dlp-ejs", "gpgv"} {
		if !strings.Contains(warnings, name) {
			t.Errorf("missing %s warning", name)
		}
	}
}

func TestDependencyTimeout(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", "#!/bin/sh\necho partial\n/bin/sleep 20\n")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	status := checkDependencies(ctx, false, false)
	if status.YtDlp != "" || ctx.Err() == nil {
		t.Fatalf("accepted timed-out tool: %+v", status)
	}
}

func TestAboutRefreshAfterNightly(t *testing.T) {
	stubDownloader(t)
	writeTestTool(t, "yt-dlp", "#!/bin/sh\necho probe >> calls\necho \"$VERSION\"\n")
	previous, _ := cachedYtDlpVersion.Load().(string)
	t.Cleanup(func() { cachedYtDlpVersion.Store(previous) })
	for _, version := range []string{"nightly-one", "nightly-one", "nightly-two"} {
		t.Setenv("VERSION", version)
		cachedYtDlpVersion.Store(version)
		if got := currentDependencies().YtDlp; got != version {
			t.Errorf("got %q, want %q", got, version)
		}
	}
	if data, err := os.ReadFile("calls"); err != nil || string(data) != "probe\nprobe\n" {
		t.Fatal("expected a single probe per version")
	}
}
