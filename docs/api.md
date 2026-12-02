# Протокол Raut (v0.10.1)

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
| GET | `/api/health` | `{app:"raut", version, ok, time, https_port, lan_ips}` |
| POST | `/api/auth/register` | `{username, password, consent:true}` → `{token, user}`. Consent обязателен (152-ФЗ) |
| POST | `/api/auth/login` | `{username, password}` → `{token, user}` |
| POST | `/api/auth/logout` | завершить сессию |
| GET | `/api/me` | мой профиль + сведения о согласии |
| PATCH | `/api/me` | `{username?, bio?, status?, accent?}` — ник и оформление профиля; отсутствующие поля не меняются. `bio` ≤ 300 символов, `status` ≤ 80, `accent` — `#RRGGBB` или пусто |
| POST | `/api/me/password` | `{current_password, new_password}` |
| POST | `/api/me/avatar` | multipart, поле `avatar` (PNG/JPEG/GIF ≤ 2 МБ) → обрезка 256×256 |
| POST | `/api/me/banner` | multipart, поле `banner` (PNG/JPEG/GIF ≤ 2 МБ) → обрезка 960×320 |
| DELETE | `/api/me/banner` | убрать баннер профиля |
| DELETE | `/api/me` | удаление аккаунта с обезличиванием сообщений |
| GET | `/api/me/export` | выгрузка своих ПДн (JSON-файл) |
| GET | `/api/users/{id}` | публичный профиль |
| GET | `/api/dm` | мои личные диалоги: `[{id, partner, online}]` |
| POST | `/api/dm` | `{username}` → открыть (или создать) диалог с другом по нику. `201` `{guild, partner}` — новый, `200` — существующий. Ошибки: `400` (сам собой), `404` (ник не найден) |
| GET | `/api/guilds` | мои серверы (включая диалоги `kind:"dm"`) |
| POST | `/api/guilds` | `{name}` → сервер + канал «общий» + роль «Участник» |
| GET | `/api/guilds/{id}` | `{guild, channels, roles, members, my_permissions, voice}`; `voice` — состав голосовых комнат |
| PATCH | `/api/guilds/{id}` | `{name}` (владелец/администратор) |
| DELETE | `/api/guilds/{id}` | удалить сервер (владелец) |
| POST | `/api/guilds/{id}/leave` | покинуть сервер (не владелец) |
| GET | `/api/guilds/{id}/members` | участники с ролями и онлайн-статусом |
| POST | `/api/guilds/{id}/channels` | `{name, kind?:"text"\|"voice"}` (право «Управление каналами»); voice — голосовая комната |
| PATCH | `/api/channels/{id}` | `{name}` — переименование |
| DELETE | `/api/channels/{id}` | удаление (нельзя удалить единственный канал) |
| GET | `/api/channels/{id}/messages?before=<id>&limit=50` | история, хронологически, до 100 |
| POST | `/api/channels/{id}/messages` | `{content}` ≤ 2000 символов; лимит 30/10 с |
| POST | `/api/channels/{id}/files` | multipart: поле `file` (TXT/PDF/EXE/ZIP/APK/MP3/MP4, ≤ 100 МБ) + необязательное `content` (подпись) → сообщение с вложением `file`. Лимит 20/мин |
| GET | `/api/files/{id}` | скачивание файла (Bearer или `?token=`). `?download=1` — принудительное скачивание. Поддерживает Range (перемотка). Только участники сервера |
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
| `dm.new` | `{guild}` | создан личный диалог (приходит обоим участникам) |
| `guild.left` | `{guild_id, reason?}` | кик/бан/выход (`reason: kick\|ban`) |
| `guild.deleted` | `{guild_id}` | сервер удалён |
| `member.joined` / `member.updated` | `{guild_id, member}` | вход, роли, мут |
| `member.left` | `{guild_id, user_id}` | выход/кик/бан |
| `presence` | `{guild_id, user_id, online}` | онлайн-статус |
| `typing` | `{guild_id, channel_id, user_id}` | набор текста (не чаще 1/2 с) |
| `user.updated` | пользователь | смена ника/аватара/оформления профиля, обезличивание |
| `voice.updated` | `{channel_id, participants}` | изменился состав голосовой комнаты (для сайдбара) |
| `role.created` / `role.updated` | `{guild_id, role}` | роли |
| `role.deleted` | `{guild_id, role_id}` | роль удалена |

Клиент → сервер: `{"type":"typing","data":{"channel_id":N}}`.
Ping/Ping-Pong каждые 30 с; мёртвые соединения закрываются через 70 с.

