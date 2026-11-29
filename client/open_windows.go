//go:build windows

package main

import "os/exec"

// openBrowser открывает URL в браузере по умолчанию средствами Windows.
func openBrowser(url string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
}
