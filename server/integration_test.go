package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// --- Инфраструктура тестов ---

type testEnv struct {
	t    *testing.T
	http *httptest.Server
	srv  *Server
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	srv, err := New(Config{
		DataDir: t.TempDir(),
		Logger:  log.New(io.Discard, "", 0),
		Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); srv.Close() })
	return &testEnv{t: t, http: hs, srv: srv}
}

// doJSON выполняет REST-запрос и проверяет статус.
func (e *testEnv) doJSON(method, path string, body any, token string, wantStatus int) map[string]any {
	e.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, e.http.URL+path, rdr)
	if err != nil {
		e.t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		e.t.Fatalf("%s %s: статус %d (ожидался %d), тело: %s", method, path, resp.StatusCode, wantStatus, raw)
	}
	var out map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		if err := json.Unmarshal(raw, &out); err != nil {
			e.t.Fatalf("не JSON: %s", raw)
		}
	}
	return out
}

func (e *testEnv) doList(method, path, token string, wantStatus int) []map[string]any {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.http.URL+path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		e.t.Fatalf("%s %s: статус %d (ожидался %d), тело: %s", method, path, resp.StatusCode, wantStatus, raw)
	}
	var out []map[string]any
	if len(raw) > 0 && raw[0] == '[' {
		if err := json.Unmarshal(raw, &out); err != nil {
			e.t.Fatalf("не JSON-массив: %s", raw)
		}
	}
	return out
}

func (e *testEnv) register(name string) (token string, id int64) {
	e.t.Helper()
	out := e.doJSON("POST", "/api/auth/register", map[string]any{
		"username": name, "password": "пароль-12345", "consent": true,
	}, "", 201)
	token = out["token"].(string)
	id = int64(out["user"].(map[string]any)["id"].(float64))
	return token, id
}

// wsConnect подключает WebSocket и читает событие ready.
func (e *testEnv) wsConnect(token string) *websocket.Conn {
	e.t.Helper()
	url := "ws" + strings.TrimPrefix(e.http.URL, "http") + "/api/ws?token=" + token
	conn, resp, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		e.t.Fatalf("WS подключение: %v (статус %d)", err, status)
	}
	e.t.Cleanup(func() { conn.Close() })
	ev := readEvent(e.t, conn)
	if ev["type"] != "ready" {
		e.t.Fatalf("первое событие должно быть ready, получено: %v", ev["type"])
	}
	return conn
}

func readEvent(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("чтение WS: %v", err)
	}
	var ev map[string]any
	if err := json.Unmarshal(raw, &ev); err != nil {
		t.Fatalf("событие не JSON: %s", raw)
	}
	return ev
}

// expectEvent ждёт событие нужного типа, пропуская остальные.
func expectEvent(t *testing.T, conn *websocket.Conn, typ string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		ev := readEvent(t, conn)
		if ev["type"] == typ {
			return ev
		}
	}
	t.Fatalf("событие %s не получено за 5 секунд", typ)
	return nil
}

func dataOf(ev map[string]any) map[string]any {
	if ev["data"] == nil {
		return map[string]any{}
	}
	return ev["data"].(map[string]any)
}

// --- Сквозной сценарий MVP ---

