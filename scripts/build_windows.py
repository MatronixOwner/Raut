#!/usr/bin/env python3
"""Сборка Raut под Windows: один exe со встроенным сервером и интерфейсом.

Запуск:  python3 scripts/build_windows.py [--version 0.1.0] [--zip]
Результат: dist/raut.exe (+ dist/raut-windows-amd64.zip с инструкцией).

Требуется только Go 1.26+ (см. scripts/bootstrap_go.py). Кросс-компиляция
из Linux/macOS/Windows без cgo и без внешних сервисов.
"""
import argparse
import hashlib
import os
import platform
import shutil
import subprocess
import sys
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DIST = ROOT / "dist"

LAUNCH_TXT = """Raut — чат для своих
====================

Как запустить:
0. Распакуйте ОБА файла (raut.exe и WebView2Loader.dll) в одну папку.
   WebView2Loader.dll — официальный компонент Microsoft (подписан) для окна
   приложения; без него Raut откроется в браузере, а не в окне.
   Если Windows Defender ругнулся на скачанный файл — это ложное срабатывание
   на неподписанное приложение: «Безопасность Windows» → «Защита от вирусов и
   угроз» → «Журнал защиты» → «Восстановить», затем добавьте папку с Raut
   в исключения. Подробности — в README.md, раздел «Антивирус».
1. Дважды щёлкните raut.exe.
2. Откроется ОКНО ПРИЛОЖЕНИЯ «Raut — чат для своих» с красной иконкой R.
   Внутри работает ваш локальный сервер (http://127.0.0.1:8330).
   Окно использует системный компонент Edge WebView2 (уже есть в Windows 10/11).
   Если компонента нет — Raut откроется в браузере, все функции сохранятся.
3. Зарегистрируйтесь (ник + пароль + согласие на обработку ПДн).
4. Создайте сервер («＋ сервер» сверху) и пригласите друзей: «🔗 пригласить».

Как подключиться второму клиенту:
- На этом же компьютере: запустите raut.exe ещё раз (откроется второе окно)
  или откройте http://127.0.0.1:8330 в браузере (инкогнито).
- С другого устройства в той же сети (Wi-Fi/LAN): откройте http://<IP-этого-ПК>:8330.
  IP показывается в журнале raut.log рядом с базой данных.
  При первом запуске Windows может спросить разрешение брандмауэра — разрешите
  доступ в частных сетях.

Где данные:
- %APPDATA%\\Raut\\raut.db — база (сообщения, аккаунты)
- %APPDATA%\\Raut\\avatars — аватары
- %APPDATA%\\Raut\\raut.log — журнал

Полезные флаги:
  raut.exe --port 8331          другой порт
  raut.exe --data-dir D:\\raut  переносимый режим (данные в указанной папке)
  raut.exe --no-browser         без окна и браузера (серверный режим)
  raut.exe --connect http://192.168.1.10:8330   окно-клиент к чужому серверу

Важно: сервер работает, пока открыто окно приложения (свернуть — можно).
Закрыли окно — сервер остановился. Данные никуда не отправляются — всё
хранится на вашем компьютере (152-ФЗ).
"""


def find_go() -> str:
    """Ищем Go в PATH или в стандартном месте установки bootstrap_go.py."""
    go = shutil.which("go")
    if go:
        return go
    home = Path.home() / ".local" / "go" / "bin"
    cand = home / ("go.exe" if platform.system() == "Windows" else "go")
    if cand.exists():
        return str(cand)
    sys.exit("Не найден Go 1.26+. Установите его: python3 scripts/bootstrap_go.py\n"
             "или скачайте с https://go.dev/dl/ (в РФ доступен без обхода блокировок).")


