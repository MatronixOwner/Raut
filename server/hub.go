package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Hub — реестр WebSocket-подключений и рассылка событий в реальном времени.
type Hub struct {
	mu         sync.Mutex
	conns      map[int64]map[*wsClient]struct{} // userID → подключения
	typing     map[string]int64                 // "userID:channelID" → время последнего события
	callInvite map[int64]int64                  // userID → время последнего приглашения к звонку
	voice      map[int64]map[int64]*voicePeer   // channelID → userID → состояние в комнате
}

// voicePeer — состояние участника голосовой комнаты.
type voicePeer struct {
	muted   bool
	sharing bool
}

type wsClient struct {
	userID int64
	send   chan []byte
	done   chan struct{}
	once   sync.Once
}

func newHub() *Hub {
	return &Hub{
		conns:      make(map[int64]map[*wsClient]struct{}),
		typing:     make(map[string]int64),
		callInvite: make(map[int64]int64),
		voice:      make(map[int64]map[int64]*voicePeer),
	}
}

func (h *Hub) register(c *wsClient) (first bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set, ok := h.conns[c.userID]
	if !ok {
		set = make(map[*wsClient]struct{})
		h.conns[c.userID] = set
	}
	first = len(set) == 0
	set[c] = struct{}{}
	return first
}

func (h *Hub) unregister(c *wsClient) (last bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set := h.conns[c.userID]
	delete(set, c)
	if len(set) == 0 {
		delete(h.conns, c.userID)
		return true
	}
	return false
}

func (h *Hub) isOnline(userID int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[userID]) > 0
}

// closeSlow закрывает медленное подключение: клиент переподключится и синхронизируется.
func (c *wsClient) closeSlow() {
	c.once.Do(func() { close(c.done) })
}

func (h *Hub) sendToUser(userID int64, ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[userID] {
		select {
		case c.send <- data:
		default:
			c.closeSlow()
		}
	}
}

func (h *Hub) sendToUsers(userIDs []int64, ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, uid := range userIDs {
		for c := range h.conns[uid] {
			select {
			case c.send <- data:
			default:
				c.closeSlow()
			}
		}
	}
}

func (h *Hub) sendToAll(ev Event) {
	data, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, set := range h.conns {
		for c := range set {
			select {
			case c.send <- data:
			default:
				c.closeSlow()
			}
		}
	}
}

// allowTyping ограничивает события «печатает» до одного в 2 секунды.
func (h *Hub) allowTyping(userID, channelID int64) bool {
	key := fmt.Sprintf("%d:%d", userID, channelID)
	now := nowMs()
	h.mu.Lock()
	defer h.mu.Unlock()
	if last, ok := h.typing[key]; ok && now-last < 2000 {
		return false
	}
	h.typing[key] = now
	if len(h.typing) > 10000 {
		for k, t := range h.typing {
			if now-t > 60000 {
				delete(h.typing, k)
			}
		}
	}
	return true
}

// allowCallInvite ограничивает приглашения к звонку: не чаще одного в 3 секунды.
func (h *Hub) allowCallInvite(userID int64) bool {
	now := nowMs()
	h.mu.Lock()
	defer h.mu.Unlock()
	if last, ok := h.callInvite[userID]; ok && now-last < 3000 {
		return false
	}
	h.callInvite[userID] = now
	if len(h.callInvite) > 10000 {
		for k, t := range h.callInvite {
			if now-t > 60000 {
				delete(h.callInvite, k)
			}
		}
	}
	return true
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	// MVP рассчитан на локальную сеть; авторизация обязательна по токену.
	CheckOrigin: func(r *http.Request) bool { return true },
}

const (
	wsWriteWait  = 10 * time.Second
	wsPongWait   = 70 * time.Second
	wsPingPeriod = 30 * time.Second
)

