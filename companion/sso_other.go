//go:build !windows

package main

import "fmt"

// Used only for non-Windows unit tests. Released Windows builds use user-bound DPAPI.
func protectCredential(raw []byte) ([]byte, error)   { return raw, nil }
func unprotectCredential(raw []byte) ([]byte, error) { return raw, nil }
func openSSOBrowser(url string) error {
	return fmt.Errorf("EVE login requires the Windows application")
}
