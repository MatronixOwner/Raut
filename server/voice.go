package server

import "encoding/json"

// Голосовые комнаты (как голосовые каналы в Discord). Участники соединяются
// между собой напрямую по WebRTC (полная сетка): звук и демонстрация экрана
// через сервер не проходят. Сервер хранит состав комнат и ретранслирует
// сигнализацию (offer/answer/ice) между участниками одной комнаты.

const maxVoicePeers = 8 // полная сетка: больше 8 участников — уже тяжело для LAN

// voiceInfo — публичные сведения об участнике комнаты.
func (s *Server) voiceInfo(uid int64, p *voicePeer) map[string]any {
	u, err := s.db.UserByID(uid)
	if err != nil {
		return map[string]any{"user_id": uid, "username": "?", "muted": p.muted, "sharing": p.sharing}
	}
	return map[string]any{
		"user_id": uid, "username": u.Username, "avatar_url": u.AvatarURL,
		"founder": u.Founder, "muted": p.muted, "sharing": p.sharing,
	}
}

// voiceParticipants — список участников комнаты (под замком нельзя вызывать db,
// поэтому собираем id под замком, а детали — после).
func (s *Server) voiceParticipants(chID int64) []map[string]any {
	s.hub.mu.Lock()
	peers := make(map[int64]*voicePeer, len(s.hub.voice[chID]))
	for uid, p := range s.hub.voice[chID] {
		cp := *p
		peers[uid] = &cp
	}
	s.hub.mu.Unlock()
	out := make([]map[string]any, 0, len(peers))
	for uid, p := range peers {
		out = append(out, s.voiceInfo(uid, p))
	}
	return out
}

// broadcastVoiceUpdated рассылает состав комнаты всем на сервере (для сайдбара).
func (s *Server) broadcastVoiceUpdated(chID int64) {
	ch, err := s.db.ChannelByID(chID)
	if err != nil {
		return
	}
	s.broadcastGuild(ch.GuildID, Event{Type: "voice.updated", Data: map[string]any{
		"channel_id": chID, "participants": s.voiceParticipants(chID),
	}})
}

// sendRoom шлёт событие всем участникам комнаты, кроме except (0 — всем).
func (s *Server) sendRoom(chID, except int64, ev Event) {
	s.hub.mu.Lock()
	ids := make([]int64, 0, len(s.hub.voice[chID]))
	for uid := range s.hub.voice[chID] {
		if uid != except {
			ids = append(ids, uid)
		}
	}
	s.hub.mu.Unlock()
	s.hub.sendToUsers(ids, ev)
}

func (s *Server) voiceError(uid int64, msg string) {
	s.hub.sendToUser(uid, Event{Type: "voice", Data: map[string]any{"action": "error", "message": msg}})
}

// handleVoiceSignal — входящие сообщения голосовых комнат.
func (s *Server) handleVoiceSignal(u *User, raw json.RawMessage) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	action, _ := m["action"].(string)
	chF, _ := m["channel_id"].(float64)
	chID := int64(chF)
	switch action {
	case "join":
		s.joinVoice(u, chID)
	case "leave":
		s.leaveVoice(u.ID, chID)
	case "mute", "share", "signal":
		s.relayVoice(u, chID, action, m)
	}
}

// joinVoice добавляет пользователя в голосовую комнату.
func (s *Server) joinVoice(u *User, chID int64) {
	ch, err := s.db.ChannelByID(chID)
	if err != nil || ch.Kind != "voice" {
		s.voiceError(u.ID, "Это не голосовая комната")
		return
	}
	if ok, _ := s.db.IsMember(ch.GuildID, u.ID); !ok {
		s.voiceError(u.ID, "Вы не участник этого сервера")
		return
	}
	g, err := s.db.GuildByID(ch.GuildID)
	if err != nil {
		return
	}
	perms, err := s.permsFor(g, u.ID)
	if err != nil || !hasPerm(perms, PermViewChannels) {
		s.voiceError(u.ID, "Нет доступа к этой комнате")
		return
	}
	// Один пользователь — одна комната: выходим из прежней.
	s.leaveAllVoice(u.ID)

	s.hub.mu.Lock()
	room := s.hub.voice[chID]
	if room == nil {
		room = make(map[int64]*voicePeer)
		s.hub.voice[chID] = room
	}
	if len(room) >= maxVoicePeers {
		s.hub.mu.Unlock()
		s.voiceError(u.ID, "Комната заполнена (максимум 8 участников)")
		return
	}
	if _, already := room[u.ID]; already {
		s.hub.mu.Unlock()
		return
	}
	room[u.ID] = &voicePeer{}
	existing := make([]int64, 0, len(room))
	for uid := range room {
		if uid != u.ID {
			existing = append(existing, uid)
		}
	}
	s.hub.mu.Unlock()

	// Новичку — полный состав; остальным — событие о новом участнике.
	s.hub.sendToUser(u.ID, Event{Type: "voice", Data: map[string]any{
		"action": "state", "channel_id": chID, "participants": s.voiceParticipants(chID),
	}})
	s.hub.sendToUsers(existing, Event{Type: "voice", Data: map[string]any{
		"action": "peer_joined", "channel_id": chID, "user": s.voiceInfo(u.ID, &voicePeer{}),
	}})
	s.broadcastVoiceUpdated(chID)
}

