//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package media

import (
	"os"
	"os/exec"
	"syscall"
)

// yt-dlp can start its own FFmpeg process. Stop the whole job at the deadline.
func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
}
