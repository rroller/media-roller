package media

import (
	"os"
	"strings"
	"time"
)

// Set by scripts/build-flags.sh. Plain go builds may lack this metadata.
var (
	buildVersion   = "Development"
	buildCommit    string
	buildDate      string
	containerBuild string
)

func buildTime(raw string) string {
	date, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return "Unknown"
	}
	return date.UTC().Format("Jan 2, 2006 · 15:04 UTC")
}

func alpineVersion() string {
	data, err := os.ReadFile("/etc/alpine-release")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