// leaveVoice убирает пользователя из комнаты.
func (s *Server) leaveVoice(uid, chID int64) {
	s.hub.mu.Lock()
	room := s.hub.voice[chID]
	if room == nil || room[uid] == nil {
		s.hub.mu.Unlock()
		return
	}
	delete(room, uid)
	if len(room) == 0 {
		delete(s.hub.voice, chID)
	}
	s.hub.mu.Unlock()
	s.sendRoom(chID, 0, Event{Type: "voice", Data: map[string]any{
		"action": "peer_left", "channel_id": chID, "user_id": uid,
	}})
	s.broadcastVoiceUpdated(chID)
}

// leaveAllVoice выводит пользователя из всех комнат (при отключении).
func (s *Server) leaveAllVoice(uid int64) {
	s.hub.mu.Lock()
	var rooms []int64
	for chID, room := range s.hub.voice {
		if room[uid] != nil {
			rooms = append(rooms, chID)
		}
	}
	s.hub.mu.Unlock()
	for _, chID := range rooms {
		s.leaveVoice(uid, chID)
	}
}

// closeVoiceRoom распускает комнату (канал удалён).
func (s *Server) closeVoiceRoom(chID int64) {
	s.hub.mu.Lock()
	room := s.hub.voice[chID]
	if room == nil {
		s.hub.mu.Unlock()
		return
	}
	ids := make([]int64, 0, len(room))
	for uid := range room {
		ids = append(ids, uid)
	}
	delete(s.hub.voice, chID)
	s.hub.mu.Unlock()
	s.hub.sendToUsers(ids, Event{Type: "voice", Data: map[string]any{
		"action": "closed", "channel_id": chID,
	}})
	s.broadcastVoiceUpdated(chID)
}

// relayVoice ретранслирует mute/share/signal участникам той же комнаты.
func (s *Server) relayVoice(u *User, chID int64, action string, m map[string]any) {
	s.hub.mu.Lock()
	room := s.hub.voice[chID]
	inRoom := room != nil && room[u.ID] != nil
	var target int64
	if action == "signal" {
		toF, _ := m["to"].(float64)
		target = int64(toF)
	}
	if inRoom && action == "mute" {
		room[u.ID].muted, _ = m["muted"].(bool)
	}
	if inRoom && action == "share" {
		room[u.ID].sharing, _ = m["on"].(bool)
	}
	s.hub.mu.Unlock()
	if !inRoom {
		return
	}
	m["from"] = u.ID
	m["from_name"] = u.Username
	if action == "signal" {
		// Сигнализация WebRTC — только конкретному участнику той же комнаты.
		s.hub.mu.Lock()
		ok := target != 0 && target != u.ID && s.hub.voice[chID] != nil && s.hub.voice[chID][target] != nil
		s.hub.mu.Unlock()
		if ok {
			s.hub.sendToUser(target, Event{Type: "voice", Data: m})
		}
		return
	}
	// mute/share — остальным в комнате (отправитель обновляет себя локально) и в сайдбар.
	s.sendRoom(chID, u.ID, Event{Type: "voice", Data: m})
	s.broadcastVoiceUpdated(chID)
}

// voiceStateForGuild — состав всех голосовых комнат сервера (для REST).
func (s *Server) voiceStateForGuild(guildID int64) map[int64][]map[string]any {
	channels, err := s.db.Channels(guildID)
	if err != nil {
		return nil
	}
	out := make(map[int64][]map[string]any)
	for _, c := range channels {
		if c.Kind != "voice" {
			continue
		}
		if p := s.voiceParticipants(c.ID); len(p) > 0 {
			out[c.ID] = p
		}
	}
	return out
}
