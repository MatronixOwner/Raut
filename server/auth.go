package server

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Параметры хеширования паролей: PBKDF2-HMAC-SHA256, 600 000 итераций
// (рекомендация OWASP). Реализация — стандартная библиотека Go, без внешних зависимостей.
const (
	pbkdf2Iterations = 600_000
	pbkdf2KeyLen     = 32
	sessionTTL       = 30 * 24 * time.Hour
	// consentVersion — версия политики обработки ПДн, с которой согласился пользователь.
	consentVersion = "1.0"
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, pbkdf2Iterations, pbkdf2KeyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s",
		pbkdf2Iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, want) == 1
}

// validUsername: 3–32 символа, буквы (включая кириллицу), цифры, _ . -
func validUsername(name string) bool {
	n := 0
	for _, r := range name {
		n++
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '.' || r == '-') {
			return false
		}
	}
	return n >= 3 && n <= 32
}

func validPassword(pw string) bool {
	return len([]rune(pw)) >= 8 && len(pw) <= 128
}

// validName — название сервера/канала/роли: 1–64 символа, без переводов строк.
func validName(name string) bool {
	n := 0
	for _, r := range name {
		if r == '\n' || r == '\r' || r == '\t' {
			return false
		}
		n++
	}
	return n >= 1 && n <= 64
}

func randomToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", buf), nil
}

// constantTimeEqual — сравнение строк за постоянное время.
func constantTimeEqual(a, b string) bool {
	return hmac.Equal([]byte(a), []byte(b))
}
