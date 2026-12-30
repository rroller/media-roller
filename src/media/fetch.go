package media

import (
	"cmp"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"media-roller/templates"

	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"
)

type Media struct {
	Id          string
	Name        string
	SizeInBytes int64
	HumanSize   string
}

var fetchIndexTmpl = template.Must(template.ParseFS(templates.Files, "media/index.html"))

// Where the media files are saved. Always has a trailing slash
var downloadDir = getDownloadDir()
var idCharSet = regexp.MustCompile(`^[a-zA-Z0-9]+$`).MatchString

func Index(w http.ResponseWriter, _ *http.Request) {
	var medias []Media
	if isMediaListEnabled() {
		var err error
		medias, err = getAllMedia()
		if err != nil {
			log.Error().Err(err).Msg("Unable to list downloaded media")
		}
	}
	data := map[string]any{
		"media":        medias,
		"ytDlpVersion": CachedYtDlpVersion,
	}
	if err := fetchIndexTmpl.Execute(w, data); err != nil {
		log.Error().Msgf("Error rendering template: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
	}
}

// DeleteMedia removes the downloaded media and its metadata for one download ID.
func DeleteMedia(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	if !isValidId(id) {
		http.Error(w, "Invalid file ID", http.StatusBadRequest)
		return
	}

	if err := os.RemoveAll(getMediaDirectory(id)); err != nil {
		log.Error().Err(err).Msgf("Unable to delete media %s", id)
		http.Error(w, "Unable to delete media", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func FetchMedia(w http.ResponseWriter, r *http.Request) {
	req, validationErr := parseDownloadRequest(r.URL.RawQuery)
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}

	defer holdDownload(req.id)()
	media, ytdlpErrorMessage, err := getMediaResults(req)
	data := map[string]any{
		"url":          req.mediaURL,
		"media":        media,
		"error":        ytdlpErrorMessage,
		"ytDlpVersion": CachedYtDlpVersion,
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusGatewayTimeout)
		}
		_ = fetchIndexTmpl.Execute(w, data)
		return
	}

	if err = fetchIndexTmpl.Execute(w, data); err != nil {
		log.Error().Msgf("Error rendering template: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
	}
}

func FetchMediaApi(w http.ResponseWriter, r *http.Request) {
	req, validationErr := parseDownloadRequest(r.URL.RawQuery)
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}
	defer holdDownload(req.id)()
	medias, message, err := getMediaResults(req)
	if err != nil {
		log.Error().Err(err).Msg("Error getting media results")
		status := http.StatusBadRequest
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
		}
		http.Error(w, message, status)
		return
	}
	if len(medias) == 0 {
		log.Error().Msgf("not media found")
		http.Error(w, "Media not found", http.StatusBadRequest)
		return
	}

	// just take the first one
	streamFileToClientById(w, r, medias[0].Id)
}

var downloads singleflight.Group

type downloadResult struct {
	files   []Media
	message string
}

func getMediaResults(req downloadRequest) ([]Media, string, error) {
	// The ID includes the URL and options. Share the cache check, download
	// and conversion, but let every HTTP request stream its own response.
	result, err, _ := downloads.Do(req.id, func() (any, error) {
		files, message, err := loadOrDownload(req)
		return downloadResult{files: files, message: message}, err
	})
	download := result.(downloadResult)
	return download.files, download.message, err
}

func loadOrDownload(req downloadRequest) ([]Media, string, error) {
	if !isValidId(req.id) {
		return nil, "Invalid download ID", errors.New("invalid download ID")
	}
	medias, err := getAllFilesForId(req.id)
	if err != nil {
		return nil, "Unable to read the download directory.", err
	}
	if len(medias) != 0 {
		return medias, "", nil
	}

	// One deadline per shared job. A single caller disconnecting must not
	// cancel work another caller is waiting for.
	ctx, cancel := context.WithTimeout(context.Background(), limits.timeout)
	defer cancel()
	if err := limits.slots.Acquire(ctx, 1); err != nil {
		return nil, "Timed out waiting for a download slot. Try again later.", err
	}
	defer limits.slots.Release(1)

	// Keep partial files and conversion inputs out of the cache. Using the
	// same filesystem lets us publish each completed file with a rename.
	if err := os.MkdirAll(downloadDir, 0755); err != nil {
		return nil, "Unable to create the download directory.", err
	}
	stage, err := os.MkdirTemp(downloadDir, ".pending-")
	if err != nil {
		return nil, "Unable to create a temporary download directory.", err
	}
	defer func() {
		if err := os.RemoveAll(stage); err != nil {
			log.Warn().Err(err).Msg("Unable to clean up temporary download")
		}
	}()
	message, err := downloadMedia(ctx, req, stage)
	if ctx.Err() != nil {
		return nil, "Download timed out. Try again or increase MR_DOWNLOAD_TIMEOUT on the server.", ctx.Err()
	}
	if err != nil {
		return nil, message, err
	}
	medias, err = publishMedia(stage, req.id)
	if err != nil {
		return nil, "Unable to save downloaded media.", err
	}
	if len(medias) == 0 {
		return nil, "No playable media was downloaded. Check the link and try again.", errors.New("no completed media")
	}
	return medias, "", nil
}

