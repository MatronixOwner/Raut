//go:build !windows

package main

import (
	"log"
	"os"
)

// runDesktopWindow — заглушка для Linux/macOS: нативное окно через WebView2
// доступно только на Windows; здесь вызывающий код откроет браузер.
func runDesktopWindow(url, dataPath string, logger *log.Logger, stop <-chan os.Signal) bool {
	return false
}
