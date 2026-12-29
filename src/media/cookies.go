package media

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func configuredCookieFile() (string, error) {
	dir := strings.TrimSpace(os.Getenv("MR_COOKIES_DIR"))
	if dir == "" {
		dir = "cookies"
	}
	filename, err := filepath.Abs(filepath.Join(dir, "cookies.txt"))
	if err != nil {
		return "", err
	}
	info, err := os.Stat(filename)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("cookie file is not a regular file: %s", filename)
	}
	return filename, nil
}
