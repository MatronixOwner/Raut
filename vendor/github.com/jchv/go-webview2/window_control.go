//go:build windows
// +build windows

package webview2

// Управление окном для режима без рамки (кастомный titlebar).
// Добавлено в Raut: сворачивание, разворачивание/восстановление,
// перетаскивание за собственную панель заголовка.

import "github.com/jchv/go-webview2/internal/w32"

// WindowMinimize сворачивает окно.
func (w *webview) WindowMinimize() {
	_, _, _ = w32.User32PostMessageW.Call(w.hwnd, w32.WMSysCommand, w32.SCMinimize, 0)
}

// WindowIsMaximized сообщает, развёрнуто ли окно на весь экран.
func (w *webview) WindowIsMaximized() bool {
	r, _, _ := w32.User32IsZoomed.Call(w.hwnd)
	return r != 0
}

// WindowMaximizeToggle разворачивает окно или возвращает прежний размер.
// Возвращает true, если после вызова окно развёрнуто.
func (w *webview) WindowMaximizeToggle() bool {
	cmd := uintptr(w32.SCMaximize)
	if w.WindowIsMaximized() {
		cmd = w32.SCRestore
	}
	_, _, _ = w32.User32PostMessageW.Call(w.hwnd, w32.WMSysCommand, cmd, 0)
	return !w.WindowIsMaximized()
}

// WindowDrag начинает системное перетаскивание окна (вызывается из JS при
// mousedown на панели заголовка). Работает через WM_NCLBUTTONDOWN/HTCAPTION.
func (w *webview) WindowDrag() {
	w.Dispatch(func() {
		_, _, _ = w32.User32ReleaseCapture.Call()
		_, _, _ = w32.User32SendMessageW.Call(w.hwnd, w32.WMNCLButtonDown, w32.HTCaption, 0)
	})
}
