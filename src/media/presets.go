package media

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const messageLimit = 25_000_000

func (req downloadRequest) convertsVideo() bool {
	return req.preset == "messaging" || req.preset == "data-saver" || req.preset == "gif"
}

func (req downloadRequest) imagePresetMessage() string {
	if req.preset == "mp3" {
		return noAudio
	}
	if req.convertsVideo() {
		return "This preset needs a video. Choose Auto to download images or existing GIFs."
	}
	return ""
}

// Reserve 10% for container overhead and encoder variation, plus stereo AAC.
// The size check after encoding is authoritative. Never truncate a video to fit.
func messageRate(ctx context.Context, input string) (int, error) {
	seconds, err := mediaDuration(ctx, input)
	if err != nil {
		return 0, err
	}
	return int(min(8000, messageLimit*8*0.9/seconds/1000-96)), nil
}

func mediaDuration(ctx context.Context, input string) (float64, error) {
	data, err := mediaCommand(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-show_entries", "format=duration", "-of", "csv=p=0", input).Output()
	if err != nil {
		return 0, err
	}
	seconds, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
	if err != nil || seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 1) {
		return 0, errors.New("unknown media duration")
	}
	return seconds, nil
}

const gifFilter = "fps=12,scale='min(480,iw)':'min(480,ih)':force_original_aspect_ratio=decrease:flags=lanczos," +
	"split[a][b];[a]palettegen[p];[b][p]paletteuse"

func (req downloadRequest) convertVideo(ctx context.Context, dir string) (string, error) {
	files, err := listMedia(dir, req.id)
	if err != nil || len(files) != 1 || files[0].IsImage() || files[0].IsAudio() {
		return "This preset needs a single video. Choose Auto for other media.", errors.New("expected one video")
	}
	file := files[0]
	input := filepath.Join(dir, file.Name)
	ext := ".mp4"
	args := []string{"-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe"}
	failure := "Could not convert this video to MP4. Try Auto instead."
	if req.preset == "gif" {
		ext = ".gif"
		failure = "Could not create a GIF. Check that the start time is inside the video."
		args = append(args, "-ss", strconv.Itoa(req.clipStart), "-t", strconv.Itoa(req.clipDuration),
			"-i", input, "-map", "0:V:0", "-vf", gifFilter, "-loop", "0")
	} else {
		height := 480
		args = append(args, "-i", input, "-map", "0:V:0", "-map", "0:a:0?", "-c:v", "libx264",
			"-preset", "veryfast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "2", "-b:a", "96k", "-movflags", "+faststart")
		if req.preset == "messaging" {
			if file.SizeInBytes < messageLimit && planIOS(ctx, input).skip {
				return "", nil
			}
			rate, err := messageRate(ctx, input)
			if err != nil {
				return "Could not determine the video length. Try Auto instead.", err
			}
			if rate < 100 {
				return "This video is too long for a 25 MB message. Try Data saver.", errors.New("insufficient video bitrate")
			}
			if rate >= 2000 {
				height = 1080
			} else if rate >= 900 {
				height = 720
			}
			args = append(args, "-crf", "22", "-maxrate", strconv.Itoa(rate)+"k", "-bufsize", strconv.Itoa(rate)+"k")
		} else {
			args = append(args, "-crf", "26")
		}
		args = append(args, "-vf", "scale=-2:'min("+strconv.Itoa(height)+",trunc(ih/2)*2)'")
	}

	// Work in the private download stage. Only publish the finished preset.
	tmp := input + ".tmp" + ext
	if err := mediaCommand(ctx, "ffmpeg", append(args, tmp)...).Run(); err != nil {
		return failure, err
	}
	info, err := os.Stat(tmp)
	if err != nil || info.Size() == 0 {
		return failure, errors.New("empty conversion output")
	}
	if req.preset == "messaging" && info.Size() >= messageLimit {
		return "Could not fit the entire video under 25 MB. Try Data saver.", errors.New("messaging size limit exceeded")
	}
	if req.preset == "gif" {
		if format, err := imageFileExtension(tmp); err != nil || format != ".gif" {
			return failure, errors.New("invalid GIF output")
		}
	}
	output := strings.TrimSuffix(input, filepath.Ext(input)) + ext
	if err := os.Rename(tmp, output); err != nil {
		return failure, err
	}
	if output != input {
		if err := os.Remove(input); err != nil {
			return failure, err
		}
	}
	return "", nil
}
