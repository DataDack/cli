//go:build !windows

package cli

import "os"

func canColour(*os.File) bool { return true }
