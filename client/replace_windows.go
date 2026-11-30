//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// replaceOldRaut завершает СТАРЫЙ фоновый сервер Raut, который занимает порт.
// Старые сборки работали невидимо (без окна и консоли), поэтому закрыть их
// штатно нельзя — завершаем процесс. Текущий процесс исключаем по PID.
func replaceOldRaut(logger *log.Logger) {
	names := map[string]bool{"raut.exe": true}
	if exe, err := os.Executable(); err == nil {
		names[strings.ToLower(filepath.Base(exe))] = true
	}
	for name := range names {
		cmd := exec.Command("taskkill", "/F", "/IM", name, "/FI", fmt.Sprintf("PID ne %d", os.Getpid()))
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.CombinedOutput()
		if err != nil {
			logger.Printf("Остановка старого %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		} else {
			logger.Printf("Старый процесс %s завершён", name)
		}
	}
}
