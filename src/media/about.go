package media

import (
	"net/http"
	"runtime"
	"strings"

	"github.com/matishsiao/goInfo"
	"github.com/rs/zerolog/log"
)

var aboutIndexTmpl = pageTemplate("about.html", nil)

func AboutIndex(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	gi, _ := goInfo.GetInfo()

	data := map[string]any{
		"updatesEnabled": updatesEnabled(),
		"updates":        currentUpdateStatus(),
		"tools":          currentDependencies(),
		"version":        buildVersion,
		"commit":         buildCommit,
		"built":          buildTime(buildDate),
		"alpine":         alpineVersion(),
		"goVersion":      strings.TrimPrefix(runtime.Version(), "go"),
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
