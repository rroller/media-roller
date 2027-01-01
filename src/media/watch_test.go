package media

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Route only the test client's example host to an in-process media source.
func testSource(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	old := streamClient
	t.Setenv("MR_PROXY", "")
	streamClient = newStreamClient()
	streamClient.Transport.(*http.Transport).DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "media.example:80" {
			t.Errorf("unexpected upstream %s", addr)
			return nil, net.ErrClosed
		}
		return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
	}
	t.Cleanup(func() {
		streamClient.CloseIdleConnections()
		streamClient = old
	})
}

func relay(method, path, byteRange string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	r.Header.Set("Cookie", "browser=private")
	r.Header.Set("Range", byteRange)
	w := httptest.NewRecorder()
	Stream(w, r)
	return w
}

func TestWatch(t *testing.T) {
	stubDownloader(t)
	setTestLimits(t, "1", "10s", "1")
	writeTestTool(t, "yt-dlp", `#!/bin/sh
echo '{"title":"Test clip","formats":[{"url":"http://media.example/clip.mp4?token=secret","ext":"mp4","protocol":"http","height":720,"http_headers":{"Cookie":"secret","User-Agent":"player"}}]}'
`)
	testSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != "secret" || r.UserAgent() != "player" || r.Header.Get("Cookie") != "" {
			t.Error("incorrect upstream request")
		}
		w.Header().Set("Set-Cookie", "private=value")
		http.ServeContent(w, r, "clip.mp4", time.Time{}, strings.NewReader("0123456789"))
	})
	start := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/watch", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		StartWatch(w, r)
		return w
	}
	if start("url=--help").Code != 400 || start("url=https://example.org&--output=test").Code != 400 {
		t.Fatal("invalid parameters accepted")
	}
	w := start("url=https://example.org")
	var session watchSession
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &session) != nil || session.ID == "" {
		t.Fatalf("failed to open player: %s", w.Body)
	}
	defer closeWatch(session.ID)
	if strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "media.example") || len(session.Tracks) != 1 || session.Tracks[0].Quality != 720 {
		t.Fatalf("bad track metadata: %s", w.Body)
	}
	path := "/stream?id=" + session.ID + "&track=0"
	w = relay(http.MethodGet, path, "bytes=2-5")
	if w.Code != 206 || w.Body.String() != "2345" || w.Header().Get("Content-Range") != "bytes 2-5/10" || w.Header().Get("Content-Type") != "video/mp4" || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("bad response: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w = relay(http.MethodHead, path, ""); w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "10" {
		t.Fatal("bad HEAD response")
	}
	if relay(http.MethodGet, path, "bytes=1-2,4-6").Code != 416 || relay(http.MethodGet, path, "bytes=20-").Code != 416 {
		t.Fatal("bad range handling")
	}
	StopWatch(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, "/api/watch?id="+session.ID, nil))
	if relay(http.MethodGet, path, "").Code != 404 {
		t.Fatal("closed session still usable")
	}
	if files, err := os.ReadDir(downloadDir); err != nil || len(files) != 0 {
		t.Fatal("watch wrote library files")
	}
}

