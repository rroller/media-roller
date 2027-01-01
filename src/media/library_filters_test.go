package media

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLibraryFilters(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	for id, file := range map[string]string{
		"movie": "file.mp4", "sound": "music.mp3", "photo": "photo.jpg", "loop": "clip.gif",
		"album": "album-001.png", "older": "old.webm", "other": "clip.mp4",
	} {
		dir := getMediaDirectory(id)
		writeTestFile(t, dir+file, "media")
		source := "https://m.youtube.com/watch?v=abc"
		if id == "other" {
			source = "https://notyoutube.com/secret?q=private"
		}
		if id == "album" {
			source = "https://youtu.be/abc"
		}
		saved := time.Now().Add(-48 * time.Hour)
		if id == "older" {
			saved = time.Now().Add(-10 * 24 * time.Hour)
		}
		writeTestFile(t, dir+detailsName, fmt.Sprintf(`{"title":"Travel %s","webpage_url":%q,"saved_at":%q}`, id, source, saved.Format(time.RFC3339)))
	}
	for _, tc := range []struct {
		query string
		count int
		id    string
	}{
		{"site=youtube.com&type=video&days=7&q=TRAVEL", 1, "movie"},
		{"site=youtube.com&type=video&days=7&q=other", 0, ""},
		{"site=youtube.com&type=video&days=30", 2, ""},
		{"site=www.YouTube.com", 6, ""},
		{"type=audio", 1, "sound"},
		{"type=gif", 1, "loop"},
		{"type=image", 2, ""},
		{"type=gallery", 1, "album"},
		{"days=1", 0, ""},
		{"days=-1&type=invalid", 7, ""},
	} {
		params, err := url.ParseQuery(tc.query)
		if err != nil {
			t.Fatal(err)
		}
		page, err := browseLibrary(t.Context(), params)
		if err != nil || len(page.Cards) != tc.count || tc.id != "" && page.Cards[0].Id != tc.id {
			t.Errorf("filter %q returned %v, err=%v", tc.query, page.Cards, err)
		}
	}
	w := httptest.NewRecorder()
	Index(w, httptest.NewRequest(http.MethodGet, "/?site=youtube.com&type=video&days=1", nil))
	for _, want := range []string{`>Stream</button>`, `id="library-filters"`, `<span>YouTube</span>`, `value="video" selected`, `value="1" selected`, `No downloads match`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Errorf("missing %q on empty results page", want)
		}
	}
	if strings.Contains(w.Body.String(), `>Downloads<`) {
		t.Fatal("unexpected downloads heading")
	}
}

func TestLibraryFilterPaginationAndSites(t *testing.T) {
	testDownloadDir(t)
	t.Setenv("MR_MEDIA_LIST_ENABLED", "true")
	for i := range libraryPageSize + 2 {
		dir := getMediaDirectory(fmt.Sprintf("item%02d", i))
		writeTestFile(t, dir+"movie.mp4", "media")
		source := "https://www.example.org/video"
		if i == 0 {
			source = "https://uncommon.example/private?token=secret"
		}
		writeTestFile(t, dir+"movie.info.json", fmt.Sprintf(`{"title":"Lake","webpage_url":%q}`, source))
		setModified(t, dir, time.Now().Add(time.Duration(i-20)*time.Hour))
	}
	sites := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		Index(w, httptest.NewRequest(http.MethodGet, "/?library=sites", nil))
		return w
	}
	w := sites()
	var labels map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &labels) != nil || len(labels) != 2 ||
		labels["uncommon.example"] != "uncommon.example" || labels["example.org"] != "example.org" {
		t.Fatalf("unexpected site list %d %s", w.Code, w.Body.String())
	}
	const query = "days=7&q=lake&site=example.org&type=video"
	params, _ := url.ParseQuery(query)
	first, err := browseLibrary(t.Context(), params)
	if err != nil || len(first.Cards) != libraryPageSize || first.Next != "/?days=7&page=2&q=lake&site=example.org&type=video" {
		t.Fatalf("first page has wrong navigation %s, err=%v", first.Next, err)
	}
	params.Set("page", "2")
	last, err := browseLibrary(t.Context(), params)
	if err != nil || len(last.Cards) != 1 || last.Previous != "/?"+query || last.Next != "" {
		t.Fatalf("second page has wrong navigation %s, err=%v", last.Previous, err)
	}
	t.Setenv("MR_MEDIA_LIST_ENABLED", "false")
	if w := sites(); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "example.org") {
		t.Fatal("disabled library exposed sites")
	}
}
