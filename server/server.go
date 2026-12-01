package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Config — параметры сервера.
type Config struct {
	DataDir   string // каталог данных (база, аватары)
	UI        fs.FS  // встроенный веб-интерфейс (может быть nil)
	Logger    *log.Logger
	Version   string
	HTTPSPort int      // защищённый порт для звонков в LAN (0 — выключен)
	LANIPs    []string // адреса в локальной сети (для ссылок-приглашений)
}

// Server — HTTP + WebSocket сервер Raut.
type Server struct {
	cfg     Config
	db      *Store
	hub     *Hub
	rl      *rateLimiter
	mux     *http.ServeMux
	avatars string
	files   string

	// Обратный прокси к серверу друга (подключение через свой localhost).
	remoteMu     sync.Mutex
	remoteLn     net.Listener
	remoteSrv    *http.Server
	remoteTarget string
	remoteLocal  string
}

// New создаёт сервер: открывает базу, собирает маршруты.
func New(cfg Config) (*Server, error) {
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	avatars := filepath.Join(cfg.DataDir, "avatars")
	if err := os.MkdirAll(avatars, 0o755); err != nil {
		return nil, err
	}
	filesDir := filepath.Join(cfg.DataDir, "files")
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		return nil, err
	}
	db, err := OpenStore(filepath.Join(cfg.DataDir, "raut.db"))
	if err != nil {
		return nil, err
	}
	s := &Server{cfg: cfg, db: db, hub: newHub(), rl: newRateLimiter(), avatars: avatars, files: filesDir}
	s.routes()
	return s, nil
}

// Close освобождает ресурсы.
func (s *Server) Close() error {
	s.remoteMu.Lock()
	s.stopRemoteProxyLocked()
	s.remoteMu.Unlock()
	return s.db.Close()
}

// Handler возвращает корневой HTTP-обработчик.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	m := http.NewServeMux()

	m.HandleFunc("GET /api/health", s.handleHealth)

	// Авторизация (с ограничением частоты).
	m.HandleFunc("POST /api/auth/register", s.handleRegister)
	m.HandleFunc("POST /api/auth/login", s.handleLogin)
	m.HandleFunc("POST /api/auth/logout", s.authed(s.handleLogout))

	// Профиль и персональные данные.
	m.HandleFunc("GET /api/me", s.authed(s.handleMe))
	m.HandleFunc("PATCH /api/me", s.authed(s.handleUpdateMe))
	m.HandleFunc("POST /api/me/password", s.authed(s.handleChangePassword))
	m.HandleFunc("POST /api/me/avatar", s.authed(s.handleAvatar))
	m.HandleFunc("POST /api/me/banner", s.authed(s.handleBanner))
	m.HandleFunc("DELETE /api/me/banner", s.authed(s.handleDeleteBanner))
	m.HandleFunc("DELETE /api/me", s.authed(s.handleDeleteMe))
	m.HandleFunc("GET /api/me/export", s.authed(s.handleExport))
	m.HandleFunc("GET /api/users/{id}", s.authed(s.handleUser))

	// Гильдии.
	m.HandleFunc("GET /api/guilds", s.authed(s.handleGuilds))
	m.HandleFunc("POST /api/guilds", s.authed(s.handleCreateGuild))
	m.HandleFunc("GET /api/guilds/{id}", s.authed(s.handleGuild))
	m.HandleFunc("PATCH /api/guilds/{id}", s.authed(s.handleUpdateGuild))
	m.HandleFunc("DELETE /api/guilds/{id}", s.authed(s.handleDeleteGuild))
	m.HandleFunc("POST /api/guilds/{id}/leave", s.authed(s.handleLeaveGuild))
	m.HandleFunc("GET /api/guilds/{id}/members", s.authed(s.handleMembers))

	// Каналы.
	m.HandleFunc("POST /api/guilds/{id}/channels", s.authed(s.handleCreateChannel))
	m.HandleFunc("PATCH /api/channels/{id}", s.authed(s.handleRenameChannel))
	m.HandleFunc("DELETE /api/channels/{id}", s.authed(s.handleDeleteChannel))

	// Сообщения.
	m.HandleFunc("GET /api/channels/{id}/messages", s.authed(s.handleMessages))
	m.HandleFunc("POST /api/channels/{id}/messages", s.authed(s.handlePostMessage))
	m.HandleFunc("POST /api/channels/{id}/files", s.authed(s.handleUploadFile))
	m.HandleFunc("DELETE /api/messages/{id}", s.authed(s.handleDeleteMessage))
	m.HandleFunc("GET /api/files/{id}", s.handleDownloadFile)

	// Личные сообщения (DM).
	m.HandleFunc("GET /api/dm", s.authed(s.handleDMList))
	m.HandleFunc("POST /api/dm", s.authed(s.handleDMCreate))

	// Приглашения.
	m.HandleFunc("POST /api/guilds/{id}/invites", s.authed(s.handleCreateInvite))
	m.HandleFunc("GET /api/invites/{code}", s.authed(s.handleInviteInfo))
	m.HandleFunc("POST /api/invites/{code}/join", s.authed(s.handleJoin))

	// Роли и модерация.
	m.HandleFunc("GET /api/guilds/{id}/roles", s.authed(s.handleRoles))
	m.HandleFunc("POST /api/guilds/{id}/roles", s.authed(s.handleCreateRole))
	m.HandleFunc("PATCH /api/roles/{id}", s.authed(s.handleUpdateRole))
	m.HandleFunc("DELETE /api/roles/{id}", s.authed(s.handleDeleteRole))
	m.HandleFunc("PUT /api/guilds/{id}/members/{uid}/roles", s.authed(s.handleSetMemberRoles))
	m.HandleFunc("POST /api/guilds/{id}/members/{uid}/kick", s.authed(s.handleKick))
	m.HandleFunc("POST /api/guilds/{id}/members/{uid}/mute", s.authed(s.handleMute))
	m.HandleFunc("DELETE /api/guilds/{id}/members/{uid}/mute", s.authed(s.handleUnmute))
	m.HandleFunc("GET /api/guilds/{id}/bans", s.authed(s.handleBans))
	m.HandleFunc("POST /api/guilds/{id}/bans", s.authed(s.handleBan))
	m.HandleFunc("DELETE /api/guilds/{id}/bans/{uid}", s.authed(s.handleUnban))

	// WebSocket.
	m.HandleFunc("GET /api/ws", s.handleWS)

	// Подключение к серверу друга через локальный прокси (только с этого ПК).
	m.HandleFunc("POST /api/remote/connect", s.handleRemoteConnect)

	// Аватары.
	m.Handle("GET /avatars/", http.StripPrefix("/avatars/", http.FileServer(http.Dir(s.avatars))))

	// Веб-интерфейс.
	if s.cfg.UI != nil {
		m.Handle("GET /", s.uiHandler())
	} else {
		m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/" {
				writeJSON(w, 200, map[string]any{"app": "raut", "note": "веб-интерфейс не встроен в эту сборку"})
				return
			}
			http.NotFound(w, r)
		})
	}

	s.mux = m
}

