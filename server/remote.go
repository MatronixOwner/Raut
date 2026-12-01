package server

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// remote.go — подключение к серверу друга через собственный localhost.
//
// Зачем: у друга в браузере самоподписанный сертификат чужого сервера вызывает
// ошибку TLS («подключение не защищено», ERR_SSL_PROTOCOL_ERROR) и не даёт
// доступ к микрофону. Решение: локальный обратный прокси. Друг обращается к
// http://127.0.0.1:<порт> — это защищённый контекст (loopback), микрофон работает,
// сертификат не нужен. Прокси пересылает запросы и WebSocket на сервер друга.

// startRemoteProxy поднимает (или переиспользует) прокси на локальном порту.
// Возвращает адрес http://127.0.0.1:<порт>, на который переходит окно друга.
func (s *Server) startRemoteProxy(target string) (string, error) {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("некорректный адрес сервера")
	}
	u.Path = ""
	u.RawQuery = ""
	u.Fragment = ""
	norm := u.String()

	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()

	// Уже подключены к этому же серверу — переиспользуем порт.
	if s.remoteSrv != nil && s.remoteTarget == norm {
		return s.remoteLocal, nil
	}
	// Другой сервер — закрываем старый прокси.
	s.stopRemoteProxyLocked()

	// Проверяем, что сервер друга доступен, прежде чем переводить окно.
	client := &http.Client{
		Timeout: 7 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true}, // LAN: самоподписанный
			DialContext:           (&net.Dialer{Timeout: 6 * time.Second}).DialContext,
			ResponseHeaderTimeout: 6 * time.Second,
		},
	}
	resp, err := client.Get(norm + "/api/health")
	if err != nil {
		return "", fmt.Errorf("сервер друга недоступен — проверьте, что он запущен и вы в одной сети")
	}
	resp.Body.Close()

	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Host = u.Host
		},
		Transport: &http.Transport{
			TLSClientConfig:       &tls.Config{InsecureSkipVerify: true},
			DialContext:           (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
			ResponseHeaderTimeout: 20 * time.Second,
			IdleConnTimeout:       90 * time.Second,
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, e error) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("<meta charset=utf-8><body style='font-family:sans-serif;background:#101114;color:#e8eaee;padding:40px'>" +
				"<h2>Сервер друга недоступен</h2><p>Проверьте, что Raut у друга запущен и вы в одной сети (Wi-Fi/роутер или VPN).</p>" +
				"<p><a style='color:#d0404b' href='javascript:history.back()'>Назад</a></p></body>"))
		},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("не удалось открыть локальный порт")
	}
	srv := &http.Server{Handler: proxy}
	go func() { _ = srv.Serve(ln) }()

	local := "http://" + ln.Addr().String()
	s.remoteLn = ln
	s.remoteSrv = srv
	s.remoteTarget = norm
	s.remoteLocal = local
	s.cfg.Logger.Printf("Подключение к серверу друга: %s через %s", norm, local)
	return local, nil
}

func (s *Server) stopRemoteProxyLocked() {
	if s.remoteSrv != nil {
		_ = s.remoteSrv.Close()
		s.remoteSrv = nil
	}
	if s.remoteLn != nil {
		_ = s.remoteLn.Close()
		s.remoteLn = nil
	}
	s.remoteTarget = ""
	s.remoteLocal = ""
}

// handleRemoteConnect запускает прокси к серверу друга. Доступно только с этого
// же компьютера (loopback), чтобы никто из сети не использовал наш сервер как прокси.
func (s *Server) handleRemoteConnect(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		fail(w, 403, "Подключение к другому серверу доступно только с этого компьютера")
		return
	}
	var req struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	target := strings.TrimSpace(req.URL)
	local, err := s.startRemoteProxy(target)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"local_url": local})
}