func TestEndToEnd(t *testing.T) {
	e := newTestEnv(t)

	// 1. Регистрация и авторизация.
	e.doJSON("POST", "/api/auth/register", map[string]any{
		"username": "БезСогласия", "password": "пароль-12345", "consent": false,
	}, "", 400)
	aliceTok, aliceID := e.register("Алиса")
	bobTok, bobID := e.register("Борис")
	carolTok, carolID := e.register("Вера")

	// Ник уникален без учёта регистра.
	e.doJSON("POST", "/api/auth/register", map[string]any{
		"username": "алиса", "password": "пароль-12345", "consent": true,
	}, "", 409)

	// Неверный пароль.
	e.doJSON("POST", "/api/auth/login", map[string]any{
		"username": "Алиса", "password": "неверный-пароль",
	}, "", 401)
	// Вход с правильным паролем (в т.ч. кириллица в другом регистре).
	e.doJSON("POST", "/api/auth/login", map[string]any{
		"username": "АЛИСА", "password": "пароль-12345",
	}, "", 200)

	// Без токена — 401.
	e.doJSON("GET", "/api/guilds", nil, "", 401)

	// 2. Создание сервера: канал «общий» и роль «Участник» создаются автоматически.
	g := e.doJSON("POST", "/api/guilds", map[string]any{"name": "Друзья"}, aliceTok, 201)
	gid := int64(g["id"].(float64))
	detail := e.doJSON("GET", fmt.Sprintf("/api/guilds/%d", gid), nil, aliceTok, 200)
	channels := detail["channels"].([]any)
	if len(channels) != 1 || channels[0].(map[string]any)["name"] != "общий" {
		t.Fatal("должен быть создан канал «общий»")
	}
	roles := detail["roles"].([]any)
	if len(roles) != 1 || roles[0].(map[string]any)["name"] != "Участник" {
		t.Fatal("должна быть создана роль «Участник»")
	}
	if int64(detail["my_permissions"].(float64)) != PermAll {
		t.Fatal("владелец должен обладать всеми правами")
	}
	generalID := int64(channels[0].(map[string]any)["id"].(float64))

	// 3. Каналы: создание и переименование.
	ch := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/channels", gid), map[string]any{"name": "Флудилка"}, aliceTok, 201)
	chID := int64(ch["id"].(float64))
	if ch["name"] != "флудилка" {
		t.Fatal("имя канала должно нормализоваться")
	}

	// 4. Приглашение и вход второго пользователя.
	inv := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/invites", gid), nil, aliceTok, 201)
	code := inv["code"].(string)
	info := e.doJSON("GET", "/api/invites/"+code, nil, bobTok, 200)
	if info["guild_name"] != "Друзья" {
		t.Fatal("превью приглашения должно показывать имя сервера")
	}
	e.doJSON("POST", "/api/invites/"+code+"/join", nil, bobTok, 200)
	e.doJSON("POST", "/api/invites/"+code+"/join", nil, carolTok, 200)

	// Чужой сервер не виден: создадим отдельный сервер Веры и проверим изоляцию.
	other := e.doJSON("POST", "/api/guilds", map[string]any{"name": "Секретный"}, carolTok, 201)
	otherID := int64(other["id"].(float64))
	e.doJSON("GET", fmt.Sprintf("/api/guilds/%d", otherID), nil, bobTok, 403)

	// 5. Реальное время: оба клиента на WebSocket.
	aliceWS := e.wsConnect(aliceTok)
	bobWS := e.wsConnect(bobTok)
	// Алиса видит, что Борис в сети (пропускаем прочие события presence).
	deadline := time.Now().Add(5 * time.Second)
	for {
		pres := expectEvent(t, aliceWS, "presence")
		if int64(dataOf(pres)["user_id"].(float64)) == bobID && dataOf(pres)["online"] == true {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("ожидалось присутствие Бориса в сети")
		}
	}

	// Алиса шлёт сообщение — Борис получает его мгновенно, без перезагрузки.
	start := time.Now()
	msg := e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "Привет, Борис!"}, aliceTok, 201)
	msgID := int64(msg["id"].(float64))
	ev := expectEvent(t, bobWS, "message.new")
	if time.Since(start) > 3*time.Second {
		t.Fatal("сообщение шло дольше 3 секунд — это не реальное время")
	}
	md := dataOf(ev)
	if md["content"] != "Привет, Борис!" || int64(md["channel_id"].(float64)) != chID {
		t.Fatalf("неверное содержимое события: %v", md)
	}
	if md["author"].(map[string]any)["username"] != "Алиса" {
		t.Fatal("в событии должен быть автор")
	}

	// Ответ Бориса — Алиса получает (своё сообщение Алиса тоже получает по WS, пропускаем его).
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "И тебе привет!"}, bobTok, 201)
	for {
		ev = expectEvent(t, aliceWS, "message.new")
		if dataOf(ev)["content"] == "И тебе привет!" {
			break
		}
	}

	// Пустое сообщение отклоняется.
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "   "}, aliceTok, 400)

	// 6. Переименование канала приходит по WS.
	e.doJSON("PATCH", fmt.Sprintf("/api/channels/%d", chID), map[string]any{"name": "Болталка"}, aliceTok, 200)
	ev = expectEvent(t, bobWS, "channel.updated")
	if dataOf(ev)["name"] != "болталка" {
		t.Fatal("Борис не получил переименование канала")
	}

	// Переименование сервера.
	e.doJSON("PATCH", fmt.Sprintf("/api/guilds/%d", gid), map[string]any{"name": "Лучшие друзья"}, aliceTok, 200)
	ev = expectEvent(t, bobWS, "guild.updated")
	if dataOf(ev)["name"] != "Лучшие друзья" {
		t.Fatal("Борис не получил переименование сервера")
	}

	// «Печатает…» доходит до второго клиента.
	if err := bobWS.WriteJSON(map[string]any{"type": "typing", "data": map[string]any{"channel_id": chID}}); err != nil {
		t.Fatal(err)
	}
	ev = expectEvent(t, aliceWS, "typing")
	if int64(dataOf(ev)["user_id"].(float64)) != bobID {
		t.Fatal("Алиса не получила индикатор набора текста")
	}

	// 7. Роли: Алиса создаёт роль модератора и назначает Борису.
	modPerms := PermViewChannels | PermSendMessages | PermManageMessages | PermMuteMembers | PermKickMembers | PermManageRoles
	role := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/roles", gid), map[string]any{
		"name": "Модератор", "color": "#e67e22", "permissions": modPerms,
	}, aliceTok, 201)
	roleID := int64(role["id"].(float64))
	expectEvent(t, bobWS, "role.created")
	e.doJSON("PUT", fmt.Sprintf("/api/guilds/%d/members/%d/roles", gid, bobID), map[string]any{
		"role_ids": []int64{roleID},
	}, aliceTok, 200)
	expectEvent(t, bobWS, "member.updated")

	// Защита от эскалации: модератор не может создать роль администратора.
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/roles", gid), map[string]any{
		"name": "Хакер", "permissions": PermAdministrator,
	}, bobTok, 403)

	// У Веры нет прав модерации.
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/members/%d/kick", gid, bobID), nil, carolTok, 403)

	// 8. Удаление сообщений: модератор удаляет чужое, обычный участник — нет.
	cmsg := e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "Сообщение Веры"}, carolTok, 201)
	cmsgID := int64(cmsg["id"].(float64))
	e.doJSON("DELETE", fmt.Sprintf("/api/messages/%d", cmsgID), nil, bobTok, 200)
	ev = expectEvent(t, aliceWS, "message.delete")
	if int64(dataOf(ev)["message_id"].(float64)) != cmsgID {
		t.Fatal("событие удаления должно содержать id сообщения")
	}
	// Вера не может удалить сообщение Алисы.
	e.doJSON("DELETE", fmt.Sprintf("/api/messages/%d", msgID), nil, carolTok, 403)
	// Алиса (владелец) может удалить любое.
	e.doJSON("DELETE", fmt.Sprintf("/api/messages/%d", msgID), nil, aliceTok, 200)

	// 9. Мут: Борис заглушает Веру, она не может писать; после снятия — может.
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/members/%d/mute", gid, carolID), map[string]any{"minutes": 10}, bobTok, 200)
	expectEvent(t, bobWS, "member.updated")
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "не пройдёт"}, carolTok, 403)
	// Модератор не может замутить владельца.
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/members/%d/mute", gid, aliceID), map[string]any{"minutes": 10}, bobTok, 403)
	e.doJSON("DELETE", fmt.Sprintf("/api/guilds/%d/members/%d/mute", gid, carolID), nil, bobTok, 200)
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", chID), map[string]any{"content": "снова могу писать"}, carolTok, 201)

	// 10. Кик: Вера получает guild.left и выпадает из списка участников.
	carolWS := e.wsConnect(carolTok)
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/members/%d/kick", gid, carolID), nil, bobTok, 200)
	ev = expectEvent(t, carolWS, "guild.left")
	if dataOf(ev)["reason"] != "kick" {
		t.Fatalf("причина исключения должна быть kick: %v", ev)
	}
	e.doJSON("GET", fmt.Sprintf("/api/guilds/%d", gid), nil, carolTok, 403)
	// Возврат по приглашению после кика возможен.
	e.doJSON("POST", "/api/invites/"+code+"/join", nil, carolTok, 200)

	// 11. Бан: вход по приглашению запрещён; разбан — снова можно.
	e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/bans", gid), map[string]any{
		"user_id": carolID, "reason": "спам",
	}, aliceTok, 200)
	ev = expectEvent(t, carolWS, "guild.left")
	if dataOf(ev)["reason"] != "ban" {
		t.Fatalf("причина должна быть ban: %v", ev)
	}
	e.doJSON("POST", "/api/invites/"+code+"/join", nil, carolTok, 403)
	bans := e.doList("GET", fmt.Sprintf("/api/guilds/%d/bans", gid), aliceTok, 200)
	if len(bans) != 1 || bans[0]["reason"] != "спам" {
		t.Fatalf("список банов неверен: %v", bans)
	}
	// Модератор без права бана не видит список банов.
	e.doList("GET", fmt.Sprintf("/api/guilds/%d/bans", gid), bobTok, 403)
	e.doJSON("DELETE", fmt.Sprintf("/api/guilds/%d/bans/%d", gid, carolID), nil, aliceTok, 200)
	e.doJSON("POST", "/api/invites/"+code+"/join", nil, carolTok, 200)

	// 12. Пагинация истории (заодно проверка лимита частоты сообщений:
	// у Алисы уже 1 отправленное сообщение, у Бориса — 1; лимит 30/10с).
	for i := 0; i < 29; i++ {
		e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", generalID), map[string]any{"content": fmt.Sprintf("алиса %d", i)}, aliceTok, 201)
	}
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", generalID), map[string]any{"content": "ещё"}, aliceTok, 429)
	for i := 0; i < 29; i++ {
		e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", generalID), map[string]any{"content": fmt.Sprintf("борис %d", i)}, bobTok, 201)
	}
	page := e.doList("GET", fmt.Sprintf("/api/channels/%d/messages?limit=50", generalID), aliceTok, 200)
	if len(page) != 50 {
		t.Fatalf("страница должна содержать 50 сообщений, получено %d", len(page))
	}
	firstID := int64(page[0]["id"].(float64))
	older := e.doList("GET", fmt.Sprintf("/api/channels/%d/messages?limit=50&before=%.0f", generalID, page[0]["id"]), aliceTok, 200)
	if len(older) == 0 {
		t.Fatal("вторая страница не должна быть пустой")
	}
	if int64(older[len(older)-1]["id"].(float64)) >= firstID {
		t.Fatal("пагинация должна возвращать более ранние сообщения")
	}

	// 13. Профиль: смена ника, пароля, аватар.
	e.doJSON("PATCH", "/api/me", map[string]any{"username": "Борис2"}, bobTok, 200)
	expectEvent(t, aliceWS, "user.updated")
	e.doJSON("POST", "/api/me/password", map[string]any{
		"current_password": "неверный", "new_password": "новый-пароль-1",
	}, bobTok, 403)
	e.doJSON("POST", "/api/me/password", map[string]any{
		"current_password": "пароль-12345", "new_password": "новый-пароль-1",
	}, bobTok, 200)
	e.doJSON("POST", "/api/auth/login", map[string]any{"username": "Борис2", "password": "пароль-12345"}, "", 401)
	e.doJSON("POST", "/api/auth/login", map[string]any{"username": "Борис2", "password": "новый-пароль-1"}, "", 200)

	// Аватар: PNG 400×200 → сервер обрезает до 256×256.
	var imgBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	if err := png.Encode(&imgBuf, img); err != nil {
		t.Fatal(err)
	}
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("avatar", "ava.png")
	fw.Write(imgBuf.Bytes())
	mw.Close()
	req, _ := http.NewRequest("POST", e.http.URL+"/api/me/avatar", &mp)
	req.Header.Set("Authorization", "Bearer "+bobTok)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("загрузка аватара: %v, статус %d", err, resp.StatusCode)
	}
	var avaOut map[string]any
	json.NewDecoder(resp.Body).Decode(&avaOut)
	resp.Body.Close()
	avaURL := avaOut["avatar_url"].(string)
	if avaURL == "" {
		t.Fatal("avatar_url пуст")
	}
	aresp, err := http.Get(e.http.URL + avaURL)
	if err != nil || aresp.StatusCode != 200 {
		t.Fatalf("аватар не отдаётся: %v", err)
	}
	acfg, _, err := image.DecodeConfig(aresp.Body)
	aresp.Body.Close()
	if err != nil || acfg.Width != 256 || acfg.Height != 256 {
		t.Fatalf("аватар должен быть 256×256: %v %+v", err, acfg)
	}

	// 14. 152-ФЗ: экспорт и удаление аккаунта.
	export := e.doJSON("GET", "/api/me/export", nil, carolTok, 200)
	if export["user"] == nil || export["messages"] == nil {
		t.Fatal("экспорт должен содержать пользователя и сообщения")
	}
	// Перед удалением аккаунта Вера должна избавиться от своего сервера.
	e.doJSON("DELETE", fmt.Sprintf("/api/guilds/%d", otherID), nil, carolTok, 200)
	e.doJSON("DELETE", "/api/me", nil, carolTok, 200)
	e.doJSON("POST", "/api/auth/login", map[string]any{"username": "Вера", "password": "пароль-12345"}, "", 401)
	// Сообщения удалённого пользователя обезличены.
	page = e.doList("GET", fmt.Sprintf("/api/channels/%d/messages?limit=100", chID), aliceTok, 200)
	found := false
	for _, m := range page {
		author := m["author"].(map[string]any)
		if int64(author["id"].(float64)) == carolID {
			found = true
			if author["username"] != "Удалённый аккаунт" {
				t.Fatalf("автор должен быть обезличен: %v", author)
			}
		}
	}
	if !found {
		t.Fatal("сообщения удалённого пользователя должны остаться (обезличенными)")
	}
	// Владелец не может удалить аккаунт, пока владеет сервером.
	e.doJSON("DELETE", "/api/me", nil, aliceTok, 409)

	// 15. Удаление канала и защита единственного канала.
	e.doJSON("DELETE", fmt.Sprintf("/api/channels/%d", chID), nil, aliceTok, 200)
	ev = expectEvent(t, bobWS, "channel.deleted")
	if int64(dataOf(ev)["channel_id"].(float64)) != chID {
		t.Fatal("событие удаления канала неверно")
	}
	e.doJSON("DELETE", fmt.Sprintf("/api/channels/%d", generalID), nil, aliceTok, 409)

	// 16. Удаление сервера: участники получают событие.
	e.doJSON("DELETE", fmt.Sprintf("/api/guilds/%d", gid), nil, bobTok, 403) // не владелец
	e.doJSON("DELETE", fmt.Sprintf("/api/guilds/%d", gid), nil, aliceTok, 200)
	expectEvent(t, bobWS, "guild.deleted")

	// 17. WS с неверным токеном отклоняется.
	url := "ws" + strings.TrimPrefix(e.http.URL, "http") + "/api/ws?token=мусор"
	_, hresp, err := websocket.DefaultDialer.Dial(url, nil)
	if err == nil {
		t.Fatal("WS с неверным токеном должен отклоняться")
	}
	if hresp == nil || hresp.StatusCode != 401 {
		t.Fatalf("ожидался статус 401, получен: %v", hresp)
	}
}

