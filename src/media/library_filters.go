package media

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type libraryFilters struct {
	Site, Kind, Days string
	since            time.Time
}

func parseLibraryFilters(params url.Values) libraryFilters {
	var filters libraryFilters
	if host := strings.TrimSpace(params.Get("site")); len(host) <= 253 && !strings.ContainsAny(host, " /?#@") {
		filters.Site = librarySite(host)
	}
	switch kind := params.Get("type"); kind {
	case "video", "audio", "image", "gif", "gallery":
		filters.Kind = kind
	}
	switch days := params.Get("days"); days {
	case "1", "7", "30", "90", "365":
		n, _ := strconv.Atoi(days)
		filters.Days = days
		filters.since = time.Now().Add(-time.Duration(n) * 24 * time.Hour)
	}
	return filters
}

// Group mobile and short links with their site. Leave other hosts distinct.
var librarySites = map[string]string{
	"youtube.com": "YouTube", "tiktok.com": "TikTok", "instagram.com": "Instagram", "reddit.com": "Reddit",
	"facebook.com": "Facebook", "x.com": "X", "twitch.tv": "Twitch", "vimeo.com": "Vimeo",
}

func librarySite(host string) string {
	host = strings.TrimPrefix(strings.ToLower(host), "www.")
	switch host {
	case "youtu.be":
		return "youtube.com"
	case "redd.it":
		return "reddit.com"
	case "twitter.com", "mobile.twitter.com":
		return "x.com"
	}
	for domain := range librarySites {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return domain
		}
	}
	return host
}

func siteLabel(site string) string {
	if label := librarySites[site]; label != "" {
		return label
	}
	return site
}

func (f libraryFilters) SiteLabel() string { return siteLabel(f.Site) }

func (f libraryFilters) matches(card *libraryCard) bool {
	if card.SavedAt.Before(f.since) || (f.Site != "" && librarySite(card.Domain) != f.Site) {
		return false
	}
	if f.Kind == "" {
		return true
	}
	for _, file := range card.Files {
		if file.matchesKind(f.Kind) {
			return true
		}
	}
	return false
}

func (m Media) matchesKind(kind string) bool {
	switch kind {
	case "audio":
		return m.IsAudio()
	case "video":
		return !m.IsAudio() && !m.IsImage()
	case "image":
		return m.IsImage() && m.Format() != "GIF"
	case "gif":
		return m.Format() == "GIF"
	case "gallery":
		return m.IsGallery()
	}
	return false
}

// Only opening the site picker needs a list of sources from every page.
func serveLibrarySites(w http.ResponseWriter, r *http.Request) {
	if !isMediaListEnabled() {
		http.NotFound(w, r)
		return
	}
	entries, err := libraryEntries(r.Context())
	if err != nil {
		http.Error(w, "Unable to list sites", http.StatusInternalServerError)
		return
	}
	sites := make(map[string]string)
	var scratch []byte
	for _, entry := range entries {
		if r.Context().Err() != nil {
			return
		}
		entry.once.Do(func() { entry.load(&scratch) })
		if entry.card != nil && entry.card.Domain != "" {
			site := librarySite(entry.card.Domain)
			sites[site] = siteLabel(site)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(sites)
}
