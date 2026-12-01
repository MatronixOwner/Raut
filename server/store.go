package server

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver" // чистый Go SQLite (без cgo)
)

// ErrNotFound — запись не найдена.
var ErrNotFound = errors.New("не найдено")

// ErrUsernameTaken — ник уже занят.
var ErrUsernameTaken = errors.New("ник уже занят")

// Store — слой хранения на SQLite. Один exe — один файл базы рядом с данными.
type Store struct {
	db *sql.DB
}

func nowMs() int64 { return time.Now().UnixMilli() }

const schema = `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL,
	username_lower TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL DEFAULT '',
	avatar TEXT NOT NULL DEFAULT '',
	bio TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	accent TEXT NOT NULL DEFAULT '',
	banner TEXT NOT NULL DEFAULT '',
	consent_at INTEGER NOT NULL DEFAULT 0,
	consent_version TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	deleted INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS guilds (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	owner_id INTEGER NOT NULL REFERENCES users(id),
	kind TEXT NOT NULL DEFAULT 'server',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS channels (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	kind TEXT NOT NULL DEFAULT 'text',
	created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS members (
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	joined_at INTEGER NOT NULL,
	muted_until INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (guild_id, user_id)
);
CREATE TABLE IF NOT EXISTS roles (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	color TEXT NOT NULL DEFAULT '',
	permissions INTEGER NOT NULL DEFAULT 0,
	is_default INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS member_roles (
	guild_id INTEGER NOT NULL,
	user_id INTEGER NOT NULL,
	role_id INTEGER NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
	PRIMARY KEY (guild_id, user_id, role_id)
);
CREATE TABLE IF NOT EXISTS messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
	author_id INTEGER NOT NULL REFERENCES users(id),
	kind TEXT NOT NULL DEFAULT 'text',
	content TEXT NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_messages_channel ON messages(channel_id, id);
CREATE TABLE IF NOT EXISTS files (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
	uploader_id INTEGER NOT NULL REFERENCES users(id),
	name TEXT NOT NULL,
	stored TEXT NOT NULL,
	size INTEGER NOT NULL,
	mime TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_files_channel ON files(channel_id);
CREATE TABLE IF NOT EXISTS invites (
	code TEXT PRIMARY KEY,
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	created_by INTEGER NOT NULL REFERENCES users(id),
	created_at INTEGER NOT NULL,
	uses INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS bans (
	guild_id INTEGER NOT NULL REFERENCES guilds(id) ON DELETE CASCADE,
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	reason TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	PRIMARY KEY (guild_id, user_id)
);
`

// OpenStore открывает (или создаёт) базу SQLite в файле path.
//
// Путь передаётся драйверу как обычный путь к файлу, БЕЗ «file:»-URI:
// на Windows URI вида file://C:/… SQLite трактует как сетевой путь (UNC),
// из-за чего база не открывалась («The network path was not found»).
// Обычный путь одинаково корректно работает и в Windows, и в Linux/macOS.
func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, fmt.Errorf("открытие базы: %w", err)
	}
	// Для MVP достаточно одного соединения: SQLite сериализует доступ,
	// а нагрузка чата невелика. Это полностью исключает SQLITE_BUSY и
	// гарантирует, что настройки ниже действуют для всего времени работы.
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("настройка базы (%s): %w", pragma, err)
		}
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("создание схемы: %w", err)
	}
	// Миграция старых баз: добавляем колонки профиля, если их ещё нет.
	for _, col := range []string{
		`bio TEXT NOT NULL DEFAULT ''`,
		`status TEXT NOT NULL DEFAULT ''`,
		`accent TEXT NOT NULL DEFAULT ''`,
		`banner TEXT NOT NULL DEFAULT ''`,
	} {
		if _, err := db.Exec(`ALTER TABLE users ADD COLUMN ` + col); err != nil &&
			!strings.Contains(err.Error(), "duplicate column") {
			db.Close()
			return nil, fmt.Errorf("миграция профиля: %w", err)
		}
	}
	// Миграция каналов: тип канала (текстовый/голосовой).
	if _, err := db.Exec(`ALTER TABLE channels ADD COLUMN kind TEXT NOT NULL DEFAULT 'text'`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("миграция каналов: %w", err)
	}
	// Миграция серверов: тип (обычный сервер / личные сообщения).
	if _, err := db.Exec(`ALTER TABLE guilds ADD COLUMN kind TEXT NOT NULL DEFAULT 'server'`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("миграция серверов: %w", err)
	}
	// Миграция сообщений: прикреплённый файл.
	if _, err := db.Exec(`ALTER TABLE messages ADD COLUMN file_id INTEGER NOT NULL DEFAULT 0`); err != nil &&
		!strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, fmt.Errorf("миграция файлов: %w", err)
	}
	st := &Store{db: db}
	if _, err := db.Exec(`DELETE FROM sessions WHERE expires_at < ?`, nowMs()); err != nil {
		db.Close()
		return nil, err
	}
	return st, nil
}

