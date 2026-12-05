package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"
)

func wide(s string) *uint16 { return syscall.StringToUTF16Ptr(s) }
func showError(message string) {
	syscall.NewLazyDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(wide(message))), uintptr(unsafe.Pointer(wide("EVEOSINT Log Reader"))), 0x10)
}
func replace(from, to string) error {
	ok, _, e := syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW").Call(uintptr(unsafe.Pointer(wide(from))), uintptr(unsafe.Pointer(wide(to))), 9)
	if ok == 0 {
		return fmt.Errorf("Sauvegarde du lecteur impossible : %v", e)
	}
	return nil
}
func run() error {
	info := make([]byte, 64)
	syscall.NewLazyDLL("kernel32.dll").NewProc("GetNativeSystemInfo").Call(uintptr(unsafe.Pointer(&info[0])))
	version := make([]byte, 284)
	binary.LittleEndian.PutUint32(version, 284)
	result, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&version[0])))
	if result != 0 {
		return fmt.Errorf("Impossible de detecter la version de Windows.")
	}
	name, e := variant(binary.LittleEndian.Uint16(info), binary.LittleEndian.Uint32(version[4:]))
	if e != nil {
		return e
	}
	root := os.Getenv("LOCALAPPDATA")
	if root == "" {
		root, e = os.UserConfigDir()
		if e != nil {
			return e
		}
	}
	path, e := install(root, name)
	if e != nil {
		return e
	}
	cmd := exec.Command(path, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
