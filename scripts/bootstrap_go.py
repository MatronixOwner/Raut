#!/usr/bin/env python3
"""Установка Go без обращения к потенциально заблокированным сервисам.

Официальные сборки Go распространяются через dl.google.com, который может
быть недоступен. Этот скрипт ставит тот же тулчейн из пакета go-bin на PyPI
(files.pythonhosted.org доступен в РФ без обхода блокировок).

Запуск: python3 scripts/bootstrap_go.py [--version 1.27.4]
Go устанавливается в ~/.local/go. Добавьте ~/.local/go/bin в PATH.
"""
import argparse
import json
import os
import platform
import shutil
import stat
import subprocess
import sys
import urllib.request
import zipfile
from pathlib import Path

DEFAULT_VERSION = "1.27.4"


def already_installed() -> bool:
    go = shutil.which("go") or str(Path.home() / ".local" / "go" / "bin" / "go")
    try:
        out = subprocess.run([go, "version"], capture_output=True, text=True, timeout=15)
        if out.returncode == 0:
            print("Go уже установлен:", out.stdout.strip())
            return True
    except (OSError, subprocess.TimeoutExpired):
        pass
    return False


def wheel_suffix() -> str:
    system = platform.system().lower()
    machine = platform.machine().lower()
    if system == "linux" and machine in ("x86_64", "amd64"):
        return "manylinux_2_17_x86_64"
    if system == "linux" and machine in ("aarch64", "arm64"):
        return "manylinux_2_17_aarch64"
    if system == "windows" and machine in ("amd64", "x86_64"):
        return "win_amd64"
    if system == "darwin" and machine == "arm64":
        return "macosx_11_0_arm64"
    if system == "darwin":
        return "macosx_11_0_x86_64"
    sys.exit(f"Неизвестная платформа: {system}/{machine}. Установите Go вручную.")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--version", default=DEFAULT_VERSION)
    ap.add_argument("--force", action="store_true")
    args = ap.parse_args()

    if not args.force and already_installed():
        return

    suffix = wheel_suffix()
    url = f"https://pypi.org/pypi/go-bin/{args.version}/json"
    print(f"Получаю метаданные go-bin {args.version} с PyPI…")
    with urllib.request.urlopen(url, timeout=60) as r:
        meta = json.load(r)
    chosen = None
    for u in meta["urls"]:
        if suffix in u["filename"]:
            chosen = u
            break
    if not chosen:
        sys.exit(f"Не найдено колесо для {suffix}")

    dest = Path.home() / ".local"
    dest.mkdir(parents=True, exist_ok=True)
    whl = dest / "go_bin.whl"
    print(f"Скачиваю {chosen['filename']} ({chosen['size']/1024/1024:.0f} МБ)…")
    with urllib.request.urlopen(chosen["url"], timeout=600) as r, open(whl, "wb") as f:
        shutil.copyfileobj(r, f)

    print("Распаковываю в", dest / "go")
    with zipfile.ZipFile(whl) as z:
        for info in z.infolist():
            if not info.filename.startswith("go/"):
                continue
            p = z.extract(info, dest)
            mode = info.external_attr >> 16
            if mode & (stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH):
                os.chmod(p, os.stat(p).st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
    whl.unlink()

    go = dest / "go" / "bin" / ("go.exe" if platform.system() == "Windows" else "go")
    out = subprocess.run([str(go), "version"], capture_output=True, text=True)
    print(out.stdout.strip())
    print("\nДобавьте в PATH:", go.parent)
    print('Linux/macOS:  export PATH="$HOME/.local/go/bin:$PATH"')
    print('Windows:      set PATH=%USERPROFILE%\\.local\\go\\bin;%PATH%')


if __name__ == "__main__":
    main()