func TestWatchTrackSelection(t *testing.T) {
	var info sourceInfo
	if err := json.Unmarshal([]byte(`{"formats":[
		{"url":"https://media.example/audio","protocol":"https","ext":"mp4","vcodec":"none","acodec":"aac"},
		{"url":"https://media.example/video","protocol":"https","ext":"mp4","acodec":"none"},
		{"url":"https://media.example/combined","protocol":"https","ext":"mp4","has_drm":"maybe"},
		{"url":"https://media.example/unsupported","protocol":"https","ext":"mp4","vcodec":"hevc"},
		{"url":"https://media.example/available","protocol":"m3u8_native","height":480}
	]}`), &info); err != nil {
		t.Fatal(err)
	}
	if tracks := watchTracks(info); len(tracks) != 1 || tracks[0].Type != hlsType {
		t.Fatal("expected only the combined, unprotected stream")
	}
	info.Live = true
	if len(watchTracks(info)) != 0 {
		t.Fatal("accepted live source")
	}
	for _, raw := range []string{"file:///tmp/example", "https://user:pass@example.org", "http://127.0.0.1", "http://localhost", "http://192.168.1.1", "http://[::ffff:127.0.0.1]", "https://[fe80::1]", "http://100.64.0.2"} {
		if validStreamURL(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
	if conn, err := streamDial(t.Context(), "tcp", "127.0.0.1:80"); err == nil {
		_ = conn.Close()
		t.Error("dialed private destination")
	}
}

func TestWatchPlaylist(t *testing.T) {
	const source = "http://media.example/video/index.m3u8"
	const playlist = "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXT-X-MAP:URI=\"init.mp4?auth=secret\"\n#EXTINF:6.0,secret\n../clip.m4s?auth=secret\n#EXT-X-ENDLIST\n"
	testSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/video/index.m3u8":
			_, _ = w.Write([]byte(playlist))
		case "/clip.m4s?auth=secret":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte("segment"))
		default:
			t.Errorf("unexpected URL: %s", r.URL)
		}
	})
	s := &watchSession{Tracks: []*watchTrack{{Type: hlsType, source: sourceFormat{URL: source}}}}
	if !storeWatch(s) {
		t.Fatal("cannot start session")
	}
	defer closeWatch(s.ID)
	path := "/stream?id=" + s.ID + "&track=0"
	w := relay(http.MethodGet, path, "")
	body := w.Body.String()
	if w.Code != 200 || strings.Contains(body, "secret") || !strings.Contains(body, path+"&part=0") || !strings.Contains(body, path+"&part=1") {
		t.Fatalf("bad playlist %s", body)
	}
	if w = relay(http.MethodGet, path+"&part=1", ""); w.Body.String() != "segment" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("bad segment response %s", w.Body)
	}
	if relay(http.MethodGet, path+"&part=2", "").Code != 404 {
		t.Fatal("unexpected segment accepted")
	}
	base, _ := url.Parse(source)
	for _, invalid := range []string{
		strings.Replace(playlist, "#EXT-X-ENDLIST", "", 1),
		strings.Replace(playlist, "../clip", "http://127.0.0.1/clip", 1),
		strings.Replace(playlist, "#EXTINF", "#EXT-X-KEY:METHOD=AES-128,URI=\"secret\"\n#EXTINF", 1),
		strings.Replace(playlist, "#EXTINF", "#EXT-X-STREAM-INF", 1),
	} {
		if _, _, err := rewritePlaylist([]byte(invalid), base, "test", 0); err == nil {
			t.Fatal("accepted unsupported playlist")
		}
	}
}

func TestWatchCloseCancelsFetch(t *testing.T) {
	started := make(chan struct{})
	testSource(t, func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	})
	s := &watchSession{Tracks: []*watchTrack{{Type: "video/mp4", source: sourceFormat{URL: "http://media.example/clip.mp4"}}}}
	if !storeWatch(s) {
		t.Fatal("cannot start session")
	}
	defer closeWatch(s.ID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		relay(http.MethodGet, "/stream?id="+s.ID+"&track=0", "")
	}()
	select {
	case <-started:
		closeWatch(s.ID)
	case <-time.After(3 * time.Second):
		t.Fatal("fetch never started")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream fetch still running")
	}
}

type watchTransport func(*http.Request) (*http.Response, error)

func (f watchTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestWatchAvailability(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var info sourceInfo
		data := fmt.Sprintf(`{"formats":[{"url":"https://media.example/clip.mp4","protocol":"https","ext":"mp4","available_at":%d.5}]}`, start.Unix()+5)
		if err := json.Unmarshal([]byte(data), &info); err != nil {
			t.Fatal(err)
		}
		s := &watchSession{Tracks: watchTracks(info)}
		if len(s.Tracks) != 1 || !storeWatch(s) {
			t.Fatal("missing watch session")
		}
		defer closeWatch(s.ID)
		path := "/stream?id=" + s.ID + "&track=0"
		old := streamClient
		defer func() { streamClient = old }()
		requests := 0
		streamClient = &http.Client{Transport: watchTransport(func(r *http.Request) (*http.Response, error) {
			requests++
			if time.Since(start) < 5500*time.Millisecond {
				t.Error("upstream request before available_at")
			}
			return &http.Response{StatusCode: 206, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader("ok"))}, nil
		})}

		// Abandon a request during the wait without contacting the source.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		Stream(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		if requests != 0 || time.Since(start) != time.Second {
			t.Fatal("did not cancel the wait")
		}

		for _, br := range []string{"bytes=0-1", "bytes=200-"} {
			if w := relay(http.MethodGet, path, br); w.Code != 206 || w.Body.String() != "ok" {
				t.Fatalf("failed to relay %s: %d", br, w.Code)
			}
			if time.Since(start) != 5500*time.Millisecond {
				t.Fatal("incorrect availability delay or repeated wait on seek")
			}
		}
		info.Formats[0].ReadyAt = 0
		info.ReadyAt = float64(start.Add(time.Hour).Unix())
		if len(watchTracks(info)) != 0 {
			t.Fatal("accepted a far-future source")
		}
	})
}

