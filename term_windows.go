//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// colorOutput reports whether f accepts ANSI colours.
func colorOutput(f *os.File) bool {
	handle := windows.Handle(f.Fd())
	var mode uint32
	if windows.GetConsoleMode(handle, &mode) == nil {
		// Older Windows consoles need escape sequence processing switched on first.
		return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
	}
	// Git Bash (mintty) and WSL give Windows programs a pipe instead of a console,
	// and their terminals understand ANSI colours. Files and NUL do not.
	fileType, err := windows.GetFileType(handle)
	return err == nil && fileType == windows.FILE_TYPE_PIPE
}
