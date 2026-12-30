package media

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type iosPlan struct {
	copyVideo bool
	copyAudio bool
	skip      bool
}

func planIOS(ctx context.Context, input string) iosPlan {
	cmd := mediaCommand(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe", "-of", "json", "-show_entries",
		"stream=codec_type,codec_name,profile,pix_fmt,codec_tag_string:format_tags=major_brand", input)
	var probe struct {
		Streams []struct {
			Type        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			Profile     string `json:"profile"`
			PixelFormat string `json:"pix_fmt"`
			Tag         string `json:"codec_tag_string"`
		} `json:"streams"`
		Format struct {
			Tags struct {
				Brand string `json:"major_brand"`
			} `json:"tags"`
		} `json:"format"`
	}
	data, err := cmd.Output()
	if err != nil || json.Unmarshal(data, &probe) != nil {
		// Keep the original full conversion when probing isn't available.
		return iosPlan{}
	}
	var plan iosPlan
	var video, audio bool
	mp4Tags := true
	for _, s := range probe.Streams {
		switch s.Type {
		case "video":
			if video {
				return iosPlan{}
			}
			video = true
			switch s.Profile {
			case "Constrained Baseline", "Baseline", "Main", "High":
				plan.copyVideo = s.Codec == "h264" && s.PixelFormat == "yuv420p"
			}
			mp4Tags = mp4Tags && s.Tag == "avc1"
		case "audio":
			if audio {
				return iosPlan{}
			}
			audio = true
			plan.copyAudio = s.Codec == "aac" && s.Profile == "LC"
			mp4Tags = mp4Tags && s.Tag == "mp4a"
		default:
			mp4Tags = false
		}
	}
	if !video {
		return iosPlan{}
	}
	switch probe.Format.Tags.Brand {
	case "isom", "iso2", "mp41", "mp42", "avc1":
		plan.skip = plan.copyVideo && (!audio || plan.copyAudio) && mp4Tags &&
			strings.EqualFold(filepath.Ext(input), ".mp4") && hasFastStart(input)
	}
	return plan
}

// Fast-start MP4 files place the movie index before the media payload.
// Unfamiliar or truncated boxes fall back to a stream copy with +faststart.
func hasFastStart(input string) bool {
	file, err := os.Open(input)
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()
	var header [8]byte
	var offset int64
	for range 64 {
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return false
		}
		size := binary.BigEndian.Uint32(header[:4])
		if size < 8 {
			return false
		}
		switch string(header[4:]) {
		case "moov":
			return true
		case "mdat":
			return false
		}
		offset += int64(size)
	}
	return false
}

func ensureIosCompatible(ctx context.Context, dir, id string) error {
	files, err := listMedia(dir, id)
	if err != nil {
		return err
	}
	for _, media := range files {
		if media.IsImage() {
			continue
		}
		input := filepath.Join(dir, media.Name)
		plan := planIOS(ctx, input)
		if err := ctx.Err(); err != nil {
			return err
		}
		if plan.skip {
			continue
		}
		output := strings.TrimSuffix(input, filepath.Ext(input)) + ".mp4"
		tmp := input + ".ios.tmp.mp4"
		args := []string{"-nostdin", "-v", "error", "-y", "-protocol_whitelist", "file,pipe", "-i", input, "-map", "0:V:0", "-map", "0:a:0?"}
		if plan.copyVideo {
			args = append(args, "-c:v", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p")
		}
		if plan.copyAudio {
			args = append(args, "-c:a", "copy")
		} else {
			args = append(args, "-c:a", "aac")
		}
		args = append(args, "-movflags", "+faststart", tmp)
		cmd := mediaCommand(ctx, "ffmpeg", args...)
		var diagnostics diagnosticTail
		cmd.Stderr = &diagnostics
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("ffmpeg iOS compatibility conversion failed: %w: %s", err, strings.TrimSpace(string(diagnostics)))
		}
		if err := os.Rename(tmp, output); err != nil {
			return err
		}
		if input != output {
			if err := os.Remove(input); err != nil {
				return err
			}
		}
	}
	return nil
}
