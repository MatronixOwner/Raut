//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"
)

// fatal показывает ошибку в нативном окне Windows (сборка без консоли)
// и завершает процесс.
func fatal(msg string) {
	user32 := syscall.NewLazyDLL("user32.dll")
	proc := user32.NewProc("MessageBoxW")
	title, _ := syscall.UTF16PtrFromString("Raut — ошибка запуска")
	text, _ := syscall.UTF16PtrFromString(msg)
	// MB_OK | MB_ICONERROR
	proc.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
	os.Exit(1)
}
