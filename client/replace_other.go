//go:build !windows

package main

import "log"

// replaceOldRaut — на Linux/macOS фоновый сервер обычно запущен из терминала
// и останавливается Ctrl+C; чужие процессы автоматически не завершаем.
func replaceOldRaut(logger *log.Logger, port int) {
	logger.Printf("Автозамена старого сервера доступна только на Windows; остановите старый процесс вручную")
}
