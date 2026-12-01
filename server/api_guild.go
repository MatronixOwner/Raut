package server

import (
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleGuilds(w http.ResponseWriter, r *http.Request, u *User) {
	guilds, err := s.db.GuildsForUser(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, guilds)
}

func (s *Server) handleCreateGuild(w http.ResponseWriter, r *http.Request, u *User) {
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название сервера: от 1 до 64 символов")
		return
	}
	g, err := s.db.CreateGuild(req.Name, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	s.hub.sendToUser(u.ID, Event{Type: "guild.joined", Data: g})
	writeJSON(w, 201, g)
}

// handleGuild — полная картина сервера: каналы, роли, участники, мои права.
func (s *Server) handleGuild(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	channels, err := s.db.Channels(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	roles, err := s.db.Roles(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	members, err := s.db.Members(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	for i := range members {
		members[i].Online = s.hub.isOnline(members[i].UserID)
	}
	perms, err := s.permsFor(g, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"guild": g, "channels": channels, "roles": roles,
		"members": members, "my_permissions": perms,
		"voice": s.voiceStateForGuild(g.ID),
	})
}

func (s *Server) handleUpdateGuild(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if g.OwnerID != u.ID && !s.requirePerm(w, g, u, PermAdministrator) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название сервера: от 1 до 64 символов")
		return
	}
	if err := s.db.UpdateGuildName(g.ID, req.Name); err != nil {
		failErr(w, err)
		return
	}
	g.Name = req.Name
	s.broadcastGuild(g.ID, Event{Type: "guild.updated", Data: g})
	writeJSON(w, 200, g)
}

func (s *Server) handleDeleteGuild(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if g.OwnerID != u.ID {
		fail(w, 403, "Удалить сервер может только владелец")
		return
	}
	memberIDs, err := s.db.MemberUserIDs(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if err := s.db.DeleteGuild(g.ID); err != nil {
		failErr(w, err)
		return
	}
	s.hub.sendToUsers(memberIDs, Event{Type: "guild.deleted", Data: map[string]int64{"guild_id": g.ID}})
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleLeaveGuild(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if g.OwnerID == u.ID {
		fail(w, 409, "Владелец не может покинуть сервер — удалите его или передайте владение")
		return
	}
	if err := s.db.RemoveMember(g.ID, u.ID); err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "member.left", Data: map[string]int64{"guild_id": g.ID, "user_id": u.ID}})
	s.hub.sendToUser(u.ID, Event{Type: "guild.left", Data: map[string]int64{"guild_id": g.ID}})
	s.systemMessage(g, u.ID, "покинул(а) сервер")
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleMembers(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	members, err := s.db.Members(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	for i := range members {
		members[i].Online = s.hub.isOnline(members[i].UserID)
	}
	writeJSON(w, 200, members)
}

// --- Каналы ---

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	if !s.requirePerm(w, g, u, PermManageChannels) {
		return
	}
	var req struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = normalizeChannelName(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название канала: от 1 до 64 символов")
		return
	}
	if req.Kind != "" && req.Kind != "text" && req.Kind != "voice" {
		fail(w, 400, "Тип канала: text или voice")
		return
	}
	c, err := s.db.CreateChannel(g.ID, req.Name, req.Kind)
	if err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "channel.created", Data: c})
	writeJSON(w, 201, c)
}

func (s *Server) handleRenameChannel(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return
	}
	c, err := s.db.ChannelByID(id)
	if err != nil {
		failErr(w, err)
		return
	}
	g, err := s.db.GuildByID(c.GuildID)
	if err != nil {
		failErr(w, err)
		return
	}
	if ok, _ := s.db.IsMember(g.ID, u.ID); !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return
	}
	if !s.requirePerm(w, g, u, PermManageChannels) {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	req.Name = normalizeChannelName(req.Name)
	if !validName(req.Name) {
		fail(w, 400, "Название канала: от 1 до 64 символов")
		return
	}
	if err := s.db.RenameChannel(c.ID, req.Name); err != nil {
		failErr(w, err)
		return
	}
	c.Name = req.Name
	s.broadcastGuild(g.ID, Event{Type: "channel.updated", Data: c})
	writeJSON(w, 200, c)
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return
	}
	c, err := s.db.ChannelByID(id)
	if err != nil {
		failErr(w, err)
		return
	}
	g, err := s.db.GuildByID(c.GuildID)
	if err != nil {
		failErr(w, err)
		return
	}
	if ok, _ := s.db.IsMember(g.ID, u.ID); !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return
	}
	if !s.requirePerm(w, g, u, PermManageChannels) {
		return
	}
	channels, err := s.db.Channels(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if c.Kind != "voice" {
		textCount := 0
		for _, ch := range channels {
			if ch.Kind != "voice" {
				textCount++
			}
		}
		if textCount <= 1 {
			fail(w, 409, "Нельзя удалить единственный текстовый канал сервера")
			return
		}
	}
	if c.Kind == "voice" {
		s.closeVoiceRoom(c.ID)
	}
	if err := s.db.DeleteChannel(c.ID); err != nil {
		failErr(w, err)
		return
	}
	s.broadcastGuild(g.ID, Event{Type: "channel.deleted", Data: map[string]int64{"guild_id": g.ID, "channel_id": c.ID}})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// normalizeChannelName: пробелы → дефисы, в нижний регистр (как в привычных чатах).
func normalizeChannelName(name string) string {
	name = strings.TrimSpace(strings.ToLower(name))
	name = strings.Join(strings.Fields(name), "-")
	return name
}

// --- Приглашения ---

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request, u *User) {
	g, ok := s.guildFor(w, r, u)
	if !ok {
		return
	}
	inv, err := s.db.CreateInvite(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{
		"code": inv.Code, "guild_id": g.ID, "guild_name": g.Name,
		"path": "/#invite=" + inv.Code,
	})
}