def main() -> None:
    ap = argparse.ArgumentParser(description="Сборка raut.exe")
    ap.add_argument("--version", default="0.1.0", help="версия для встраивания")
    ap.add_argument("--zip", action="store_true", help="упаковать exe с инструкцией в zip")
    ap.add_argument("--linux", action="store_true", help="дополнительно собрать linux-бинарник")
    args = ap.parse_args()

    go = find_go()
    ver = subprocess.run([go, "version"], capture_output=True, text=True)
    print("Инструментарий:", ver.stdout.strip() or ver.stderr.strip())

    DIST.mkdir(exist_ok=True)
    env = dict(os.environ)
    env.update({
        "CGO_ENABLED": "0",       # чистый Go: кросс-компиляция без mingw
        "GOTOOLCHAIN": "local",   # не скачивать тулчейн из сети
    })
    if (ROOT / "vendor").is_dir():
        env["GOFLAGS"] = "-mod=vendor"  # полностью офлайн-сборка
        print("Зависимости: vendor/ (сборка без сети)")

    # Без -s -w: «голый» ужатый Go-бинарник чаще попадает под эвристики
    # антивирусов (Wacatac и т.п.). Символы и отладочные данные оставляем —
    # exe больше, зато выглядит как обычное приложение, а не упаковщик.
    ldflags = f"-H windowsgui -X main.version={args.version}"
    exe = DIST / "raut.exe"
    cmd = [go, "build", "-trimpath", "-ldflags", ldflags, "-o", str(exe), "./client"]
    print("Сборка:", " ".join(cmd))
    build_env = dict(env, GOOS="windows", GOARCH="amd64")
    res = subprocess.run(cmd, cwd=ROOT, env=build_env)
    if res.returncode != 0:
        sys.exit("Сборка не удалась")

    data = exe.read_bytes()
    if data[:2] != b"MZ":
        sys.exit("Файл не является Windows-исполняемым (нет MZ-заголовка)")
    digest = hashlib.sha256(data).hexdigest()
    print(f"Готово: {exe} ({len(data)/1024/1024:.1f} МБ)")
    print(f"SHA-256: {digest}")
    (DIST / "raut.exe.sha256").write_text(f"{digest}  raut.exe\n", encoding="utf-8")

    # Официальная WebView2Loader.dll (подписана Microsoft) — рядом с exe.
    # В exe её НЕ встраиваем: загрузка DLL из памяти — паттерн, на который
    # ругаются антивирусы. Без DLL окно приложения недоступно (будет браузер).
    dll_src = ROOT / "assets" / "WebView2Loader.dll"
    if dll_src.exists():
        shutil.copyfile(dll_src, DIST / "WebView2Loader.dll")
        dll_digest = hashlib.sha256((DIST / "WebView2Loader.dll").read_bytes()).hexdigest()
        print(f"Готово: {DIST / 'WebView2Loader.dll'} (подписана Microsoft)")
        (DIST / "WebView2Loader.dll.sha256").write_text(f"{dll_digest}  WebView2Loader.dll\n", encoding="utf-8")

    if args.linux:
        out = DIST / "raut-linux"
        cmd = [go, "build", "-trimpath", "-ldflags", f"-s -w -X main.version={args.version}", "-o", str(out), "./client"]
        subprocess.run(cmd, cwd=ROOT, env=dict(env, GOOS="linux", GOARCH="amd64"), check=True)
        print(f"Готово: {out}")

    if args.zip:
        zpath = DIST / "raut-windows-amd64.zip"
        with zipfile.ZipFile(zpath, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
            z.write(exe, "raut.exe")
            if (DIST / "WebView2Loader.dll").exists():
                z.write(DIST / "WebView2Loader.dll", "WebView2Loader.dll")
            z.writestr("ЗАПУСК.txt", LAUNCH_TXT)
            readme = ROOT / "README.md"
            if readme.exists():
                z.write(readme, "README.md")
        print(f"Упаковано: {zpath} ({zpath.stat().st_size/1024/1024:.1f} МБ)")


if __name__ == "__main__":
    main()
