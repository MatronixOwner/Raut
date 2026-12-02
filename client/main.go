// Raut — десктопный чат для России. Один exe: встроенный сервер (Go + SQLite),
// встроенный интерфейс и НАТИВНОЕ окно приложения (WebView2 на Windows).
// Если WebView2 недоступен — запасной вариант: открыть в браузере.
// Данные хранятся локально на машине пользователя (152-ФЗ).
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/MatronixOwner/Raut/server"
)

//go:embed ui
var uiFS embed.FS

var version = "0.11.0"

func main() {
	var (
		port      = flag.Int("port", 8330, "порт сервера")
		host      = flag.String("host", "0.0.0.0", "адрес прослушивания (0.0.0.0 — доступен в локальной сети)")
		dataDir   = flag.String("data-dir", "", "каталог данных (база, аватары, лог)")
		noBrowser = flag.Bool("no-browser", false, "не открывать браузер автоматически")
		connect   = flag.String("connect", "", "режим клиента: открыть указанный сервер, например http://192.168.1.10:8330")
		showVer   = flag.Bool("version", false, "показать версию и выйти")
	)
	flag.Parse()

	if *showVer {
		fmt.Println("Raut", version)
		return
	}

	// Режим «только клиент»: локальный сервер не запускаем, открываем окно
	// приложения с указанным сервером.
	if *connect != "" {
		url := *connect
		if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
			url = "http://" + url
		}
		logger := log.New(os.Stderr, "", log.LstdFlags)
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		if !*noBrowser {
			dir := defaultDataDir()
			_ = os.MkdirAll(dir, 0o755)
			profile := filepath.Join(dir, fmt.Sprintf("webview-connect-%d", os.Getpid()))
			if runDesktopWindow(url, profile, logger, stop) {
				return
			}
			if err := openBrowser(url); err != nil {
				fatal("Не удалось открыть браузер: " + err.Error() + "\nОткройте вручную: " + url)
			}
		}
		return
	}

	dir := *dataDir
	if dir == "" {
		dir = defaultDataDir()
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal("Не удалось создать каталог данных:\n" + dir + "\n" + err.Error())
	}

	logger, logFile := setupLogger(dir)
	if logFile != nil {
		defer logFile.Close()
	}

	ui, err := fs.Sub(uiFS, "ui")
	if err != nil {
		fatal("Внутренняя ошибка интерфейса: " + err.Error())
	}

	addr := fmt.Sprintf("%s:%d", *host, *port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		// Порт занят. Возможно, Raut уже запущен (двойной клик по ярлыку).
		local := fmt.Sprintf("http://127.0.0.1:%d", *port)
		if ok, oldVer := existingInfo(local); ok {
			if oldVer == version {
				// Та же версия — просто откроем ещё одно окно к этому серверу.
				logger.Printf("Raut уже запущен, открываю %s", local)
				if !*noBrowser {
					stop := make(chan os.Signal, 1)
					signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
					// Отдельный профиль WebView2: основной занят первым экземпляром.
					profile := filepath.Join(dir, fmt.Sprintf("webview-%d", os.Getpid()))
					if !runDesktopWindow(local, profile, logger, stop) {
						_ = openBrowser(local)
					}
				}
				return
			}
			// Иначе это СТАРАЯ версия, работающая в фоне (без окна). Именно она
			// отдаёт устаревший интерфейс. Заменяем её собой, чтобы пользователь
			// увидел актуальное приложение, а не прошлую сборку.
			logger.Printf("Обнаружен старый Raut %s — заменяю на %s", oldVer, version)
			replaceOldRaut(logger, *port)
			for i := 0; i < 40; i++ {
				time.Sleep(250 * time.Millisecond)
				ln, err = net.Listen("tcp", addr)
				if err == nil {
					break
				}
			}
			if err != nil {
				// Не смогли освободить основной порт — всё равно запускаемся на
				// свободном, чтобы пользователь гарантированно увидел новый интерфейс.
				logger.Printf("Порт %d не освободился — подбираю свободный порт", *port)
				for p := *port + 1; p <= *port+60; p++ {
					ln, err = net.Listen("tcp", fmt.Sprintf("%s:%d", *host, p))
					if err == nil {
						*port = p
						break
					}
				}
				if err != nil {
					fatal(fmt.Sprintf("Не удалось запустить Raut: порт %d занят старым процессом.\nЗакройте raut.exe в Диспетчере задач (Ctrl+Shift+Esc) и запустите снова.\n\n%s", *port, err.Error()))
				}
				logger.Printf("Запускаюсь на запасном порту %d (старый сервер не удалось остановить)", *port)
			} else {
				logger.Printf("Старый Raut остановлен, порт %d свободен", *port)
			}
		} else {
			fatal(fmt.Sprintf("Не удалось занять порт %d.\nВозможно, порт занят другой программой.\nЗапустите с другим портом: raut.exe --port 8331\n\n%s", *port, err.Error()))
		}
	}

	// Защищённый порт (на 1 больше основного) — для звонков с других устройств
	// LAN: микрофон доступен только в защищённом контексте (https/localhost).
	ips := lanIPs()
	httpsPort := *port + 1
	httpsLn, httpsErr := net.Listen("tcp", fmt.Sprintf("%s:%d", *host, httpsPort))
	if httpsErr != nil {
		logger.Printf("HTTPS-порт %d недоступен (%v): звонки будут работать только на этом компьютере", httpsPort, httpsErr)
		httpsPort = 0
	}

	srv, err := server.New(server.Config{
		DataDir: dir, UI: ui, Logger: logger, Version: version,
		HTTPSPort: httpsPort, LANIPs: ips,
	})
	if err != nil {
		ln.Close()
		if httpsLn != nil {
			httpsLn.Close()
		}
		fatal("Не удалось открыть базу данных:\n" + filepath.Join(dir, "raut.db") + "\n" + err.Error())
	}
	defer srv.Close()

	httpServer := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		if err := httpServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("HTTP сервер остановлен: %v", err)
		}
	}()

	var httpsServer *http.Server
	if httpsLn != nil {
		cert, certErr := ensureCert(dir, ips, logger)
		if certErr != nil {
			logger.Printf("Не удалось создать сертификат HTTPS: %v", certErr)
			httpsLn.Close()
		} else {
			tlsLn := tls.NewListener(httpsLn, &tls.Config{Certificates: []tls.Certificate{cert}})
			httpsServer = &http.Server{
				Handler:           srv.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				IdleTimeout:       120 * time.Second,
			}
			go func() {
				if err := httpsServer.Serve(tlsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Printf("HTTPS сервер остановлен: %v", err)
				}
			}()
		}
	}

	local := fmt.Sprintf("http://127.0.0.1:%d", *port)
	logger.Printf("Raut %s запущен. Данные: %s", version, dir)
	logger.Printf("Адрес сервера: %s", local)
	for _, ip := range ips {
		logger.Printf("Другие устройства в сети: http://%s:%d", ip, *port)
		if httpsPort != 0 {
			logger.Printf("Звонки с других устройств (защищённо): https://%s:%d", ip, httpsPort)
		}
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	windowClosed := false
	if !*noBrowser {
		// Сначала пробуем НАТИВНОЕ окно приложения (как у Discord-клиента).
		profile := filepath.Join(dir, "webview")
		if runDesktopWindow(local, profile, logger, stop) {
			windowClosed = true // пользователь закрыл окно — завершаемся
		} else if err := openBrowser(local); err != nil {
			logger.Printf("Не удалось открыть браузер автоматически: %v. Откройте вручную: %s", err, local)
		}
	}
	if !windowClosed {
		<-stop
	}
	logger.Printf("Останавливаюсь…")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
	if httpsServer != nil {
		_ = httpsServer.Shutdown(ctx)
	}
	logger.Printf("Raut остановлен. До встречи!")
}