func TestWatchQualityWithSeparateAudio(t *testing.T) {
	audio := sourceFormat{URL: "http://media.example/audio?token=private", Ext: "m4a", Protocol: "http", Video: "none", Audio: "mp4a.40.2", Headers: map[string]string{"User-Agent": "audio-client"}}
	video := sourceFormat{URL: "http://media.example/video?token=private", Ext: "mp4", Protocol: "http", Video: "avc1.640028", Audio: "none", Height: 1080, Width: 1920}
	combined := video
	combined.Audio, combined.Height = audio.Audio, 360
	lower := video
	lower.Height = 360
	alternate := audio
	alternate.URL = "http://media.example/alternate"
	av1 := video
	av1.Video = "av01.0.08M.08"
	info := sourceInfo{Formats: []sourceFormat{alternate, audio, combined, lower, video, av1}}
	tracks := watchTracks(info)
	if len(tracks) != 2 || tracks[0].Quality != 360 || tracks[0].audio != nil || tracks[1].Quality != 1080 || tracks[1].VideoCodec != video.Video || tracks[1].AudioCodec != audio.Audio {
		t.Fatal("expected one combined 360p track and one paired H.264 1080p track")
	}
	body, err := json.Marshal(tracks)
	if err != nil || strings.Contains(string(body), "private") || strings.Contains(string(body), "media.example") || strings.Contains(string(body), "audio-client") {
		t.Fatal("leaked track details")
	}
	testSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/audio" || r.URL.Query().Get("token") != "private" || r.UserAgent() != "audio-client" || r.Header.Get("Cookie") != "" {
			t.Error("wrong audio source or request headers")
		}
		w.Header().Set("Content-Type", "audio/mp4")
		http.ServeContent(w, r, "audio.m4a", time.Time{}, strings.NewReader("0123456789"))
	})
	s := &watchSession{Tracks: tracks}
	if !storeWatch(s) {
		t.Fatal("cannot start session")
	}
	defer closeWatch(s.ID)
	path := "/stream?id=" + s.ID
	w := relay(http.MethodGet, path+"&track=1&audio=1", "bytes=3-6")
	if w.Code != 206 || w.Header().Get("Content-Type") != "audio/mp4" || w.Body.String() != "3456" {
		t.Fatalf("unexpected audio response: %d %s", w.Code, w.Body)
	}
	for _, query := range []string{"&track=0&audio=1", "&track=1&audio=2", "&track=1&audio=1&part=0"} {
		if relay(http.MethodGet, path+query, "").Code != 404 {
			t.Fatalf("accepted %q", query)
		}
	}
}

func TestWatchRejectsUnusableAudio(t *testing.T) {
	video := sourceFormat{URL: "https://media.example/video", Ext: "mp4", Protocol: "https", Video: "avc1.640028", Audio: "none", Height: 720}
	audio := sourceFormat{URL: "https://media.example/audio", Ext: "m4a", Protocol: "https", Video: "none", Audio: "mp4a.40.2"}
	for _, change := range []func(*sourceFormat){
		func(f *sourceFormat) { f.DRM = true },
		func(f *sourceFormat) { f.URL = "http://127.0.0.1/private" },
		func(f *sourceFormat) { f.Audio = "opus" },
		func(f *sourceFormat) { f.Protocol = "m3u8_native" },
		func(f *sourceFormat) { f.ReadyAt = float64(time.Now().Add(time.Hour).Unix()) },
	} {
		invalid := audio
		change(&invalid)
		if len(watchTracks(sourceInfo{Formats: []sourceFormat{video, invalid}})) != 0 {
			t.Fatal("paired unusable audio or exposed silent video")
		}
	}
}
