package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// TestOpenStorePlainPath — регрессия бага Windows: база должна открываться
// по обычному пути к файлу (в т.ч. с пробелами), а не через «file:»-URI,
// который на Windows превращался в сетевой путь (UNC).
func TestOpenStorePlainPath(t *testing.T) {
	dir := t.TempDir()
	// Пробелы в пути — частый случай на Windows (C:\Users\Имя Фамилия\...).
	path := filepath.Join(dir, "папка с пробелами", "raut.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := OpenStore(path)
	if err != nil {
		t.Fatalf("открытие базы по обычному пути: %v", err)
	}
	defer st.Close()

	var mode string
	if err := st.db.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, ожидался wal", mode)
	}
	var fk int
	if err := st.db.QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, ожидался 1", fk)
	}

	// База действительно работает: создаём пользователя и гильдию.
	u, err := st.CreateUser("ТестПути", "хеш", "1.0")
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.CreateGuild("Сервер", u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.GuildByID(g.ID); err != nil {
		t.Fatalf("чтение из базы не работает: %v", err)
	}
}

func TestPasswordHashRoundtrip(t *testing.T) {
	h, err := hashPassword("секретный-пароль")
	if err != nil {
		t.Fatal(err)
	}
	if !verifyPassword("секретный-пароль", h) {
		t.Fatal("правильный пароль не прошёл проверку")
	}
	if verifyPassword("неправильный", h) {
		t.Fatal("неправильный пароль прошёл проверку")
	}
	if verifyPassword("секретный-пароль", "мусор") {
		t.Fatal("повреждённый хеш прошёл проверку")
	}
}

func TestValidators(t *testing.T) {
	validNames := []string{"Иван", "ivan_99", "Мария-Петрова", "abc", "тест.имя"}
	for _, n := range validNames {
		if !validUsername(n) {
			t.Errorf("ник %q должен быть валидным", n)
		}
	}
	invalidNames := []string{"ab", "", "a b", "drop;table", "ник!", "очень-длинный-ник-больше-тридцати-двух-символов"}
	for _, n := range invalidNames {
		if validUsername(n) {
			t.Errorf("ник %q должен быть невалидным", n)
		}
	}
	if !validPassword("12345678") || validPassword("1234567") {
		t.Error("валидация пароля работает неверно")
	}
	if !validName("общий") || validName("") || validName("a\nb") {
		t.Error("валидация названий работает неверно")
	}
}

func TestNormalizeChannelName(t *testing.T) {
	cases := map[string]string{
		"Флудилка":    "флудилка",
		" Мой Канал ": "мой-канал",
		"  a   b  c ": "a-b-c",
	}
	for in, want := range cases {
		if got := normalizeChannelName(in); got != want {
			t.Errorf("normalizeChannelName(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}

func TestResizeCover(t *testing.T) {
	// Прямоугольник 400×200: левая половина красная, правая синяя.
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			if x < 200 {
				src.Set(x, y, color.RGBA{255, 0, 0, 255})
			} else {
				src.Set(x, y, color.RGBA{0, 0, 255, 255})
			}
		}
	}
	out := resizeCover(src, 256)
	if out.Bounds().Dx() != 256 || out.Bounds().Dy() != 256 {
		t.Fatal("размер результата должен быть 256×256")
	}
	// Центральный квадрат 200×200 (x от 100 до 300): половина красная, половина синяя.
	r, _, _, _ := out.At(30, 128).RGBA()
	_, _, b, _ := out.At(226, 128).RGBA()
	if r < 0xf000 {
		t.Error("левая часть должна быть красной")
	}
	if b < 0xf000 {
		t.Error("правая часть должна быть синей")
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		t.Fatal(err)
	}
}

func TestRuDuration(t *testing.T) {
	cases := map[int64]string{10: "10 мин", 60: "1 ч", 1440: "1 дн", 90: "90 мин"}
	for m, want := range cases {
		if got := ruDuration(m); got != want {
			t.Errorf("ruDuration(%d) = %q, ожидалось %q", m, got, want)
		}
	}
}

func TestHasPerm(t *testing.T) {
	if !hasPerm(PermAdministrator, PermBanMembers) {
		t.Error("администратор должен обладать всеми правами")
	}
	if hasPerm(PermSendMessages, PermBanMembers) {
		t.Error("право бана не должно вытекать из права отправки")
	}
	if !hasPerm(PermSendMessages|PermKickMembers, PermKickMembers) {
		t.Error("битовая маска прав работает неверно")
	}
}
