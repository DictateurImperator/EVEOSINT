package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

type credentialBlob struct {
	Size uint32
	Data *byte
}

func windowsCredential(raw []byte, encrypt bool) ([]byte, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("Empty credential")
	}
	input := credentialBlob{Size: uint32(len(raw)), Data: &raw[0]}
	output := credentialBlob{}
	method := "CryptProtectData"
	if !encrypt {
		method = "CryptUnprotectData"
	}
	ok, _, _ := syscall.NewLazyDLL("crypt32.dll").NewProc(method).Call(uintptr(unsafe.Pointer(&input)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&output)))
	runtime.KeepAlive(raw)
	if ok == 0 {
		return nil, fmt.Errorf("Windows could not protect the session")
	}
	defer syscall.NewLazyDLL("kernel32.dll").NewProc("LocalFree").Call(uintptr(unsafe.Pointer(output.Data)))
	if output.Size > 1024*1024 {
		return nil, fmt.Errorf("Invalid protected credential")
	}
	out := make([]byte, int(output.Size))
	copy(out, (*[1024 * 1024]byte)(unsafe.Pointer(output.Data))[:output.Size:output.Size])
	return out, nil
}
func protectCredential(raw []byte) ([]byte, error)   { return windowsCredential(raw, true) }
func unprotectCredential(raw []byte) ([]byte, error) { return windowsCredential(raw, false) }
func openSSOBrowser(url string) error {
	result, _, _ := syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW").Call(0, uintptr(unsafe.Pointer(wide("open"))), uintptr(unsafe.Pointer(wide(url))), 0, 0, 1)
	if result <= 32 {
		return fmt.Errorf("Could not open your browser")
	}
	return nil
}
