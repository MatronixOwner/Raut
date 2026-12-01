#!/usr/bin/env python3
"""Сквозная проверка живого сервера Raut — только стандартная библиотека Python.

Сценарий: регистрация двух пользователей → создание сервера и канала →
приглашение → вход второго пользователя → обмен сообщениями через WebSocket
в реальном времени → переименование канала → мут/размут → кик → бан/разбан →
удаление сообщения. Минимальный WebSocket-клиент реализован по RFC 6455.

Запуск:  python3 scripts/e2e_check.py [--server http://127.0.0.1:8330]
"""
import argparse
import base64
import hashlib
import json
import os
import random
import socket
import struct
import sys
import time
import urllib.error
import urllib.request
from urllib.parse import urlparse

WS_GUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
CHECKS = 0


def ok(msg: str) -> None:
    global CHECKS
    CHECKS += 1
    print(f"  ✔ {msg}")


class WS:
    """Минимальный клиент WebSocket (RFC 6455): текстовые кадры, ping/pong."""

    def __init__(self, base: str, token: str):
        u = urlparse(base)
        self.sock = socket.create_connection((u.hostname, u.port or 80), timeout=10)
        key = base64.b64encode(os.urandom(16)).decode()
        path = f"/api/ws?token={token}"
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {u.hostname}:{u.port or 80}\r\n"
            "Upgrade: websocket\r\nConnection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n"
        )
        self.sock.sendall(req.encode())
        resp = b""
        while b"\r\n\r\n" not in resp:
            chunk = self.sock.recv(4096)
            if not chunk:
                raise RuntimeError("сервер закрыл соединение при рукопожатии")
            resp += chunk
        head = resp.split(b"\r\n\r\n", 1)[0].decode(errors="replace")
        if "101" not in head.split("\r\n")[0]:
            raise RuntimeError("рукопожатие не удалось: " + head.split("\r\n")[0])
        accept = base64.b64encode(hashlib.sha1((key + WS_GUID).encode()).digest()).decode()
        if accept.lower() not in head.lower():
            raise RuntimeError("неверный Sec-WebSocket-Accept")

    def _read_exact(self, n: int) -> bytes:
        buf = b""
        while len(buf) < n:
            chunk = self.sock.recv(n - len(buf))
            if not chunk:
                raise RuntimeError("соединение закрыто")
            buf += chunk
        return buf

    def send_text(self, text: str) -> None:
        payload = text.encode()
        mask = os.urandom(4)
        header = bytes([0x81])
        n = len(payload)
        if n < 126:
            header += bytes([0x80 | n])
        elif n < 65536:
            header += bytes([0x80 | 126]) + struct.pack(">H", n)
        else:
            header += bytes([0x80 | 127]) + struct.pack(">Q", n)
        masked = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self.sock.sendall(header + mask + masked)

    def _send_pong(self, payload: bytes) -> None:
        mask = os.urandom(4)
        header = bytes([0x8A, 0x80 | len(payload)])
        masked = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
        self.sock.sendall(header + mask + masked)

    def recv_event(self, timeout: float = 5.0) -> dict:
        self.sock.settimeout(timeout)
        while True:
            b1, b2 = self._read_exact(2)
            opcode = b1 & 0x0F
            masked = b2 & 0x80
            n = b2 & 0x7F
            if n == 126:
                n = struct.unpack(">H", self._read_exact(2))[0]
            elif n == 127:
                n = struct.unpack(">Q", self._read_exact(8))[0]
            mask = self._read_exact(4) if masked else b""
            payload = self._read_exact(n)
            if masked:
                payload = bytes(b ^ mask[i % 4] for i, b in enumerate(payload))
            if opcode == 0x9:  # ping → pong
                self._send_pong(payload)
                continue
            if opcode == 0xA:  # pong
                continue
            if opcode == 0x8:
                raise RuntimeError("сервер закрыл WebSocket")
            if opcode == 0x1:
                return json.loads(payload.decode())

    def expect(self, typ: str, pred=None, timeout: float = 5.0) -> dict:
        deadline = time.time() + timeout
        while time.time() < deadline:
            ev = self.recv_event(timeout=max(0.1, deadline - time.time()))
            if ev.get("type") == typ and (pred is None or pred(ev.get("data") or {})):
                return ev
        raise RuntimeError(f"событие {typ} не получено за {timeout} с")

    def close(self) -> None:
        try:
            self.sock.sendall(bytes([0x88, 0x80]) + os.urandom(4))
        except OSError:
            pass
        self.sock.close()