// defaultDataDir: %APPDATA%\Raut на Windows, ~/.config/raut на других ОС.
func defaultDataDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	if runtimeWindows() {
		return filepath.Join(base, "Raut")
	}
	return filepath.Join(base, "raut")
}

func setupLogger(dir string) (*log.Logger, *os.File) {
	f, err := os.OpenFile(filepath.Join(dir, "raut.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return log.New(os.Stderr, "", log.LstdFlags), nil
	}
	w := io.MultiWriter(f, os.Stderr)
	return log.New(w, "", log.LstdFlags), f
}

// existingInfo проверяет, отвечает ли на порту уже запущенный Raut,
// и возвращает его версию (чтобы отличить старую сборку от текущей).
func existingInfo(base string) (bool, string) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(base + "/api/health")
	if err != nil {
		return false, ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return false, ""
	}
	var h struct {
		App     string `json:"app"`
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &h) != nil || h.App != "raut" {
		return false, ""
	}
	return true, h.Version
}

// lanIPs — адреса IPv4 в локальной сети, по которым доступен сервер.
func lanIPs() []string {
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return out
	}
	for _, a := range addrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLoopback() {
			continue
		}
		ip4 := ipnet.IP.To4()
		if ip4 != nil {
			out = append(out, ip4.String())
		}
	}
	return out
}
