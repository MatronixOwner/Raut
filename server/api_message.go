package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxMessageLen = 2000

func (s *Server) channelFor(w http.ResponseWriter, r *http.Request, u *User) (*Channel, *Guild, bool) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return nil, nil, false
	}
	c, err := s.db.ChannelByID(id)
	if err != nil {
		failErr(w, err)
		return nil, nil, false
	}
	g, err := s.db.GuildByID(c.GuildID)
	if err != nil {
		failErr(w, err)
		return nil, nil, false
	}
	ok, err := s.db.IsMember(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return nil, nil, false
	}
	if !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return nil, nil, false
	}
	return c, g, true
}

// handleMessages — история канала с пагинацией: ?before=<id>&limit=50.
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request, u *User) {
	c, _, ok := s.channelFor(w, r, u)
	if !ok {
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	msgs, err := s.db.Messages(c.ID, before, limit)
	if err != nil {
		failErr(w, err)
		return
	}
	ptrs := make([]*Message, len(msgs))
	for i := range msgs {
		ptrs[i] = &msgs[i]
	}
	s.attachAuthors(ptrs)
	s.attachFiles(ptrs)
	writeJSON(w, 200, msgs)
}

// handlePostMessage — отправка сообщения; мгновенная рассылка по WebSocket.
func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request, u *User) {
	c, g, ok := s.channelFor(w, r, u)
	if !ok {
		return
	}
	if c.Kind == "voice" {
		fail(w, 400, "Это голосовая комната — в неё нельзя отправлять сообщения")
		return
	}
	if !s.requirePerm(w, g, u, PermSendMessages) {
		return
	}
	until, err := s.db.MemberMutedUntil(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if until > nowMs() {
		fail(w, 403, fmt.Sprintf("Вы в муте до %s (UTC)", formatRuTime(until)))
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		fail(w, 400, "Сообщение пустое")
		return
	}
	if utf8.RuneCountInString(content) > maxMessageLen {
		fail(w, 400, "Сообщение длиннее 2000 символов")
		return
	}
	if !s.rl.allow(fmt.Sprintf("msg:%d", u.ID), 30, 10*time.Second) {
		fail(w, 429, "Слишком быстро: не более 30 сообщений за 10 секунд")
		return
	}
	m, err := s.db.CreateMessage(c.ID, u.ID, "text", content)
	if err != nil {
		failErr(w, err)
		return
	}
	m.Author = u
	s.broadcastGuild(g.ID, Event{Type: "message.new", Data: m})
	writeJSON(w, 201, m)
}

// handleDeleteMessage — удаление своего сообщения или любого при праве ManageMessages.
func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request, u *User) {
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return
	}
	m, err := s.db.MessageByID(id)
	if err != nil {
		failErr(w, err)
		return
	}
	g, err := s.db.GuildByID(m.GuildID)
	if err != nil {
		failErr(w, err)
		return
	}
	ok, err := s.db.IsMember(g.ID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return
	}
	if m.AuthorID != u.ID {
		if !s.requirePerm(w, g, u, PermManageMessages) {
			return
		}
	}
	if err := s.db.DeleteMessage(m.ID); err != nil {
		failErr(w, err)
		return
	}
	// Удаляем прикреплённый файл с диска и из базы.
	if m.FileID > 0 {
		if f, err := s.db.FileByID(m.FileID); err == nil {
			_ = os.Remove(filepath.Join(s.files, filepath.Base(f.Stored)))
			_ = s.db.DeleteFile(f.ID)
		}
	}
	s.broadcastGuild(g.ID, Event{Type: "message.delete", Data: map[string]int64{
		"guild_id": g.ID, "channel_id": m.ChannelID, "message_id": m.ID,
	}})
	writeJSON(w, 200, map[string]any{"ok": true})
}

// formatRuTime — привычный русский формат даты и времени (UTC).
func formatRuTime(ms int64) string {
	t := time.UnixMilli(ms).UTC()
	return t.Format("02.01.2006 15:04")
}
