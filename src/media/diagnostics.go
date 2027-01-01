package media

import (
	"errors"
	"regexp"
	"strings"
)

type diagnosticTail []byte

func (tail *diagnosticTail) Write(p []byte) (int, error) {
	const limit = 16 * 1024
	n := len(p)
	if n >= limit {
		*tail = append((*tail)[:0], p[n-limit:]...)
	} else {
		if extra := len(*tail) + n - limit; extra > 0 {
			*tail = (*tail)[extra:]
		}
		*tail = append(*tail, p...)
	}
	return n, nil
}

// TikTok reports cross_border_violation as 10231. Match the extractor
// and code together and never pass raw downloader output to the browser.
var tikTokRegion = regexp.MustCompile(`(?i)\[tiktok\][^\n]*video not available, status code 10231\b`)
var errTikTokRegion = errors.New("TikTok region restriction")

const tikTokRegionMessage = "TikTok restricts this video in the server’s region (10231)."

func lookupMessage(err error, fallback string) string {
	if errors.Is(err, errTikTokRegion) {
		return tikTokRegionMessage
	}
	return fallback
}

func downloadFailure(diagnostics diagnosticTail, authenticatedProxy bool) string {
	text := strings.ToLower(string(diagnostics))
	switch {
	case tikTokRegion.Match(diagnostics):
		return tikTokRegionMessage
	case strings.Contains(text, "unsupported url"), strings.Contains(text, "no video formats found"), strings.Contains(text, "no video could be found"):
		return "No supported video or image was found. Try a direct media link."
	case strings.Contains(text, "requested format is not available"):
		return "The requested format is unavailable. Try another format or remove the format option."
	case strings.Contains(text, "no space left on device"):
		return "The server is out of disk space."
	case strings.Contains(text, "netscape format"), strings.Contains(text, "invalid netscape"), strings.Contains(text, "does not look like a netscape"):
		return "Invalid cookies.txt format. Export fresh cookies in Netscape format."
	case strings.Contains(text, "cookies.txt") && (strings.Contains(text, "permission denied") || strings.Contains(text, "read-only file system")):
		return "Cannot access cookies.txt. Check that the cookie file and directory are writable."
	case strings.Contains(text, "login required"), strings.Contains(text, "sign in to"), strings.Contains(text, "authentication required"):
		return "The site requires sign-in. Check access to the media and the server's cookie export."
	case strings.Contains(text, "http error 403"):
		return "The site denied access to this media (HTTP 403)."
	case strings.Contains(text, "http error 429"):
		return "The site is limiting requests. Try again later."
	case authenticatedProxy:
		return "The download failed while using an authenticated proxy."
	default:
		return "The download failed. Check that the link is supported and the media is accessible."
	}
}