// wsCall шлёт сигнальное сообщение звонка.
func wsCall(t *testing.T, conn *websocket.Conn, data map[string]any) {
	t.Helper()
	if err := conn.WriteJSON(map[string]any{"type": "call", "data": data}); err != nil {
		t.Fatalf("отправка call: %v", err)
	}
}

// TestCallSignaling проверяет ретрансляцию сигнализации WebRTC-звонка между
// двумя участниками одного сервера и изоляцию от посторонних.
func TestCallSignaling(t *testing.T) {
	e := newTestEnv(t)
	aTok, aID := e.register("Звонящий")
	bTok, bID := e.register("Отвечающий")
	cTok, cID := e.register("Посторонний")

	g := e.doJSON("POST", "/api/guilds", map[string]any{"name": "Звонки"}, aTok, 201)
	gid := int64(g["id"].(float64))
	inv := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/invites", gid), nil, aTok, 201)
	e.doJSON("POST", "/api/invites/"+inv["code"].(string)+"/join", nil, bTok, 200)
	// Посторонний — на своём отдельном сервере, общего с Звонящим нет.
	e.doJSON("POST", "/api/guilds", map[string]any{"name": "Другой"}, cTok, 201)

	aWS := e.wsConnect(aTok)
	bWS := e.wsConnect(bTok)
	cWS := e.wsConnect(cTok)

	// Приглашение: Звонящий → Отвечающий.
	wsCall(t, aWS, map[string]any{"action": "invite", "to": bID})
	ev := expectEvent(t, bWS, "call")
	d := dataOf(ev)
	if d["action"] != "invite" || int64(d["from"].(float64)) != aID || d["from_name"] != "Звонящий" {
		t.Fatalf("приглашение не доставлено верно: %v", d)
	}

	// Принятие: Отвечающий → Звонящий.
	wsCall(t, bWS, map[string]any{"action": "accept", "to": aID})
	ev = expectEvent(t, aWS, "call")
	if dataOf(ev)["action"] != "accept" || int64(dataOf(ev)["from"].(float64)) != bID {
		t.Fatalf("accept не доставлен: %v", dataOf(ev))
	}

	// SDP-оффер с полезной нагрузкой.
	sdp := map[string]any{"type": "offer", "sdp": "v=0\r\no=- 1 2 IN IP4 127.0.0.1\r\n"}
	wsCall(t, aWS, map[string]any{"action": "offer", "to": bID, "sdp": sdp})
	ev = expectEvent(t, bWS, "call")
	d = dataOf(ev)
	if d["action"] != "offer" || d["sdp"].(map[string]any)["type"] != "offer" {
		t.Fatalf("offer не доставлен: %v", d)
	}

	// SDP-ответ.
	wsCall(t, bWS, map[string]any{"action": "answer", "to": aID, "sdp": map[string]any{"type": "answer", "sdp": "v=0\r\n"}})
	ev = expectEvent(t, aWS, "call")
	if dataOf(ev)["action"] != "answer" {
		t.Fatalf("answer не доставлен: %v", dataOf(ev))
	}

	// ICE-кандидат.
	cand := map[string]any{"candidate": "candidate:1 1 udp 2122260223 192.168.1.10 50000 typ host", "sdpMid": "0", "sdpMLineIndex": 0}
	wsCall(t, aWS, map[string]any{"action": "ice", "to": bID, "candidate": cand})
	ev = expectEvent(t, bWS, "call")
	if dataOf(ev)["action"] != "ice" || dataOf(ev)["candidate"].(map[string]any)["sdpMid"] != "0" {
		t.Fatalf("ice не доставлен: %v", dataOf(ev))
	}

	// Демонстрация экрана: включение и выключение (сигнал share).
	wsCall(t, aWS, map[string]any{"action": "share", "to": bID, "on": true})
	ev = expectEvent(t, bWS, "call")
	d = dataOf(ev)
	if d["action"] != "share" || d["on"] != true || int64(d["from"].(float64)) != aID {
		t.Fatalf("share on не доставлен: %v", d)
	}
	wsCall(t, aWS, map[string]any{"action": "share", "to": bID, "on": false})
	ev = expectEvent(t, bWS, "call")
	if d = dataOf(ev); d["action"] != "share" || d["on"] != false {
		t.Fatalf("share off не доставлен: %v", d)
	}

	// Посторонний не может звонить Звонящему (нет общего сервера): событие не дойдёт.
	wsCall(t, cWS, map[string]any{"action": "invite", "to": aID})
	// Завершение звонка.
	wsCall(t, bWS, map[string]any{"action": "hangup", "to": aID})
	ev = expectEvent(t, aWS, "call")
	if dataOf(ev)["action"] != "hangup" || int64(dataOf(ev)["from"].(float64)) != bID {
		t.Fatalf("hangup не доставлен: %v", dataOf(ev))
	}
	_ = cID

	// Приглашение офлайн-пользователю → недоступен. Шлёт Отвечающий (у него
	// ещё не было приглашений, чтобы не сработал лимит частоты).
	dTok, dID := e.register("Офлайн")
	e.doJSON("POST", "/api/invites/"+inv["code"].(string)+"/join", nil, dTok, 200)
	wsCall(t, bWS, map[string]any{"action": "invite", "to": dID})
	ev = expectEvent(t, bWS, "call")
	if dataOf(ev)["action"] != "unavailable" || int64(dataOf(ev)["from"].(float64)) != dID {
		t.Fatalf("ожидался unavailable для офлайн: %v", dataOf(ev))
	}
}

