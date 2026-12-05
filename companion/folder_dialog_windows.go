package main

import (
	"syscall"
	"unsafe"
)

type guid struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

//go:uintptrescapes
func comMethod(object uintptr, index uintptr, args ...uintptr) uintptr {
	table := *(*uintptr)(unsafe.Pointer(object))
	method := *(*uintptr)(unsafe.Pointer(table + index*unsafe.Sizeof(uintptr(0))))
	result, _, _ := syscall.SyscallN(method, append([]uintptr{object}, args...)...)
	return result
}
func modernFolderPicker(owner uintptr) (string, bool) {
	ole := syscall.NewLazyDLL("ole32.dll")
	cls := guid{0xDC1C5A9C, 0xE88A, 0x4DDE, [8]byte{0xA5, 0xA1, 0x60, 0xF8, 0x2A, 0x20, 0xAE, 0xF7}}
	iid := guid{0xD57C7288, 0xD4AD, 0x4768, [8]byte{0xBE, 0x02, 0x9D, 0x96, 0x95, 0x32, 0xD9, 0x60}}
	var dialog uintptr
	result, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&cls)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dialog)))
	if int32(result) < 0 || dialog == 0 {
		return "", false
	}
	defer comMethod(dialog, 2)
	var options uint32
	comMethod(dialog, 10, uintptr(unsafe.Pointer(&options)))
	comMethod(dialog, 9, uintptr(options|0x20|0x40|0x800))
	comMethod(dialog, 17, uintptr(unsafe.Pointer(wide("Choose EVE logs / Gamelogs"))))
	if int32(comMethod(dialog, 3, owner)) < 0 {
		return "", true
	}
	var item uintptr
	if int32(comMethod(dialog, 20, uintptr(unsafe.Pointer(&item)))) < 0 || item == 0 {
		return "", true
	}
	defer comMethod(item, 2)
	var name *uint16
	if int32(comMethod(item, 5, 0x80058000, uintptr(unsafe.Pointer(&name)))) < 0 || name == nil {
		return "", true
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(name)))
	length := 0
	for *(*uint16)(unsafe.Pointer(uintptr(unsafe.Pointer(name)) + uintptr(length*2))) != 0 {
		length++
	}
	return syscall.UTF16ToString(unsafe.Slice(name, length)), true
}
