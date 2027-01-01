package media

import (
	"slices"
	"testing"
)

func TestQualityPreference(t *testing.T) {
	const raw = "url=https://example.org/post"
	auto, _ := parseDownloadRequest(raw)
	best, err := parseDownloadRequest(raw + "&quality=best")
	if err != nil || best.id != auto.id {
		t.Fatal("best must keep old cache keys")
	}
	for _, preset := range []string{"", "original", "ios", "messaging"} {
		req, err := parseDownloadRequest(raw + "&preset=" + preset + "&quality=720")
		if err != nil || req.id == auto.id {
			t.Fatalf("quality not applied to %q: %v", preset, err)
		}
		args := req.downloaderArgs("", "", "test")
		if !slices.Contains(args, "--format-sort-force") || !slices.Contains(args, "res:720,codec:h264") && !slices.Contains(args, "res:720") {
			t.Fatal(args)
		}
	}
	for _, value := range []string{"0", "-720", "9999", "720p", "720,codec", "720&quality=480", "720&--format=best", "720&preset=mp3", "720&preset=gif", "720&preset=data-saver", "720&-S=size"} {
		if _, err := parseDownloadRequest(raw + "&quality=" + value); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
}

func TestPreviewQualities(t *testing.T) {
	info := sourceInfo{Formats: []sourceFormat{{Width: 720, Height: 1280}, {Width: 1920, Height: 1080}, {Height: 720}, {Video: "none", Height: 360}, {DRM: true, Height: 2160}, {}}}
	if got := info.summary().Qualities; !slices.Equal(got, []int{1080, 720}) {
		t.Fatal(got)
	}
}
