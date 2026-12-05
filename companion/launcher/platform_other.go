//go:build !windows

package main

import (
	"fmt"
	"os"
)

func replace(from, to string) error { return os.Rename(from, to) }
func showError(message string)      { fmt.Fprintln(os.Stderr, message) }
func run() error                    { return fmt.Errorf("Windows executable only") }
