//go:build !windows

package update

import (
	"os"
	"os/exec"
	"syscall"
)

func replace(from, to string) error { return os.Rename(from, to) }

// Detach starts a command that goes on after this one has ended and does not
// hear the terminal's Ctrl-C.
func Detach(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
