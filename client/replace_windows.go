//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// hiddenCmd запускает служебную команду без вспышки консольного окна.
func hiddenCmd(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}

// pidsOnPort находит PID процессов, слушающих указанный TCP-порт (через netstat).
// Это надёжнее, чем поиск по имени файла: старый exe мог быть сохранён как
// «raut (1).exe» и т.п., и taskkill /IM raut.exe его бы не нашёл.
func pidsOnPort(port int) []int {
	out, err := hiddenCmd("netstat", "-ano", "-p", "TCP").Output()
	if err != nil {
		return nil
	}
	suffix := fmt.Sprintf(":%d", port)
	seen := map[int]bool{}
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || !strings.EqualFold(f[0], "TCP") {
			continue
		}
		if !strings.HasSuffix(f[1], suffix) || !strings.EqualFold(f[3], "LISTENING") {
			continue
		}
		pid, err := strconv.Atoi(f[4])
		if err == nil && pid > 0 && pid != os.Getpid() && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	return pids
}

// replaceOldRaut завершает СТАРЫЙ фоновый сервер Raut, занимающий порт.
// Старые сборки работали невидимо (без окна), поэтому закрыть их штатно нельзя.
// Сначала бьём точно по PID владельца порта; если netstat не помог — по имени.
func replaceOldRaut(logger *log.Logger, port int) {
	pids := pidsOnPort(port)
	for _, pid := range pids {
		out, err := hiddenCmd("taskkill", "/F", "/T", "/PID", strconv.Itoa(pid)).CombinedOutput()
		if err != nil {
			logger.Printf("Остановка старого сервера (PID %d): %v (%s)", pid, err, strings.TrimSpace(string(out)))
		} else {
			logger.Printf("Старый сервер (PID %d) завершён", pid)
		}
	}
	if len(pids) > 0 {
		return
	}
	// Запасной вариант: по имени образа (кроме собственного PID).
	names := map[string]bool{"raut.exe": true}
	if exe, err := os.Executable(); err == nil {
		names[strings.ToLower(filepath.Base(exe))] = true
	}
	for name := range names {
		out, err := hiddenCmd("taskkill", "/F", "/IM", name, "/FI", fmt.Sprintf("PID ne %d", os.Getpid())).CombinedOutput()
		if err != nil {
			logger.Printf("Остановка старого %s: %v (%s)", name, err, strings.TrimSpace(string(out)))
		} else {
			logger.Printf("Старый процесс %s завершён", name)
		}
	}
}
