package server

import (
	"net/http"
	"strings"
)

// Личные сообщения (DM) — диалог двух пользователей. Технически это сервер
// kind='dm' с двумя участниками и одним текстовым каналом, поэтому переиспользует
// всю инфраструктуру сообщений/звонков. В интерфейсе показывается отдельно от серверов.

// handleDMCreate — добавить друга по нику и открыть (или создать) диалог.
func (s *Server) handleDMCreate(w http.ResponseWriter, r *http.Request, u *User) {
	var req struct {
		Username string `json:"username"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Username)
	if name == "" {
		fail(w, 400, "Введите ник друга")
		return
	}
	target, err := s.db.UserByLogin(name)
	if err != nil {
		fail(w, 404, "Пользователь с таким ником не найден")
		return
	}
	if target.ID == u.ID {
		fail(w, 400, "Нельзя открыть диалог с самим собой")
		return
	}
	g, created, err := s.db.CreateDM(u.ID, target.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if created {
		// Сообщаем обоим, что появился новый диалог.
		s.hub.sendToUser(u.ID, Event{Type: "dm.new", Data: map[string]any{"guild": g}})
		s.hub.sendToUser(target.ID, Event{Type: "dm.new", Data: map[string]any{"guild": g}})
	}
	status := 200
	if created {
		status = 201
	}
	writeJSON(w, status, map[string]any{"guild": g, "partner": target})
}

// handleDMList — список моих диалогов с собеседником и его статусом в сети.
func (s *Server) handleDMList(w http.ResponseWriter, r *http.Request, u *User) {
	guilds, err := s.db.GuildsForUser(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	out := []map[string]any{}
	for _, g := range guilds {
		if g.Kind != "dm" {
			continue
		}
		members, err := s.db.Members(g.ID)
		if err != nil {
			failErr(w, err)
			return
		}
		var partner *User
		for i := range members {
			if members[i].UserID != u.ID {
				partner = members[i].User
				break
			}
		}
		if partner == nil {
			continue
		}
		out = append(out, map[string]any{
			"id": g.ID, "partner": partner, "online": s.hub.isOnline(partner.ID),
		})
	}
	writeJSON(w, 200, out)
}
