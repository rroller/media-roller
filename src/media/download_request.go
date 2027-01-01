package media

import (
	"cmp"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"media-roller/src/utils"
)

// Only these fields can affect yt-dlp. No query key becomes a command argument.
type downloadRequest struct {
	saved                         *savedInput
	mediaURL, id, proxy           string
	format, formatSort            string
	mergeFormat, recodeVideo      string
	audioFormat, audioQuality     string
	playlistItems                 string
	preset, quality               string
	clipStart, clipDuration       int
	extractAudio                  bool
	noPlaylist, noCookies         bool
	embedMetadata, embedThumbnail bool
}

var (
	audioFormats      = regexp.MustCompile(`^(best|aac|alac|flac|m4a|mp3|opus|vorbis|wav)$`)
	audioQualities    = regexp.MustCompile(`^([0-9]|10|[1-9][0-9]{0,3}[kK])$`)
	mergeFormats      = regexp.MustCompile(`^(avi|flv|mkv|mov|mp4|webm)(/(avi|flv|mkv|mov|mp4|webm))*$`)
	videoFormats      = regexp.MustCompile(`^(avi|flv|gif|mkv|mov|mp4|webm|aac|aiff|alac|flac|m4a|mka|mp3|ogg|opus|vorbis|wav)$`)
	playlistSelection = regexp.MustCompile(`^[0-9,:-]*[0-9][0-9,:-]*$`)
	museShare         = regexp.MustCompile(`^(?i:https?://(?:www\.)?muse\.ai)/share/m/[A-Za-z0-9_-]+/?(?:[?#]|$)`)
	bareDomain        = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9-]*\.)+[a-zA-Z]{2,}(:[0-9]+)?([/?#]|$)`)
)

func parseDownloadRequest(rawQuery string) (downloadRequest, error) {
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return downloadRequest{}, errors.New("invalid download query")
	}
	var req downloadRequest
	fields := map[string]*string{
		"--format":              &req.format,
		"-f":                    &req.format,
		"--format-sort":         &req.formatSort,
		"-S":                    &req.formatSort,
		"--playlist-items":      &req.playlistItems,
		"-I":                    &req.playlistItems,
		"--audio-format":        &req.audioFormat,
		"--audio-quality":       &req.audioQuality,
		"--proxy":               &req.proxy,
		"--merge-output-format": &req.mergeFormat,
		"--recode-video":        &req.recodeVideo,
	}
	switches := map[string]*bool{
		"--extract-audio":   &req.extractAudio,
		"-x":                &req.extractAudio,
		"--no-playlist":     &req.noPlaylist,
		"--no-cookies":      &req.noCookies,
		"--embed-metadata":  &req.embedMetadata,
		"--add-metadata":    &req.embedMetadata,
		"--embed-thumbnail": &req.embedThumbnail,
	}

	// Keep the original option spellings in the cache key for existing clients.
	cacheArgs := make(map[string]string)
	for key, values := range query {
		if key != "url" && key != "preset" && key != "quality" && fields[key] == nil && switches[key] == nil {
			if strings.HasPrefix(key, "-") {
				return downloadRequest{}, errors.New("unsupported download option")
			}
			continue // Older clients may include unrelated query parameters.
		}
		if len(values) != 1 {
			return downloadRequest{}, errors.New("duplicate download parameter " + key)
		}
		value := values[0]
		switch {
		case key == "url":
			input := strings.TrimSpace(value)
			if strings.HasPrefix(input, "-") {
				return downloadRequest{}, errors.New("a valid HTTP or HTTPS media URL is required")
			}
			req.mediaURL = utils.NormalizeUrl(input)
			continue
		case key == "quality":
			if value == "" || value == "best" {
				continue
			}
			req.quality = value
		case key == "preset":
			value = strings.ToLower(strings.TrimSpace(value))
			switch value {
			case "", "auto":
				continue
			case "iphone":
				value = "ios"
			case "audio":
				value = "mp3"
			case "datasaver":
				value = "data-saver"
			case "original", "ios", "messaging", "mp3", "gif", "data-saver":
			default:
				return downloadRequest{}, errors.New("unsupported download preset")
			}
			req.preset = value
		case fields[key] != nil:
			if *fields[key] != "" || strings.TrimSpace(value) == "" {
				return downloadRequest{}, errors.New("duplicate or empty download option " + key)
			}
			*fields[key] = value
		case switches[key] != nil:
			if *switches[key] || value != "" {
				return downloadRequest{}, errors.New(key + " must appear once without a value")
			}
			*switches[key] = true
		}
		cacheArgs[key] = value
	}
	if req.preset == "gif" {
		if err := req.parseClip(query); err != nil {
			return downloadRequest{}, err
		}
		// GetMD5Hash sorts values independently of keys. Keep the times ordered.
		cacheArgs["clip"] = strconv.Itoa(req.clipStart) + ":" + strconv.Itoa(req.clipDuration)
	}
	if (req.convertsVideo() || req.preset == "original") && (req.extractAudio || req.audioFormat != "" ||
		req.audioQuality != "" || req.recodeVideo != "" || req.mergeFormat != "") {
		return downloadRequest{}, errors.New("preset=" + req.preset + " cannot be combined with audio or conversion options")
	}
	if req.preset == "mp3" {
		if req.recodeVideo != "" || req.mergeFormat != "" || (req.audioFormat != "" && req.audioFormat != "mp3") {
			return downloadRequest{}, errors.New("preset=mp3 cannot be combined with other output formats")
		}
		req.extractAudio, req.audioFormat = true, "mp3"
		req.format = cmp.Or(req.format, "bestaudio/best")
	}
	cacheURL := req.mediaURL
	if bareDomain.MatchString(req.mediaURL) {
		req.mediaURL = "https://" + req.mediaURL
	}
	// Older versions may have cached an unplayable MP4 for this GIF.
	// Keep those files accessible by ID without serving them as images.
	if source, err := url.Parse(req.mediaURL); err == nil && directImageURL(source) != "" {
		cacheArgs["image"] = "original"
	}
	req.id = GetMD5Hash(cacheURL, cacheArgs)
	if err := req.validate(); err != nil {
		return downloadRequest{}, err
	}
	return req, nil
}