// TestProfileCustomization — оформление профиля, баннер и бейдж создателя.
func TestProfileCustomization(t *testing.T) {
	e := newTestEnv(t)
	founderTok, founderID := e.register("MertBers")
	bobTok, _ := e.register("Обычный")

	// Бейдж создателя: у MertBers — есть, у остальных — нет.
	me := e.doJSON("GET", "/api/me", nil, founderTok, 200)
	if me["founder"] != true {
		t.Fatalf("у MertBers должен быть founder=true: %v", me)
	}
	bobMe := e.doJSON("GET", "/api/me", nil, bobTok, 200)
	if bobMe["founder"] == true {
		t.Fatal("у обычного пользователя не должно быть founder")
	}

	// Сохранение статуса, «о себе» и цвета.
	e.doJSON("PATCH", "/api/me", map[string]any{
		"bio": "Создатель Raut. Люблю локальные чаты.", "status": "Пишу код", "accent": "#d0404b",
	}, founderTok, 200)
	me = e.doJSON("GET", "/api/me", nil, founderTok, 200)
	if me["bio"] != "Создатель Raut. Люблю локальные чаты." || me["status"] != "Пишу код" || me["accent"] != "#d0404b" {
		t.Fatalf("профиль не сохранился: %v", me)
	}

	// Частичное обновление: только статус — «о себе» не теряется.
	e.doJSON("PATCH", "/api/me", map[string]any{"status": "Отдыхаю"}, founderTok, 200)
	me = e.doJSON("GET", "/api/me", nil, founderTok, 200)
	if me["status"] != "Отдыхаю" || me["bio"] != "Создатель Raut. Люблю локальные чаты." {
		t.Fatalf("частичное обновление затёрло поля: %v", me)
	}

	// Валидация: плохой цвет и слишком длинное «о себе».
	e.doJSON("PATCH", "/api/me", map[string]any{"accent": "красный"}, founderTok, 400)
	e.doJSON("PATCH", "/api/me", map[string]any{"bio": strings.Repeat("я", 301)}, founderTok, 400)

	// Другой пользователь видит оформление и бейдж в профиле MertBers.
	other := e.doJSON("GET", fmt.Sprintf("/api/users/%d", founderID), nil, bobTok, 200)
	if other["founder"] != true || other["status"] != "Отдыхаю" || other["accent"] != "#d0404b" {
		t.Fatalf("чужой профиль не показывает оформление: %v", other)
	}

	// Баннер: загрузка, отдача файла, удаление.
	img := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for x := 0; x < 40; x++ {
		for y := 0; y < 20; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 12), 90, 255})
		}
	}
	var imgBuf bytes.Buffer
	if err := png.Encode(&imgBuf, img); err != nil {
		t.Fatal(err)
	}
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("banner", "banner.png")
	fw.Write(imgBuf.Bytes())
	mw.Close()
	req, _ := http.NewRequest("POST", e.http.URL+"/api/me/banner", &mp)
	req.Header.Set("Authorization", "Bearer "+founderTok)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("загрузка баннера: %v, статус %d", err, resp.StatusCode)
	}
	var bOut map[string]any
	json.NewDecoder(resp.Body).Decode(&bOut)
	resp.Body.Close()
	bURL, _ := bOut["banner_url"].(string)
	if bURL == "" {
		t.Fatal("banner_url пуст")
	}
	bresp, err := http.Get(e.http.URL + bURL)
	if err != nil || bresp.StatusCode != 200 {
		t.Fatalf("баннер не отдаётся: %v", err)
	}
	bcfg, _, err := image.DecodeConfig(bresp.Body)
	bresp.Body.Close()
	if err != nil || bcfg.Width != 960 || bcfg.Height != 320 {
		t.Fatalf("баннер должен быть 960×320, получено %dx%d (%v)", bcfg.Width, bcfg.Height, err)
	}
	e.doJSON("DELETE", "/api/me/banner", nil, founderTok, 200)
	me = e.doJSON("GET", "/api/me", nil, founderTok, 200)
	if me["banner_url"] != "" {
		t.Fatalf("баннер не удалён: %v", me)
	}

	// Событие user.updated доходит до других пользователей в реальном времени.
	bWS := e.wsConnect(bobTok)
	e.doJSON("PATCH", "/api/me", map[string]any{"status": "На связи"}, founderTok, 200)
	ev := expectEvent(t, bWS, "user.updated")
	d := dataOf(ev)
	if int64(d["id"].(float64)) != founderID || d["status"] != "На связи" || d["founder"] != true {
		t.Fatalf("user.updated без новых полей: %v", d)
	}
}

