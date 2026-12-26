#!/usr/bin/env python3
"""Upload ready prompt-audit corpus packages without downloading them back.

The host keeps plaintext packages in ``hot`` for a short, bounded retention
window.  Baidu is checked with ``meta`` after upload, so the 512 MiB (or larger)
object is never downloaded just to verify a transfer.
"""

from __future__ import annotations

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path

import fcntl


PROXY_ENVIRONMENT = (
    "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy",
    "NO_PROXY", "no_proxy",
)
MIN_FREE_BYTES = 512 * 1024 * 1024
CONFIG_PATH = "/etc/ccs-corpus-uploader.conf"
DEFAULTS = {
	"CORPUS_ROOT": "/data/prompt-audit-corpus",
    "AGE_KEY": "",
    "BAIDU_CLI": "/usr/local/bin/BaiduPCS-Go",
    "REMOTE_ROOT": "/ccs-backup/corpus",
    "HOT_RETENTION_HOURS": "48",
    "MAX_HOT_BYTES": str(2 * 1024 * 1024 * 1024),
    "NOTIFY": "/usr/local/bin/ccs-backup-notify.sh",
    "RCLONE_REMOTE": "",
}


@dataclass(frozen=True)
class Config:
    values: dict[str, str]

    def __getattr__(self, name: str) -> str:
        return self.values[name]

    @property
    def root(self) -> Path:
        return Path(self.CORPUS_ROOT)

    @property
    def retention_seconds(self) -> int:
        return max(0, int(self.HOT_RETENTION_HOURS)) * 3600

    @property
    def max_hot_bytes(self) -> int:
        return max(0, int(self.MAX_HOT_BYTES))


def read_config(path: str = CONFIG_PATH) -> Config:
    values = dict(DEFAULTS)
    try:
        lines = Path(path).read_text(encoding="utf-8").splitlines()
    except FileNotFoundError:
        lines = []
    for line in lines:
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        name, value = line.split("=", 1)
        name, value = name.strip(), value.strip().strip("'\"")
        if name in values:
            values[name] = value
    for name in values:
        if name in os.environ:
            values[name] = os.environ[name]
    return Config(values)


def command_environment() -> dict[str, str]:
    environment = dict(os.environ)
    for name in PROXY_ENVIRONMENT:
        environment.pop(name, None)
    return environment


def run_command(arguments: list[str], *, input_file=None) -> subprocess.CompletedProcess[bytes]:
    stdin = input_file if input_file is not None else subprocess.DEVNULL
    result = subprocess.run(arguments, stdin=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            env=command_environment(), check=False)
    if result.returncode:
        message = (result.stderr or b"").decode(errors="replace").strip()[-1000:]
        raise RuntimeError(f"{Path(arguments[0]).name} exited {result.returncode}: {message}")
    return result


def notify(config: Config, level: str, message: str) -> None:
    if not config.NOTIFY:
        return
    try:
        subprocess.run([config.NOTIFY, level, message], env=command_environment(),
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       timeout=30, check=False)
    except (OSError, subprocess.SubprocessError):
        pass


def load_state(config: Config) -> dict:
    path = config.root / ".state.json"
    try:
        value = json.loads(path.read_text(encoding="utf-8"))
        return value if isinstance(value, dict) else {}
    except (FileNotFoundError, json.JSONDecodeError, OSError):
        return {}


def save_state(config: Config, state: dict) -> None:
    config.root.mkdir(parents=True, exist_ok=True)
    path = config.root / ".state.json"
    temporary = path.with_suffix(".json.tmp")
    temporary.write_text(json.dumps(state, ensure_ascii=False, sort_keys=True), encoding="utf-8")
    os.replace(temporary, path)


def package_tar(meta: Path) -> Path:
    name = meta.name[:-len(".meta.json")] if meta.name.endswith(".meta.json") else meta.stem
    candidate = meta.with_name(name)
    if candidate.suffix != ".tar":
        candidate = meta.with_name(name + ".tar")
    return candidate


