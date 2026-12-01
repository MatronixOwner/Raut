package server

import (
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// handleRegister — регистрация. Согласие на обработку ПДн обязательно (152-ФЗ).
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.rl.allow("auth:"+clientIP(r), 30, time.Minute) {
		fail(w, 429, "Слишком много попыток, подождите минуту")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Consent  bool   `json:"consent"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !req.Consent {
		fail(w, 400, "Необходимо согласие на обработку персональных данных")
		return
	}
	if !validUsername(req.Username) {
		fail(w, 400, "Ник: от 3 до 32 символов, буквы, цифры, знаки _ . -")
		return
	}
	if !validPassword(req.Password) {
		fail(w, 400, "Пароль: минимум 8 символов")
		return
	}
	hash, err := hashPassword(req.Password)
	if err != nil {
		failErr(w, err)
		return
	}
	u, err := s.db.CreateUser(req.Username, hash, consentVersion)
	if err != nil {
		failErr(w, err)
		return
	}
	token, err := s.db.CreateSession(u.ID, sessionTTL)
	if err != nil {
		failErr(w, err)
		return
	}
	s.logf("регистрация: id=%d", u.ID)
	writeJSON(w, 201, map[string]any{"token": token, "user": u})
}

// handleLogin — вход по нику и паролю.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.rl.allow("auth:"+clientIP(r), 30, time.Minute) {
		fail(w, 429, "Слишком много попыток, подождите минуту")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	u, err := s.db.UserByLogin(req.Username)
	if err != nil || u.Deleted || !verifyPassword(req.Password, u.PasswordHash) {
		fail(w, 401, "Неверный ник или пароль")
		return
	}
	token, err := s.db.CreateSession(u.ID, sessionTTL)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"token": token, "user": u})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, u *User) {
	_ = s.db.DeleteSession(bearerToken(r))
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request, u *User) {
	writeJSON(w, 200, map[string]any{
		"id": u.ID, "username": u.Username, "avatar_url": u.AvatarURL,
		"bio": u.Bio, "status": u.Status, "accent": u.Accent, "banner_url": u.BannerURL,
		"founder": u.Founder,
		"created_at": u.CreatedAt, "consent_at": u.ConsentAt, "consent_version": u.ConsentVer,
	})
}

// handleUpdateMe — смена ника и оформление профиля (статус, «о себе», цвет).
// Все поля необязательные: отсутствующее поле не меняется.
func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request, u *User) {
	var req struct {
		Username *string `json:"username"`
		Bio      *string `json:"bio"`
		Status   *string `json:"status"`
		Accent   *string `json:"accent"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Username != nil {
		if !validUsername(*req.Username) {
			fail(w, 400, "Ник: от 3 до 32 символов, буквы, цифры, знаки _ . -")
			return
		}
		if err := s.db.UpdateUsername(u.ID, *req.Username); err != nil {
			failErr(w, err)
			return
		}
	}
	if req.Bio != nil || req.Status != nil || req.Accent != nil {
		full, err := s.db.UserByID(u.ID)
		if err != nil {
			failErr(w, err)
			return
		}
		bio, status, accent := full.Bio, full.Status, full.Accent
		if req.Bio != nil {
			bio = strings.TrimSpace(*req.Bio)
			if utf8.RuneCountInString(bio) > 300 {
				fail(w, 400, "«О себе»: не более 300 символов")
				return
			}
		}
		if req.Status != nil {
			status = strings.TrimSpace(*req.Status)
			if utf8.RuneCountInString(status) > 80 {
				fail(w, 400, "Статус: не более 80 символов")
				return
			}
		}
		if req.Accent != nil {
			accent = strings.TrimSpace(*req.Accent)
			if accent != "" && !accentRe.MatchString(accent) {
				fail(w, 400, "Цвет: формат #RRGGBB, например #d0404b")
				return
			}
		}
		if err := s.db.UpdateProfile(u.ID, bio, status, accent); err != nil {
			failErr(w, err)
			return
		}
	}
	nu, err := s.db.UserByID(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	s.hub.sendToAll(Event{Type: "user.updated", Data: nu})
	writeJSON(w, 200, nu)
}

var accentRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// handleChangePassword — смена пароля (требуется текущий).
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request, u *User) {
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	full, err := s.db.UserByID(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if !verifyPassword(req.Current, full.PasswordHash) {
		fail(w, 403, "Текущий пароль указан неверно")
		return
	}
	if !validPassword(req.New) {
		fail(w, 400, "Новый пароль: минимум 8 символов")
		return
	}
	hash, err := hashPassword(req.New)
	if err != nil {
		failErr(w, err)
		return
	}
	if err := s.db.UpdatePassword(u.ID, hash); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleDeleteMe — удаление аккаунта с обезличиванием (152-ФЗ, право на удаление).
func (s *Server) handleDeleteMe(w http.ResponseWriter, r *http.Request, u *User) {
	guilds, err := s.db.GuildsForUser(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	// Владелец не может удалить аккаунт, пока владеет серверами.
	for _, g := range guilds {
		if g.OwnerID == u.ID {
			fail(w, 409, "Сначала удалите или передайте серверы, которыми вы владеете: «"+g.Name+"»")
			return
		}
	}
	if err := s.db.AnonymizeUser(u.ID); err != nil {
		failErr(w, err)
		return
	}
	s.removeAvatarFiles(u.ID)
	s.removeUserFiles(u.ID)
	nu, _ := s.db.UserByID(u.ID)
	if nu != nil {
		s.hub.sendToAll(Event{Type: "user.updated", Data: nu})
	}
	for _, g := range guilds {
		s.broadcastGuild(g.ID, Event{Type: "member.left", Data: map[string]int64{"guild_id": g.ID, "user_id": u.ID}})
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleExport — выгрузка своих персональных данных (152-ФЗ, право доступа).
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, u *User) {
	guilds, err := s.db.GuildsForUser(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	msgs, err := s.db.UserMessages(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	type exportedMessage struct {
		ID        int64  `json:"id"`
		ChannelID int64  `json:"channel_id"`
		GuildID   int64  `json:"guild_id"`
		Content   string `json:"content"`
		CreatedAt int64  `json:"created_at"`
	}
	out := make([]exportedMessage, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, exportedMessage{m.ID, m.ChannelID, m.GuildID, m.Content, m.CreatedAt})
	}
	w.Header().Set("Content-Disposition", `attachment; filename="raut-my-data.json"`)
	writeJSON(w, 200, map[string]any{
		"exported_at": nowMs(),
		"user": map[string]any{
			"id": u.ID, "username": u.Username, "avatar_url": u.AvatarURL,
			"bio": u.Bio, "status": u.Status, "accent": u.Accent, "banner_url": u.BannerURL,
			"created_at": u.CreatedAt, "consent_at": u.ConsentAt, "consent_version": u.ConsentVer,
		},
		"guilds":   guilds,
		"messages": out,
	})
}

func (s *Server) handleUser(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return
	}
	other, err := s.db.UserByID(id)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, other)
}