func wsVoice(t *testing.T, conn *websocket.Conn, data map[string]any) {
	t.Helper()
	if err := conn.WriteJSON(map[string]any{"type": "voice", "data": data}); err != nil {
		t.Fatalf("отправка voice: %v", err)
	}
}

// TestVoiceRoom — голосовые комнаты: создание, вход, состав, mesh-сигнализация,
// мут/демонстрация, выход и изоляция.
func TestVoiceRoom(t *testing.T) {
	e := newTestEnv(t)
	aTok, aID := e.register("Ведущий")
	bTok, bID := e.register("Собеседник")
	cTok, _ := e.register("Посторонний")

	g := e.doJSON("POST", "/api/guilds", map[string]any{"name": "Комнаты"}, aTok, 201)
	gid := int64(g["id"].(float64))
	inv := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/invites", gid), nil, aTok, 201)
	e.doJSON("POST", "/api/invites/"+inv["code"].(string)+"/join", nil, bTok, 200)
	e.doJSON("POST", "/api/guilds", map[string]any{"name": "Другой"}, cTok, 201)

	// Создаём голосовую комнату.
	vc := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/channels", gid), map[string]any{"name": "Голос", "kind": "voice"}, aTok, 201)
	if vc["kind"] != "voice" {
		t.Fatalf("канал должен быть voice: %v", vc)
	}
	vid := int64(vc["id"].(float64))
	// В голосовую комнату нельзя писать.
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", vid), map[string]any{"content": "тест"}, aTok, 400)

	aWS := e.wsConnect(aTok)
	bWS := e.wsConnect(bTok)
	cWS := e.wsConnect(cTok)

	// A входит первым.
	wsVoice(t, aWS, map[string]any{"action": "join", "channel_id": vid})
	ev := expectEvent(t, aWS, "voice")
	d := dataOf(ev)
	if d["action"] != "state" || int64(d["channel_id"].(float64)) != vid {
		t.Fatalf("A должен получить state: %v", d)
	}
	if parts := d["participants"].([]any); len(parts) != 1 {
		t.Fatalf("в комнате должен быть только A: %v", parts)
	}

	// B входит: получает state с двумя, A получает peer_joined.
	wsVoice(t, bWS, map[string]any{"action": "join", "channel_id": vid})
	ev = expectEvent(t, bWS, "voice")
	d = dataOf(ev)
	if d["action"] != "state" || len(d["participants"].([]any)) != 2 {
		t.Fatalf("B должен получить state с двумя участниками: %v", d)
	}
	ev = expectEvent(t, aWS, "voice")
	d = dataOf(ev)
	if d["action"] != "peer_joined" || int64(d["user"].(map[string]any)["user_id"].(float64)) != bID {
		t.Fatalf("A должен получить peer_joined о B: %v", d)
	}

	// Mesh: A (уже в комнате) шлёт оффер B.
	sdp := map[string]any{"type": "offer", "sdp": "v=0\r\n"}
	wsVoice(t, aWS, map[string]any{"action": "signal", "channel_id": vid, "to": bID, "payload": map[string]any{"action": "offer", "sdp": sdp}})
	ev = expectEvent(t, bWS, "voice")
	d = dataOf(ev)
	if d["action"] != "signal" || int64(d["from"].(float64)) != aID || d["payload"].(map[string]any)["action"] != "offer" {
		t.Fatalf("B должен получить offer от A: %v", d)
	}
	// B отвечает.
	wsVoice(t, bWS, map[string]any{"action": "signal", "channel_id": vid, "to": aID, "payload": map[string]any{"action": "answer", "sdp": map[string]any{"type": "answer", "sdp": "v=0\r\n"}}})
	ev = expectEvent(t, aWS, "voice")
	if dataOf(ev)["payload"].(map[string]any)["action"] != "answer" {
		t.Fatalf("A должен получить answer: %v", dataOf(ev))
	}

	// Мут и демонстрация — всем в комнате.
	wsVoice(t, aWS, map[string]any{"action": "mute", "channel_id": vid, "muted": true})
	ev = expectEvent(t, bWS, "voice")
	if d = dataOf(ev); d["action"] != "mute" || d["muted"] != true {
		t.Fatalf("B должен получить mute: %v", d)
	}
	wsVoice(t, aWS, map[string]any{"action": "share", "channel_id": vid, "on": true})
	ev = expectEvent(t, bWS, "voice")
	if d = dataOf(ev); d["action"] != "share" || d["on"] != true {
		t.Fatalf("B должен получить share: %v", d)
	}

	// Посторонний не может войти (не участник сервера).
	wsVoice(t, cWS, map[string]any{"action": "join", "channel_id": vid})
	ev = expectEvent(t, cWS, "voice")
	if dataOf(ev)["action"] != "error" {
		t.Fatalf("посторонний должен получить error: %v", dataOf(ev))
	}

	// B выходит — A получает peer_left.
	wsVoice(t, bWS, map[string]any{"action": "leave", "channel_id": vid})
	ev = expectEvent(t, aWS, "voice")
	if d = dataOf(ev); d["action"] != "peer_left" || int64(d["user_id"].(float64)) != bID {
		t.Fatalf("A должен получить peer_left о B: %v", d)
	}

	// Удаление комнаты распускает её.
	e.doJSON("DELETE", fmt.Sprintf("/api/channels/%d", vid), nil, aTok, 200)
	ev = expectEvent(t, aWS, "voice")
	if dataOf(ev)["action"] != "closed" {
		t.Fatalf("A должен получить closed: %v", dataOf(ev))
	}
}

