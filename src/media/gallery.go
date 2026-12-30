package media

import (
	"archive/zip"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"
)

var galleryNumber = regexp.MustCompile(`^[0-9]{3}$`)
var redditPostPath = regexp.MustCompile(`(?i)^/(?:(?:r|user)/[^/]+/)?(gallery|comments)/([a-z0-9]+)(?:/|$)`)

func redditPost(u *url.URL) (id string, gallery bool) {
	if !redditHost(u) {
		return "", false
	}
	if match := redditPostPath.FindStringSubmatch(u.Path); match != nil {
		return match[2], strings.EqualFold(match[1], "gallery")
	}
	if strings.EqualFold(u.Hostname(), "redd.it") {
		if short := strings.Trim(u.Path, "/"); isValidId(short) {
			return short, false
		}
	}
	return "", false
}

type redditData struct {
	Title   string `json:"title"`
	Gallery struct {
		Items []struct {
			ID string `json:"media_id"`
		} `json:"items"`
	} `json:"gallery_data"`
	Media map[string]struct {
		Source struct {
			URL string `json:"u"`
			GIF string `json:"gif"`
		} `json:"s"`
	} `json:"media_metadata"`
}

func parseGallery(data []byte) (string, []string, error) {
	var listings []struct {
		Data struct {
			Children []struct {
				Data redditData `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &listings); err != nil || len(listings) == 0 || len(listings[0].Data.Children) == 0 {
		return "", nil, errors.New("missing Reddit post")
	}
	post := listings[0].Data.Children[0].Data
	if len(post.Gallery.Items) > 100 {
		return "", nil, errors.New("too many gallery items")
	}
	var links []string
	for _, item := range post.Gallery.Items {
		src := post.Media[item.ID].Source
		u, err := url.Parse(html.UnescapeString(cmp.Or(src.GIF, src.URL)))
		if err != nil {
			return "", nil, errors.New("invalid gallery image")
		}
		link := redditImageURL(u)
		if link == "" {
			return "", nil, errors.New("missing or unsupported gallery image")
		}
		links = append(links, link)
	}
	return post.Title, links, nil
}

// A normal Reddit video stays on the yt-dlp path. Only request post JSON
// for an explicit gallery or after the extractor cannot handle a post.
func (job *downloadJob) downloadGallery(ctx context.Context, req downloadRequest, post, dir, cookieFile, proxy string, explicit bool) (bool, string, error) {
	const message = "Could not read this Reddit gallery. Check the post link and the server's Reddit cookies."
	if msg := req.imagePresetMessage(); explicit && msg != "" {
		return true, msg, errors.New("preset unavailable for galleries")
	}
	filename := filepath.Join(dir, ".post.json")
	link := "https://www.reddit.com/comments/" + post + "/.json?raw_json=1&limit=1"
	args := curlArgs(filename, cookieFile, proxy)
	args = append(args, "--max-filesize", "5242880", "--header", "Accept: application/json",
		"--user-agent", "MediaRoller/1.0 (+https://github.com/rroller/media-roller)", "--", link)
	if err := mediaCommand(ctx, "curl", args...).Run(); err != nil {
		return explicit, message, err
	}
	body, err := os.ReadFile(filename)
	if err != nil {
		return explicit, message, err
	}
	title, links, err := parseGallery(body)
	if err != nil || len(links) == 0 {
		return explicit, message, errors.New("no usable gallery")
	}
	if msg := req.imagePresetMessage(); msg != "" {
		return true, msg, errors.New("preset unavailable for galleries")
	}
	// Isolate the gallery from any partial output left by an extractor.
	gallery := filepath.Join(dir, ".gallery")
	if err := os.Mkdir(gallery, 0777); err != nil {
		return true, "Unable to save the gallery.", err
	}
	for i, imageURL := range links {
		job.progress.Store(&progressEvent{Stage: "downloading", Item: i + 1, Total: len(links)})
		name := fmt.Sprintf("%s-%03d", req.id, i+1)
		if msg, err := downloadImage(ctx, imageURL, gallery, name, cookieFile, proxy); err != nil {
			return true, fmt.Sprintf("Image %d of %d. %s", i+1, len(links), msg), err
		}
	}
	job.galleryReady = true
	job.title = title
	return true, "", nil
}

func galleryFilename(id, name string) bool {
	stem, ok := strings.CutPrefix(name, id+"-")
	return ok && galleryNumber.MatchString(stem)
}

func (m Media) IsGallery() bool {
	return m.IsImage() && galleryFilename(m.Id, strings.TrimSuffix(m.Name, filepath.Ext(m.Name)))
}

// Stream stored bytes straight to the client. Image files are already compressed.
func sendArchive(w http.ResponseWriter, r *http.Request, files []Media) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="gallery-`+files[0].Id+`.zip"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	archive := zip.NewWriter(w)
	for _, file := range files {
		if r.Context().Err() != nil {
			return
		}
		if err := addGalleryFile(archive, file); err != nil {
			log.Warn().Err(err).Msg("Could not complete gallery archive")
			return
		}
	}
	if err := archive.Close(); err != nil {
		log.Warn().Err(err).Msg("Could not finish gallery archive")
	}
}

func addGalleryFile(archive *zip.Writer, file Media) error {
	f, err := os.Open(filepath.Join(getMediaDirectory(file.Id), file.Name))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	part, err := archive.CreateHeader(&zip.FileHeader{Name: file.Name, Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.Copy(part, f)
	return err
}
