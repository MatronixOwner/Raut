package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Отправка файлов в чат. Поддерживаемые типы и предельный размер.
const maxFileBytes = 100 << 20 // 100 МБ

// fileKinds сопоставляет расширение файла его MIME-типу и способу отдачи
// (inline — можно смотреть/слушать в чате, attachment — только скачать).
var fileKinds = map[string]struct {
	mime   string
	inline bool
}{
	".txt": {"text/plain; charset=utf-8", true},
	".pdf": {"application/pdf", true},
	".exe": {"application/octet-stream", false},
	".zip": {"application/zip", false},
	".apk": {"application/vnd.android.package-archive", false},
	".mp3": {"audio/mpeg", true},
	".mp4": {"video/mp4", true},
}

// handleUploadFile — загрузка файла в канал: multipart-поле «file» и необязательная
// подпись «content». Создаёт сообщение с вложением и рассылает его по WebSocket.
func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request, u *User) {
	c, g, ok := s.channelFor(w, r, u)
	if !ok {
		return
	}
	if c.Kind == "voice" {
		fail(w, 400, "Это голосовая комната — в неё нельзя отправлять файлы")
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
	if !s.rl.allow(fmt.Sprintf("file:%d", u.ID), 20, time.Minute) {
		fail(w, 429, "Слишком много файлов: подождите минуту")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFileBytes+1<<20)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		fail(w, 400, "Файл слишком большой (максимум 100 МБ)")
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil {
		fail(w, 400, "Не найден файл (поле file)")
		return
	}
	defer file.Close()
	if header.Size > maxFileBytes {
		fail(w, 400, "Файл слишком большой (максимум 100 МБ)")
		return
	}
	name := strings.TrimSpace(header.Filename)
	if name == "" {
		fail(w, 400, "У файла нет имени")
		return
	}
	ext := strings.ToLower(filepath.Ext(name))
	kind, allowed := fileKinds[ext]
	if !allowed {
		fail(w, 400, "Поддерживаются файлы: TXT, PDF, EXE, ZIP, APK, MP3, MP4")
		return
	}
	// Случайное имя на диске с НЕЙТРАЛЬНЫМ расширением .bin. Исходное имя и тип
	// хранятся в базе и подставляются только при скачивании (Content-Disposition).
	// Так загруженный .exe/.apk никогда не ложится на диск как исполняемый файл:
	// это и безопаснее (нельзя случайно запустить), и не выглядит для антивируса
	// как «дроппер», сбрасывающий исполняемые файлы.
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		failErr(w, err)
		return
	}
	stored := hex.EncodeToString(buf) + ".bin"
	dst, err := os.OpenFile(filepath.Join(s.files, stored), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		failErr(w, err)
		return
	}
	written, err := io.Copy(dst, file)
	dst.Close()
	if err != nil {
		os.Remove(filepath.Join(s.files, stored))
		fail(w, 400, "Не удалось сохранить файл")
		return
	}
	if written > maxFileBytes {
		os.Remove(filepath.Join(s.files, stored))
		fail(w, 400, "Файл слишком большой (максимум 100 МБ)")
		return
	}
	f, err := s.db.CreateFile(g.ID, c.ID, u.ID, name, stored, written, kind.mime)
	if err != nil {
		os.Remove(filepath.Join(s.files, stored))
		failErr(w, err)
		return
	}
	content := strings.TrimSpace(r.FormValue("content"))
	if len([]rune(content)) > maxMessageLen {
		content = string([]rune(content)[:maxMessageLen])
	}
	m, err := s.db.CreateMessageFile(c.ID, u.ID, "text", content, f.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	m.Author = u
	m.File = f
	s.broadcastGuild(g.ID, Event{Type: "message.new", Data: m})
	writeJSON(w, 201, m)
}

// handleDownloadFile — отдача файла участнику сервера. Авторизация заголовком
// Bearer или query-параметром token (для тегов <audio>/<video> и ссылок).
// Поддерживает Range-запросы (перемотка видео/аудио).
func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	if token == "" {
		fail(w, 401, "Требуется вход в аккаунт")
		return
	}
	u, err := s.db.SessionUser(token)
	if err != nil || u.Deleted {
		fail(w, 401, "Сессия недействительна, войдите заново")
		return
	}
	id, err := pathID(r, "id")
	if err != nil {
		fail(w, 400, "Некорректный идентификатор")
		return
	}
	f, err := s.db.FileByID(id)
	if err != nil {
		failErr(w, err)
		return
	}
	ok, err := s.db.IsMember(f.GuildID, u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	if !ok {
		fail(w, 403, "Вы не состоите на этом сервере")
		return
	}
	path := filepath.Join(s.files, filepath.Base(f.Stored))
	osFile, err := os.Open(path)
	if err != nil {
		fail(w, 404, "Файл не найден на диске")
		return
	}
	defer osFile.Close()
	ext := strings.ToLower(filepath.Ext(f.Name))
	kind := fileKinds[ext]
	disposition := "attachment"
	if kind.inline && r.URL.Query().Get("download") != "1" {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", kind.mime)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": f.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, f.Name, time.UnixMilli(f.CreatedAt), osFile)
}

// attachFiles подставляет метаданные файлов в сообщения.
func (s *Server) attachFiles(msgs []*Message) {
	ids := make([]int64, 0, len(msgs))
	for _, m := range msgs {
		if m.FileID > 0 {
			ids = append(ids, m.FileID)
		}
	}
	if len(ids) == 0 {
		return
	}
	files, err := s.db.FilesByIDs(ids)
	if err != nil {
		return
	}
	for _, m := range msgs {
		if m.FileID > 0 {
			m.File = files[m.FileID]
		}
	}
}

// removeUserFiles удаляет файлы пользователя с диска и из базы (при удалении аккаунта).
func (s *Server) removeUserFiles(userID int64) {
	files, err := s.db.UserFiles(userID)
	if err != nil {
		return
	}
	for _, f := range files {
		_ = os.Remove(filepath.Join(s.files, filepath.Base(f.Stored)))
		_ = s.db.DeleteFile(f.ID)
	}
}