// TestRemoteProxy — подключение к серверу друга через собственный localhost:
// прокси пересылает REST и WebSocket на удалённый сервер.
func TestRemoteProxy(t *testing.T) {
	remote := newTestEnv(t) // «сервер друга»
	local := newTestEnv(t)  // наш сервер, к нему обращается окно

	// Запускаем прокси через API (запрос с loopback — разрешён).
	out := local.doJSON("POST", "/api/remote/connect", map[string]any{"url": remote.http.URL}, "", 200)
	proxyURL := out["local_url"].(string)
	if !strings.HasPrefix(proxyURL, "http://127.0.0.1:") {
		t.Fatalf("прокси должен быть на localhost: %s", proxyURL)
	}

	// Health сквозь прокси отвечает удалённый сервер.
	resp, err := http.Get(proxyURL + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health сквозь прокси: %v (статус %v)", err, resp)
	}
	resp.Body.Close()

	// Регистрация сквозь прокси создаёт пользователя НА УДАЛЁННОМ сервере.
	body, _ := json.Marshal(map[string]any{"username": "ЧерезПрокси", "password": "пароль-12345", "consent": true})
	resp, err = http.Post(proxyURL+"/api/auth/register", "application/json", bytes.NewReader(body))
	if err != nil || resp.StatusCode != 201 {
		t.Fatalf("регистрация сквозь прокси: %v", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var reg map[string]any
	_ = json.Unmarshal(raw, &reg)
	token := reg["token"].(string)

	// Токен действителен на удалённом сервере…
	remote.doJSON("GET", "/api/me", nil, token, 200)
	// …и недействителен на нашем (значит, прокси действительно ходит на удалённый).
	local.doJSON("GET", "/api/me", nil, token, 401)

	// WebSocket сквозь прокси: получаем ready от удалённого сервера.
	wsURL := "ws" + strings.TrimPrefix(proxyURL, "http") + "/api/ws?token=" + token
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("WS сквозь прокси: %v", err)
	}
	defer conn.Close()
	if ev := readEvent(t, conn); ev["type"] != "ready" {
		t.Fatalf("ожидался ready сквозь прокси, получено: %v", ev["type"])
	}

	// Повторный вызов к тому же серверу переиспользует порт.
	out2 := local.doJSON("POST", "/api/remote/connect", map[string]any{"url": remote.http.URL}, "", 200)
	if out2["local_url"].(string) != proxyURL {
		t.Fatalf("прокси должен переиспользоваться: %s != %s", out2["local_url"], proxyURL)
	}

	// Недоступный сервер — понятная ошибка, а не зависание.
	local.doJSON("POST", "/api/remote/connect", map[string]any{"url": "http://127.0.0.1:1"}, "", 400)
}

// TestDM — личные сообщения: диалог двух пользователей вне серверов.
func TestDM(t *testing.T) {
	e := newTestEnv(t)
	aTok, aID := e.register("Аня")
	bTok, bID := e.register("Борис")

	aWS := e.wsConnect(aTok)
	bWS := e.wsConnect(bTok)

	// Аня открывает диалог с Борисом по нику.
	out := e.doJSON("POST", "/api/dm", map[string]any{"username": "Борис"}, aTok, 201)
	g := out["guild"].(map[string]any)
	if g["kind"] != "dm" {
		t.Fatalf("диалог должен быть kind=dm: %v", g)
	}
	gid := int64(g["id"].(float64))
	if out["partner"].(map[string]any)["id"].(float64) != float64(bID) {
		t.Fatalf("собеседник должен быть Борис: %v", out["partner"])
	}
	// Обоим пришло уведомление о новом диалоге.
	if ev := dataOf(expectEvent(t, aWS, "dm.new")); int64(ev["guild"].(map[string]any)["id"].(float64)) != gid {
		t.Fatalf("Аня должна получить dm.new")
	}
	expectEvent(t, bWS, "dm.new")

	// Повторное открытие возвращает тот же диалог.
	out2 := e.doJSON("POST", "/api/dm", map[string]any{"username": "борис"}, aTok, 200)
	if int64(out2["guild"].(map[string]any)["id"].(float64)) != gid {
		t.Fatalf("повторный DM должен вернуть тот же диалог")
	}

	// Список диалогов Ани содержит Бориса.
	list := e.doList("GET", "/api/dm", aTok, 200)
	if len(list) != 1 || int64(list[0]["id"].(float64)) != gid {
		t.Fatalf("список DM должен содержать один диалог: %v", list)
	}

	// Канал диалога: Аня пишет, Борис получает в реальном времени.
	detail := e.doJSON("GET", fmt.Sprintf("/api/guilds/%d", gid), nil, aTok, 200)
	chs := detail["channels"].([]any)
	cid := int64(chs[0].(map[string]any)["id"].(float64))
	e.doJSON("POST", fmt.Sprintf("/api/channels/%d/messages", cid), map[string]any{"content": "привет!"}, aTok, 201)
	ev := dataOf(expectEvent(t, bWS, "message.new"))
	if ev["content"] != "привет!" || int64(ev["author"].(map[string]any)["id"].(float64)) != aID {
		t.Fatalf("Борис должен получить сообщение от Ани: %v", ev)
	}

	// Нельзя открыть диалог с самим собой и с несуществующим ником.
	e.doJSON("POST", "/api/dm", map[string]any{"username": "Аня"}, aTok, 400)
	e.doJSON("POST", "/api/dm", map[string]any{"username": "НетТакого"}, aTok, 404)
	_ = aID
}

// uploadFile отправляет multipart-файл в канал и проверяет статус.
func (e *testEnv) uploadFile(token string, channelID int64, filename string, data []byte, caption string, wantStatus int) map[string]any {
	e.t.Helper()
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(data)
	if caption != "" {
		mw.WriteField("content", caption)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/api/channels/%d/files", e.http.URL, channelID), &mp)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		e.t.Fatalf("upload %s: статус %d (ожидался %d), тело: %s", filename, resp.StatusCode, wantStatus, raw)
	}
	var out map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		json.Unmarshal(raw, &out)
	}
	return out
}

