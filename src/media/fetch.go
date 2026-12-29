package media

import (
	"cmp"
	"crypto/md5"
	"errors"
	"fmt"
	"github.com/dustin/go-humanize"
	"golang.org/x/sync/errgroup"
	"html/template"
	"media-roller/templates"
	"net/http"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

/**
This file will download the media from a URL and save it to disk.
*/

import (
	"bytes"
	"github.com/rs/zerolog/log"
	"io"
	"os"
	"os/exec"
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

	media, ytdlpErrorMessage, err := getMediaResults(req)
	data := map[string]any{
		"url":          req.mediaURL,
		"media":        media,
		"error":        ytdlpErrorMessage,
		"ytDlpVersion": CachedYtDlpVersion,
	}
	if err != nil {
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
	medias, _, err := getMediaResults(req)
	if err != nil {
		log.Error().Msgf("error getting media results: %v", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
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

func getMediaResults(req downloadRequest) ([]Media, string, error) {
	if !isValidId(req.id) {
		return nil, "", errors.New("invalid download ID")
	}
	medias, err := getAllFilesForId(req.id)
	if err != nil || len(medias) != 0 {
		return medias, "", err
	}
	if message, err := downloadMedia(req); err != nil {
		return nil, message, err
	}
	medias, err = getAllFilesForId(req.id)
	return medias, "", err
}

func downloadMedia(req downloadRequest) (string, error) {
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
	args := req.downloaderArgs(cookieFile, proxy)
	log.Info().Msgf("Downloading media %s", req.id)
	cmd := exec.Command("yt-dlp", args...)

	var stdoutBuf, stderrBuf bytes.Buffer
	stdoutIn, _ := cmd.StdoutPipe()
	stderrIn, _ := cmd.StderrPipe()

	var errStdout, errStderr error
	stdout := io.MultiWriter(os.Stdout, &stdoutBuf)
	stderr := io.MultiWriter(os.Stderr, &stderrBuf)
	proxyCredentials := strings.Contains(proxy, "@")
	if cookieFile != "" || proxyCredentials {
		// Downloader diagnostics can include cookies or proxy credentials.
		stdout, stderr = io.Discard, io.Discard
	}

	err := cmd.Start()
	if err != nil {
		log.Error().Msgf("Error starting command: %v", err)
		return err.Error(), err
	}

	eg := errgroup.Group{}

	eg.Go(func() error {
		_, errStdout = io.Copy(stdout, stdoutIn)
		return nil
	})

	_, errStderr = io.Copy(stderr, stderrIn)
	_ = eg.Wait()
	log.Info().Msgf("Done with %s", req.id)

	err = cmd.Wait()
	if err != nil {
		log.Error().Err(err).Msgf("cmd.Run() failed with %s", err)
		if cookieFile != "" {
			message := "download failed with cookies. Check that cookies.txt is writable and contains a valid, fresh cookie export, or remove it to retry without cookies"
			return message, errors.New(message)
		}
		if proxyCredentials {
			return "download failed while using an authenticated proxy", err
		}
		return strings.TrimSpace(stderrBuf.String()), err
	} else if errStdout != nil {
		log.Error().Msgf("failed to capture stdout: %v", errStdout)
	} else if errStderr != nil {
		log.Error().Msgf("failed to capture stderr: %v", errStderr)
	}
	if req.ios {
		if err := ensureIosCompatible(req.id); err != nil {
			message := "Downloaded media could not be converted to iOS-compatible H.264/AAC MP4."
			log.Error().Err(err).Msg(message)
			return message, err
		}
	}

	return "", nil
}

func ensureIosCompatible(id string) error {
	files, err := getAllFilesForId(id)
	if err != nil {
		return err
	}
	for _, media := range files {
		input := getMediaDirectory(id) + media.Name
		tmp := input + ".ios.tmp.mp4"
		cmd := exec.Command("ffmpeg", "-y", "-i", input, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", tmp)
		var stderrBuf bytes.Buffer
		cmd.Stderr = &stderrBuf
		if err := cmd.Run(); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("ffmpeg iOS compatibility conversion failed: %w: %s", err, strings.TrimSpace(stderrBuf.String()))
		}
		if err := os.Rename(tmp, input); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}

// Returns the relative directory containing the media file, with a trailing slash.
// Id is expected to be pre validated
func getMediaDirectory(id string) string {
	return downloadDir + id + "/"
}

// id is expected to be validated prior to calling this func
func getAllFilesForId(id string) ([]Media, error) {
	root := getMediaDirectory(id)
	file, err := os.Open(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	files, _ := file.Readdirnames(0) // 0 to read all files and folders
	if len(files) == 0 {
		return nil, errors.New("ID not found: " + id)
	}

	var medias []Media

	// We expect two files to be produced for each video, a json manifest and an mp4.
	for _, f := range files {
		if !strings.HasSuffix(f, ".json") {
			fi, err2 := os.Stat(root + f)
			var size int64 = 0
			if err2 == nil {
				size = fi.Size()
			}

			media := Media{
				Id:          id,
				Name:        filepath.Base(f),
				SizeInBytes: size,
				HumanSize:   humanize.Bytes(uint64(size)),
			}
			medias = append(medias, media)
		}
	}

	return medias, nil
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
			return nil, err
		}
		medias = append(medias, files...)
	}
	sort.Slice(medias, func(i, j int) bool {
		return medias[i].Name < medias[j].Name
	})
	return medias, nil
}

// id is expected to be validated prior to calling this func
// TODO: This needs to handle multiple files in the directory
func getFileFromId(id string) (string, error) {
	root := getMediaDirectory(id)
	file, err := os.Open(root)
	if err != nil {
		return "", err
	}
	files, _ := file.Readdirnames(0) // 0 to read all files and folders
	if len(files) == 0 {
		return "", errors.New("ID not found")
	}

	// We expect two files to be produced, a json manifest and an mp4. We want to return the mp4
	// Sometimes the video file might not have an mp4 extension, so filter out the json file
	for _, f := range files {
		if !strings.HasSuffix(f, ".json") {
			// TODO: This is just returning the first file found. We need to handle multiple
			return root + f, nil
		}
	}

	return "", errors.New("unable to find file")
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
