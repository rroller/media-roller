package media

import (
	"html/template"
	"media-roller/src/utils"
	"media-roller/templates"
	"net/http"
	"regexp"
	"runtime"
	"strings"

	"github.com/matishsiao/goInfo"
	"github.com/rs/zerolog/log"
)

var aboutIndexTmpl = template.Must(template.ParseFS(templates.Files, "media/about.html"))

var newlineRegex = regexp.MustCompile("\r?\n")

func AboutIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	pythonVersion := utils.RunCommand("python3", "--version")
	if pythonVersion == "" {
		pythonVersion = utils.RunCommand("python", "--version")
	}

	gi, _ := goInfo.GetInfo()

	data := map[string]any{
		"updatesEnabled": updatesEnabled(),
		"updates":        currentUpdateStatus(),
		"ytDlpVersion":   cachedYtDlpVersion.Load(),
		"goVersion":      strings.TrimPrefix(runtime.Version(), "go"),
		"pythonVersion":  strings.TrimPrefix(pythonVersion, "Python "),
		"ffmpegVersion":  newlineRegex.Split(utils.RunCommand("ffmpeg", "-version"), -1),
		"ffprobeVersion": newlineRegex.Split(utils.RunCommand("ffprobe", "-version"), -1),
		"deno":           strings.TrimPrefix(utils.RunCommand("deno", "--version"), "go version "),
		"os":             gi.OS,
		"kernel":         gi.Kernel,
		"core":           gi.Core,
		"platform":       gi.Platform,
		"hostname":       gi.Hostname,
		"cpus":           gi.CPUs,
	}

	if err := aboutIndexTmpl.Execute(w, data); err != nil {
		log.Error().Msgf("Error rendering template: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
	}
}