func downloadMedia(ctx context.Context, req downloadRequest, dir string) (string, error) {
	if err := req.validate(); err != nil {
		return err.Error(), err
	}
	var cookieFile string
	if !req.noCookies {
		var cookieErr error
		cookieFile, cookieErr = configuredCookieFile()
		if cookieErr != nil {
			message := "unable to access cookies.txt in MR_COOKIES_DIR. Check the file and directory permissions"
			return message, errors.New(message)
		}
	}
	proxy := cmp.Or(req.proxy, strings.TrimSpace(os.Getenv("MR_PROXY")))
	source, _ := url.Parse(req.mediaURL) // already validated above
	if imageURL := directImageURL(source); imageURL != "" {
		return downloadImage(ctx, imageURL, dir, req.id, cookieFile, proxy)
	}
	args := req.downloaderArgs(cookieFile, proxy, dir)
	log.Info().Msgf("Downloading media %s", req.id)
	cmd := mediaCommand(ctx, "yt-dlp", args...)

	// Downloader output can include URLs, cookies and proxy credentials.
	// Capture only the last diagnostics and return fixed messages to clients.
	var diagnostics diagnosticTail
	cmd.Stderr = &diagnostics
	if err := cmd.Run(); err != nil {
		if imageURL := redditImageFallback(source, diagnostics); imageURL != "" {
			return downloadImage(ctx, imageURL, dir, req.id, cookieFile, proxy)
		}
		log.Error().Err(err).Msg("yt-dlp failed")
		return downloadFailure(diagnostics, strings.Contains(proxy, "@")), err
	}
	if req.ios {
		if err := ensureIosCompatible(ctx, dir, req.id); err != nil {
			message := "Downloaded media could not be converted to iOS-compatible H.264/AAC MP4."
			log.Error().Err(err).Msg(message)
			return message, err
		}
	}

	return "", nil
}

// Returns the relative directory containing the media file, with a trailing slash.
// Id is expected to be pre validated
func getMediaDirectory(id string) string {
	return downloadDir + id + "/"
}

func getAllFilesForId(id string) ([]Media, error) {
	return listMedia(getMediaDirectory(id), id)
}

// getAllMedia returns every downloaded media file.
func getAllMedia() ([]Media, error) {
	entries, err := os.ReadDir(downloadDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	var medias []Media
	for _, entry := range entries {
		if !entry.IsDir() || !isValidId(entry.Name()) {
			continue
		}
		files, err := getAllFilesForId(entry.Name())
		if err != nil {
			log.Warn().Err(err).Str("id", entry.Name()).Msg("Skipping unreadable download")
			continue
		}
		medias = append(medias, files...)
	}
	sort.Slice(medias, func(i, j int) bool {
		return medias[i].Name < medias[j].Name
	})
	return medias, nil
}

func GetMD5Hash(url string, args map[string]string) string {
	id := url
	if len(args) > 0 {
		tmp := make([]string, 0)
		for k, v := range args {
			tmp = append(tmp, k, v)
		}
		sort.Strings(tmp)
		id += ":" + strings.Join(tmp, ",")
	}
	return fmt.Sprintf("%x", md5.Sum([]byte(id)))
}

func isValidId(id string) bool {
	return idCharSet(id)
}

func getDownloadDir() string {
	dir := os.Getenv("MR_DOWNLOAD_DIR")
	if dir != "" {
		if !strings.HasSuffix(dir, "/") {
			return dir + "/"
		}
		return dir
	}
	return "downloads/"
}

// isMediaListEnabled reports whether the downloaded-media library is shown on
// the home page. It defaults to enabled so existing deployments keep showing it.
func isMediaListEnabled() bool {
	enabled, err := strconv.ParseBool(strings.TrimSpace(os.Getenv("MR_MEDIA_LIST_ENABLED")))
	return err != nil || enabled
}