func (s *Server) uiHandler() http.Handler {
	fileServer := http.FileServerFS(s.cfg.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Не даём окну/браузеру закэшировать интерфейс прошлой версии.
		w.Header().Set("Cache-Control", "no-cache")
		if r.URL.Path == "/" {
			// Подставляем версию в ссылки на скрипты/стили (кэш-сброс при обновлении).
			if data, err := fs.ReadFile(s.cfg.UI, "index.html"); err == nil {
				html := strings.ReplaceAll(string(data), "__VER__", s.cfg.Version)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(html))
				return
			}
		}
		fileServer.ServeHTTP(w, r)
	})
}

// --- Вспомогательные функции HTTP ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func failErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		fail(w, 404, "Не найдено")
	case errors.Is(err, ErrUsernameTaken):
		fail(w, 409, "Этот ник уже занят")
	default:
		fail(w, 500, "Внутренняя ошибка сервера")
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		fail(w, 400, "Некорректный JSON в запросе")
		return false
	}
	return true
}

func pathID(r *http.Request, name string) (int64, error) {
	return strconv.ParseInt(r.PathValue(name), 10, 64)
}

// bearerToken достаёт токен из заголовка Authorization.
func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// authed оборачивает обработчик проверкой авторизации.
func (s *Server) authed(h func(w http.ResponseWriter, r *http.Request, u *User)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			fail(w, 401, "Требуется вход в аккаунт")
			return
		}
		u, err := s.db.SessionUser(token)
		if err != nil || u.Deleted {
			fail(w, 401, "Сессия недействительна, войдите заново")
			return
		}
		h(w, r, u)
	}
}

// guildFor загружает гильдию и проверяет членство пользователя.
func (s *Server) guildFor(w http.ResponseWriter, r *http.Request, u *User) (*Guild, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return nil, false
	}
	g, err := s.db.GuildByID(id)
	if err != nil {
		failErr(w, err)
		return nil, false
	}
	ok, err := s.db.IsMember(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return nil, false
	}
	if !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return nil, false
	}
	return g, true
}

// requirePerm проверяет право участника в гильдии.
func (s *Server) requirePerm(w http.ResponseWriter, g *Guild, u *User, perm int64) bool {
	perms, err := s.permsFor(g, u.ID)
	if err != nil {
		failErr(w, err)
		return false
	}
	if !hasPerm(perms, perm) {
		fail(w, 403, "Недостаточно прав для этого действия")
		return false
	}
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"app": "raut", "version": s.cfg.Version, "ok": true, "time": nowMs(),
		"https_port": s.cfg.HTTPSPort, "lan_ips": s.cfg.LANIPs,
	})
}

// systemMessage публикует системное сообщение в первый канал гильдии.
func (s *Server) systemMessage(g *Guild, authorID int64, text string) {
	channels, err := s.db.Channels(g.ID)
	if err != nil || len(channels) == 0 {
		return
	}
	m, err := s.db.CreateMessage(channels[0].ID, authorID, "system", text)
	if err != nil {
		s.cfg.Logger.Printf("системное сообщение: %v", err)
		return
	}
	s.attachAuthors([]*Message{m})
	s.broadcastGuild(g.ID, Event{Type: "message.new", Data: m})
}

// attachAuthors подставляет авторов в сообщения.
func (s *Server) attachAuthors(msgs []*Message) {
	ids := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.AuthorID)
	}
	users, err := s.db.UsersByIDs(ids)
	if err != nil {
		return
	}
	for _, m := range msgs {
		m.Author = users[m.AuthorID]
	}
}

func (s *Server) broadcastGuild(guildID int64, ev Event) {
	ids, err := s.db.MemberUserIDs(guildID)
	if err != nil {
		return
	}
	s.hub.sendToUsers(ids, ev)
}

// memberJSON собирает участника с актуальными данными для рассылки.
func (s *Server) memberJSON(guildID, userID int64) *Member {
	members, err := s.db.Members(guildID)
	if err != nil {
		return nil
	}
	for i := range members {
		if members[i].UserID == userID {
			m := members[i]
			m.Online = s.hub.isOnline(userID)
			return &m
		}
	}
	return nil
}

func (s *Server) logf(format string, args ...any) {
	s.cfg.Logger.Printf(format, args...)
}
