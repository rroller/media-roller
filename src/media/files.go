package media

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dustin/go-humanize"
)

// Existing download directories may contain separate yt-dlp format streams,
// conversion scratch files, thumbnails, and unfinished fragments.
var unfinishedMedia = regexp.MustCompile(`(?i)\.(part(-frag[0-9]+)?|tmp|temp|ytdl|f[0-9]+)\.[^.]+$`)

func isMediaFile(id, name string) bool {
	if strings.HasPrefix(name, ".") || unfinishedMedia.MatchString(name) {
		return false
	}
	// Only accept stored images with the server-assigned name. Keep old
	// GIF downloads working and ignore video thumbnails in the same folder.
	ext := filepath.Ext(name)
	if imageExtension(ext) {
		return strings.EqualFold(ext, ".gif") || name == id+ext
	}
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v", ".mov", ".mkv", ".webm", ".avi", ".flv", ".ts", ".3gp", ".ogv",
		".aac", ".aiff", ".alac", ".flac", ".m4a", ".mka", ".mp3", ".ogg", ".opus", ".vorbis", ".wav", ".weba":
		return true
	}
	return false
}

// The library, cache and download endpoints must agree on which files are ready.
func listMedia(dir, id string) ([]Media, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []Media
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !isMediaFile(id, entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		files = append(files, Media{Id: id, Name: entry.Name(), SizeInBytes: info.Size(), HumanSize: humanize.Bytes(uint64(info.Size()))})
	}
	return files, nil
}

// Preserve existing directory modes unless the operator selected a mask.
func downloadDirMode() os.FileMode {
	if os.Getenv("UMASK") != "" {
		return 0777
	}
	return 0755
}

func publishMedia(stage, id string) ([]Media, error) {
	files, err := listMedia(stage, id)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	root := getMediaDirectory(id)
	if err := os.MkdirAll(root, downloadDirMode()); err != nil {
		return nil, err
	}
	// Preserve yt-dlp's metadata alongside the media as in older downloads.
	metadata, err := os.ReadDir(stage)
	if err != nil {
		return nil, err
	}
	for _, entry := range metadata {
		if entry.Type().IsRegular() && strings.HasSuffix(entry.Name(), ".info.json") {
			if err := os.Rename(filepath.Join(stage, entry.Name()), filepath.Join(root, entry.Name())); err != nil {
				return nil, err
			}
		}
	}
	for _, file := range files {
		if err := os.Rename(filepath.Join(stage, file.Name), filepath.Join(root, file.Name)); err != nil {
			return nil, err
		}
	}
	return files, nil
}
