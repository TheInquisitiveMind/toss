//go:build !windows

package main

import "os"

// colorOutput reports whether f is a terminal, where ANSI colours work.
func colorOutput(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
