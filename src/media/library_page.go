package media

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

const libraryPageSize = 12

type libraryPage struct {
	Cards                 []libraryCard
	Query, Previous, Next string
	Number                int
}

// A snapshot only needs directory timestamps to find the newest downloads.
// Open a directory and decode its metadata once, when browsing reaches it.
type libraryEntry struct {
	id       string
	modified time.Time
	once     sync.Once
	card     *libraryCard
	search   string
}

func (entry *libraryEntry) load() {
	// The directory may have been replaced since the snapshot was built.
	if info, err := os.Lstat(filepath.Join(downloadDir, entry.id)); err != nil || !info.IsDir() {
		return
	}
	files, err := getAllFilesForId(entry.id)
	if err != nil {
		log.Warn().Err(err).Str("id", entry.id).Msg("Skipping unreadable download")
		return
	}
	if len(files) == 0 {
		return
	}
	card := cardForDownload(files)
	entry.card = &card
	format := card.Format()
	if card.IsGallery() {
		format += " gallery"
	}
	entry.search = strings.ToLower(card.Title + " " + card.Domain + " " + format)
}

var homeLibrary struct {
	sync.Mutex
	version           uint64
	dir               string
	modified, expires time.Time
	entries           []*libraryEntry
}

// Downloads and retention cleanup never wait for a scan of the media drive.
var libraryVersion atomic.Uint64

func invalidateLibrary() { libraryVersion.Add(1) }

func libraryEntries(ctx context.Context) ([]*libraryEntry, error) {
	homeLibrary.Lock()
	defer homeLibrary.Unlock()
	version := libraryVersion.Load()
	root, err := os.Stat(downloadDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if homeLibrary.version == version && homeLibrary.dir == downloadDir &&
		root.ModTime().Equal(homeLibrary.modified) && time.Now().Before(homeLibrary.expires) {
		return homeLibrary.entries, nil
	}
	folders, err := os.ReadDir(downloadDir)
	if err != nil {
		return nil, err
	}
	var entries []*libraryEntry
	for _, folder := range folders {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !folder.IsDir() || !isValidId(folder.Name()) {
			continue
		}
		if info, err := folder.Info(); err == nil && info.IsDir() {
			entries = append(entries, &libraryEntry{id: folder.Name(), modified: info.ModTime()})
		}
	}
	// ReadDir supplies a stable tie-breaker by ID.
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].modified.After(entries[j].modified) })
	homeLibrary.version = version
	homeLibrary.dir, homeLibrary.modified = downloadDir, root.ModTime()
	homeLibrary.entries, homeLibrary.expires = entries, time.Now().Add(time.Minute)
	return entries, nil
}

func browseLibrary(ctx context.Context, params url.Values) (libraryPage, error) {
	entries, err := libraryEntries(ctx)
	if err != nil {
		return libraryPage{}, err
	}
	number, err := strconv.Atoi(params.Get("page"))
	if err != nil || number < 1 || number > (len(entries)+libraryPageSize-1)/libraryPageSize {
		number = 1
	}
	page := libraryPage{Number: number, Query: strings.TrimSpace(params.Get("q"))}
	link := func(n int) string {
		values := url.Values{}
		if n > 1 {
			values.Set("page", strconv.Itoa(n))
		}
		if page.Query != "" {
			values.Set("q", page.Query)
		}
		return (&url.URL{Path: "/", RawQuery: values.Encode()}).String()
	}
	if number > 1 {
		page.Previous = link(number - 1)
	}
	skip := (number - 1) * libraryPageSize
	query := strings.ToLower(page.Query)
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return libraryPage{}, err
		}
		entry.once.Do(entry.load)
		if entry.card == nil || !strings.Contains(entry.search, query) {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		if len(page.Cards) == libraryPageSize {
			page.Next = link(number + 1)
			break
		}
		page.Cards = append(page.Cards, *entry.card)
	}
	return page, nil
}
