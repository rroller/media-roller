package media

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

func (m Media) IsImage() bool {
	return imageExtension(filepath.Ext(m.Name))
}

func imageExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}

func redditHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return host == "reddit.com" || strings.HasSuffix(host, ".reddit.com") || host == "redd.it"
}

// Reddit sometimes redirects an image to a /media page with an encoded URL.
// Only take a Reddit-hosted image from a nested link or extractor diagnostic.
func redditImageURL(u *url.URL) string {
	if redditHost(u) && strings.TrimSuffix(u.Path, "/") == "/media" {
		nested, err := url.Parse(u.Query().Get("url"))
		if err != nil {
			return ""
		}
		u = nested
	}
	if u.Scheme != "https" || u.User != nil || (u.Host != "i.redd.it" && u.Host != "preview.redd.it") {
		return ""
	}
	if !imageExtension(path.Ext(u.Path)) {
		return ""
	}
	return u.String()
}

func directImageURL(u *url.URL) string {
	if imageURL := redditImageURL(u); imageURL != "" {
		return imageURL
	}
	if imageExtension(path.Ext(u.Path)) || imageExtension("."+u.Query().Get("format")) {
		return u.String()
	}
	return ""
}

// yt-dlp resolves Reddit permalinks with the user's existing session before
// reporting an unsupported image. Never fetch arbitrary URLs from stderr.
func redditImageFallback(source *url.URL, diagnostics diagnosticTail) string {
	if !redditHost(source) {
		return ""
	}
	for line := range strings.Lines(string(diagnostics)) {
		_, value, ok := strings.Cut(line, "Unsupported URL:")
		if !ok {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(value))
		if err == nil {
			if imageURL := redditImageURL(u); imageURL != "" {
				return imageURL
			}
		}
	}
	return ""
}

// Use curl's Netscape cookie and proxy support, including SOCKS. Only the
// server sets flags and paths. Never log the URL, credentials or diagnostics.
func curlArgs(tmp, cookieFile, proxy string) []string {
	args := []string{"--disable", "--silent", "--fail", "--globoff", "--location", "--max-redirs", "5",
		"--proto", "=http,https", "--proto-redir", "=http,https", "--output", tmp}
	if cookieFile != "" {
		args = append(args, "--cookie", cookieFile)
	}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	return args
}

func downloadImage(ctx context.Context, source, dir, id, cookieFile, proxy string) (string, error) {
	tmp := filepath.Join(dir, ".image.part")
	args := append(curlArgs(tmp, cookieFile, proxy), "--header", "Accept: image/gif,image/png,image/jpeg,image/webp")
	if u, err := url.Parse(source); err == nil && redditImageURL(u) != "" {
		args = append(args, "--referer", "https://www.reddit.com/")
	}
	args = append(args, "--", source)
	if err := mediaCommand(ctx, "curl", args...).Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return "Image downloads require curl. Install curl on the server and retry.", err
		}
		return "Unable to download the image. Check the link and access to the file.", err
	}
	ext, err := imageFileExtension(tmp)
	if err != nil {
		return "The link did not return a supported image. Try a direct JPEG, PNG, GIF or WebP link.", err
	}
	if err := os.Rename(tmp, filepath.Join(dir, id+ext)); err != nil {
		return "Unable to save the image.", err
	}
	return "", nil
}

// Use the file contents, never the URL suffix or the server's Content-Type.
// Check the container without decompressing an animation into memory.
func imageFileExtension(filename string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	var head [16]byte
	invalid := errors.New("invalid or unsupported image")
	if _, err := f.ReadAt(head[:], 0); err != nil {
		return "", invalid
	}
	if http.DetectContentType(head[:]) == "image/webp" {
		if int64(binary.LittleEndian.Uint32(head[4:8]))+8 == info.Size() && info.Size() > 20 {
			return ".webp", nil
		}
		return "", invalid
	}
	cfg, format, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return "", invalid
	}
	var end [12]byte
	if _, err := f.ReadAt(end[:], info.Size()-12); err != nil {
		return "", invalid
	}
	switch format {
	case "gif":
		if end[11] == 0x3b {
			return ".gif", nil
		}
	case "jpeg":
		if end[10] == 0xff && end[11] == 0xd9 {
			return ".jpg", nil
		}
	case "png":
		if string(end[4:8]) == "IEND" {
			return ".png", nil
		}
	}
	return "", invalid
}