func (s *Server) handleInviteInfo(w http.ResponseWriter, r *http.Request, u *User) {
	inv, err := s.db.InviteByCode(r.PathValue("code"))
	if err != nil {
		fail(w, 404, "Приглашение не найдено или устарело")
		return
	}
	g, err := s.db.GuildByID(inv.GuildID)
	if err != nil {
		fail(w, 404, "Сервер приглашения больше не существует")
		return
	}
	members, err := s.db.MemberUserIDs(g.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"code": inv.Code, "guild_id": g.ID, "guild_name": g.Name, "member_count": len(members),
	})
}

func (s *Server) handleJoin(w http.ResponseWriter, r *http.Request, u *User) {
	if !s.rl.allow("join:"+clientIP(r), 20, time.Minute) {
		fail(w, 429, "Слишком много попыток, подождите минуту")
		return
	}
	inv, err := s.db.InviteByCode(r.PathValue("code"))
	if err != nil {
		fail(w, 404, "Приглашение не найдено или устарело")
		return
	}
	g, err := s.db.GuildByID(inv.GuildID)
	if err != nil {
		fail(w, 404, "Сервер приглашения больше не существует")
		return
	}
	banned, err := s.db.IsBanned(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if banned {
		fail(w, 403, "Вы заблокированы на этом сервере")
		return
	}
	already, err := s.db.IsMember(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if already {
		writeJSON(w, 200, g)
		return
	}
	if err := s.db.AddMember(g.ID, u.ID); err != nil {
		failErr(w, err)
		return
	}
	_ = s.db.UseInvite(inv.Code)
	if m := s.memberJSON(g.ID, u.ID); m != nil {
		s.broadcastGuild(g.ID, Event{Type: "member.joined", Data: map[string]any{"guild_id": g.ID, "member": m}})
	}
	s.hub.sendToUser(u.ID, Event{Type: "guild.joined", Data: g})
	s.systemMessage(g, u.ID, "присоединился(ась) к серверу")
	writeJSON(w, 200, g)
}