def free_bytes(path: Path) -> int:
    return shutil.disk_usage(path).free


def encrypt_tar(config: Config, tar_path: Path) -> Path:
    recipient = config.AGE_KEY.strip()
    if not recipient:
        raise RuntimeError("AGE_KEY is required for corpus encryption")
    if not recipient.startswith("age1"):
        key_file = Path(recipient)
        if not key_file.is_file():
            raise RuntimeError("AGE_KEY must be an age recipient or a readable identity file")
        derived = run_command(["age-keygen", "-y", str(key_file)]).stdout.decode(errors="replace")
        recipients = [line.strip() for line in derived.splitlines() if line.strip().startswith("age1")]
        if not recipients:
            raise RuntimeError("age-keygen did not derive a valid recipient from AGE_KEY")
        recipient = recipients[-1]
    if free_bytes(config.root) < MIN_FREE_BYTES:
        raise RuntimeError("less than 512 MiB free; encryption skipped")
    temporary = tar_path.with_suffix(tar_path.suffix + ".age.tmp")
    try:
        with tar_path.open("rb") as source, temporary.open("wb") as encrypted:
            process = subprocess.Popen(["age", "-r", recipient], stdin=source, stdout=encrypted,
                                       stderr=subprocess.PIPE, env=command_environment())
            _, error = process.communicate()
            if process.returncode:
                detail = (error or b"").decode(errors="replace").strip()[-1000:]
                raise RuntimeError(f"age exited {process.returncode}: {detail}")
        os.replace(temporary, tar_path.with_suffix(tar_path.suffix + ".age"))
        return tar_path.with_suffix(tar_path.suffix + ".age")
    finally:
        try:
            temporary.unlink()
        except FileNotFoundError:
            pass


def meta_size(output: bytes) -> int | None:
    text = output.decode(errors="replace")
    for candidate in (text,):
        try:
            decoded = json.loads(candidate)
            if isinstance(decoded, dict):
                for key in ("size", "Size", "bytes", "Bytes", "file_size"):
                    if key in decoded:
                        return int(decoded[key])
        except (ValueError, TypeError):
            pass
    matches = re.findall(r"(?i)(?:size|bytes?|文件大小)\s*[:=：]?\s*([0-9]+)", text)
    return int(matches[-1]) if matches else None


def upload_one(config: Config, meta: Path) -> None:
    tar_path = package_tar(meta)
    if not tar_path.is_file():
        raise RuntimeError(f"missing package for {meta.name}")
    encrypted = encrypt_tar(config, tar_path)
    try:
        expected = encrypted.stat().st_size
        if config.RCLONE_REMOTE.strip():
            remote_file = f"{config.RCLONE_REMOTE.rstrip('/')}/{datetime.now().strftime('%Y-%m')}/{encrypted.name}"
            run_command(["rclone", "copyto", str(encrypted), remote_file])
            result = run_command(["rclone", "size", "--json", remote_file])
            try:
                actual = int(json.loads(result.stdout).get("bytes", -1))
            except (ValueError, TypeError, json.JSONDecodeError):
                actual = None
        else:
            remote_dir = f"{config.REMOTE_ROOT.rstrip('/')}/{datetime.now().strftime('%Y-%m')}"
            remote_file = f"{remote_dir}/{encrypted.name}"
            run_command([config.BAIDU_CLI, "upload", "-p", "1", "-l", "1", "--norapid",
                         "--policy", "overwrite", str(encrypted), remote_dir])
            result = run_command([config.BAIDU_CLI, "meta", remote_file])
            actual = meta_size(result.stdout)
        if actual != expected:
            raise RuntimeError(f"remote size mismatch for {remote_file}: {actual} != {expected}")
    finally:
        try:
            encrypted.unlink()
        except FileNotFoundError:
            pass
    if config.retention_seconds == 0:
        tar_path.unlink(missing_ok=True)
        meta.unlink(missing_ok=True)
    else:
        hot = config.root / "hot"
        hot.mkdir(parents=True, exist_ok=True)
        os.replace(tar_path, hot / tar_path.name)
        os.replace(meta, hot / meta.name)


