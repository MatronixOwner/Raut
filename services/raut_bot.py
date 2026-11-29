#!/usr/bin/env python3
"""Raut-бот — пример вспомогательного сервиса на Python (только stdlib).

Бот подключается к серверу по REST, опрашивает каналы и отвечает на команды:
  !помощь  — список команд
  !пинг    — проверка связи и задержка
  !время   — текущее время (МСК, UTC+3)
  !инфо    — сведения о сервере
  !эхо ... — повторить текст

Это вспомогательный сервис: горячий путь сообщений остаётся в Go.
Запуск:
  python3 services/raut_bot.py --server http://127.0.0.1:8330 \
      --username RautBot --password бот-пароль-123 --invite КОД

Если аккаунт не существует — бот зарегистрируется сам (с согласием на ПДн).
"""
import argparse
import json
import random
import sys
import time
import urllib.error
import urllib.request
from datetime import datetime, timedelta, timezone

POLL_SECONDS = 2.0
MSK = timezone(timedelta(hours=3))


class Client:
    def __init__(self, base: str):
        self.base = base.rstrip("/")
        self.token = ""

    def call(self, method: str, path: str, body=None, want=(200, 201)):
        req = urllib.request.Request(self.base + path, method=method)
        if self.token:
            req.add_header("Authorization", "Bearer " + self.token)
        data = None
        if body is not None:
            data = json.dumps(body).encode()
            req.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(req, data, timeout=15) as r:
                status, raw = r.status, r.read()
        except urllib.error.HTTPError as e:
            status, raw = e.code, e.read()
        if status not in want:
            raise RuntimeError(f"{method} {path}: {status} {raw[:200]!r}")
        return json.loads(raw) if raw else {}

    def auth(self, username: str, password: str):
        try:
            out = self.call("POST", "/api/auth/login", {"username": username, "password": password})
            print(f"[бот] вход как {username}")
        except RuntimeError:
            out = self.call("POST", "/api/auth/register",
                            {"username": username, "password": password, "consent": True})
            print(f"[бот] зарегистрирован новый аккаунт {username}")
        self.token = out["token"]
        self.me = out["user"]


HELP = ("Команды бота:\n"
        "!помощь — этот список\n"
        "!пинг — проверка связи\n"
        "!время — текущее время (МСК)\n"
        "!инфо — сведения о сервере\n"
        "!эхо текст — повторить текст")


def main() -> None:
    ap = argparse.ArgumentParser(description="Raut-бот")
    ap.add_argument("--server", default="http://127.0.0.1:8330")
    ap.add_argument("--username", default="RautBot")
    ap.add_argument("--password", default="бот-пароль-" + str(random.randint(100000, 999999)))
    ap.add_argument("--invite", default="", help="код приглашения на сервер")
    args = ap.parse_args()

    c = Client(args.server)
    c.auth(args.username, args.password)

    if args.invite:
        code = args.invite.split("invite=")[-1].strip()
        g = c.call("POST", f"/api/invites/{code}/join")
        print(f"[бот] вошёл на сервер «{g['name']}»")

    guilds = c.call("GET", "/api/guilds")
    if not guilds:
        sys.exit("[бот] бот не состоит ни на одном сервере. Передайте --invite КОД.")

    # Запоминаем последние увиденные сообщения, чтобы не отвечать дважды.
    last_seen: dict[int, int] = {}
    for g in guilds:
        detail = c.call("GET", f"/api/guilds/{g['id']}")
        for ch in detail["channels"]:
            msgs = c.call("GET", f"/api/channels/{ch['id']}/messages?limit=1")
            last_seen[ch["id"]] = msgs[-1]["id"] if msgs else 0
    print(f"[бот] слежу за {len(last_seen)} каналами, опрос каждые {POLL_SECONDS:.0f} с. Ctrl+C — выход.")

    while True:
        try:
            for g in guilds:
                detail = c.call("GET", f"/api/guilds/{g['id']}")
                for ch in detail["channels"]:
                    msgs = c.call("GET", f"/api/channels/{ch['id']}/messages?limit=20")
                    for m in msgs:
                        if m["id"] <= last_seen.get(ch["id"], 0):
                            continue
                        last_seen[ch["id"]] = m["id"]
                        if m["kind"] != "text" or m["author"]["id"] == c.me["id"]:
                            continue
                        reply = handle_command(m["content"], detail, c)
                        if reply:
                            c.call("POST", f"/api/channels/{ch['id']}/messages", {"content": reply})
            time.sleep(POLL_SECONDS)
        except KeyboardInterrupt:
            print("\n[бот] остановлен")
            return
        except (RuntimeError, urllib.error.URLError) as e:
            print(f"[бот] ошибка: {e}; повтор через 5 с")
            time.sleep(5)


def handle_command(text: str, detail: dict, c: Client) -> str:
    text = text.strip()
    if not text.startswith("!"):
        return ""
    parts = text.split(maxsplit=1)
    cmd = parts[0].lower()
    arg = parts[1] if len(parts) > 1 else ""
    if cmd == "!помощь":
        return HELP
    if cmd == "!пинг":
        t0 = time.monotonic()
        c.call("GET", "/api/health")
        ms = (time.monotonic() - t0) * 1000
        return f"Понг! Задержка до сервера: {ms:.0f} мс"
    if cmd == "!время":
        now = datetime.now(MSK)
        return "Сейчас " + now.strftime("%d.%m.%Y %H:%M") + " (МСК)"
    if cmd == "!инфо":
        g = detail["guild"]
        return (f"Сервер «{g['name']}»: участников — {len(detail['members'])}, "
                f"каналов — {len(detail['channels'])}, ролей — {len(detail['roles'])}.")
    if cmd == "!эхо":
        return ("Эхо: " + arg) if arg else "Напишите текст после команды: !эхо привет"
    return ""


if __name__ == "__main__":
    main()