func TestFiles(t *testing.T) {
	e := newTestEnv(t)
	aTok, _ := e.register("ФайлАня")
	bTok, _ := e.register("ФайлБоря")
	cTok, _ := e.register("ФайлВера")

	g := e.doJSON("POST", "/api/guilds", map[string]any{"name": "Файлы"}, aTok, 201)
	gid := int64(g["id"].(float64))
	detail := e.doJSON("GET", fmt.Sprintf("/api/guilds/%d", gid), nil, aTok, 200)
	cid := int64(detail["channels"].([]any)[0].(map[string]any)["id"].(float64))
	inv := e.doJSON("POST", fmt.Sprintf("/api/guilds/%d/invites", gid), nil, aTok, 201)
	e.doJSON("POST", "/api/invites/"+inv["code"].(string)+"/join", nil, bTok, 200)

	aWS := e.wsConnect(aTok)
	bWS := e.wsConnect(bTok)

	// Аня загружает TXT с подписью.
	txt := []byte("Привет, это текстовый файл!")
	out := e.uploadFile(aTok, cid, "заметка.txt", txt, "держи файл", 201)
	file := out["file"].(map[string]any)
	if file["name"] != "заметка.txt" {
		t.Fatalf("имя файла должно сохраниться: %v", file)
	}
	if int64(file["size"].(float64)) != int64(len(txt)) {
		t.Fatalf("размер файла неверный: %v", file)
	}
	if out["content"] != "держи файл" {
		t.Fatalf("подпись должна сохраниться: %v", out)
	}
	fid := int64(file["id"].(float64))

	// Боря получает сообщение с файлом в реальном времени.
	ev := dataOf(expectEvent(t, bWS, "message.new"))
	if ev["file"] == nil {
		t.Fatalf("Боря должен получить сообщение с файлом: %v", ev)
	}
	expectEvent(t, aWS, "message.new")

	// Боря скачивает файл по ссылке с токеном.
	resp, err := http.Get(fmt.Sprintf("%s/api/files/%d?token=%s", e.http.URL, fid, bTok))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Equal(body, txt) {
		t.Fatalf("скачивание файла: статус %d, тело %q", resp.StatusCode, body)
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "inline") {
		t.Fatalf("TXT должен отдаваться inline: %q", cd)
	}

	// Без токена — 401.
	resp2, _ := http.Get(fmt.Sprintf("%s/api/files/%d", e.http.URL, fid))
	resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("без токена должен быть 401, получен %d", resp2.StatusCode)
	}
	// Посторонний (Вера не на сервере) — 403.
	resp3, _ := http.Get(fmt.Sprintf("%s/api/files/%d?token=%s", e.http.URL, fid, cTok))
	resp3.Body.Close()
	if resp3.StatusCode != 403 {
		t.Fatalf("посторонний должен получить 403, получен %d", resp3.StatusCode)
	}

	// Запрещённое расширение — 400.
	e.uploadFile(aTok, cid, "картинка.png", []byte("png"), "", 400)

	// MP3 отдаётся с правильным MIME.
	mp3 := e.uploadFile(aTok, cid, "трек.mp3", []byte("ID3fake-audio"), "", 201)
	mp3fid := int64(mp3["file"].(map[string]any)["id"].(float64))
	resp4, _ := http.Get(fmt.Sprintf("%s/api/files/%d?token=%s", e.http.URL, mp3fid, aTok))
	resp4.Body.Close()
	if ct := resp4.Header.Get("Content-Type"); ct != "audio/mpeg" {
		t.Fatalf("MP3 должен быть audio/mpeg, получен %q", ct)
	}

	// EXE отдаётся как attachment (скачивание, не исполнение).
	exe := e.uploadFile(aTok, cid, "setup.exe", []byte("MZfake"), "", 201)
	exefid := int64(exe["file"].(map[string]any)["id"].(float64))
	resp5, _ := http.Get(fmt.Sprintf("%s/api/files/%d?token=%s", e.http.URL, exefid, aTok))
	resp5.Body.Close()
	if cd := resp5.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Fatalf("EXE должен отдаваться attachment: %q", cd)
	}

	// История канала содержит метаданные файла.
	hist := e.doList("GET", fmt.Sprintf("/api/channels/%d/messages", cid), aTok, 200)
	found := false
	for _, m := range hist {
		if m["file"] != nil && int64(m["file"].(map[string]any)["id"].(float64)) == fid {
			found = true
		}
	}
	if !found {
		t.Fatalf("история должна содержать файл: %v", hist)
	}

	// Удаление сообщения удаляет файл с диска.
	mid := int64(out["id"].(float64))
	e.doJSON("DELETE", fmt.Sprintf("/api/messages/%d", mid), nil, aTok, 200)
	resp6, _ := http.Get(fmt.Sprintf("%s/api/files/%d?token=%s", e.http.URL, fid, aTok))
	resp6.Body.Close()
	if resp6.StatusCode != 404 {
		t.Fatalf("после удаления сообщения файл должен быть 404, получен %d", resp6.StatusCode)
	}
}