// Close закрывает базу.
func (st *Store) Close() error { return st.db.Close() }

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	var deleted int
	var uname string
	err := row.Scan(&u.ID, &uname, &u.PasswordHash, &u.Avatar, &u.Bio, &u.Status, &u.Accent, &u.Banner,
		&u.ConsentAt, &u.ConsentVer, &u.CreatedAt, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	finishUser(u, uname, deleted)
	return u, nil
}

// finishUser заполняет публичные поля после сканирования строки users.
func finishUser(u *User, uname string, deleted int) {
	u.Deleted = deleted != 0
	if u.Deleted {
		u.Username = "Удалённый аккаунт"
		u.Avatar = ""
		u.Bio = ""
		u.Status = ""
		u.Accent = ""
		u.Banner = ""
	} else {
		u.Username = uname
		u.Founder = strings.EqualFold(uname, FounderName)
	}
	if u.Avatar != "" {
		u.AvatarURL = "/avatars/" + u.Avatar
	}
	if u.Banner != "" {
		u.BannerURL = "/avatars/" + u.Banner
	}
}

const userCols = `id, username, password_hash, avatar, bio, status, accent, banner, consent_at, consent_version, created_at, deleted`

// CreateUser создаёт пользователя (согласие на обработку ПДн обязательно).
func (st *Store) CreateUser(username, passHash, consentVer string) (*User, error) {
	res, err := st.db.Exec(
		`INSERT INTO users(username, username_lower, password_hash, consent_at, consent_version, created_at) VALUES(?,?,?,?,?,?)`,
		username, strings.ToLower(username), passHash, nowMs(), consentVer, nowMs())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, ErrUsernameTaken
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return st.UserByID(id)
}