// handleWS — единая точка реального времени: /api/ws?token=...
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	u, err := s.db.SessionUser(token)
	if err != nil || u.Deleted {
		fail(w, 401, "Сессия недействительна, войдите заново")
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &wsClient{userID: u.ID, send: make(chan []byte, 256), done: make(chan struct{})}
	first := s.hub.register(c)

	guilds, _ := s.db.GuildsForUser(u.ID)
	ready, _ := json.Marshal(Event{Type: "ready", Data: map[string]any{"user": u, "guilds": guilds}})
	c.send <- ready

	if first {
		s.presence(u.ID, guilds, true)
	}

	go s.wsWritePump(conn, c)
	s.wsReadPump(conn, c, u)

	last := s.hub.unregister(c)
	c.closeSlow()
	conn.Close()
	if last {
		s.leaveAllVoice(u.ID)
		guilds, _ := s.db.GuildsForUser(u.ID)
		s.presence(u.ID, guilds, false)
	}
}

func (s *Server) presence(userID int64, guilds []Guild, online bool) {
	for _, g := range guilds {
		s.broadcastGuild(g.ID, Event{Type: "presence", Data: map[string]any{
			"guild_id": g.ID, "user_id": userID, "online": online,
		}})
	}
}

func (s *Server) wsWritePump(conn *websocket.Conn, c *wsClient) {
	ticker := time.NewTicker(wsPingPeriod)
	defer ticker.Stop()
	for {
		select {
		case data := <-c.send:
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ticker.C:
			_ = conn.SetWriteDeadline(time.Now().Add(wsWriteWait))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (s *Server) wsReadPump(conn *websocket.Conn, c *wsClient, u *User) {
	// SDP-описания WebRTC весят несколько килобайт, поэтому лимит больше,
	// чем для обычных событий «печатает».
	conn.SetReadLimit(64 * 1024)
	_ = conn.SetReadDeadline(time.Now().Add(wsPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(wsPongWait))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg struct {
			Type string          `json:"type"`
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "typing":
			var d struct {
				ChannelID int64 `json:"channel_id"`
			}
			if json.Unmarshal(msg.Data, &d) == nil {
				s.handleTyping(u, d.ChannelID)
			}
		case "call":
			s.handleCallSignal(u, msg.Data)
		case "voice":
			s.handleVoiceSignal(u, msg.Data)
		}
	}
}

func (s *Server) handleTyping(u *User, chID int64) {
	ch, err := s.db.ChannelByID(chID)
	if err != nil || ch.Kind == "voice" {
		return
	}
	if ok, _ := s.db.IsMember(ch.GuildID, u.ID); !ok {
		return
	}
	if !s.hub.allowTyping(u.ID, chID) {
		return
	}
	s.broadcastGuild(ch.GuildID, Event{Type: "typing", Data: map[string]int64{
		"guild_id": ch.GuildID, "channel_id": chID, "user_id": u.ID,
	}})
}

// callActions — разрешённые сигнальные сообщения звонка (WebRTC).
var callActions = map[string]bool{
	"invite": true, "accept": true, "decline": true, "busy": true,
	"offer": true, "answer": true, "ice": true, "hangup": true,
	"share": true, // вкл/выкл демонстрацию экрана (поле on)
}

// handleCallSignal ретранслирует сигнализацию звонка между двумя участниками.
// Сервер не разбирает SDP/ICE — только проверяет права и пересылает адресату.
// Сам звук идёт напрямую между браузерами (WebRTC), через сервер не проходит.
func (s *Server) handleCallSignal(u *User, raw json.RawMessage) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	action, _ := m["action"].(string)
	toF, _ := m["to"].(float64)
	to := int64(toF)
	if to == 0 || to == u.ID || !callActions[action] {
		return
	}
	// Звонить можно только тому, с кем делишь хотя бы один сервер.
	if !s.shareGuild(u.ID, to) {
		return
	}
	if action == "invite" {
		if !s.hub.allowCallInvite(u.ID) {
			return
		}
		if !s.hub.isOnline(to) {
			s.hub.sendToUser(u.ID, Event{Type: "call", Data: map[string]any{
				"action": "unavailable", "from": to,
			}})
			return
		}
	}
	m["from"] = u.ID
	m["from_name"] = u.Username
	s.hub.sendToUser(to, Event{Type: "call", Data: m})
}

// shareGuild — есть ли у двух пользователей общий сервер.
func (s *Server) shareGuild(a, b int64) bool {
	ga, _ := s.db.GuildsForUser(a)
	for _, g := range ga {
		if ok, _ := s.db.IsMember(g.ID, b); ok {
			return true
		}
	}
	return false
}
