package update

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// replace moves the old command aside first: Windows lets a running program be
// renamed, not overwritten. The next update removes the old one.
func replace(from, to string) error {
	old := to + ".old"
	_ = os.Remove(old)
	if err := os.Rename(to, old); err != nil {
		return err
	}
	if err := os.Rename(from, to); err != nil {
		_ = os.Rename(old, to)
		return err
	}
	_ = os.Remove(old)
	return nil
}

// Detach starts a command that goes on after this one has ended, without a
// window.
func Detach(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}