// UserByID возвращает пользователя по id.
func (st *Store) UserByID(id int64) (*User, error) {
	return scanUser(st.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
}

// UserByLogin ищет пользователя по нику без учёта регистра.
func (st *Store) UserByLogin(login string) (*User, error) {
	return scanUser(st.db.QueryRow(`SELECT `+userCols+` FROM users WHERE username_lower = ?`, strings.ToLower(login)))
}

// UsersByIDs возвращает карту пользователей.
func (st *Store) UsersByIDs(ids []int64) (map[int64]*User, error) {
	out := make(map[int64]*User, len(ids))
	for _, id := range ids {
		if _, ok := out[id]; ok {
			continue
		}
		u, err := st.UserByID(id)
		if err != nil {
			return nil, err
		}
		out[id] = u
	}
	return out, nil
}

// UpdateUsername меняет ник.
func (st *Store) UpdateUsername(id int64, username string) error {
	res, err := st.db.Exec(`UPDATE users SET username = ?, username_lower = ? WHERE id = ? AND deleted = 0`,
		username, strings.ToLower(username), id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrUsernameTaken
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdatePassword меняет хеш пароля.
func (st *Store) UpdatePassword(id int64, hash string) error {
	_, err := st.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	return err
}

// UpdateAvatar запоминает файл аватара.
func (st *Store) UpdateAvatar(id int64, file string) error {
	_, err := st.db.Exec(`UPDATE users SET avatar = ? WHERE id = ?`, file, id)
	return err
}

// UpdateProfile сохраняет оформление профиля: «о себе», статус, акцентный цвет.
func (st *Store) UpdateProfile(id int64, bio, status, accent string) error {
	_, err := st.db.Exec(`UPDATE users SET bio = ?, status = ?, accent = ? WHERE id = ? AND deleted = 0`,
		bio, status, accent, id)
	return err
}

// UpdateBanner запоминает файл баннера профиля.
func (st *Store) UpdateBanner(id int64, file string) error {
	_, err := st.db.Exec(`UPDATE users SET banner = ? WHERE id = ?`, file, id)
	return err
}

// AnonymizeUser обезличивает аккаунт (право на удаление по 152-ФЗ):
// ник, пароль и аватар стираются, сообщения остаются без автора.
func (st *Store) AnonymizeUser(id int64) error {
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET username = ?, username_lower = ?, password_hash = '',
		avatar = '', bio = '', status = '', accent = '', banner = '', deleted = 1 WHERE id = ?`,
		fmt.Sprintf("Удалённый аккаунт %d", id), fmt.Sprintf("deleted_%d", id), id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM members WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM member_roles WHERE user_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM bans WHERE user_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// CreateSession создаёт сессию и возвращает токен (в базе хранится только его SHA-256).
func (st *Store) CreateSession(userID int64, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	_, err := st.db.Exec(`INSERT INTO sessions(token_hash, user_id, created_at, expires_at) VALUES(?,?,?,?)`,
		hex.EncodeToString(sum[:]), userID, nowMs(), nowMs()+ttl.Milliseconds())
	if err != nil {
		return "", err
	}
	return token, nil
}

// SessionUser проверяет токен и возвращает пользователя.
func (st *Store) SessionUser(token string) (*User, error) {
	sum := sha256.Sum256([]byte(token))
	var uid int64
	var expires int64
	err := st.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token_hash = ?`, hex.EncodeToString(sum[:])).Scan(&uid, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if expires < nowMs() {
		return nil, ErrNotFound
	}
	return st.UserByID(uid)
}

// DeleteSession удаляет сессию (выход).
func (st *Store) DeleteSession(token string) error {
	sum := sha256.Sum256([]byte(token))
	_, err := st.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hex.EncodeToString(sum[:]))
	return err
}

// CreateGuild создаёт гильдию: владелец, роль «Участник», канал «общий».
func (st *Store) CreateGuild(name string, ownerID int64) (*Guild, error) {
	tx, err := st.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO guilds(name, owner_id, kind, created_at) VALUES(?,?,?,?)`, name, ownerID, "server", nowMs())
	if err != nil {
		return nil, err
	}
	gid, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO roles(guild_id, name, color, permissions, is_default) VALUES(?,?,?,?,1)`,
		gid, "Участник", "", PermDefault); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO members(guild_id, user_id, joined_at) VALUES(?,?,?)`, gid, ownerID, nowMs()); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`INSERT INTO channels(guild_id, name, created_at) VALUES(?,?,?)`, gid, "общий", nowMs()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Guild{ID: gid, Name: name, OwnerID: ownerID, Kind: "server", CreatedAt: nowMs()}, nil
}

// FindDM ищет существующий диалог (личные сообщения) между двумя пользователями.
func (st *Store) FindDM(a, b int64) (*Guild, error) {
	g := &Guild{}
	err := st.db.QueryRow(`SELECT g.id, g.name, g.owner_id, g.kind, g.created_at FROM guilds g
		JOIN members m1 ON m1.guild_id = g.id AND m1.user_id = ?
		JOIN members m2 ON m2.guild_id = g.id AND m2.user_id = ?
		WHERE g.kind = 'dm' LIMIT 1`, a, b).
		Scan(&g.ID, &g.Name, &g.OwnerID, &g.Kind, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return g, err
}

// CreateDM создаёт (или возвращает существующий) диалог между двумя пользователями.
func (st *Store) CreateDM(a, b int64) (*Guild, bool, error) {
	if g, err := st.FindDM(a, b); err == nil {
		return g, false, nil
	}
	tx, err := st.db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`INSERT INTO guilds(name, owner_id, kind, created_at) VALUES(?,?,?,?)`, "", a, "dm", nowMs())
	if err != nil {
		return nil, false, err
	}
	gid, _ := res.LastInsertId()
	if _, err := tx.Exec(`INSERT INTO roles(guild_id, name, color, permissions, is_default) VALUES(?,?,?,?,1)`,
		gid, "Участник", "", PermDefault); err != nil {
		return nil, false, err
	}
	for _, uid := range []int64{a, b} {
		if _, err := tx.Exec(`INSERT INTO members(guild_id, user_id, joined_at) VALUES(?,?,?)`, gid, uid, nowMs()); err != nil {
			return nil, false, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO channels(guild_id, name, kind, created_at) VALUES(?,?,?,?)`, gid, "личные сообщения", "text", nowMs()); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return &Guild{ID: gid, Name: "", OwnerID: a, Kind: "dm", CreatedAt: nowMs()}, true, nil
}

