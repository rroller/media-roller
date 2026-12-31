package media

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"
)

type dependencyStatus struct {
	YtDlp, Python, Deno string
	FFmpeg, FFprobe     []string
	Warnings            []string
}

// Reuse the results during About auto-refreshes. A newly installed nightly
// must be visible immediately, even within the normal refresh interval.
var aboutChecks struct {
	sync.Mutex
	checked time.Time
	nightly string
	status  dependencyStatus
}

func currentDependencies() dependencyStatus {
	aboutChecks.Lock()
	defer aboutChecks.Unlock()
	nightlyVersion, _ := cachedYtDlpVersion.Load().(string)
	if aboutChecks.nightly != nightlyVersion || time.Since(aboutChecks.checked) >= 30*time.Second {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		aboutChecks.status = checkDependencies(ctx, containerBuild == "true", updatesEnabled())
		aboutChecks.nightly = nightlyVersion
		aboutChecks.checked = time.Now()
	}
	return aboutChecks.status
}

func checkDependencies(ctx context.Context, container, updates bool) dependencyStatus {
	// Discard stderr and any partial output from commands that failed.
	probe := func(tool string, args ...string) string {
		out, err := mediaCommand(ctx, tool, args...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}

	var status dependencyStatus
	var curl, verifier, modules string
	var wg sync.WaitGroup
	wg.Go(func() { status.YtDlp = probe("yt-dlp", "--version") })
	wg.Go(func() {
		python := "python3"
		version := probe(python, "--version")
		if version == "" && !container {
			python = "python"
			version = probe(python, "--version")
		}
		status.Python = strings.TrimPrefix(version, "Python ")
		if container && status.Python != "" {
			modules = probe(python, "-I", "-c", `from importlib import import_module
for name in ("curl_cffi", "yt_dlp_ejs"):
    try:
        import_module(name)
    except Exception:
        continue
    print(name)`)
		}
	})
	wg.Go(func() { status.Deno = probe("deno", "--version") })
	wg.Go(func() { status.FFmpeg = versionLines(probe("ffmpeg", "-version")) })
	wg.Go(func() { status.FFprobe = versionLines(probe("ffprobe", "-version")) })
	wg.Go(func() { curl = probe("curl", "--version") })
	if container && updates {
		wg.Go(func() { verifier = probe("gpgv", "--version") })
	}
	wg.Wait()

	warn := func(unavailable bool, msg string) {
		if unavailable {
			status.Warnings = append(status.Warnings, msg)
		}
	}
	warn(status.YtDlp == "" || status.YtDlp == "unknown", "yt-dlp is unavailable. Video and audio downloads may fail.")
	warn(status.Python == "", "Python is unavailable. Python-based downloads and updates may fail.")
	warn(status.Deno == "", "Deno is unavailable. Some sites need JavaScript support.")
	warn(len(status.FFmpeg) == 0, "FFmpeg is unavailable. Merging, converting and trimming require it.")
	warn(len(status.FFprobe) == 0, "FFprobe is unavailable. Media inspection and trimming require it.")
	warn(curl == "", "curl is unavailable. Image and gallery downloads require it.")
	warn(container && updates && verifier == "", "gpgv is unavailable. Nightly updates cannot be verified.")
	if container && status.Python != "" {
		packages := strings.Fields(modules)
		warn(!slices.Contains(packages, "curl_cffi"), "curl_cffi could not be detected. Muse downloads may fail.")
		warn(!slices.Contains(packages, "yt_dlp_ejs"), "yt-dlp-ejs could not be detected. Some YouTube downloads may fail.")
	}
	return status
}

func versionLines(version string) []string {
	if version == "" {
		return nil
	}
	return strings.Split(strings.ReplaceAll(version, "\r\n", "\n"), "\n")
}
