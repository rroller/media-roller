package media

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type savedInput struct {
	file  Media
	info  os.FileInfo
	title string
	trim  videoTrim
}

func (m Media) Convertible() bool {
	return !m.IsImage() && m.Format() != "MP3"
}

func (card libraryCard) ConvertibleFiles() []Media {
	var files []Media
	for _, file := range card.Files {
		if file.Convertible() {
			files = append(files, file)
		}
	}
	return files
}

func ConvertMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid conversion request.", http.StatusBadRequest)
		return
	}
	req, err := savedRequest(r.PostForm)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, os.ErrNotExist) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	renderDownload(w, r, req)
}

// Resolve a saved item by ID and position using the same list as /download.
// The client cannot supply a path, source URL or command options.
func savedRequest(form url.Values) (downloadRequest, error) {
	for key, values := range form {
		switch key {
		case "id", "item", "preset", "start", "duration", "end":
		default:
			return downloadRequest{}, errors.New("unsupported conversion option")
		}
		if len(values) != 1 {
			return downloadRequest{}, errors.New("duplicate conversion option")
		}
	}
	id := form.Get("id")
	item, err := strconv.Atoi(cmp.Or(form.Get("item"), "1"))
	if !isValidId(id) || err != nil || item < 1 {
		return downloadRequest{}, errors.New("invalid saved download or item")
	}
	req := downloadRequest{preset: form.Get("preset")}
	label := map[string]string{"trim": "Trim", "ios": "iPhone", "messaging": "Messaging", "mp3": "MP3", "gif": "GIF", "data-saver": "Data saver"}[req.preset]
	if label == "" {
		return downloadRequest{}, errors.New("choose a conversion preset")
	}
	var trim videoTrim
	if req.preset == "trim" {
		trim, err = parseTrim(form)
		if err != nil {
			return downloadRequest{}, err
		}
		label = fmt.Sprintf("Clip %s–%ss", trimSeconds(trim.start), trimSeconds(trim.end))
	} else if form.Has("end") {
		return downloadRequest{}, errors.New("end is only valid when trimming a video")
	}
	if req.preset == "gif" {
		if err := req.parseClip(form); err != nil {
			return downloadRequest{}, err
		}
		label = fmt.Sprintf("GIF %d–%ds", req.clipStart, req.clipStart+req.clipDuration)
	}
	dir := filepath.Join(downloadDir, id)
	missing := fmt.Errorf("saved media unavailable: %w", os.ErrNotExist)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return downloadRequest{}, missing
	}
	files, err := getAllFilesForId(id)
	if err != nil || item > len(files) {
		return downloadRequest{}, missing
	}
	file := files[item-1]
	if !file.Convertible() || (file.IsAudio() && req.preset != "mp3") {
		return downloadRequest{}, errors.New("this file cannot be converted to that format")
	}
	info, err := os.Lstat(filepath.Join(dir, file.Name))
	if err != nil || !info.Mode().IsRegular() {
		return downloadRequest{}, missing
	}
	card := cardForDownload([]Media{file})
	req.mediaURL = card.Source
	req.saved = &savedInput{file: file, info: info, trim: trim, title: label + " · " + card.Title}
	key := fmt.Sprintf("saved:%s:%q:%d:%d:%s:%d:%d", id, file.Name, info.Size(), info.ModTime().UnixNano(), req.preset, req.clipStart, req.clipDuration)
	if req.preset == "trim" {
		key += fmt.Sprintf(":%d:%d", trim.start, trim.end)
	}
	req.id = GetMD5Hash(key, nil)
	return req, nil
}

func (s *savedInput) matches(info os.FileInfo) bool {
	return os.SameFile(s.info, info) && s.info.Size() == info.Size() && s.info.ModTime().Equal(info.ModTime())
}

// Work on a private staging name. The video presets write a new file and
// rename it into place, so neither a failed job nor a successful one edits
// the original. Shares without hard link support use a private copy.
func (s *savedInput) stage(dir string) (string, error) {
	src := filepath.Join(getMediaDirectory(s.file.Id), s.file.Name)
	dst := filepath.Join(dir, s.file.Name)
	if err := os.Link(src, dst); err == nil {
		info, err := os.Lstat(dst)
		if err != nil || !s.matches(info) {
			return "", os.ErrNotExist
		}
		return dst, nil
	}
	input, err := os.OpenInRoot(downloadDir, filepath.Join(s.file.Id, s.file.Name))
	if err != nil {
		return "", err
	}
	defer func() { _ = input.Close() }()
	info, err := input.Stat()
	if err != nil || !s.matches(info) {
		return "", os.ErrNotExist
	}
	output, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0666)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(output, input)
	return dst, errors.Join(err, output.Close())
}

func (job *downloadJob) convertSaved(ctx context.Context, req downloadRequest, dir string) (string, error) {
	input, err := req.saved.stage(dir)
	if err != nil {
		return "Could not read the saved file. Refresh and try again.", err
	}
	if req.preset == "trim" {
		return req.saved.trim.save(ctx, input)
	}
	if req.preset != "mp3" {
		return job.applyVideoPreset(ctx, req, dir)
	}
	output := strings.TrimSuffix(input, filepath.Ext(input)) + ".mp3"
	cmd := mediaCommand(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-i", input, "-map", "0:a:0", "-vn", "-c:a", "libmp3lame", "-q:a", "2", output)
	if err := cmd.Run(); err != nil {
		return "Could not create an MP3. Check that this file has an audio track.", err
	}
	if err := os.Remove(input); err != nil {
		return "Could not finish the MP3 conversion.", err
	}
	return "", nil
}