func (req *downloadRequest) parseClip(query url.Values) error {
	var err error
	if len(query["start"]) > 1 || len(query["duration"]) > 1 {
		return errors.New("provide only one GIF start and duration")
	}
	req.clipStart, err = strconv.Atoi(cmp.Or(query.Get("start"), "0"))
	if err != nil || req.clipStart < 0 || req.clipStart > 86400 {
		return errors.New("GIF start must be 0 to 86400 whole seconds")
	}
	req.clipDuration, err = strconv.Atoi(cmp.Or(query.Get("duration"), "5"))
	if err != nil || req.clipDuration < 1 || req.clipDuration > 15 {
		return errors.New("GIF duration must be 1 to 15 whole seconds")
	}
	return nil
}

func validateProxyOverride(address string) error {
	enabled, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("MR_ALLOW_PROXY_OVERRIDE")))
	if err != nil || !enabled {
		return errors.New("--proxy is disabled by the server. To enable it, set MR_ALLOW_PROXY_OVERRIDE=true on the server and restart media-roller")
	}
	invalid := errors.New("invalid proxy address for --proxy")
	if strings.HasPrefix(address, "-") || strings.IndexFunc(address, unicode.IsControl) >= 0 {
		return invalid
	}
	// Older clients also pass host:port without an explicit scheme.
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") {
		return invalid
	}
	switch u.Scheme {
	case "http", "https", "socks4", "socks4a", "socks5", "socks5h":
		return nil
	default:
		return invalid
	}
}

func (req downloadRequest) validate() error {
	if req.proxy != "" {
		if err := validateProxyOverride(req.proxy); err != nil {
			return err
		}
	}
	if !isValidId(req.id) {
		return errors.New("invalid download ID")
	}
	parsed, err := url.Parse(req.mediaURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" || parsed.User != nil || strings.IndexFunc(req.mediaURL, unicode.IsControl) >= 0 {
		return errors.New("a valid HTTP or HTTPS media URL is required")
	}
	if req.quality != "" {
		pixels, err := strconv.Atoi(req.quality)
		if err != nil || pixels < 1 || pixels > 8640 || strconv.Itoa(pixels) != req.quality {
			return errors.New("quality must be best or a resolution such as 720")
		}
		if req.format != "" || req.formatSort != "" || req.extractAudio || req.preset == "gif" || req.preset == "data-saver" {
			return errors.New("quality cannot be combined with format overrides, audio extraction, GIF or Data saver")
		}
	}
	// Name the option without returning client values or credentials.
	switch {
	case invalidFormatValue(req.format):
		return errors.New("invalid value for --format (-f)")
	case invalidFormatValue(req.formatSort):
		return errors.New("invalid value for --format-sort (-S)")
	case req.mergeFormat != "" && (len(req.mergeFormat) > 128 || !mergeFormats.MatchString(req.mergeFormat)):
		return errors.New("invalid value for --merge-output-format, expected containers such as mp4/mkv")
	case req.recodeVideo != "" && !videoFormats.MatchString(req.recodeVideo):
		return errors.New("invalid value for --recode-video, expected one format such as mp4")
	case req.audioFormat != "" && !audioFormats.MatchString(req.audioFormat):
		return errors.New("invalid value for --audio-format, expected one format such as mp3")
	case req.audioQuality != "" && !audioQualities.MatchString(req.audioQuality):
		return errors.New("invalid value for --audio-quality, expected 0 to 10 or a bitrate such as 192K")
	case req.playlistItems != "" && (len(req.playlistItems) > 4096 || !playlistSelection.MatchString(req.playlistItems)):
		return errors.New("invalid value for --playlist-items (-I), expected indices or ranges such as 1:3,7")
	}
	return nil
}

