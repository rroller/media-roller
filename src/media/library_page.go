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
	libraryFilters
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
	metadata *cardMetadata
	card     *libraryCard
	search   string
}

func (entry *libraryEntry) load(scratch *[]byte) {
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
	card := entry.metadata.card(files, scratch)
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
	fresh := homeLibrary.dir == downloadDir && time.Now().Before(homeLibrary.expires)
	if fresh && homeLibrary.version == version && root.ModTime().Equal(homeLibrary.modified) {
		return homeLibrary.entries, nil
	}
	folders, err := os.ReadDir(downloadDir)
	if err != nil {
		return nil, err
	}
	// Adding or removing one download shouldn't discard every other card.
	previous := make(map[string]*libraryEntry)
	if homeLibrary.dir == downloadDir {
		for _, entry := range homeLibrary.entries {
			previous[entry.id] = entry
		}
	}
	entries := make([]*libraryEntry, 0, len(folders))
	for _, folder := range folders {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !folder.IsDir() || !isValidId(folder.Name()) {
			continue
		}
		if info, err := folder.Info(); err == nil && info.IsDir() {
			entry := &libraryEntry{id: folder.Name(), modified: info.ModTime()}
			if old := previous[entry.id]; old != nil && old.modified.Equal(entry.modified) {
				// On expiry, recheck media and both sidecars lazily. In-place
				// changes to files don't necessarily change the folder mtime.
				if fresh {
					entry = old
				} else {
					entry.metadata = old.metadata
				}
			} else {
				entry.metadata = new(cardMetadata)
			}
			entries = append(entries, entry)
		}
	}
	// ReadDir supplies a stable tie-breaker by ID.
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].modified.After(entries[j].modified) })
	homeLibrary.version = version
	homeLibrary.dir, homeLibrary.modified = downloadDir, root.ModTime()
	homeLibrary.entries = entries
	if !fresh {
		homeLibrary.expires = time.Now().Add(time.Minute)
	}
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
	page := libraryPage{Number: number, Query: strings.TrimSpace(params.Get("q")), libraryFilters: parseLibraryFilters(params)}
	link := func(n int) string {
		values := url.Values{}
		if n > 1 {
			values.Set("page", strconv.Itoa(n))
		}
		for key, value := range map[string]string{"q": page.Query, "site": page.Site, "type": page.Kind, "days": page.Days} {
			if value != "" {
				values.Set(key, value)
			}
		}
		return (&url.URL{Path: "/", RawQuery: values.Encode()}).String()
	}
	if number > 1 {
		page.Previous = link(number - 1)
	}
	skip := (number - 1) * libraryPageSize
	query := strings.ToLower(page.Query)
	var scratch []byte
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return libraryPage{}, err
		}
		entry.once.Do(func() { entry.load(&scratch) })
		if entry.card == nil || !strings.Contains(entry.search, query) || !page.matches(entry.card) {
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
