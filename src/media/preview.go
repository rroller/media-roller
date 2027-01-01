package media

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

// The full yt-dlp result can include signed
// URLs, authentication headers and cookies, and must never reach the browser.
type sourceFormat struct {
	ReadyAt  float64           `json:"available_at"`
	Width    int               `json:"width"`
	Height   int               `json:"height"`
	Bytes    float64           `json:"filesize"`
	Approx   float64           `json:"filesize_approx"`
	Video    string            `json:"vcodec"`
	DRM      drmFlag           `json:"has_drm"`
	Audio    string            `json:"acodec"`
	Ext      string            `json:"ext"`
	Protocol string            `json:"protocol"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"http_headers"`
}

// yt-dlp also uses "maybe" for uncertain protection.
type drmFlag bool

func (d *drmFlag) UnmarshalJSON(data []byte) error {
	*d = string(data) != "false" && string(data) != "null"
	return nil
}

type sourceInfo struct {
	Live bool `json:"is_live"`
	sourceFormat
	Title     string         `json:"title"`
	Thumbnail string         `json:"thumbnail"`
	Duration  float64        `json:"duration"`
	Formats   []sourceFormat `json:"formats"`
	Requested []sourceFormat `json:"requested_formats"`
}

type preview struct {
	Title     string `json:"title"`
	Thumbnail string `json:"thumbnail,omitempty"`
	Duration  int    `json:"duration,omitempty"`
	Width     int    `json:"width,omitempty"`
	Height    int    `json:"height,omitempty"`
	Qualities []int  `json:"qualities,omitempty"`
	Size      int64  `json:"size,omitempty"`
}

func (f sourceFormat) size() int64 {
	if f.Bytes > 0 {
		return int64(f.Bytes)
	}
	return int64(f.Approx)
}

func (f sourceFormat) resolution() int {
	if bool(f.DRM) || f.Video == "none" {
		return 0
	}
	if f.Width > 0 && f.Height > 0 {
		return min(f.Width, f.Height)
	}
	return f.Height
}

func (s sourceInfo) summary() preview {
	p := preview{Title: s.Title, Duration: int(s.Duration), Width: s.Width, Height: s.Height, Size: s.size()}
	if p.Size <= 0 {
		for _, track := range s.Requested {
			if track.size() <= 0 {
				p.Size = 0
				break
			}
			p.Size += track.size()
		}
	}
	for _, format := range s.Formats {
		if q := format.resolution(); q > 0 && q <= 8640 {
			p.Qualities = append(p.Qualities, q)
		}
	}
	if len(p.Qualities) == 0 && s.resolution() > 0 && s.resolution() <= 8640 {
		p.Qualities = []int{s.resolution()}
	}
	slices.Sort(p.Qualities)
	p.Qualities = slices.Compact(p.Qualities)
	slices.Reverse(p.Qualities)
	return p
}

// Stop the child on oversized output instead of buffering unbounded metadata.
func readTool(ctx context.Context, limit int64, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := mediaCommand(ctx, name, args...)
	var diagnostics diagnosticTail
	if name == "yt-dlp" {
		cmd.Stderr = &diagnostics
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	if err != nil || int64(len(data)) > limit {
		cancel()
		_ = cmd.Wait()
		return nil, errors.New("unable to read bounded result")
	}
	err = cmd.Wait()
	if err != nil && tikTokRegion.Match(diagnostics) {
		return nil, errTikTokRegion
	}
	return data, err
}

// Keep this projection in sync with sourceInfo, including sourceFormat for
// direct files. Automatic caption catalogs alone can exceed the 8 MiB limit.
const linkMetadata = "%(.{title,thumbnail,duration,is_live,width,height,filesize,filesize_approx," +
	"available_at,vcodec,acodec,has_drm,ext,protocol,url,http_headers,formats,requested_formats})j"

func inspectLink(ctx context.Context, req downloadRequest) (sourceInfo, error) {
	var info sourceInfo
	if err := req.validate(); err != nil {
		return info, err
	}
	source, _ := url.Parse(req.mediaURL)
	if image := directImageURL(source); image != "" {
		return sourceInfo{Title: source.Hostname(), Thumbnail: image}, nil
	}
	cookie, err := configuredCookieFile()
	if err != nil {
		return info, err
	}
	args := []string{"--ignore-config", "--no-cache-dir", "--no-playlist", "--playlist-items", "1", "--skip-download", "--print", linkMetadata}
	args = append(args, req.sourceArgs(cookie, strings.TrimSpace(os.Getenv("MR_PROXY")))...)
	data, err := readTool(ctx, 8<<20, "yt-dlp", append(args, "--", req.mediaURL)...)
	if err != nil {
		return info, err
	}
	if err = json.Unmarshal(data, &info); err != nil || info.Title == "" {
		return sourceInfo{}, errors.New("no preview metadata")
	}
	return info, nil
}

// A small raster image, never the remote thumbnail URL or arbitrary HTML.
func previewImage(ctx context.Context, raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	args := curlArgs("-", "", strings.TrimSpace(os.Getenv("MR_PROXY")))
	args = append(args, "--max-time", "4", "--max-filesize", "1048576", "--", raw)
	data, err := readTool(ctx, 1<<20, "curl", args...)
	if err != nil {
		return ""
	}
	switch mime := http.DetectContentType(data); mime {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return ""
}

func previewRequest(w http.ResponseWriter, r *http.Request) (downloadRequest, error) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil || len(r.PostForm) != 1 || len(r.PostForm["url"]) != 1 {
		return downloadRequest{}, errors.New("provide one link")
	}
	return parseDownloadRequest(r.PostForm.Encode())
}

func Preview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	req, err := previewRequest(w, r)
	if err != nil {
		http.Error(w, "Enter a valid HTTP or HTTPS link.", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	if !limits.slots.TryAcquire(1) {
		http.Error(w, "All download slots are busy. Try preview again shortly.", http.StatusServiceUnavailable)
		return
	}
	defer limits.slots.Release(1)
	info, err := inspectLink(ctx, req)
	if err != nil {
		http.Error(w, lookupMessage(err, "Preview unavailable. You can still try downloading this link."), http.StatusUnprocessableEntity)
		return
	}
	result := info.summary()
	result.Thumbnail = previewImage(ctx, info.Thumbnail)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
