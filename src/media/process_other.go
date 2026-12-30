//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package media

import "os/exec"

// Use exec.CommandContext's direct process cancellation on other platforms.
func configureProcessGroup(_ *exec.Cmd) {}
