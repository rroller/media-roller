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
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"media-roller/templates"

	"github.com/rs/zerolog/log"
)

type Media struct {
	Position    int
	Id          string
	Name        string
	SizeInBytes int64
}

const noAudio = "This link has no audio. Choose Auto to download images."

var fetchIndexTmpl = template.Must(template.New("index.html").ParseFS(templates.Files, "media/index.html"))

// Where the media files are saved. Always has a trailing slash
var downloadDir = getDownloadDir()
var idCharSet = regexp.MustCompile(`^[a-zA-Z0-9]+$`).MatchString

func Index(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	data := map[string]any{"queueEnabled": isMediaListEnabled(), "ytDlpVersion": cachedYtDlpVersion.Load()}
	partial := params.Get("library") == "1"
	if !partial {
		// Send the download form before touching a potentially sleeping disk.
		if err := fetchIndexTmpl.ExecuteTemplate(w, "header", data); err != nil {
			log.Error().Err(err).Msg("Unable to render the download form")
			return
		}
		_ = http.NewResponseController(w).Flush()
	}
	if isMediaListEnabled() {
		page, err := browseLibrary(r.Context(), params)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			log.Error().Err(err).Msg("Unable to list downloaded media")
			if partial {
				http.Error(w, "Unable to load downloads", http.StatusInternalServerError)
				return
			}
			data["error"] = "Could not load downloads. Refresh to try again."
		}
		data["page"], data["cards"], data["pageSize"] = page, page.Cards, libraryPageSize
	}
	name := "body"
	if partial {
		if data["page"] == nil {
			http.NotFound(w, r)
			return
		}
		name = "cards"
	}
	if err := fetchIndexTmpl.ExecuteTemplate(w, name, data); err != nil {
		log.Error().Err(err).Msg("Unable to render downloads")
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

	invalidateLibrary()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func FetchMedia(w http.ResponseWriter, r *http.Request) {
	req, validationErr := parseDownloadRequest(r.URL.RawQuery)
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}

	renderDownload(w, r, req)
}

