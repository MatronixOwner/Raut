# Протокол Raut (MVP)

Свой REST + WebSocket протокол поверх JSON. Никаких внешних SDK.
Базовый адрес: `http://<хост>:8330`. Все ответы — JSON в UTF-8.

## Авторизация

Все методы, кроме `health`, `register`, `login`, требуют заголовок:

```
Authorization: Bearer <токен>
```

Токен выдаётся при регистрации/входе, действует 30 дней. В базе хранится
только SHA-256 токена. Пароли — PBKDF2-HMAC-SHA256, 600 000 итераций, случайная соль.

Ошибки: `{"error": "текст на русском"}` со статусами 400/401/403/404/409/429/500.

## REST

| Метод | Путь | Описание |
|---|---|---|
| GET | `/api/health` | `{app:"raut", version, ok, time}` |
| POST | `/api/auth/register` | `{username, password, consent:true}` → `{token, user}`. Consent обязателен (152-ФЗ) |
| POST | `/api/auth/login` | `{username, password}` → `{token, user}` |
| POST | `/api/auth/logout` | завершить сессию |
| GET | `/api/me` | мой профиль + сведения о согласии |
| PATCH | `/api/me` | `{username}` — смена ника |
| POST | `/api/me/password` | `{current_password, new_password}` |
| POST | `/api/me/avatar` | multipart, поле `avatar` (PNG/JPEG/GIF ≤ 2 МБ) → обрезка 256×256 |
| DELETE | `/api/me` | удаление аккаунта с обезличиванием сообщений |
| GET | `/api/me/export` | выгрузка своих ПДн (JSON-файл) |
| GET | `/api/users/{id}` | публичный профиль |
| GET | `/api/guilds` | мои серверы |
| POST | `/api/guilds` | `{name}` → сервер + канал «общий» + роль «Участник» |
| GET | `/api/guilds/{id}` | `{guild, channels, roles, members, my_permissions}` |
| PATCH | `/api/guilds/{id}` | `{name}` (владелец/администратор) |
| DELETE | `/api/guilds/{id}` | удалить сервер (владелец) |
| POST | `/api/guilds/{id}/leave` | покинуть сервер (не владелец) |
| GET | `/api/guilds/{id}/members` | участники с ролями и онлайн-статусом |
| POST | `/api/guilds/{id}/channels` | `{name}` (право «Управление каналами») |
| PATCH | `/api/channels/{id}` | `{name}` — переименование |
| DELETE | `/api/channels/{id}` | удаление (нельзя удалить единственный канал) |
| GET | `/api/channels/{id}/messages?before=<id>&limit=50` | история, хронологически, до 100 |
| POST | `/api/channels/{id}/messages` | `{content}` ≤ 2000 символов; лимит 30/10 с |
| DELETE | `/api/messages/{id}` | своё сообщение или любое с правом «Удаление чужих сообщений» |
| POST | `/api/guilds/{id}/invites` | → `{code, path:"/#invite=CODE"}` |
| GET | `/api/invites/{code}` | превью: имя сервера, число участников |
| POST | `/api/invites/{code}/join` | войти (бан блокирует) |
| GET | `/api/guilds/{id}/roles` | роли |
| POST | `/api/guilds/{id}/roles` | `{name, color:"#rrggbb", permissions}` |
| PATCH | `/api/roles/{id}` | изменение роли |
| DELETE | `/api/roles/{id}` | удаление (роль по умолчанию защищена) |
| PUT | `/api/guilds/{id}/members/{uid}/roles` | `{role_ids:[…]}` — переназначение |
| POST | `/api/guilds/{id}/members/{uid}/kick` | кик |
| POST | `/api/guilds/{id}/members/{uid}/mute` | `{minutes: 1…43200}` — мут |
| DELETE | `/api/guilds/{id}/members/{uid}/mute` | снять мут |
| GET | `/api/guilds/{id}/bans` | список банов |
| POST | `/api/guilds/{id}/bans` | `{user_id, reason?}` — бан |
| DELETE | `/api/guilds/{id}/bans/{uid}` | разбан |

### Права (битовая маска `permissions`)

| Бит | Значение | Право |
|---|---|---|
| 1 | `VIEW` | просмотр каналов |
| 2 | `SEND` | отправка сообщений |
| 4 | `MANAGE_MESSAGES` | удаление чужих сообщений |
| 8 | `MANAGE_CHANNELS` | управление каналами |
| 16 | `KICK` | кик |
| 32 | `BAN` | бан/разбан |
| 64 | `MUTE` | мут |
| 128 | `MANAGE_ROLES` | управление ролями |
| 256 | `ADMIN` | все права |

Правила иерархии: владелец обладает всеми правами; действия нельзя применять
к владельцу и к себе; модерировать администраторов и выдавать право `ADMIN`
может только владелец. Роль по умолчанию («Участник», права 1|2) неизменяема.

## WebSocket

Подключение: `GET /api/ws?token=<токен>` (Upgrade). Формат событий:
`{"type": "...", "data": {...}}`.

Сервер → клиент:

| Тип | Данные | Когда |
|---|---|---|
| `ready` | `{user, guilds}` | сразу после подключения |
| `message.new` | сообщение с автором | новое сообщение (включая системные `kind:"system"`) |
| `message.delete` | `{guild_id, channel_id, message_id}` | удаление сообщения |
| `channel.created` / `channel.updated` | канал | создание/переименование |
| `channel.deleted` | `{guild_id, channel_id}` | удаление канала |
| `guild.joined` / `guild.updated` | сервер | вход/переименование |
| `guild.left` | `{guild_id, reason?}` | кик/бан/выход (`reason: kick\|ban`) |
| `guild.deleted` | `{guild_id}` | сервер удалён |
| `member.joined` / `member.updated` | `{guild_id, member}` | вход, роли, мут |
| `member.left` | `{guild_id, user_id}` | выход/кик/бан |
| `presence` | `{guild_id, user_id, online}` | онлайн-статус |
| `typing` | `{guild_id, channel_id, user_id}` | набор текста (не чаще 1/2 с) |
| `user.updated` | пользователь | смена ника/аватара, обезличивание |
| `role.created` / `role.updated` | `{guild_id, role}` | роли |
| `role.deleted` | `{guild_id, role_id}` | роль удалена |

Клиент → сервер: `{"type":"typing","data":{"channel_id":N}}`.
Ping/Ping-Pong каждые 30 с; мёртвые соединения закрываются через 70 с.

## Форматы

- Время — Unix-миллисекунды (UTC); клиент отображает в локальном часовом поясе
  в привычном русском формате (`29.11.2026, 14:32`, «сегодня в 14:32»).
- Идентификаторы — целые числа; коды приглашений — 8 символов.
- Сообщения: `kind: "text" | "system"`; системные рендерятся по центру.
