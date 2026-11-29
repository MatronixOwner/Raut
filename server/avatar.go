package server

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"time"

	_ "image/gif"
	_ "image/jpeg"
)

const (
	maxAvatarBytes  = 2 << 20 // 2 МБ
	avatarSize      = 256
	maxAvatarPixels = 16_000_000
)

// handleAvatar — загрузка аватара: проверка формата, обрезка до квадрата,
// сжатие до 256×256 PNG. Всё на чистом Go, без внешних сервисов.
func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request, u *User) {
	if !s.rl.allow(fmt.Sprintf("avatar:%d", u.ID), 10, time.Minute) {
		fail(w, 429, "Слишком часто: подождите минуту")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAvatarBytes+64*1024)
	if err := r.ParseMultipartForm(maxAvatarBytes + 64*1024); err != nil {
		fail(w, 400, "Файл слишком большой (максимум 2 МБ)")
		return
	}
	file, header, err := r.FormFile("avatar")
	if err != nil {
		fail(w, 400, "Не найден файл аватара (поле avatar)")
		return
	}
	defer file.Close()
	if header.Size > maxAvatarBytes {
		fail(w, 400, "Файл слишком большой (максимум 2 МБ)")
		return
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(file); err != nil {
		fail(w, 400, "Не удалось прочитать файл")
		return
	}
	raw := buf.Bytes()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		fail(w, 400, "Поддерживаются изображения PNG, JPEG и GIF")
		return
	}
	if cfg.Width*cfg.Height > maxAvatarPixels {
		fail(w, 400, "Изображение слишком большое (максимум 16 мегапикселей)")
		return
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		fail(w, 400, "Не удалось прочитать изображение")
		return
	}
	resized := resizeCover(img, avatarSize)
	var out bytes.Buffer
	if err := png.Encode(&out, resized); err != nil {
		fail(w, 500, "Не удалось сохранить изображение")
		return
	}
	name := fmt.Sprintf("%d_%d.png", u.ID, nowMs())
	if err := os.WriteFile(filepath.Join(s.avatars, name), out.Bytes(), 0o644); err != nil {
		failErr(w, err)
		return
	}
	old := u.Avatar
	if err := s.db.UpdateAvatar(u.ID, name); err != nil {
		failErr(w, err)
		return
	}
	if old != "" {
		_ = os.Remove(filepath.Join(s.avatars, filepath.Base(old)))
	}
	nu, err := s.db.UserByID(u.ID)
	if err != nil {
		failErr(w, err)
		return
	}
	s.hub.sendToAll(Event{Type: "user.updated", Data: nu})
	writeJSON(w, 200, map[string]any{"avatar_url": nu.AvatarURL})
}

// removeAvatarFiles удаляет файлы аватаров пользователя.
func (s *Server) removeAvatarFiles(userID int64) {
	matches, _ := filepath.Glob(filepath.Join(s.avatars, fmt.Sprintf("%d_*.png", userID)))
	for _, m := range matches {
		_ = os.Remove(m)
	}
}

// resizeCover обрезает изображение до центрального квадрата и усредняет
// пиксели до размера size×size (бокс-фильтр — просто и без зависимостей).
func resizeCover(src image.Image, size int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	x0 := b.Min.X + (w-side)/2
	y0 := b.Min.Y + (h-side)/2
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for oy := 0; oy < size; oy++ {
		sy0 := y0 + oy*side/size
		sy1 := y0 + (oy+1)*side/size
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for ox := 0; ox < size; ox++ {
			sx0 := x0 + ox*side/size
			sx1 := x0 + (ox+1)*side/size
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var rr, gg, bb, aa uint64
			var n uint64
			for y := sy0; y < sy1; y++ {
				for x := sx0; x < sx1; x++ {
					pr, pg, pb, pa := src.At(x, y).RGBA()
					rr += uint64(pr)
					gg += uint64(pg)
					bb += uint64(pb)
					aa += uint64(pa)
					n++
				}
			}
			i := oy*out.Stride + ox*4
			out.Pix[i+0] = uint8(rr / n >> 8)
			out.Pix[i+1] = uint8(gg / n >> 8)
			out.Pix[i+2] = uint8(bb / n >> 8)
			out.Pix[i+3] = uint8(aa / n >> 8)
		}
	}
	return out
}
