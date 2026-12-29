package media

import (
	"errors"
	"media-roller/src/utils"
	"net/url"
	"strings"
	"unicode"
)

// HTTP clients may select media formats, but cannot configure executable hooks,
// filesystem paths, credentials, or network settings in the downloader.
func validateDownloadRequest(input string, args map[string]string) (string, error) {
	for option, value := range args {
		switch option {
		case "preset":
			if preset := strings.ToLower(strings.TrimSpace(value)); preset != "" && preset != "ios" {
				return "", errors.New("unsupported download preset")
			}
		case "--format", "--format-sort":
			if strings.TrimSpace(value) == "" || len(value) > 4096 ||
				strings.HasPrefix(strings.TrimSpace(value), "-") || strings.IndexFunc(value, unicode.IsControl) >= 0 {
				return "", errors.New("invalid download option value")
			}
		default:
			return "", errors.New("unsupported download option")
		}
	}
	input = strings.TrimSpace(input)
	if input == "" || strings.HasPrefix(input, "-") {
		return "", errors.New("a valid HTTP or HTTPS media URL is required")
	}
	normalized := utils.NormalizeUrl(input)
	if strings.HasPrefix(normalized, "www.") {
		normalized = "https://" + normalized
	}
	parsed, err := url.Parse(normalized)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.Hostname() == "" || parsed.User != nil || strings.IndexFunc(normalized, unicode.IsControl) >= 0 {
		return "", errors.New("a valid HTTP or HTTPS media URL is required")
	}
	return normalized, nil
}