func invalidFormatValue(value string) bool {
	return len(value) > 4096 || strings.HasPrefix(strings.TrimSpace(value), "-") || strings.IndexFunc(value, unicode.IsControl) >= 0
}

func (req downloadRequest) sourceArgs(cookieFile, proxy string) []string {
	var args []string
	// Muse can send 103 Early Hints before the share page. Use yt-dlp's
	// curl-backed generic extractor so it reads the final response.
	if museShare.MatchString(req.mediaURL) {
		args = append(args, "--extractor-args", "generic:impersonate")
	}
	if req.noCookies {
		args = append(args, "--no-cookies")
	} else if cookieFile != "" {
		args = append(args, "--cookies", cookieFile)
	}
	if proxy != "" {
		args = append(args, "--proxy", proxy)
	}
	return args
}

func (req downloadRequest) downloaderArgs(cookieFile, proxy, dir string) []string {
	args := req.sourceArgs(cookieFile, proxy)
	format := "bestvideo[ext=mp4]+bestaudio[ext=m4a]/best[ext=mp4]/best"
	sortBy, merge := "codec:h264", "mp4"
	switch req.preset {
	case "ios":
		format = "bv*[vcodec^=avc1][ext=mp4]+ba[acodec^=mp4a]/b[ext=mp4][vcodec^=avc1]/best[ext=mp4]/best"
	case "original":
		format, sortBy, merge = "bv*+ba/b/bv/ba", "", ""
	case "messaging":
		format, sortBy, merge = "bv*+ba/b/bv", "res:1080,codec:h264", ""
	case "data-saver":
		format, sortBy, merge = "bv*+ba/b/bv", "res:480,codec:h264", ""
	case "gif":
		format, sortBy, merge = "bv/b", "res:480", ""
	}
	if req.quality != "" {
		// Prefer resolution before codecs. res uses the smaller dimension,
		// so a portrait 720x1280 clip and a landscape 1280x720 clip match.
		format, sortBy = "bv*+ba/b/bv", "res:"+req.quality
		if req.preset != "original" {
			sortBy += ",codec:h264"
		}
		args = append(args, "--format-sort-force")
	}
	args = append(args, "--format", cmp.Or(req.format, format))
	if order := cmp.Or(req.formatSort, sortBy); order != "" {
		args = append(args, "--format-sort", order)
	}
	if container := cmp.Or(req.mergeFormat, merge); container != "" {
		args = append(args, "--merge-output-format", container)
	}
	args = append(args,
		"--trim-filenames", "100", "--restrict-filenames", "--write-info-json",
		"--output", filepath.Join(dir, "%(id)s.%(ext)s"),
	)
	if req.extractAudio {
		args = append(args, "--extract-audio")
	}
	if (req.preset == "" && !req.extractAudio) || req.recodeVideo != "" {
		// A site extractor may return a GIF even when the post URL has no suffix.
		args = append(args, "--recode-video", cmp.Or(req.recodeVideo, "gif>gif/mp4"))
	}
	if req.audioFormat != "" {
		args = append(args, "--audio-format", req.audioFormat)
	}
	if req.audioQuality != "" {
		args = append(args, "--audio-quality", req.audioQuality)
	}
	if req.noPlaylist || req.convertsVideo() {
		args = append(args, "--no-playlist")
	}
	if req.playlistItems != "" {
		args = append(args, "--playlist-items="+req.playlistItems)
	}
	if req.embedMetadata {
		args = append(args, "--embed-metadata")
	}
	if req.embedThumbnail {
		args = append(args, "--embed-thumbnail")
	}
	args = append(args, progressArgs...)
	return append(args, "--", req.mediaURL)
}
