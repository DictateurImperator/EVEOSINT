//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func defaultFolder() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, "Documents", "EVE", "logs", "Gamelogs")
}
func openLog(path string) (*os.File, error) { return os.Open(path) }
func atomicRename(from, to string) error    { return os.Rename(from, to) }
func browseFolder(owner uintptr) string     { return "" }

func runDesktop(d *Desktop) error { return fmt.Errorf("the desktop interface requires Windows") }
func showAppError(message string) { fmt.Fprintln(os.Stderr, message) }