def hot_files(config: Config) -> list[Path]:
    directory = config.root / "hot"
    return [path for path in directory.glob("corpus-*") if path.is_file()]


def hot_packages(config: Config) -> list[list[Path]]:
    packages: dict[str, list[Path]] = {}
    for path in hot_files(config):
        name = path.name
        if name.endswith(".meta.json"):
            name = name[:-len(".meta.json")]
        if name.endswith(".tar"):
            name = name[:-len(".tar")]
        packages.setdefault(name, []).append(path)
    return list(packages.values())


def hot_package_count(config: Config) -> int:
    return len(hot_packages(config))


def cleanup_hot(config: Config) -> None:
    packages = hot_packages(config)
    cutoff = time.time() - config.retention_seconds if config.retention_seconds else float("inf")
    active = []
    for package in packages:
        modified = max(path.stat().st_mtime for path in package)
        if config.retention_seconds == 0 or modified < cutoff:
            for path in package:
                path.unlink(missing_ok=True)
        else:
            active.append((modified, package))
    total = sum(path.stat().st_size for _, package in active for path in package)
    for _, package in sorted(active, key=lambda item: item[0]):
        if total <= config.max_hot_bytes:
            break
        total -= sum(path.stat().st_size for path in package)
        for path in package:
            path.unlink(missing_ok=True)


def status(config: Config) -> dict:
    ready = config.root / "ready"
    pending_meta = list(ready.glob("*.meta.json")) if ready.is_dir() else []
    pending_bytes = sum(meta.stat().st_size + package_tar(meta).stat().st_size
                        for meta in pending_meta if package_tar(meta).is_file())
    hot = hot_files(config)
    state = load_state(config)
    return {"pending": {"count": len(pending_meta), "bytes": pending_bytes},
            "hot": {"count": hot_package_count(config), "bytes": sum(path.stat().st_size for path in hot)},
            "last_upload_time": state.get("last_upload_time"),
            "last_error": state.get("last_error"),
            "consecutive_failures": state.get("consecutive_failures", 0)}


def process(config: Config) -> int:
    config.root.mkdir(parents=True, exist_ok=True)
    ready = config.root / "ready"
    ready.mkdir(parents=True, exist_ok=True)
    state = load_state(config)
    failures = 0
    last_error = None
    try:
        lock_path = config.root / ".lock"
        with lock_path.open("w") as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return 0
            for meta in sorted(ready.glob("*.meta.json")):
                try:
                    upload_one(config, meta)
                    state.update(last_upload_time=datetime.now(timezone.utc).isoformat(),
                                 last_error=None, consecutive_failures=0)
                except Exception as error:  # hot cleanup must always run
                    failures += 1
                    last_error = str(error)
                    state["consecutive_failures"] = state.get("consecutive_failures", 0) + 1
                    state["last_error"] = last_error
                    # Protect local disk before invoking an external notifier.
                    cleanup_hot(config)
                    notify(config, "error", f"corpus upload failed: {last_error}")
                finally:
                    cleanup_hot(config)
            cleanup_hot(config)
    finally:
        save_state(config, state)
    return 1 if failures else 0


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("command", nargs="?", choices=("run", "status"), default="run")
    parser.add_argument("--config", default=CONFIG_PATH)
    arguments = parser.parse_args(argv)
    config = read_config(arguments.config)
    if arguments.command == "status":
        print(json.dumps(status(config), ensure_ascii=False, sort_keys=True))
        return 0
    return process(config)


if __name__ == "__main__":
    sys.exit(main())
