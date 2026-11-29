package server

import (
	"fmt"
	"net/http"
	"strings"
)

// --- Роли ---

func (s *Server) handleRoles(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	roles, err := s.db.Roles(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, roles)
}

func validColor(c string) bool {
	if c == "" {
		return true
	}
	if len(c) != 7 || c[0] != '#' {
		return false
	}
	for _, r := range c[1:] {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func (s *Server) handleCreateRole(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermManageRoles) {
		return
	}
	var req struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Permissions int64  `json:"permissions"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название роли: от 1 до 64 символов")
		return
	}
	if !validColor(req.Color) {
		fail(w, 400, "Цвет роли должен быть в формате #rrggbb")
		return
	}
	req.Permissions &= PermAll
	if req.Permissions&PermAdministrator != 0 && g.OwnerID != u.ID {
		fail(w, 403, "Роль с правом «Администратор» может создавать только владелец сервера")
		return
	}
	role, err := s.db.CreateRole(g.ID, req.Name, req.Color, req.Permissions)
	if err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "role.created", Data: map[string]any{"guild_id": g.ID, "role": role}})
	writeJSON(w, 201, role)
}

func (s *Server) handleUpdateRole(w http.ResponseWriter, r *http.Request, u *User) {
	role, g, ok := s.roleFor(w, r, u, PermManageRoles)
	if !ok {
		return
	}
	if role.IsDefault {
		fail(w, 409, "Роль по умолчанию нельзя изменять")
		return
	}
	var req struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Permissions int64  `json:"permissions"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название роли: от 1 до 64 символов")
		return
	}
	if !validColor(req.Color) {
		fail(w, 400, "Цвет роли должен быть в формате #rrggbb")
		return
	}
	req.Permissions &= PermAll
	if (req.Permissions&PermAdministrator != 0 || role.Permissions&PermAdministrator != 0) && g.OwnerID != u.ID {
		fail(w, 403, "Роли с правом «Администратор» может изменять только владелец сервера")
		return
	}
	if err := s.db.UpdateRole(role.ID, req.Name, req.Color, req.Permissions); err != nil {
		failErr(w, err)
		return
	}
	role.Name, role.Color, role.Permissions = req.Name, req.Color, req.Permissions
	s.broadcastGuild(g.ID, Event{Type: "role.updated", Data: map[string]any{"guild_id": g.ID, "role": role}})
	writeJSON(w, 200, role)
}

func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request, u *User) {
	role, g, ok := s.roleFor(w, r, u, PermManageRoles)
	if !ok {
		return
	}
	if role.IsDefault {
		fail(w, 409, "Роль по умолчанию нельзя удалить")
		return
	}
	if role.Permissions&PermAdministrator != 0 && g.OwnerID != u.ID {
		fail(w, 403, "Роли с правом «Администратор» может удалять только владелец сервера")
		return
	}
	if err := s.db.DeleteRole(role.ID); err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "role.deleted", Data: map[string]int64{"guild_id": g.ID, "role_id": role.ID}})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// roleFor загружает роль и проверяет право на управление ролями.
func (s *Server) roleFor(w http.ResponseWriter, r *http.Request, u *User, perm int64) (*Role, *Guild, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return nil, nil, false
	}
	role, err := s.db.RoleByID(id)
	if err != nil {
		failErr(w, err)
		return nil, nil, false
	}
	g, err := s.db.GuildByID(role.GuildID)
	if err != nil {
		failErr(w, err)
		return nil, nil, false
	}
	if ok, _ := s.db.IsMember(g.ID, u.ID); !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return nil, nil, false
	}
	if !s.requirePerm(w, g, u, perm) {
		return nil, nil, false
	}
	return role, g, true
}

