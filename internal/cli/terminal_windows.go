package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// canColour turns on escape codes, which an older Windows console leaves off.
func canColour(f *os.File) bool {
	var mode uint32
	h := windows.Handle(f.Fd())
	if windows.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}
