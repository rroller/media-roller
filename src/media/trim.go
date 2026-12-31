package media

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type videoTrim struct {
	start, end time.Duration
}

var trimTime = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,3})?$`)

func parseTrim(form url.Values) (videoTrim, error) {
	start, end := form.Get("start"), form.Get("end")
	if form.Has("duration") || !trimTime.MatchString(start) || !trimTime.MatchString(end) {
		return videoTrim{}, errors.New("enter start and end in seconds with up to three decimal places")
	}
	from, _ := time.ParseDuration(start + "s")
	to, _ := time.ParseDuration(end + "s")
	if to <= from {
		return videoTrim{}, errors.New("end must be after start")
	}
	return videoTrim{from, to}, nil
}

func trimSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
}

func (clip videoTrim) save(ctx context.Context, input string) (string, error) {
	duration, err := mediaDuration(ctx, input)
	if err != nil {
		return "Could not read this video's length.", err
	}
	// Allow a millisecond of rounding from the browser's metadata.
	if clip.start.Seconds() >= duration || clip.end.Seconds() > duration+0.001 {
		return "Choose a start and end inside the video.", errors.New("clip outside video")
	}
	output := strings.TrimSuffix(input, filepath.Ext(input)) + "-clip.mp4"
	// Re-encode for accurate cuts between keyframes. Only the staged link
	// is removed, leaving the original and its saved date unchanged.
	cmd := mediaCommand(ctx, "ffmpeg", "-nostdin", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-ss", trimSeconds(clip.start), "-i", input, "-t", trimSeconds(clip.end-clip.start),
		"-map", "0:V:0", "-map", "0:a:0?", "-abort_on", "empty_output_stream",
		"-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", "-c:v", "libx264", "-preset", "veryfast",
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-movflags", "+faststart", output)
	if err := cmd.Run(); err != nil {
		return "Could not save this clip. Try a longer selection.", err
	}
	if err := os.Remove(input); err != nil {
		return "Could not finish saving this clip.", err
	}
	return "", nil
}
