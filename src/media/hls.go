package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Accept a limited set of media playlist tags. Never return an upstream
// playlist verbatim, even in an error response or a segment title.
var (
	hlsTag      = regexp.MustCompile(`^#EXT-X-((VERSION|MEDIA-SEQUENCE|DISCONTINUITY-SEQUENCE|TARGETDURATION):[0-9]+|BYTERANGE:[0-9]+(@[0-9]+)?|DISCONTINUITY|INDEPENDENT-SEGMENTS|PLAYLIST-TYPE:VOD|KEY:METHOD=NONE)$`)
	hlsDuration = regexp.MustCompile(`^#EXTINF:[0-9]+(\.[0-9]+)?,$`)
	hlsMap      = regexp.MustCompile(`^#EXT-X-MAP:URI="([^"]+)"(,BYTERANGE="[0-9]+(@[0-9]+)?")?$`)
	errPlaylist = errors.New("unsupported media playlist")
)

func rewritePlaylist(data []byte, base *url.URL, id string, index int) ([]byte, []string, error) {
	var result strings.Builder
	var parts []string
	budget := 1 << 20
	add := func(path string) (string, error) {
		u, err := base.Parse(path)
		if err != nil || !validStreamURL(u.String()) || len(parts) >= 4096 {
			return "", errPlaylist
		}
		budget -= len(u.String())
		if budget < 0 {
			return "", errPlaylist
		}
		parts = append(parts, u.String())
		return fmt.Sprintf("/stream?id=%s&track=%d&part=%d", id, index, len(parts)-1), nil
	}
	pending, ended, media := false, false, false
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case i == 0:
			if line != "#EXTM3U" {
				return nil, nil, errPlaylist
			}
		case line == "":
			continue
		case ended:
			return nil, nil, errPlaylist
		case line == "#EXT-X-ENDLIST":
			ended = true
		case strings.HasPrefix(line, "#EXTINF:"):
			duration, _, _ := strings.Cut(line, ",")
			line = duration + ","
			if pending || !hlsDuration.MatchString(line) {
				return nil, nil, errPlaylist
			}
			pending = true
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			match := hlsMap.FindStringSubmatch(line)
			if match == nil {
				return nil, nil, errPlaylist
			}
			path, err := add(match[1])
			if err != nil {
				return nil, nil, err
			}
			line = `#EXT-X-MAP:URI="` + path + `"` + match[2]
		case strings.HasPrefix(line, "#EXT"):
			if !hlsTag.MatchString(line) {
				return nil, nil, errPlaylist
			}
		case strings.HasPrefix(line, "#"):
			continue
		default:
			if !pending {
				return nil, nil, errPlaylist
			}
			path, err := add(line)
			if err != nil {
				return nil, nil, err
			}
			line, pending, media = path, false, true
		}
		result.WriteString(line + "\n")
	}
	if !ended || !media || pending {
		return nil, nil, errPlaylist
	}
	return []byte(result.String()), parts, nil
}

func (track *watchTrack) loadPlaylist(ctx context.Context, id string, index int) ([]byte, error) {
	track.mu.Lock()
	defer track.mu.Unlock()
	if track.playlist != nil {
		return track.playlist, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resp, err := track.open(ctx, http.MethodGet, track.source.URL, "")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if resp.StatusCode != http.StatusOK || err != nil || len(data) > limit {
		return nil, errPlaylist
	}
	track.playlist, track.segments, err = rewritePlaylist(data, resp.Request.URL, id, index)
	return track.playlist, err
}

func (track *watchTrack) servePlaylist(ctx context.Context, w http.ResponseWriter, id string, index int) {
	data, err := track.loadPlaylist(ctx, id, index)
	if err != nil {
		http.Error(w, "Unsupported stream", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", hlsType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}
