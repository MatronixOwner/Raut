//go:build windows

package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jchv/go-webview2"
	"golang.org/x/sys/windows/registry"
)

// webview2Available проверяет, установлен ли WebView2 Evergreen Runtime.
// На Windows 10/11 он обычно уже есть; если нет — откроем браузер.
func webview2Available() bool {
	const guid = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}`
	paths := []string{
		`SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\` + guid,
		`SOFTWARE\Microsoft\EdgeUpdate\Clients\` + guid,
	}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		for _, p := range paths {
			k, err := registry.OpenKey(root, p, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			pv, _, err := k.GetStringValue("pv")
			k.Close()
			if err == nil && pv != "" && pv != "0.0.0.0" {
				return true
			}
		}
	}
	return false
}

// loaderDLLNextToExe проверяет, что официальная WebView2Loader.dll лежит рядом
// с raut.exe. DLL распространяется отдельным файлом (подписана Microsoft):
// встраивать её в exe и грузить из памяти нельзя — антивирусы принимают такой
// паттерн за вирус. Без DLL окно приложения недоступно → откроется браузер.
func loaderDLLNextToExe() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(filepath.Dir(exe), "WebView2Loader.dll"))
	return err == nil
}

// runDesktopWindow открывает НАТИВНОЕ окно приложения: без адресной строки,
// со своей иконкой в заголовке и панели задач (ресурс 32512 в exe).
// dataPath — каталог профиля WebView2 (у каждого экземпляра свой).
// Возвращает true, если окно работало и было закрыто; false — WebView2
// недоступен, и вызывающий код откроет браузер как запасной вариант.
func runDesktopWindow(url, dataPath string, logger *log.Logger, stop <-chan os.Signal) bool {
	if !webview2Available() {
		logger.Printf("WebView2 не найден — открываю в браузере как запасной вариант")
		return false
	}
	if !loaderDLLNextToExe() {
		logger.Printf("Рядом с raut.exe нет WebView2Loader.dll — открываю в браузере. Скачайте ZIP и держите exe и dll в одной папке.")
		return false
	}
	// Подключение к серверу друга идёт по https с самоподписанным сертификатом
	// (LAN, без внешнего удостоверяющего центра). Чтобы окно приложения принимало
	// такой сертификат без страницы-предупреждения, передаём Chromium флаг
	// --ignore-certificate-errors через переменную окружения WebView2. Это касается
	// только встроенного окна Raut; адресной строки нет, надпись «не защищено»
	// не показывается. Трафик при этом остаётся зашифрованным (TLS).
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--ignore-certificate-errors")
	}
	// Окно и цикл сообщений должны жить на одном потоке ОС.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		AutoFocus: true,
		DataPath:  dataPath,
		WindowOptions: webview2.WindowOptions{
			Title:      "Raut",
			Width:      1280,
			Height:     840,
			Center:     true,
			Borderless: true, // своя панель заголовка с кнопками (рисует интерфейс)
			// IconId 0 → окно берёт иконку из ресурса 32512 (наша иконка).
		},
	})
	if w == nil {
		logger.Printf("Не удалось создать окно WebView2 — открываю в браузере")
		return false
	}
	defer w.Destroy()

	// Мосты для собственной панели заголовка: интерфейс вызывает эти функции
	// из JS (кнопки «свернуть», «развернуть/восстановить», «закрыть», перетаскивание).
	_ = w.Bind("rautWinMinimize", func() { w.WindowMinimize() })
	_ = w.Bind("rautWinMaximize", func() bool { return w.WindowMaximizeToggle() })
	_ = w.Bind("rautWinIsMaximized", func() bool { return w.WindowIsMaximized() })
	_ = w.Bind("rautWinClose", func() { w.Destroy() })
	_ = w.Bind("rautWinDrag", func() { w.WindowDrag() })
	// Признак нативного окна: интерфейс показывает свою панель заголовка.
	w.Init(`window.__RAUT_NATIVE__ = true;`)

	// Ctrl+C / SIGTERM в консоли тоже закрывают окно.
	done := make(chan struct{})
	go func() {
		select {
		case <-stop:
			w.Terminate()
		case <-done:
		}
	}()

	w.Navigate(url)
	logger.Printf("Открыто окно приложения: %s", url)
	w.Run() // блокирует, пока пользователь не закроет окно
	close(done)
	return true
}
