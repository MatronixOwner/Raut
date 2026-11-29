#!/usr/bin/env python3
"""Обслуживание базы Raut (SQLite) — только стандартная библиотека Python.

  python3 services/db_maintenance.py                 # статистика + проверка
  python3 services/db_maintenance.py --vacuum        # сжать базу
  python3 services/db_maintenance.py --clean-sessions  # удалить истёкшие сессии

Путь к базе определяется автоматически (%APPDATA%/Raut или ~/.config/raut),
либо задаётся явно: --db /путь/к/raut.db. Перед --vacuum остановите Raut.
"""
import argparse
import os
import platform
import sqlite3
import sys
import time
from pathlib import Path


def default_db() -> Path:
    if platform.system() == "Windows":
        base = Path(os.environ.get("APPDATA", Path.home() / "AppData" / "Roaming")) / "Raut"
    else:
        base = Path(os.environ.get("XDG_CONFIG_HOME", Path.home() / ".config")) / "raut"
    return base / "raut.db"


def main() -> None:
    ap = argparse.ArgumentParser(description="Обслуживание базы Raut")
    ap.add_argument("--db", default=str(default_db()))
    ap.add_argument("--vacuum", action="store_true", help="сжать файл базы (остановите Raut)")
    ap.add_argument("--analyze", action="store_true", help="обновить статистику планировщика")
    ap.add_argument("--clean-sessions", action="store_true", help="удалить истёкшие сессии")
    args = ap.parse_args()

    db = Path(args.db)
    if not db.exists():
        sys.exit(f"База не найдена: {db}")
    print(f"База: {db} ({db.stat().st_size/1024:.0f} КБ)")
    con = sqlite3.connect(str(db), timeout=10)
    con.row_factory = sqlite3.Row
    try:
        check = con.execute("PRAGMA integrity_check").fetchone()[0]
        print("Проверка целостности:", "ОК" if check == "ok" else check)
        if check != "ok":
            sys.exit("База повреждена — восстановите из резервной копии")

        tables = ["users", "guilds", "channels", "messages", "roles", "members", "invites", "bans", "sessions"]
        names = {"users": "пользователи", "guilds": "серверы", "channels": "каналы",
                 "messages": "сообщения", "roles": "роли", "members": "участники",
                 "invites": "приглашения", "bans": "баны", "sessions": "сессии"}
        print("\nСтатистика:")
        for t in tables:
            n = con.execute(f"SELECT COUNT(*) FROM {t}").fetchone()[0]
            print(f"  {names[t]:<12} {n}")
        deleted = con.execute("SELECT COUNT(*) FROM users WHERE deleted = 1").fetchone()[0]
        if deleted:
            print(f"  обезличено   {deleted}")

        if args.clean_sessions:
            now = int(time.time() * 1000)
            cur = con.execute("DELETE FROM sessions WHERE expires_at < ?", (now,))
            con.commit()
            print(f"\nУдалено истёкших сессий: {cur.rowcount}")
        if args.analyze:
            con.execute("ANALYZE")
            print("ANALYZE выполнен")
        if args.vacuum:
            before = db.stat().st_size
            con.execute("VACUUM")
            after = db.stat().st_size
            print(f"VACUUM выполнен: {before/1024:.0f} КБ → {after/1024:.0f} КБ")
    finally:
        con.close()


if __name__ == "__main__":
    main()
