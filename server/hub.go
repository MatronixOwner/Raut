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
	mu     sync.Mutex
	conns  map[int64]map[*wsClient]struct{} // userID → подключения
	typing map[string]int64                 // "userID:channelID" → время последнего события
}

type wsClient struct {
	userID int64
	send   chan []byte
	done   chan struct{}
	once   sync.Once
}

func newHub() *Hub {
	return &Hub{
		conns:  make(map[int64]map[*wsClient]struct{}),
		typing: make(map[string]int64),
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
	conn.SetReadLimit(4096)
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
			Type string `json:"type"`
			Data struct {
				ChannelID int64 `json:"channel_id"`
			} `json:"data"`
		}
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "typing":
			chID := msg.Data.ChannelID
			ch, err := s.db.ChannelByID(chID)
			if err != nil {
				continue
			}
			if ok, _ := s.db.IsMember(ch.GuildID, u.ID); !ok {
				continue
			}
			if !s.hub.allowTyping(u.ID, chID) {
				continue
			}
			s.broadcastGuild(ch.GuildID, Event{Type: "typing", Data: map[string]int64{
				"guild_id": ch.GuildID, "channel_id": chID, "user_id": u.ID,
			}})
		}
	}
}
