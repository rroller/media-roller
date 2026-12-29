package media

import (
	"crypto/md5"
	"errors"
	"fmt"
	"github.com/dustin/go-humanize"
	"golang.org/x/sync/errgroup"
	"html/template"
	"media-roller/templates"
	"net/http"
	"net/url"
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
	url, args, validationErr := getUrl(r)
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}

	media, ytdlpErrorMessage, err := getMediaResults(url, args)
	data := map[string]any{
		"url":          url,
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
	url, args, validationErr := getUrl(r)
	if validationErr != nil {
		http.Error(w, validationErr.Error(), http.StatusBadRequest)
		return
	}
	medias, _, err := getMediaResults(url, args)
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

func getUrl(r *http.Request) (string, map[string]string, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return "", nil, errors.New("invalid download query")
	}
	args := make(map[string]string)
	for key, values := range query {
		if key == "url" || key == "preset" || strings.HasPrefix(key, "-") {
			if len(values) != 1 {
				return "", nil, errors.New("duplicate download parameter")
			}
			if key != "url" {
				args[key] = values[0]
			}
		}
	}
	mediaURL, err := validateDownloadRequest(query.Get("url"), args)
	return mediaURL, args, err
}

func getMediaResults(inputUrl string, args map[string]string) ([]Media, string, error) {
	url, validationErr := validateDownloadRequest(inputUrl, args)
	if validationErr != nil {
		return nil, validationErr.Error(), validationErr
	}
	log.Info().Msgf("Got input '%s' and extracted '%s' with args %v", inputUrl, url, args)

	// NOTE: This system is for a simple use case, meant to run at home. This is not a great design for a robust system.
	// We are hashing the URL here and writing files to disk to a consistent directory based on the ID. You can imagine
	// concurrent users would break this for the same URL. That's fine given this is for a simple home system.
	// Future work can make this more sophisticated.
	id := GetMD5Hash(url, args)
	// Look to see if we already have the media on disk
	medias, err := getAllFilesForId(id)
	if err != nil {
		return nil, "", err
	}
	if len(medias) == 0 {
		// We don't, so go fetch it
		errMessage := ""
		id, errMessage, err = downloadMedia(url, args)
		if err != nil {
			return nil, errMessage, err
		}
		medias, err = getAllFilesForId(id)
		if err != nil {
			return nil, "", err
		}
	}

	return medias, "", nil
}

// returns the ID of the file, and error message, and an error
func downloadMedia(url string, requestArgs map[string]string) (string, string, error) {
	validatedURL, validationErr := validateDownloadRequest(url, requestArgs)
	if validationErr != nil {
		return "", validationErr.Error(), validationErr
	}
	url = validatedURL
	cookieFile, cookieErr := configuredCookieFile()
	if cookieErr != nil {
		message := "unable to access cookies.txt in MR_COOKIES_DIR. Check the file and directory permissions"
		return "", message, errors.New(message)
	}
	preset := strings.ToLower(strings.TrimSpace(requestArgs["preset"]))
	iosPreset := preset == "ios"

	// The id will be used as the name of the parent directory of the output files
	id := GetMD5Hash(url, requestArgs)
	name := getMediaDirectory(id) + "%(id)s.%(ext)s"

	log.Info().Msgf("Downloading %s to %s", url, name)

	defaultArgs := map[string]string{
		"--format":              "bestvideo[ext=mp4]+bestaudio[ext=m4a]/best[ext=mp4]/best",
		"--merge-output-format": "mp4",
		"--trim-filenames":      "100",
		"--recode-video":        "mp4",
		"--format-sort":         "codec:h264",
		"--restrict-filenames":  "",
		"--write-info-json":     "",
		"--verbose":             "",
		"--output":              name,
	}
	if iosPreset {
		defaultArgs["--format"] = "bv*[vcodec^=avc1][ext=mp4]+ba[acodec^=mp4a]/b[ext=mp4][vcodec^=avc1]/best[ext=mp4]/best"
	}

	args := make([]string, 0)

	// First add all default arguments that were not supplied as request level arguments
	for arg, value := range defaultArgs {
		if _, has := requestArgs[arg]; !has {
			args = append(args, arg)
			if value != "" {
				args = append(args, value)
			}
		}
	}

	// Now add all request level arguments
	for arg, value := range requestArgs {
		if arg == "preset" {
			continue
		}
		args = append(args, arg)
		if value != "" {
			args = append(args, value)
		}
	}

	// And finally add any environment level arguments not supplied as request level args
	for arg, value := range getEnvVars() {
		if _, has := requestArgs[arg]; !has {
			args = append(args, arg)
			if value != "" {
				args = append(args, value)
			}
		}
	}

	args = append(args, "--", url)
	if cookieFile != "" {
		args = append([]string{"--cookies", cookieFile}, args...)
	}

	cmd := exec.Command("yt-dlp", args...)

	var stdoutBuf, stderrBuf bytes.Buffer
	stdoutIn, _ := cmd.StdoutPipe()
	stderrIn, _ := cmd.StderrPipe()

	var errStdout, errStderr error
	stdout := io.MultiWriter(os.Stdout, &stdoutBuf)
	stderr := io.MultiWriter(os.Stderr, &stderrBuf)
	if cookieFile != "" {
		// Downloader diagnostics can contain cookie values, especially for malformed files.
		stdout, stderr = io.Discard, io.Discard
	}

	err := cmd.Start()
	if err != nil {
		log.Error().Msgf("Error starting command: %v", err)
		return "", err.Error(), err
	}

	eg := errgroup.Group{}

	eg.Go(func() error {
		_, errStdout = io.Copy(stdout, stdoutIn)
		return nil
	})

	_, errStderr = io.Copy(stderr, stderrIn)
	_ = eg.Wait()
	log.Info().Msgf("Done with %s", id)

	err = cmd.Wait()
	if err != nil {
		log.Error().Err(err).Msgf("cmd.Run() failed with %s", err)
		if cookieFile != "" {
			message := "download failed with cookies. Check that cookies.txt is writable and contains a valid, fresh cookie export, or remove it to retry without cookies"
			return "", message, errors.New(message)
		}
		return "", strings.TrimSpace(stderrBuf.String()), err
	} else if errStdout != nil {
		log.Error().Msgf("failed to capture stdout: %v", errStdout)
	} else if errStderr != nil {
		log.Error().Msgf("failed to capture stderr: %v", errStderr)
	}
	if iosPreset {
		if err := ensureIosCompatible(id); err != nil {
			message := "Downloaded media could not be converted to iOS-compatible H.264/AAC MP4."
			log.Error().Err(err).Msg(message)
			return "", message, err
		}
	}

	return id, "", nil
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

func getEnvVars() map[string]string {
	vars := make(map[string]string)
	if ev := strings.TrimSpace(os.Getenv("MR_PROXY")); ev != "" {
		vars["--proxy"] = ev
	}
	return vars
}
