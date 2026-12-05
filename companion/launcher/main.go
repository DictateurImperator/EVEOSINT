package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

//go:embed payloads/*.gz
var payloads embed.FS

func variant(architecture uint16, major uint32) (string, error) {
	arch := ""
	switch architecture {
	case 0:
		arch = "386"
	case 9:
		arch = "amd64"
	case 12:
		arch = "arm64"
	default:
		return "", fmt.Errorf("Cette architecture Windows n'est pas prise en charge (%d).", architecture)
	}
	if major < 6 {
		return "", fmt.Errorf("Windows 7 ou plus recent est necessaire.")
	}
	if major < 10 {
		if arch == "arm64" {
			return "", fmt.Errorf("Windows ARM64 10 ou plus recent est necessaire.")
		}
		arch = "legacy-" + arch
	}
	return arch, nil
}
func executable(name string) ([]byte, error) {
	raw, e := payloads.ReadFile("payloads/" + name + ".gz")
	if e != nil {
		return nil, e
	}
	r, e := gzip.NewReader(bytes.NewReader(raw))
	if e != nil {
		return nil, e
	}
	defer r.Close()
	b, e := io.ReadAll(io.LimitReader(r, 64*1024*1024+1))
	if e != nil {
		return nil, e
	}
	if len(b) > 64*1024*1024 || len(b) < 2 || string(b[:2]) != "MZ" {
		return nil, fmt.Errorf("Le programme integre est invalide.")
	}
	return b, nil
}
func install(root, name string) (string, error) {
	b, e := executable(name)
	if e != nil {
		return "", e
	}
	hash := sha256.Sum256(b)
	dir := filepath.Join(root, "EVEOSINT", "LogReader", "bin")
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	path := filepath.Join(dir, fmt.Sprintf("reader-%s-%x.exe", name, hash[:8]))
	if existing, e := os.ReadFile(path); e == nil && sha256.Sum256(existing) == hash {
		return path, nil
	}
	file, e := os.CreateTemp(dir, "reader-*.tmp")
	if e != nil {
		return "", e
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if e = file.Chmod(0700); e == nil {
		_, e = file.Write(b)
	}
	if e == nil {
		e = file.Sync()
	}
	closeErr := file.Close()
	if e == nil {
		e = closeErr
	}
	if e != nil {
		return "", e
	}
	if e = replace(tmp, path); e != nil {
		return "", e
	}
	return path, nil
}
func main() {
	if e := run(); e != nil {
		showError(e.Error())
		os.Exit(1)
	}
}
