package media

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Validate the actual dial target, including after DNS and redirects.
func publicStreamIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() &&
		!netip.MustParsePrefix("100.64.0.0/10").Contains(ip) &&
		!netip.MustParsePrefix("0.0.0.0/8").Contains(ip)
}

func validStreamURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 16384 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.EqualFold(u.Hostname(), "localhost") {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err != nil || publicStreamIP(ip)
}

func streamDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 8 * time.Second}
	for _, ip := range ips {
		if !publicStreamIP(ip) {
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("unavailable media host")
}

// Only the administrator-configured proxy can replace direct dialing.
// A proxy performs its own DNS resolution and network filtering.
func newStreamClient() *http.Client {
	transport := &http.Transport{DialContext: streamDial, ResponseHeaderTimeout: 20 * time.Second, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
	if address := strings.TrimSpace(os.Getenv("MR_PROXY")); address != "" {
		if !strings.Contains(address, "://") {
			address = "http://" + address
		}
		proxy, err := url.Parse(address)
		transport.Proxy = func(*http.Request) (*url.URL, error) { return proxy, err }
		transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	}
	return &http.Client{Transport: transport, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 5 || !validStreamURL(r.URL.String()) {
			return errors.New("invalid media redirect")
		}
		r.Header.Del("Referer")
		return nil
	}}
}

var streamClient = newStreamClient()
var streamRange = regexp.MustCompile(`^bytes=([0-9]{1,19}-[0-9]{0,19}|-[0-9]{1,19})$`)
var relaySlots = make(chan struct{}, 12)

func (track *watchTrack) open(ctx context.Context, method, raw, byteRange string) (*http.Response, error) {
	if !validStreamURL(raw) {
		return nil, errors.New("invalid media URL")
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, nil)
	if err != nil {
		return nil, err
	}
	// Do not forward browser cookies or arbitrary request/response headers.
	for _, name := range []string{"User-Agent", "Referer", "Origin", "Accept-Language"} {
		if value := track.source.Headers[name]; value != "" {
			req.Header.Set(name, value)
		}
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	return streamClient.Do(req)
}

func Stream(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Accel-Buffering", "no")
	q := r.URL.Query()
	watches.Lock()
	s := watches.active[q.Get("id")]
	watches.Unlock()
	index, err := strconv.Atoi(q.Get("track"))
	if s == nil || err != nil || index < 0 || index >= len(s.Tracks) {
		http.NotFound(w, r)
		return
	}
	select {
	case relaySlots <- struct{}{}:
		defer func() { <-relaySlots }()
	default:
		http.Error(w, "Player busy", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	track := s.Tracks[index]
	if q.Has("audio") {
		if q.Get("audio") != "1" || track.audio == nil || q.Has("part") {
			http.NotFound(w, r)
			return
		}
		track = track.audio
	}
	// Wait before any upstream request, including Safari's initial range
	// probe and HLS playlist fetches. Seeks after this time are immediate.
	if delay := time.Until(track.readyAt); delay > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
	target, kind := track.source.URL, track.Type
	if kind == hlsType {
		if !q.Has("part") {
			track.servePlaylist(ctx, w, s.ID, index)
			return
		}
		part, err := strconv.Atoi(q.Get("part"))
		track.mu.Lock()
		if err != nil || part < 0 || part >= len(track.segments) {
			track.mu.Unlock()
			http.NotFound(w, r)
			return
		}
		target, kind = track.segments[part], "video/mp2t"
		track.mu.Unlock()
		if u, err := url.Parse(target); err == nil && (strings.HasSuffix(u.Path, ".mp4") || strings.HasSuffix(u.Path, ".m4s")) {
			kind = "video/mp4"
		}
	}
	byteRange := r.Header.Get("Range")
	if byteRange != "" && !streamRange.MatchString(byteRange) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	resp, err := track.open(ctx, r.Method, target, byteRange)
	if err != nil {
		http.Error(w, "Source unavailable", http.StatusBadGateway)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		h.Set("Content-Range", resp.Header.Get("Content-Range"))
		w.WriteHeader(resp.StatusCode)
		return
	}
	mime, _, _ := strings.Cut(strings.ToLower(resp.Header.Get("Content-Type")), ";")
	binary := mime == "application/octet-stream" || mime == "binary/octet-stream" || mime == "application/mp4"
	media := binary || strings.HasPrefix(mime, "video/")
	if kind == "audio/mp4" {
		media = binary || mime == "audio/mp4" || mime == "audio/x-m4a"
	}
	if (resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent) || !media {
		http.Error(w, "Source unavailable", http.StatusBadGateway)
		return
	}
	for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := resp.Header.Get(name); value != "" {
			h.Set(name, value)
		}
	}
	h.Set("Content-Type", kind)
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, resp.Body)
	}
}