func renderDownload(w http.ResponseWriter, r *http.Request, req downloadRequest) {
	w.Header().Add("Vary", "Accept")
	defer holdDownload(req.id)()
	if r.Header.Get("Accept") == "application/x-ndjson" {
		streamProgress(w, r, startDownload(req))
		return
	}
	media, ytdlpErrorMessage, err := getMediaResults(req)
	data := map[string]any{
		"queueEnabled": isMediaListEnabled(),
		"url":          req.mediaURL,
		"preset":       req.preset,
		"clipStart":    req.clipStart,
		"clipDuration": req.clipDuration,
		"cards":        library(media),
		"error":        ytdlpErrorMessage,
		"ytDlpVersion": cachedYtDlpVersion.Load(),
	}
	if req.saved != nil {
		data["url"] = ""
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

	serveFiles(w, r, medias, req.preset != "ios")
}

func getMediaResults(req downloadRequest) ([]Media, string, error) {
	job := startDownload(req)
	<-job.done
	return job.files, job.message, job.err
}

func (job *downloadJob) loadOrDownload(parent context.Context, req downloadRequest) ([]Media, string, error) {
	if !isValidId(req.id) {
		return nil, "Invalid download ID", errors.New("invalid download ID")
	}
	medias, err := getAllFilesForId(req.id)
	if err != nil {
		return nil, "Unable to read the download directory.", err
	}
	if len(medias) != 0 {
		job.cached = true
		return medias, "", nil
	}

	// One deadline per shared job. A single caller disconnecting must not
	// cancel work another caller is waiting for.
	ctx, cancel := context.WithTimeout(parent, limits.timeout)
	defer cancel()
	if err := limits.slots.Acquire(ctx, 1); err != nil {
		return nil, "Timed out waiting for a download slot. Try again later.", err
	}
	defer limits.slots.Release(1)

	// Keep partial files and conversion inputs out of the cache. Using the
	// same filesystem lets us publish each completed file with a rename.
	if err := os.MkdirAll(downloadDir, downloadDirMode()); err != nil {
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
	var message string
	if req.saved != nil {
		job.update("converting")
		message, err = job.convertSaved(ctx, req, stage)
		job.title = req.saved.title
	} else {
		job.update("downloading")
		message, err = job.downloadMedia(ctx, req, stage)
	}
	// Once publishing starts, cancellation can no longer discard the staged files.
	queue.Lock()
	job.cancel = nil
	queue.Unlock()
	if ctx.Err() != nil {
		return nil, "Download timed out. Try again or increase MR_DOWNLOAD_TIMEOUT on the server.", ctx.Err()
	}
	if err != nil {
		return nil, message, err
	}
	output := stage
	if job.galleryReady {
		output = filepath.Join(stage, ".gallery")
	}
	if err := saveDetails(output, req.mediaURL, job.title); err != nil {
		log.Warn().Err(err).Msg("Could not save library details")
	}
	if job.galleryReady {
		// Rename the complete set in one operation. A failed transfer must
		// never turn the first few images into a successful cache hit.
		medias, err = listMedia(output, req.id)
		if err == nil {
			err = os.Rename(output, filepath.Clean(getMediaDirectory(req.id)))
		}
	} else {
		medias, err = publishMedia(stage, req.id)
	}
	if err != nil {
		return nil, "Unable to save downloaded media.", err
	}
	if len(medias) == 0 {
		return nil, "No playable media was downloaded. Check the link and try again.", errors.New("no completed media")
	}
	invalidateLibrary()
	return medias, "", nil
}

func (job *downloadJob) downloadMedia(ctx context.Context, req downloadRequest, dir string) (string, error) {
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
		if msg := req.imagePresetMessage(); msg != "" {
			return msg, errors.New("preset unavailable for images")
		}
		return downloadImage(ctx, imageURL, dir, req.id, cookieFile, proxy)
	}
	post, explicit := redditPost(source)
	if explicit {
		_, msg, err := job.downloadGallery(ctx, req, post, dir, cookieFile, proxy, true)
		return msg, err
	}
	args := req.downloaderArgs(cookieFile, proxy, dir)
	log.Info().Msgf("Downloading media %s", req.id)
	cmd := mediaCommand(ctx, "yt-dlp", args...)

	// Downloader output can include URLs, cookies and proxy credentials.
	// Capture only the last diagnostics and return fixed messages to clients.
	var diagnostics diagnosticTail
	cmd.Stderr = &diagnostics
	cmd.Stdout = &progressWriter{job: job}
	if err := cmd.Run(); err != nil {
		if imageURL := redditImageFallback(source, diagnostics); imageURL != "" {
			if msg := req.imagePresetMessage(); msg != "" {
				return msg, errors.New("preset unavailable for images")
			}
			return downloadImage(ctx, imageURL, dir, req.id, cookieFile, proxy)
		}
		if post != "" && ctx.Err() == nil {
			if ok, msg, galleryErr := job.downloadGallery(ctx, req, post, dir, cookieFile, proxy, false); ok {
				return msg, galleryErr
			}
		}
		log.Error().Err(err).Msg("yt-dlp failed")
		return downloadFailure(diagnostics, strings.Contains(proxy, "@")), err
	}
	if req.preset == "mp3" {
		files, err := listMedia(dir, req.id)
		if err != nil || len(files) == 0 || !strings.EqualFold(filepath.Ext(files[0].Name), ".mp3") {
			return "No MP3 was produced. Check that the source contains audio.", errors.New("no MP3 output")
		}
	}
	return job.applyVideoPreset(ctx, req, dir)
}

func (job *downloadJob) applyVideoPreset(ctx context.Context, req downloadRequest, dir string) (string, error) {
	if req.convertsVideo() {
		job.update("converting")
		return req.convertVideo(ctx, dir)
	}
	if req.preset == "ios" {
		job.update("converting")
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