// GuildByID возвращает гильдию.
func (st *Store) GuildByID(id int64) (*Guild, error) {
	g := &Guild{}
	err := st.db.QueryRow(`SELECT id, name, owner_id, kind, created_at FROM guilds WHERE id = ?`, id).
		Scan(&g.ID, &g.Name, &g.OwnerID, &g.Kind, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return g, err
}

// GuildsForUser — список гильдий пользователя.
func (st *Store) GuildsForUser(userID int64) ([]Guild, error) {
	rows, err := st.db.Query(`SELECT g.id, g.name, g.owner_id, g.kind, g.created_at FROM guilds g
		JOIN members m ON m.guild_id = g.id WHERE m.user_id = ? ORDER BY g.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Guild{}
	for rows.Next() {
		var g Guild
		if err := rows.Scan(&g.ID, &g.Name, &g.OwnerID, &g.Kind, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// UpdateGuildName переименовывает сервер.
func (st *Store) UpdateGuildName(id int64, name string) error {
	_, err := st.db.Exec(`UPDATE guilds SET name = ? WHERE id = ?`, name, id)
	return err
}

// DeleteGuild удаляет сервер со всем содержимым (каскадом).
func (st *Store) DeleteGuild(id int64) error {
	_, err := st.db.Exec(`DELETE FROM guilds WHERE id = ?`, id)
	return err
}

// IsMember проверяет членство.
func (st *Store) IsMember(guildID, userID int64) (bool, error) {
	var n int
	err := st.db.QueryRow(`SELECT COUNT(*) FROM members WHERE guild_id = ? AND user_id = ?`, guildID, userID).Scan(&n)
	return n > 0, err
}

// MemberMutedUntil возвращает время окончания мута (0 — нет мута).
func (st *Store) MemberMutedUntil(guildID, userID int64) (int64, error) {
	var until int64
	err := st.db.QueryRow(`SELECT muted_until FROM members WHERE guild_id = ? AND user_id = ?`, guildID, userID).Scan(&until)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return until, err
}

// AddMember добавляет участника.
func (st *Store) AddMember(guildID, userID int64) error {
	_, err := st.db.Exec(`INSERT INTO members(guild_id, user_id, joined_at) VALUES(?,?,?)`, guildID, userID, nowMs())
	return err
}

// RemoveMember удаляет участника вместе с его ролями.
func (st *Store) RemoveMember(guildID, userID int64) error {
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM member_roles WHERE guild_id = ? AND user_id = ?`, guildID, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM members WHERE guild_id = ? AND user_id = ?`, guildID, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// MemberUserIDs — id участников гильдии.
func (st *Store) MemberUserIDs(guildID int64) ([]int64, error) {
	rows, err := st.db.Query(`SELECT user_id FROM members WHERE guild_id = ?`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Members — участники с ролями и временем вступления.
func (st *Store) Members(guildID int64) ([]Member, error) {
	rows, err := st.db.Query(`SELECT m.user_id, m.joined_at, m.muted_until, `+userCols+`
		FROM members m JOIN users u ON u.id = m.user_id WHERE m.guild_id = ? ORDER BY u.username_lower`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		var uid int64
		var deleted int
		var uname string
		u := &User{}
		if err := rows.Scan(&m.UserID, &m.JoinedAt, &m.MutedUntil,
			&u.ID, &uname, &u.PasswordHash, &u.Avatar, &u.Bio, &u.Status, &u.Accent, &u.Banner,
			&u.ConsentAt, &u.ConsentVer, &u.CreatedAt, &deleted); err != nil {
			return nil, err
		}
		_ = uid
		finishUser(u, uname, deleted)
		m.User = u
		m.RoleIDs = []int64{}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Роли одним запросом.
	rr, err := st.db.Query(`SELECT user_id, role_id FROM member_roles WHERE guild_id = ?`, guildID)
	if err != nil {
		return nil, err
	}
	defer rr.Close()
	idx := make(map[int64]int, len(out))
	for i, m := range out {
		idx[m.UserID] = i
	}
	for rr.Next() {
		var uid, rid int64
		if err := rr.Scan(&uid, &rid); err != nil {
			return nil, err
		}
		if i, ok := idx[uid]; ok {
			out[i].RoleIDs = append(out[i].RoleIDs, rid)
		}
	}
	return out, rr.Err()
}

// SetMute устанавливает мут до указанного момента (0 — снять).
func (st *Store) SetMute(guildID, userID, until int64) error {
	res, err := st.db.Exec(`UPDATE members SET muted_until = ? WHERE guild_id = ? AND user_id = ?`, until, guildID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Roles — роли гильдии.
func (st *Store) Roles(guildID int64) ([]Role, error) {
	rows, err := st.db.Query(`SELECT id, guild_id, name, color, permissions, is_default FROM roles WHERE guild_id = ? ORDER BY is_default DESC, id`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Role{}
	for rows.Next() {
		var r Role
		var def int
		if err := rows.Scan(&r.ID, &r.GuildID, &r.Name, &r.Color, &r.Permissions, &def); err != nil {
			return nil, err
		}
		r.IsDefault = def != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

// RoleByID возвращает роль.
func (st *Store) RoleByID(id int64) (*Role, error) {
	var r Role
	var def int
	err := st.db.QueryRow(`SELECT id, guild_id, name, color, permissions, is_default FROM roles WHERE id = ?`, id).
		Scan(&r.ID, &r.GuildID, &r.Name, &r.Color, &r.Permissions, &def)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	r.IsDefault = def != 0
	return &r, err
}

// CreateRole создаёт роль.
func (st *Store) CreateRole(guildID int64, name, color string, perms int64) (*Role, error) {
	res, err := st.db.Exec(`INSERT INTO roles(guild_id, name, color, permissions, is_default) VALUES(?,?,?,?,0)`,
		guildID, name, color, perms)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return st.RoleByID(id)
}

// UpdateRole обновляет роль.
func (st *Store) UpdateRole(id int64, name, color string, perms int64) error {
	_, err := st.db.Exec(`UPDATE roles SET name = ?, color = ?, permissions = ? WHERE id = ?`, name, color, perms, id)
	return err
}

// DeleteRole удаляет роль (кроме роли по умолчанию).
func (st *Store) DeleteRole(id int64) error {
	_, err := st.db.Exec(`DELETE FROM roles WHERE id = ? AND is_default = 0`, id)
	return err
}

// MemberRoleIDs — назначенные роли участника (без роли по умолчанию).
func (st *Store) MemberRoleIDs(guildID, userID int64) ([]int64, error) {
	rows, err := st.db.Query(`SELECT role_id FROM member_roles WHERE guild_id = ? AND user_id = ?`, guildID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetMemberRoles переназначает роли участника.
func (st *Store) SetMemberRoles(guildID, userID int64, roleIDs []int64) error {
	tx, err := st.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM member_roles WHERE guild_id = ? AND user_id = ?`, guildID, userID); err != nil {
		return err
	}
	for _, rid := range roleIDs {
		var gid int64
		var def int
		err := tx.QueryRow(`SELECT guild_id, is_default FROM roles WHERE id = ?`, rid).Scan(&gid, &def)
		if err != nil || gid != guildID || def != 0 {
			return fmt.Errorf("роль %d не принадлежит этому серверу", rid)
		}
		if _, err := tx.Exec(`INSERT INTO member_roles(guild_id, user_id, role_id) VALUES(?,?,?)`, guildID, userID, rid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Channels — каналы гильдии.
func (st *Store) Channels(guildID int64) ([]Channel, error) {
	rows, err := st.db.Query(`SELECT id, guild_id, name, kind, created_at FROM channels WHERE guild_id = ? ORDER BY id`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Channel{}
	for rows.Next() {
		var c Channel
		if err := rows.Scan(&c.ID, &c.GuildID, &c.Name, &c.Kind, &c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ChannelByID возвращает канал.
func (st *Store) ChannelByID(id int64) (*Channel, error) {
	var c Channel
	err := st.db.QueryRow(`SELECT id, guild_id, name, kind, created_at FROM channels WHERE id = ?`, id).
		Scan(&c.ID, &c.GuildID, &c.Name, &c.Kind, &c.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}

// CreateChannel создаёт канал заданного типа (text или voice).
func (st *Store) CreateChannel(guildID int64, name, kind string) (*Channel, error) {
	if kind != "voice" {
		kind = "text"
	}
	res, err := st.db.Exec(`INSERT INTO channels(guild_id, name, kind, created_at) VALUES(?,?,?,?)`, guildID, name, kind, nowMs())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return st.ChannelByID(id)
}

// RenameChannel переименовывает канал.
func (st *Store) RenameChannel(id int64, name string) error {
	_, err := st.db.Exec(`UPDATE channels SET name = ? WHERE id = ?`, name, id)
	return err
}

// DeleteChannel удаляет канал с сообщениями.
func (st *Store) DeleteChannel(id int64) error {
	_, err := st.db.Exec(`DELETE FROM channels WHERE id = ?`, id)
	return err
}

// CreateMessage сохраняет сообщение (без файла).
func (st *Store) CreateMessage(channelID, authorID int64, kind, content string) (*Message, error) {
	return st.CreateMessageFile(channelID, authorID, kind, content, 0)
}

// CreateMessageFile сохраняет сообщение с прикреплённым файлом (fileID, 0 — без файла).
func (st *Store) CreateMessageFile(channelID, authorID int64, kind, content string, fileID int64) (*Message, error) {
	res, err := st.db.Exec(`INSERT INTO messages(channel_id, author_id, kind, content, file_id, created_at) VALUES(?,?,?,?,?,?)`,
		channelID, authorID, kind, content, fileID, nowMs())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return st.MessageByID(id)
}

// MessageByID возвращает сообщение.
func (st *Store) MessageByID(id int64) (*Message, error) {
	var m Message
	err := st.db.QueryRow(`SELECT m.id, m.channel_id, c.guild_id, m.author_id, m.kind, m.content, m.file_id, m.created_at
		FROM messages m JOIN channels c ON c.id = m.channel_id WHERE m.id = ?`, id).
		Scan(&m.ID, &m.ChannelID, &m.GuildID, &m.AuthorID, &m.Kind, &m.Content, &m.FileID, &m.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &m, err
}

// Messages возвращает до limit сообщений канала старше before (0 — с конца),
// в хронологическом порядке.
func (st *Store) Messages(channelID, before int64, limit int) ([]Message, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	var rows *sql.Rows
	var err error
	if before > 0 {
		rows, err = st.db.Query(`SELECT m.id, m.channel_id, c.guild_id, m.author_id, m.kind, m.content, m.file_id, m.created_at
			FROM messages m JOIN channels c ON c.id = m.channel_id
			WHERE m.channel_id = ? AND m.id < ? ORDER BY m.id DESC LIMIT ?`, channelID, before, limit)
	} else {
		rows, err = st.db.Query(`SELECT m.id, m.channel_id, c.guild_id, m.author_id, m.kind, m.content, m.file_id, m.created_at
			FROM messages m JOIN channels c ON c.id = m.channel_id
			WHERE m.channel_id = ? ORDER BY m.id DESC LIMIT ?`, channelID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.GuildID, &m.AuthorID, &m.Kind, &m.Content, &m.FileID, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Разворачиваем в хронологический порядок.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, nil
}

// DeleteMessage удаляет сообщение.
func (st *Store) DeleteMessage(id int64) error {
	_, err := st.db.Exec(`DELETE FROM messages WHERE id = ?`, id)
	return err
}

// CreateFile сохраняет метаданные загруженного файла.
func (st *Store) CreateFile(guildID, channelID, uploaderID int64, name, stored string, size int64, mime string) (*File, error) {
	res, err := st.db.Exec(`INSERT INTO files(guild_id, channel_id, uploader_id, name, stored, size, mime, created_at)
		VALUES(?,?,?,?,?,?,?,?)`, guildID, channelID, uploaderID, name, stored, size, mime, nowMs())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return st.FileByID(id)
}

// FileByID возвращает метаданные файла.
func (st *Store) FileByID(id int64) (*File, error) {
	var f File
	err := st.db.QueryRow(`SELECT id, guild_id, channel_id, uploader_id, name, stored, size, mime, created_at
		FROM files WHERE id = ?`, id).
		Scan(&f.ID, &f.GuildID, &f.ChannelID, &f.UploaderID, &f.Name, &f.Stored, &f.Size, &f.Mime, &f.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err == nil {
		f.URL = "/api/files/" + strconv.FormatInt(f.ID, 10)
	}
	return &f, err
}

// FilesByIDs возвращает файлы по списку идентификаторов (для подстановки в сообщения).
func (st *Store) FilesByIDs(ids []int64) (map[int64]*File, error) {
	out := map[int64]*File{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := st.db.Query(`SELECT id, guild_id, channel_id, uploader_id, name, stored, size, mime, created_at
		FROM files WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.GuildID, &f.ChannelID, &f.UploaderID, &f.Name, &f.Stored, &f.Size, &f.Mime, &f.CreatedAt); err != nil {
			return nil, err
		}
		f.URL = "/api/files/" + strconv.FormatInt(f.ID, 10)
		out[f.ID] = &f
	}
	return out, rows.Err()
}

// DeleteFile удаляет запись о файле.
func (st *Store) DeleteFile(id int64) error {
	_, err := st.db.Exec(`DELETE FROM files WHERE id = ?`, id)
	return err
}

// UserFiles возвращает файлы, загруженные пользователем (для очистки при удалении аккаунта).
func (st *Store) UserFiles(userID int64) ([]File, error) {
	rows, err := st.db.Query(`SELECT id, guild_id, channel_id, uploader_id, name, stored, size, mime, created_at
		FROM files WHERE uploader_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []File{}
	for rows.Next() {
		var f File
		if err := rows.Scan(&f.ID, &f.GuildID, &f.ChannelID, &f.UploaderID, &f.Name, &f.Stored, &f.Size, &f.Mime, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// CreateInvite создаёт приглашение с случайным кодом.
func (st *Store) CreateInvite(guildID, byUser int64) (*Invite, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	for attempt := 0; attempt < 5; attempt++ {
		buf := make([]byte, 8)
		if _, err := rand.Read(buf); err != nil {
			return nil, err
		}
		code := make([]byte, 8)
		for i, b := range buf {
			code[i] = alphabet[int(b)%len(alphabet)]
		}
		inv := &Invite{Code: string(code), GuildID: guildID, CreatedBy: byUser, CreatedAt: nowMs()}
		_, err := st.db.Exec(`INSERT INTO invites(code, guild_id, created_by, created_at) VALUES(?,?,?,?)`,
			inv.Code, guildID, byUser, inv.CreatedAt)
		if err == nil {
			return inv, nil
		}
		if !strings.Contains(err.Error(), "UNIQUE") {
			return nil, err
		}
	}
	return nil, fmt.Errorf("не удалось создать код приглашения")
}

// InviteByCode возвращает приглашение.
func (st *Store) InviteByCode(code string) (*Invite, error) {
	var inv Invite
	err := st.db.QueryRow(`SELECT code, guild_id, created_by, created_at, uses FROM invites WHERE code = ?`, code).
		Scan(&inv.Code, &inv.GuildID, &inv.CreatedBy, &inv.CreatedAt, &inv.Uses)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &inv, err
}

// UseInvite увеличивает счётчик использований.
func (st *Store) UseInvite(code string) error {
	_, err := st.db.Exec(`UPDATE invites SET uses = uses + 1 WHERE code = ?`, code)
	return err
}

// AddBan банит пользователя.
func (st *Store) AddBan(guildID, userID int64, reason string) error {
	_, err := st.db.Exec(`INSERT INTO bans(guild_id, user_id, reason, created_at) VALUES(?,?,?,?)
		ON CONFLICT(guild_id, user_id) DO UPDATE SET reason = excluded.reason`, guildID, userID, reason, nowMs())
	return err
}

// RemoveBan снимает бан.
func (st *Store) RemoveBan(guildID, userID int64) error {
	_, err := st.db.Exec(`DELETE FROM bans WHERE guild_id = ? AND user_id = ?`, guildID, userID)
	return err
}

// IsBanned проверяет бан.
func (st *Store) IsBanned(guildID, userID int64) (bool, error) {
	var n int
	err := st.db.QueryRow(`SELECT COUNT(*) FROM bans WHERE guild_id = ? AND user_id = ?`, guildID, userID).Scan(&n)
	return n > 0, err
}

// Bans — список банов гильдии.
func (st *Store) Bans(guildID int64) ([]Ban, error) {
	rows, err := st.db.Query(`SELECT guild_id, user_id, reason, created_at FROM bans WHERE guild_id = ? ORDER BY created_at DESC`, guildID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Ban{}
	for rows.Next() {
		var b Ban
		if err := rows.Scan(&b.GuildID, &b.UserID, &b.Reason, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// UserMessages — все сообщения пользователя (для экспорта ПДн).
func (st *Store) UserMessages(userID int64) ([]Message, error) {
	rows, err := st.db.Query(`SELECT m.id, m.channel_id, c.guild_id, m.author_id, m.kind, m.content, m.created_at
		FROM messages m JOIN channels c ON c.id = m.channel_id WHERE m.author_id = ? ORDER BY m.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Message{}
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.ChannelID, &m.GuildID, &m.AuthorID, &m.Kind, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
