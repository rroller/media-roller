package media

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
)

func setModified(t *testing.T, name string, when time.Time) {
	t.Helper()
	if err := os.Chtimes(name, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupExpired(t *testing.T) {
	testDownloadDir(t)
	setTestLimits(t, "", "", "1")
	now := time.Now().Truncate(time.Second)
	const day = 24 * time.Hour
	old := now.Add(-8 * day)
	cutoff := now.Add(-7 * day)
	makeDownload := func(id string) string {
		t.Helper()
		dir := filepath.Join(downloadDir, id)
		for _, name := range []string{"clip.mp4", "clip.info.json"} {
			writeTestFile(t, filepath.Join(dir, name), "data")
			setModified(t, filepath.Join(dir, name), old)
		}
		setModified(t, dir, old)
		return dir
	}
	expired := makeDownload(GetMD5Hash("expired", nil))
	recent := makeDownload(GetMD5Hash("recent", nil))
	setModified(t, recent, now)
	boundary := makeDownload(GetMD5Hash("boundary", nil))
	setModified(t, boundary, cutoff)
	changed := makeDownload(GetMD5Hash("changed", nil))
	setModified(t, filepath.Join(changed, "clip.mp4"), now)
	mixed := makeDownload(GetMD5Hash("mixed", nil))
	writeTestFile(t, filepath.Join(mixed, "notes.txt"), "keep")
	setModified(t, filepath.Join(mixed, "notes.txt"), old)
	setModified(t, mixed, old)
	nested := makeDownload(GetMD5Hash("nested", nil))
	writeTestFile(t, filepath.Join(nested, "folder", "other.mp4"), "keep")
	setModified(t, nested, old)
	outside := filepath.Join(t.TempDir(), "outside.mp4")
	writeTestFile(t, outside, "keep")
	linked := makeDownload(GetMD5Hash("linked", nil))
	if err := os.Symlink(outside, filepath.Join(linked, "symlink.mp4")); err != nil {
		t.Fatal(err)
	}
	setModified(t, linked, old)
	unrelated := makeDownload("family")
	link := filepath.Join(downloadDir, GetMD5Hash("link", nil))
	if err := os.Symlink(unrelated, link); err != nil {
		t.Fatal(err)
	}
	stage := makeDownload(".pending-123")
	activeID := GetMD5Hash("streaming", nil)
	active := makeDownload(activeID)
	release := holdDownload(activeID)
	defer release()
	second := holdDownload(activeID)
	second()
	disabled, cancel := context.WithCancel(t.Context())
	cancel()
	cleanupExpired(disabled, now, day)
	cleanupExpired(t.Context(), now, 0)
	cleanupExpired(t.Context(), now, -day)
	if _, err := os.Stat(expired); err != nil {
		t.Fatalf("disabled cleanup removed data: %v", err)
	}
	cleanupExpired(t.Context(), now, 7*day)
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("expired download still exists: %v", err)
	}
	for _, dir := range []string{recent, boundary, changed, mixed, nested, linked, unrelated, link, stage, active} {
		for _, name := range []string{"clip.mp4", "clip.info.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Errorf("unexpected cleanup: %v", err)
			}
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal(err)
	}
}

// Trigger cleanup while ServeFile is writing the actual response body.
type cleanupDuringWrite struct {
	*httptest.ResponseRecorder
	cleanup func()
}

func (w *cleanupDuringWrite) Write(data []byte) (int, error) {
	w.cleanup()
	return w.ResponseRecorder.Write(data)
}

func TestCleanupDuringPlayback(t *testing.T) {
	testDownloadDir(t)
	setTestLimits(t, "", "", "1")
	const source = "https://example.com/playing"
	id := GetMD5Hash(source, nil)
	dir := getMediaDirectory(id)
	name := dir + "clip.mp4"
	writeTestFile(t, name, "playing")
	sweep := func() { cleanupExpired(t.Context(), time.Now().Add(48*time.Hour), 24*time.Hour) }
	for target, handler := range map[string]http.HandlerFunc{
		"/download?id=" + id:          ServeMedia,
		"/api/download?url=" + source: FetchMediaApi,
	} {
		called := false
		w := &cleanupDuringWrite{httptest.NewRecorder(), func() { called = true; sweep() }}
		handler(w, httptest.NewRequest(http.MethodGet, target, nil))
		if !called || w.Code != 200 || w.Body.String() != "playing" {
			t.Fatalf("unexpected playback response: %d %q", w.Code, w.Body.String())
		}
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("removed video during playback: %v", err)
		}
	}
	sweep()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("did not release active download: %v", err)
	}
}

func TestCleanupSchedule(t *testing.T) {
	testDownloadDir(t)
	setTestLimits(t, "", "", "1")
	synctest.Test(t, func(t *testing.T) {
		age := func(name string, ago time.Duration) string {
			dir := getMediaDirectory(GetMD5Hash(name, nil))
			writeTestFile(t, dir+"clip.mp4", "media")
			when := time.Now().Add(-ago)
			setModified(t, dir+"clip.mp4", when)
			setModified(t, dir, when)
			return dir
		}
		old := age("old", 48*time.Hour)
		current := age("current", time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go RunCleanup(ctx)
		synctest.Wait()
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatalf("startup cleanup missed expired media: %v", err)
		}
		if _, err := os.Stat(current); err != nil {
			t.Fatalf("removed recent media: %v", err)
		}
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if _, err := os.Stat(current); !os.IsNotExist(err) {
			t.Fatalf("daily cleanup missed expired media: %v", err)
		}
		cancel()
		synctest.Wait()
		after := age("after", 48*time.Hour)
		time.Sleep(24 * time.Hour)
		synctest.Wait()
		if _, err := os.Stat(after); err != nil {
			t.Fatalf("cleanup ran after cancellation: %v", err)
		}
	})
}