### Звонки и демонстрация экрана (сигнализация)

Клиент → сервер: `{"type":"call","data":{"action":"…","to":<id>,…}}`.
Сервер проверяет, что адресат существует, не равен отправителю и состоит
с ним хотя бы в одном общем сервере, затем ретранслирует сообщение адресату,
добавляя `from` и `from_name`. Сам звук и видео идут напрямую между
участниками по WebRTC (`iceServers: []` — только локальная сеть), через сервер
не проходят и не сохраняются.

| `action` | Поля | Назначение |
|---|---|---|
| `invite` | `to` | приглашение позвонить (не чаще 1/3 с; офлайн → `unavailable`) |
| `accept` / `decline` / `busy` | `to` | ответ на приглашение |
| `offer` / `answer` | `to`, `sdp` | обмен SDP (в т.ч. повторное согласование при демонстрации) |
| `ice` | `to`, `candidate` | ICE-кандидат |
| `share` | `to`, `on:true\|false`, `audio` | включение/выключение демонстрации экрана; `audio` — передаётся ли звук экрана |
| `hangup` | `to` | завершение звонка |

Сервер → клиент: `{"type":"call","data":{action, from, from_name, …}}`.
Дополнительно сервер сам шлёт `unavailable`, если адресат приглашения не в сети.

### Голосовые комнаты (сигнализация)

Клиент → сервер: `{"type":"voice","data":{"action":"…","channel_id":N,…}}`.
Сервер хранит состав комнат и ретранслирует сигнализацию WebRTC между участниками
одной комнаты. Звук и видео идут напрямую между участниками (полная сетка, до 8),
через сервер не проходят.

| `action` | Поля | Назначение |
|---|---|---|
| `join` | `channel_id` | войти в комнату (нужно право «Просмотр»); в ответ — `state` |
| `leave` | `channel_id` | выйти |
| `signal` | `channel_id`, `to`, `payload:{action:offer\|answer\|ice, sdp/candidate}` | сигнализация WebRTC конкретному участнику |
| `mute` | `channel_id`, `muted` | состояние микрофона |
| `share` | `channel_id`, `on`, `audio` | включение/выключение демонстрации экрана; `audio` — передаётся ли звук экрана |

Сервер → клиент (тип `voice`): `state` (полный состав при входе), `peer_joined`,
`peer_left`, `signal` (от другого участника), `mute`, `share`, `closed` (комната удалена),
`error`. Участник: `{user_id, username, avatar_url, founder, muted, sharing}`.
При обрыве WebSocket участник автоматически покидает все комнаты.

### Подключение к серверу друга (локальный прокси)

| Метод | Путь | Тело / ответ |
|---|---|---|
| POST | `/api/remote/connect` | `{url:"http://<IP друга>:<порт>"}` → `{local_url:"http://127.0.0.1:<порт>"}` |

Доступно **только с этого компьютера** (loopback). Сервер проверяет доступность друга,
поднимает обратный прокси на свободном локальном порту и возвращает его адрес. Окно
переходит на `local_url` — это защищённый контекст (loopback), поэтому микрофон работает
и чужой самоподписанный сертификат не показывается. Прокси пересылает REST и WebSocket
на сервер друга. Повторный вызов к тому же адресу переиспользует порт.

## Объект пользователя

`{id, username, avatar_url, bio, status, accent, banner_url, founder, created_at, deleted}`.
`founder:true` — постоянный бейдж «Owner Raut» — носит ник `MertBers`
(создатель приложения). Поля оформления видны всем участникам общих серверов.

## Форматы

- Время — Unix-миллисекунды (UTC); клиент отображает в локальном часовом поясе
  в привычном русском формате (`29.11.2026, 14:32`, «сегодня в 14:32»).
- Идентификаторы — целые числа; коды приглашений — 8 символов.
- Сообщения: `kind: "text" | "system"`; системные рендерятся по центру.
- Файлы: объект `file` в сообщении — `{id, name, size, mime, url}`. `url` ведёт на
  `/api/files/{id}` (добавьте `?token=<токен>` для тегов `<audio>`/`<video>` и ссылок).
  MP3/MP4/PDF/TXT отдаются `inline` (можно смотреть/слушать), EXE/ZIP/APK — `attachment`.
- Серверы: `kind: "server" | "dm"`. Диалог (`dm`) — сервер с двумя участниками,
  пустым именем и одним текстовым каналом «личные сообщения»; переиспользует
  сообщения/звонки/права как обычный сервер. В интерфейсе показывается в разделе
  «Личные», отдельно от серверов.