class API:
    def __init__(self, base: str):
        self.base = base.rstrip("/")

    def call(self, method: str, path: str, body=None, token: str = "", want: int = 200):
        req = urllib.request.Request(self.base + path, method=method)
        if token:
            req.add_header("Authorization", "Bearer " + token)
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, data, timeout=15) as r:
                status = r.status
                raw = r.read()
        except urllib.error.HTTPError as e:
            status = e.code
            raw = e.read()
        if status != want:
            raise RuntimeError(f"{method} {path}: статус {status} (ожидался {want}): {raw[:300]!r}")
        return json.loads(raw) if raw else {}


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--server", default="http://127.0.0.1:8330")
    args = ap.parse_args()
    api = API(args.server)
    suffix = random.randint(10000, 99999)
    print(f"Проверка Raut на {args.server}\n")

    print("[1] Здоровье и регистрация")
    health = api.call("GET", "/api/health")
    assert health.get("app") == "raut"
    ok(f"сервер отвечает, версия {health.get('version')}")
    api.call("POST", "/api/auth/register", {"username": f"БезСогласия{suffix}", "password": "пароль-12345", "consent": False}, want=400)
    ok("регистрация без согласия на ПДн отклоняется (152-ФЗ)")
    a = api.call("POST", "/api/auth/register", {"username": f"ПроверкаА{suffix}", "password": "пароль-12345", "consent": True}, want=201)
    b = api.call("POST", "/api/auth/register", {"username": f"ПроверкаБ{suffix}", "password": "пароль-12345", "consent": True}, want=201)
    at, bt = a["token"], b["token"]
    aid, bid = a["user"]["id"], b["user"]["id"]
    ok("два пользователя зарегистрированы")

    print("[2] Сервер, канал, приглашение")
    g = api.call("POST", "/api/guilds", {"name": "Проверка E2E"}, at, want=201)
    gid = g["id"]
    detail = api.call("GET", f"/api/guilds/{gid}", token=at)
    assert detail["channels"][0]["name"] == "общий"
    ok("сервер создан с каналом «общий» и ролью «Участник»")
    c = api.call("POST", f"/api/guilds/{gid}/channels", {"name": "Тест связи"}, at, want=201)
    cid = c["id"]
    assert c["name"] == "тест-связи"
    ok("канал создан и нормализован")
    inv = api.call("POST", f"/api/guilds/{gid}/invites", token=at, want=201)
    api.call("POST", f"/api/invites/{inv['code']}/join", token=bt)
    ok("второй пользователь вошёл по приглашению")

    print("[3] Реальное время (WebSocket)")
    wa, wb = WS(args.server, at), WS(args.server, bt)
    wa.expect("ready")
    wb.expect("ready")
    ok("оба клиента подключены к WebSocket")
    t0 = time.time()
    m1 = api.call("POST", f"/api/channels/{cid}/messages", {"content": "Привет от А!"}, at, want=201)
    ev = wb.expect("message.new", lambda d: d.get("content") == "Привет от А!")
    dt = (time.time() - t0) * 1000
    assert dt < 3000
    ok(f"Б получил сообщение А за {dt:.0f} мс (без перезагрузки)")
    api.call("POST", f"/api/channels/{cid}/messages", {"content": "Ответ от Б!"}, bt, want=201)
    wa.expect("message.new", lambda d: d.get("content") == "Ответ от Б!")
    ok("А получил ответ Б в реальном времени")
    wb.send_text(json.dumps({"type": "typing", "data": {"channel_id": cid}}))
    wa.expect("typing", lambda d: d.get("user_id") == bid)
    ok("индикатор «печатает…» доходит до второго клиента")

    print("[4] Переименование канала в реальном времени")
    api.call("PATCH", f"/api/channels/{cid}", {"name": "Связь есть"}, at)
    ev = wb.expect("channel.updated", lambda d: d.get("name") == "связь-есть")
    ok("Б увидел новое имя канала без перезагрузки")

    print("[5] Мут / размут")
    api.call("POST", f"/api/guilds/{gid}/members/{bid}/mute", {"minutes": 10}, at)
    wb.expect("member.updated", lambda d: d.get("member", {}).get("muted_until", 0) > 0)
    api.call("POST", f"/api/channels/{cid}/messages", {"content": "не пройдёт"}, bt, want=403)
    ok("замученный пользователь не может писать (403)")
    api.call("DELETE", f"/api/guilds/{gid}/members/{bid}/mute", token=at)
    api.call("POST", f"/api/channels/{cid}/messages", {"content": "снова пишу"}, bt, want=201)
    ok("после размута сообщения снова отправляются")

    print("[6] Кик и возврат по приглашению")
    api.call("POST", f"/api/guilds/{gid}/members/{bid}/kick", token=at)
    wb.expect("guild.left", lambda d: d.get("reason") == "kick")
    ok("Б получил событие исключения в реальном времени")
    api.call("POST", f"/api/invites/{inv['code']}/join", token=bt)
    ok("после кика можно вернуться по приглашению")

    print("[7] Бан / разбан")
    api.call("POST", f"/api/guilds/{gid}/bans", {"user_id": bid, "reason": "тест"}, at)
    wb.expect("guild.left", lambda d: d.get("reason") == "ban")
    api.call("POST", f"/api/invites/{inv['code']}/join", token=bt, want=403)
    ok("забаненный не может войти по приглашению (403)")
    api.call("DELETE", f"/api/guilds/{gid}/bans/{bid}", token=at)
    api.call("POST", f"/api/invites/{inv['code']}/join", token=bt)
    ok("после разбана вход восстановлен")

    print("[8] Удаление сообщения в реальном времени")
    m2 = api.call("POST", f"/api/channels/{cid}/messages", {"content": "подлежит удалению"}, bt, want=201)
    api.call("DELETE", f"/api/messages/{m2['id']}", token=at)
    wa.expect("message.delete", lambda d: d.get("message_id") == m2["id"])
    ok("владелец удалил чужое сообщение, событие доставлено")

    print("[9] Экспорт ПДн (152-ФЗ)")
    export = api.call("GET", "/api/me/export", token=bt)
    assert export["user"]["id"] == bid and isinstance(export["messages"], list)
    ok("выгрузка персональных данных работает")

    print("[10] Профиль: оформление и бейдж Owner Raut")
    api.call("PATCH", "/api/me", {"bio": "Проверяю профиль", "status": "На проверке", "accent": "#4a7fd4"}, at)
    me = api.call("GET", "/api/me", token=at)
    assert me["bio"] == "Проверяю профиль" and me["status"] == "На проверке" and me["accent"] == "#4a7fd4"
    ok("статус, «о себе» и акцентный цвет сохраняются")
    api.call("PATCH", "/api/me", {"accent": "не-цвет"}, at, want=400)
    ok("некорректный цвет отклоняется (400)")
    ev = wb.expect("user.updated", lambda d: d.get("id") == aid and d.get("status") == "На проверке")
    ok("оформление профиля доставляется в реальном времени")
    try:
        f = api.call("POST", "/api/auth/register", {"username": "MertBers", "password": "пароль-12345", "consent": True}, want=201)
    except RuntimeError:
        f = api.call("POST", "/api/auth/login", {"username": "MertBers", "password": "пароль-12345"})
    assert f["user"].get("founder") is True
    fid = f["user"]["id"]
    other = api.call("GET", f"/api/users/{fid}", token=bt)
    assert other.get("founder") is True
    ok("ник MertBers носит бейдж Owner Raut, виден другим пользователям")

    print("[11] Голосовые комнаты")
    vc = api.call("POST", f"/api/guilds/{gid}/channels", {"name": "Голос E2E", "kind": "voice"}, at, want=201)
    vid = vc["id"]
    assert vc["kind"] == "voice"
    ok("голосовая комната создана (kind=voice)")
    api.call("POST", f"/api/channels/{vid}/messages", {"content": "тест"}, at, want=400)
    ok("в голосовую комнату нельзя отправлять сообщения (400)")
    wa.send_text(json.dumps({"type": "voice", "data": {"action": "join", "channel_id": vid}}))
    ev = wa.expect("voice", lambda d: d.get("action") == "state")["data"]
    assert len(ev["participants"]) == 1
    ok("А вошёл в комнату и получил состав")
    wb.send_text(json.dumps({"type": "voice", "data": {"action": "join", "channel_id": vid}}))
    ev = wb.expect("voice", lambda d: d.get("action") == "state")["data"]
    assert len(ev["participants"]) == 2
    ev = wa.expect("voice", lambda d: d.get("action") == "peer_joined")["data"]
    assert ev["user"]["user_id"] == bid
    ok("Б вошёл: состав из двух, А уведомлён о новом участнике")
    wb.send_text(json.dumps({"type": "voice", "data": {"action": "leave", "channel_id": vid}}))
    ev = wa.expect("voice", lambda d: d.get("action") == "peer_left")["data"]
    assert ev["user_id"] == bid
    ok("Б вышел, А получил уведомление")

    wa.close()
    wb.close()
    print(f"\nВСЕ ПРОВЕРКИ ПРОЙДЕНЫ: {CHECKS} ✔")


if __name__ == "__main__":
    try:
        main()
    except Exception as e:
        print(f"\nПРОВАЛ: {e}", file=sys.stderr)
        sys.exit(1)
