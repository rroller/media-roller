package media

import (
	"cmp"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dustin/go-humanize"
)

const detailsName = ".media.info.json"

type mediaDetails struct {
	Title   string    `json:"title"`
	Source  string    `json:"webpage_url"`
	SavedAt time.Time `json:"saved_at"`
}

// Never expose signed query strings, userinfo or fragments on the shared page.
// YouTube's watch links need the public video ID to remain usable.
func sourceLink(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	query := u.Query()
	u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
	host := strings.ToLower(u.Hostname())
	if (host == "youtube.com" || strings.HasSuffix(host, ".youtube.com")) && u.Path == "/watch" {
		if id := query.Get("v"); id != "" {
			u.RawQuery = url.Values{"v": {id}}.Encode()
		}
	}
	return u.String()
}

func saveDetails(dir, source, title string) error {
	data, err := json.Marshal(mediaDetails{Title: title, Source: sourceLink(source), SavedAt: time.Now().UTC()})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, detailsName), data, 0600)
}

// Each folder has at most two metadata files for its card. Keep only the
// parsed display fields, never the full yt-dlp response, across snapshots.
type cachedDetails struct {
	info    os.FileInfo
	details mediaDetails
}

type cardMetadata struct {
	sync.Mutex
	current, legacy cachedDetails
}

// A scan reuses one scratch buffer across files. A concurrent scan has its own.
func (cache *cachedDetails) read(dir, name string, scratch *[]byte) mediaDetails {
	filename := filepath.Join(dir, name)
	info, err := os.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8<<20 {
		return mediaDetails{}
	}
	if old := cache.info; old != nil && old.Name() == name && old.Size() == info.Size() &&
		old.ModTime().Equal(info.ModTime()) && os.SameFile(old, info) {
		return cache.details
	}
	file, err := os.Open(filename)
	if err != nil {
		return mediaDetails{}
	}
	defer func() { _ = file.Close() }()
	var d mediaDetails
	if int64(cap(*scratch)) < info.Size() {
		*scratch = make([]byte, info.Size())
	}
	data := (*scratch)[:info.Size()]
	if _, err := io.ReadFull(file, data); err != nil {
		return mediaDetails{}
	}
	if json.Unmarshal(data, &d) != nil {
		return mediaDetails{}
	}
	d.Source = sourceLink(d.Source)
	cache.info, cache.details = info, d
	return d
}

func audioExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".aac", ".aiff", ".alac", ".flac", ".m4a", ".mka", ".mp3", ".ogg", ".opus", ".vorbis", ".wav", ".weba":
		return true
	}
	return false
}

func (m Media) IsAudio() bool  { return audioExtension(filepath.Ext(m.Name)) }
func (m Media) Format() string { return strings.ToUpper(strings.TrimPrefix(filepath.Ext(m.Name), ".")) }

type libraryCard struct {
	Media
	Files                 []Media
	Title, Source, Domain string
	SavedAt               time.Time
	Size                  string
}

func (card libraryCard) Timestamp() string { return card.SavedAt.UTC().Format(time.RFC3339) }
func (card libraryCard) Date() string      { return card.SavedAt.UTC().Format("Jan 2, 2006 · 15:04 UTC") }

// A streamed result or a regular /fetch response contains one download.
func library(files []Media) []libraryCard {
	if len(files) == 0 {
		return nil
	}
	return []libraryCard{cardForDownload(files)}
}

func cardForDownload(files []Media) libraryCard {
	var scratch []byte
	return new(cardMetadata).card(files, &scratch)
}

func (meta *cardMetadata) card(files []Media, scratch *[]byte) libraryCard {
	meta.Lock()
	defer meta.Unlock()
	first := files[0]
	dir := getMediaDirectory(first.Id)
	var size int64
	for _, file := range files {
		size += file.SizeInBytes
	}
	d := meta.current.read(dir, detailsName, scratch)
	base := strings.TrimSuffix(first.Name, filepath.Ext(first.Name))
	legacy := meta.legacy.read(dir, base+".info.json", scratch)
	card := libraryCard{Media: first, Files: files, Size: humanize.Bytes(uint64(size)), SavedAt: d.SavedAt,
		Title: cmp.Or(d.Title, legacy.Title), Source: cmp.Or(legacy.Source, d.Source)}
	if card.SavedAt.IsZero() {
		if info, err := os.Stat(dir); err == nil {
			card.SavedAt = info.ModTime()
		}
	}
	if u, err := url.Parse(card.Source); err == nil && u.Hostname() != "" {
		card.Domain = strings.TrimPrefix(u.Hostname(), "www.")
		if card.Title == "" && first.IsImage() && imageExtension(path.Ext(u.Path)) {
			card.Title = path.Base(u.Path)
		}
	}
	card.Title = cmp.Or(card.Title, first.Name)
	return card
}
