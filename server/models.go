// Package server реализует HTTP + WebSocket API чата Raut.
// Всё самописное, без внешних сервисов: авторизация, гильдии, каналы,
// сообщения в реальном времени, роли и модерация.
package server

// User — пользователь. Храним минимум персональных данных (152-ФЗ):
// ник, хеш пароля, аватар и факт согласия на обработку ПДн. Email не собираем.
// Профиль можно оформить: статус, «о себе», акцентный цвет и баннер.
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	AvatarURL    string `json:"avatar_url"`
	Bio          string `json:"bio"`
	Status       string `json:"status"`
	Accent       string `json:"accent"`
	BannerURL    string `json:"banner_url"`
	Founder      bool   `json:"founder"`
	CreatedAt    int64  `json:"created_at"`
	Deleted      bool   `json:"deleted"`
	Avatar       string `json:"-"`
	Banner       string `json:"-"`
	PasswordHash string `json:"-"`
	ConsentAt    int64  `json:"-"`
	ConsentVer   string `json:"-"`
}

// FounderName — ник создателя Raut. Владелец этого ника получает
// постоянный бейдж «Owner Raut» во всех профилях и списках участников.
const FounderName = "MertBers"

// Guild — сервер (гильдия).
type Guild struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	OwnerID   int64  `json:"owner_id"`
	Kind      string `json:"kind"` // "server" (обычный) или "dm" (личные сообщения)
	CreatedAt int64  `json:"created_at"`
}

// Channel — канал внутри гильдии: текстовый (kind:"text") или
// голосовая комната (kind:"voice").
type Channel struct {
	ID        int64  `json:"id"`
	GuildID   int64  `json:"guild_id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	CreatedAt int64  `json:"created_at"`
}

// Role — роль гильдии с битовой маской прав.
type Role struct {
	ID          int64  `json:"id"`
	GuildID     int64  `json:"guild_id"`
	Name        string `json:"name"`
	Color       string `json:"color"`
	Permissions int64  `json:"permissions"`
	IsDefault   bool   `json:"is_default"`
}

// Member — участник гильдии.
type Member struct {
	User       *User   `json:"user"`
	UserID     int64   `json:"-"`
	RoleIDs    []int64 `json:"role_ids"`
	JoinedAt   int64   `json:"joined_at"`
	MutedUntil int64   `json:"muted_until"`
	Online     bool    `json:"online"`
}

// Message — сообщение канала. Kind: "text" (обычное) или "system" (системное).
// К сообщению может быть прикреплён файл (File).
type Message struct {
	ID        int64  `json:"id"`
	ChannelID int64  `json:"channel_id"`
	GuildID   int64  `json:"guild_id"`
	Author    *User  `json:"author"`
	AuthorID  int64  `json:"-"`
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	FileID    int64  `json:"-"`
	File      *File  `json:"file,omitempty"`
	CreatedAt int64  `json:"created_at"`
}

// File — прикреплённый к сообщению файл. Хранится на диске владельца сервера
// под случайным именем (Stored); наружу отдаётся только по авторизованной ссылке.
type File struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"` // исходное имя файла
	Size       int64  `json:"size"` // байт
	Mime       string `json:"mime"`
	URL        string `json:"url"` // ссылка для скачивания/воспроизведения
	GuildID    int64  `json:"-"`
	ChannelID  int64  `json:"-"`
	UploaderID int64  `json:"-"`
	Stored     string `json:"-"` // имя файла на диске
	CreatedAt  int64  `json:"-"`
}

// Invite — приглашение на сервер.
type Invite struct {
	Code      string `json:"code"`
	GuildID   int64  `json:"guild_id"`
	CreatedBy int64  `json:"created_by"`
	CreatedAt int64  `json:"created_at"`
	Uses      int64  `json:"uses"`
}

// Ban — запись о бане.
type Ban struct {
	GuildID   int64  `json:"guild_id"`
	UserID    int64  `json:"user_id"`
	User      *User  `json:"user"`
	Reason    string `json:"reason"`
	CreatedAt int64  `json:"created_at"`
}

// Event — событие WebSocket-протокола (JSON).
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}