// handleSetMemberRoles — переназначение ролей участника.
func (s *Server) handleSetMemberRoles(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermManageRoles) {
		return
	}
	uid, err := pathID(r, "uid")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор участника")
		return
	}
	if ok, _ := s.db.IsMember(g.ID, uid); !ok {
		fail(w, 404, "Участник не найден на этом сервере")
		return
	}
	var req struct {
		RoleIDs []int64 `json:"role_ids"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	roles, err := s.db.Roles(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	byID := make(map[int64]*Role, len(roles))
	for i := range roles {
		byID[roles[i].ID] = &roles[i]
	}
	for _, rid := range req.RoleIDs {
		role, exists := byID[rid]
		if !exists || role.IsDefault {
			fail(w, 400, "Роль не принадлежит этому серверу")
			return
		}
		if role.Permissions&PermAdministrator != 0 && g.OwnerID != u.ID {
			fail(w, 403, "Назначать роль «Администратор» может только владелец сервера")
			return
		}
	}
	if err := s.db.SetMemberRoles(g.ID, uid, req.RoleIDs); err != nil {
		fail(w, 400, "Не удалось назначить роли: "+err.Error())
		return
	}
	if m := s.memberJSON(g.ID, uid); m != nil {
		s.broadcastGuild(g.ID, Event{Type: "member.updated", Data: map[string]any{"guild_id": g.ID, "member": m}})
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// canModerate проверяет иерархию: нельзя модерировать владельца, себя
// и (без владения) обладателей права «Администратор».
func (s *Server) canModerate(w http.ResponseWriter, g *Guild, actor, target int64) bool {
	if target == g.OwnerID {
		fail(w, 403, "Нельзя применить это действие к владельцу сервера")
		return false
	}
	if target == actor {
		fail(w, 400, "Нельзя применить это действие к себе")
		return false
	}
	if ok, _ := s.db.IsMember(g.ID, target); !ok {
		fail(w, 404, "Участник не найден на этом сервере")
		return false
	}
	if actor != g.OwnerID {
		perms, err := s.permsFor(g, target)
		if err != nil {
			failErr(w, err)
			return false
		}
		if perms&PermAdministrator != 0 {
			fail(w, 403, "Модерировать администраторов может только владелец сервера")
			return false
		}
	}
	return true
}

// --- Кик / бан / мут ---

func (s *Server) handleKick(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermKickMembers) {
		return
	}
	uid, err := pathID(r, "uid")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор участника")
		return
	}
	if !s.canModerate(w, g, u.ID, uid) {
		return
	}
	if err := s.db.RemoveMember(g.ID, uid); err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "member.left", Data: map[string]int64{"guild_id": g.ID, "user_id": uid}})
	s.hub.sendToUser(uid, Event{Type: "guild.left", Data: map[string]any{"guild_id": g.ID, "reason": "kick"}})
	s.systemMessage(g, uid, "исключён(а) с сервера")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMute(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermMuteMembers) {
		return
	}
	uid, err := pathID(r, "uid")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор участника")
		return
	}
	if !s.canModerate(w, g, u.ID, uid) {
		return
	}
	var req struct {
		Minutes int64 `json:"minutes"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if req.Minutes < 1 || req.Minutes > 43200 {
		fail(w, 400, "Длительность мута: от 1 минуты до 30 дней")
		return
	}
	until := nowMs() + req.Minutes*60_000
	if err := s.db.SetMute(g.ID, uid, until); err != nil {
		failErr(w, err)
		return
	}
	if m := s.memberJSON(g.ID, uid); m != nil {
		s.broadcastGuild(g.ID, Event{Type: "member.updated", Data: map[string]any{"guild_id": g.ID, "member": m}})
	}
	s.systemMessage(g, uid, fmt.Sprintf("получил(а) мут на %s", ruDuration(req.Minutes)))
	writeJSON(w, 200, map[string]any{"ok": true, "muted_until": until})
}

func (s *Server) handleUnmute(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermMuteMembers) {
		return
	}
	uid, err := pathID(r, "uid")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор участника")
		return
	}
	if !s.canModerate(w, g, u.ID, uid) {
		return
	}
	if err := s.db.SetMute(g.ID, uid, 0); err != nil {
		failErr(w, err)
		return
	}
	if m := s.memberJSON(g.ID, uid); m != nil {
		s.broadcastGuild(g.ID, Event{Type: "member.updated", Data: map[string]any{"guild_id": g.ID, "member": m}})
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleBans(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermBanMembers) {
		return
	}
	bans, err := s.db.Bans(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	for i := range bans {
		if bu, err := s.db.UserByID(bans[i].UserID); err == nil {
			bans[i].User = bu
		}
	}
	writeJSON(w, 200, bans)
}

func (s *Server) handleBan(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermBanMembers) {
		return
	}
	var req struct {
		UserID int64  `json:"user_id"`
		Reason string `json:"reason"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if !s.canModerate(w, g, u.ID, req.UserID) {
		return
	}
	if len([]rune(req.Reason)) > 200 {
		fail(w, 400, "Причина бана: не более 200 символов")
		return
	}
	if err := s.db.AddBan(g.ID, req.UserID, strings.TrimSpace(req.Reason)); err != nil {
		failErr(w, err)
		return
	}
	if err := s.db.RemoveMember(g.ID, req.UserID); err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "member.left", Data: map[string]int64{"guild_id": g.ID, "user_id": req.UserID}})
	s.hub.sendToUser(req.UserID, Event{Type: "guild.left", Data: map[string]any{"guild_id": g.ID, "reason": "ban"}})
	s.systemMessage(g, req.UserID, "заблокирован(а) на сервере")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleUnban(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermBanMembers) {
		return
	}
	uid, err := pathID(r, "uid")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор участника")
		return
	}
	if err := s.db.RemoveBan(g.ID, uid); err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ruDuration — длительность по-русски: «10 мин», «2 ч», «3 дн».
func ruDuration(minutes int64) string {
	switch {
	case minutes%1440 == 0:
		return fmt.Sprintf("%d дн", minutes/1440)
	case minutes%60 == 0:
		return fmt.Sprintf("%d ч", minutes/60)
	default:
		return fmt.Sprintf("%d мин", minutes)
	}
}
