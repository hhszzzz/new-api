#!/usr/bin/env python3
"""Host adapter for independent audit archives, encrypted imports and df alerts."""
import argparse
import datetime as dt
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid
from urllib.parse import parse_qsl, unquote, urlsplit

DEFAULTS = {
    "APP_CONTAINER": "newapi-app", "APP_BINARY": "/new-api",
    "DB_CONTAINER": "newapi-postgres", "DB_USER": "newapi", "DB_NAME": "newapi",
    "HOST_ROOT": "/opt/new-api/data/prompt-audit-maintenance",
    "CONTAINER_ROOT": "/data/prompt-audit-maintenance",
    "AGE_KEY": "/root/.config/age/keys.txt", "BAIDU_CLI": "/usr/local/bin/BaiduPCS-Go",
    "REMOTE_ROOT": "/ccs-backup/prompt-audit",
    "R2_LIFECYCLE_ONLY": "false",
    "LEGACY_REMOTE_ROOT": "/ccs-backup/prompt-audit",
    "NOTIFY": "/usr/local/bin/ccs-backup-notify.sh", "DISK_PATH": "/opt/new-api",
}
NAME = re.compile(r"^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,199}$")
LIMIT = 2 << 30
VOLUME_BYTES = 512 << 20
MAINTENANCE_FREE_BYTES = 768 << 20
DIAGNOSTIC_BYTES = 2048
SPACE_CHECK_BYTES = 64 << 20
HOST_LOCK_WAIT_SECONDS = 6 * 60 * 60
WINDOW_SECONDS = 900
WINDOW_ARCHIVE_BYTES = 512 << 20
PROXY_ENVIRONMENT = ("HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy")


def configuration():
    values = dict(DEFAULTS)
    path = Path(os.environ.get("PROMPT_AUDIT_HOST_CONFIG", "/etc/ccs-prompt-audit-storage.conf"))
    if path.exists():
        for line in path.read_text().splitlines():
            key, separator, value = line.partition("=")
            if separator and key.strip() in values:
                values[key.strip()] = value.strip().strip('"').strip("'")
    for key in values:
        values[key] = os.environ.get("PROMPT_AUDIT_"+key, values[key])
    return values


def write_json(path, value):
    path = Path(path)
    temporary = path.with_suffix(path.suffix+".tmp")
    with temporary.open("w") as file:
        os.chmod(temporary, 0o600)
        json.dump(value, file, ensure_ascii=False)
    temporary.replace(path)


def file_digest(path):
    digest = hashlib.sha256()
    with Path(path).open("rb") as file:
        for data in iter(lambda: file.read(1 << 20), b""):
            digest.update(data)
    return digest.hexdigest()


def diagnostic_text(output):
    if not output:
        return ""
    if isinstance(output, bytes):
        output = output.decode("utf-8", "replace")
    output = re.sub(r"(?i)(://[^:/@\s]+:)[^@\s]+@", r"\1[redacted]@", output)
    output = re.sub(
        r"(?im)\b(authorization|proxy-authorization|cookie|set-cookie)(\s*[=:]\s*)[^\r\n]*",
        r"\1\2[redacted]",
        output,
    )
    output = re.sub(
        r"(?i)\b(password|token|secret|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret)(\s*[=:]\s*)(?:(?:bearer|basic)\s+)?[^\s,;]+",
        r"\1\2[redacted]",
        output,
    )
    lines = [" ".join(line.split()) for line in output.splitlines() if line.strip()]
    return " | ".join(lines[-8:])[-DIAGNOSTIC_BYTES:]


def run(arguments, **kwargs):
    env = kwargs.setdefault("env", dict(os.environ, GOMAXPROCS="1", GOMEMLIMIT="256MiB"))
    program = Path(arguments[0]).name
    if program in ("BaiduPCS-Go", "ccs-prompt-audit-baidu"):
        for name in PROXY_ENVIRONMENT:
            env.pop(name, None)
    try:
        result = subprocess.run(arguments, capture_output=True, **kwargs)
    except subprocess.TimeoutExpired as error:
        timeout = kwargs.get("timeout")
        duration = f" after {timeout}s" if timeout else ""
        detail = diagnostic_text(error.stderr)
        suffix = ": "+detail if detail else ""
        raise RuntimeError(f"{program} timed out{duration}{suffix}") from error
    if result.returncode:
        detail = diagnostic_text(result.stderr)
        suffix = ": "+detail if detail else " (no stderr)"
        raise RuntimeError(f"{program} exited {result.returncode}{suffix}")
    return result.stdout


def audit_command(config, *arguments, input_stream=False):
    return maintenance_command(config, "cli", *arguments)


def maintenance_command(config, role, *arguments):
    root = Path(config["HOST_ROOT"])/"workers"
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    values = {key: config[key] for key in DEFAULTS}
    path = root/("worker-config-"+uuid.uuid4().hex+".json")
    write_json(path, values)
    return [sys.executable, str(Path(__file__).resolve()), "worker", "--role", role,
            "--worker-config", str(path), "--", *arguments]


def cleanup_workers(config, invocation=None, worker_name=None):
    root = Path(config["HOST_ROOT"])/"workers"
    if not root.exists():
        return
    for marker in root.glob("audit-worker-*.json"):
        if marker.is_symlink() or not re.fullmatch(r"audit-worker-[a-f0-9]{32}\.json", marker.name):
            continue
        record = json.loads(marker.read_text())
        name = marker.stem
        if worker_name and worker_name != name:
            continue
        if invocation:
            if record.get("invocation") != invocation:
                continue
        elif not worker_name and Path("/proc/"+str(record["pid"])).exists():
            continue
        inspected = subprocess.run(["docker", "inspect", name], capture_output=True, timeout=15)
        if inspected.returncode == 0:
            container = json.loads(inspected.stdout)[0]
            if (container["Config"].get("Labels") or {}).get("new-api.prompt-audit-worker") != name:
                continue
            subprocess.run(["docker", "rm", "-f", container["Id"]], check=True, timeout=20,
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        elif b"no such object" not in inspected.stderr.lower() and b"no such container" not in inspected.stderr.lower():
            raise RuntimeError("Docker worker inspection failed; cleanup marker retained")
        (root/(name+".env")).unlink(missing_ok=True)
        marker.unlink()
    for path in root.glob("worker-config-*.json"):
        if not path.is_symlink() and re.fullmatch(r"worker-config-[a-f0-9]{32}\.json", path.name) and time.time()-path.stat().st_mtime > 86400:
            path.unlink()


def maintenance_worker(config, role, arguments):
    app = json.loads(run(["docker", "inspect", config["APP_CONTAINER"]]))[0]
    database = json.loads(run(["docker", "inspect", config["DB_CONTAINER"]]))[0]
    networks = sorted(set(app["NetworkSettings"]["Networks"]) & set(database["NetworkSettings"]["Networks"]))
    if not networks:
        raise RuntimeError("the application and database have no shared maintenance network")
    environment = dict(item.split("=", 1) for item in app["Config"]["Env"] if "=" in item)
    values = {key: environment[key] for key in ("SQL_DSN", "SQLITE_PATH") if key in environment}
    image, memory, cpu, heap = app["Image"], "512m", "0.35", "256MiB"
    if role == "cli" and arguments[:1] == ["export"]:
        memory, cpu, heap = "1g", "0.75", "768MiB"
    entrypoint, command = "nice", ["-n", "15", config["APP_BINARY"], "prompt-audit", *arguments]
    if role == "pg-dump":
        dsn = environment.get("SQL_DSN", "")
        parsed = urlsplit(dsn)
        if parsed.scheme in ("postgres", "postgresql"):
            settings = dict(host=parsed.hostname or config["DB_CONTAINER"], port=str(parsed.port or 5432),
                            user=unquote(parsed.username or config["DB_USER"]),
                            password=unquote(parsed.password or ""), dbname=unquote(parsed.path.lstrip("/")))
            settings.update(parse_qsl(parsed.query))
        else:
            settings = dict(item.split("=", 1) for item in shlex.split(dsn) if "=" in item)
        if not settings.get("host") or not settings.get("dbname"):
            raise RuntimeError("the application PostgreSQL connection could not be identified")
        keys = {"host": "PGHOST", "hostaddr": "PGHOSTADDR", "port": "PGPORT", "user": "PGUSER",
                "password": "PGPASSWORD", "dbname": "PGDATABASE", "sslmode": "PGSSLMODE",
                "sslrootcert": "PGSSLROOTCERT", "sslcert": "PGSSLCERT", "sslkey": "PGSSLKEY",
                "sslcrl": "PGSSLCRL", "sslcrldir": "PGSSLCRLDIR", "channel_binding": "PGCHANNELBINDING",
                "ssl_min_protocol_version": "PGSSLMINPROTOCOLVERSION", "ssl_max_protocol_version": "PGSSLMAXPROTOCOLVERSION",
                "connect_timeout": "PGCONNECT_TIMEOUT", "target_session_attrs": "PGTARGETSESSIONATTRS",
                "options": "PGOPTIONS"}
        values = {keys[key]: value for key, value in settings.items() if key in keys}
        image, memory, entrypoint = database["Image"], "256m", "pg_dump"
        command = ["-Fc", "-Z", "1", "--no-owner", "--no-privileges", *arguments]
    if any("\n" in value or "\r" in value for value in values.values()):
        raise RuntimeError("maintenance environment contains an unsupported line break")
    root = Path(config["HOST_ROOT"])/"workers"
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    name = "audit-worker-"+uuid.uuid4().hex
    environment_file, marker = root/(name+".env"), root/(name+".json")
    with environment_file.open("w") as file:
        os.chmod(environment_file, 0o600)
        file.write("".join(key+"="+value+"\n" for key, value in values.items()))
    invocation = os.environ.get("INVOCATION_ID", "")
    write_json(marker, {"pid": os.getpid(), "invocation": invocation})
    arguments = ["docker", "run", "--log-driver", "none", "--name", name,
                 "--label", "new-api.prompt-audit-worker="+name, "--cpus", cpu,
                 "--memory", memory, "--memory-swap", memory, "--network", networks[0],
                 "--env-file", str(environment_file), "-e", "GOMAXPROCS=1", "-e", "GOMEMLIMIT="+heap]
    if role == "cli":
        arguments.append("-i")
    for mount in app.get("Mounts", []):
        if mount["Type"] not in ("bind", "volume"):
            continue
        source = mount["Name"] if mount["Type"] == "volume" else mount["Source"]
        mode = "rw" if role == "cli" and mount.get("RW", False) else "ro"
        arguments.extend(["--volume", source+":"+mount["Destination"]+":"+mode])
    arguments.extend(["--entrypoint", entrypoint, image, *command])

    def interrupted(signum, frame):
        raise SystemExit(128+signum)

    previous = {sig: signal.signal(sig, interrupted) for sig in (signal.SIGTERM, signal.SIGINT)}
    process = None
    status = None
    try:
        process = subprocess.Popen(arguments)
        status = process.wait()
        if status:
            state = json.loads(run(["docker", "inspect", "--format", "{{json .State}}", name]))
            raise RuntimeError(f"maintenance {role} worker exited {status}; OOMKilled={bool(state.get('OOMKilled'))}")
    finally:
        if process is not None and process.poll() is None:
            process.terminate()
            try:
                process.wait(timeout=10)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()
        cleanup_workers(config, worker_name=name)
        for sig, handler in previous.items():
            signal.signal(sig, handler)


def cli(config, *arguments):
    output = run(audit_command(config, *arguments))
    for line in reversed(output.decode("utf-8", "replace").splitlines()):
        try:
            return json.loads(line)
        except ValueError:
            pass
    raise RuntimeError("invalid maintenance response")


def container_path(config, path):
    relative = Path(path).relative_to(config["HOST_ROOT"])
    return str(Path(config["CONTAINER_ROOT"])/relative)


def notify(config, level, message):
    if Path(config["NOTIFY"]).is_file():
        subprocess.run([config["NOTIFY"], level, message], check=False, timeout=25, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def remote_expiry_managed(config):
    if config.get("R2_LIFECYCLE_ONLY", "false").strip().lower() not in ("1", "true", "yes", "on"):
        return False
    if not config.get("REMOTE_ROOT", "").startswith("r2:"):
        raise RuntimeError("R2_LIFECYCLE_ONLY requires an R2 REMOTE_ROOT")
    return True


def remote_download(config, remote, directory, name, size, checksum):
    roots = (config["REMOTE_ROOT"], config.get("LEGACY_REMOTE_ROOT", ""))
    if not NAME.fullmatch(name) or not any(root and remote == root.rstrip("/")+"/"+name for root in roots):
        raise RuntimeError("invalid archive remote path")
    if remote.startswith("r2:"):
        destination = Path(directory)/name
        last_error = None
        for attempt in range(3):
            try:
                run(["rclone", "copyto", remote, str(destination), "--retries", "3", "--low-level-retries", "10"],
                    timeout=max(900, size//(2 << 20)+900))
                if destination.is_file() and destination.stat().st_size == size and file_digest(destination) == checksum:
                    return destination
                last_error = RuntimeError("R2 archive volume size or checksum did not match")
            except (RuntimeError, subprocess.SubprocessError) as error:
                last_error = error
            destination.unlink(missing_ok=True)
            if attempt < 2:
                time.sleep(2*(attempt+1))
        detail = ": "+str(last_error) if last_error else ""
        raise RuntimeError("R2 volume verification failed after three attempts"+detail)

    # The client can return success when metadata lookup queued no downloads.
    # Each retry gets a fresh directory so an incomplete file cannot be skipped.
    last_error = None
    for attempt in range(3):
        with tempfile.TemporaryDirectory(prefix="download-", dir=directory) as work:
            try:
                run([config["BAIDU_CLI"], "download", "-p", "1", "-l", "1", "--saveto", work, "--retry", "2", remote], timeout=max(900, size//(2 << 20)+900))
                matches = list(Path(work).rglob(name))
                if len(matches) == 1 and matches[0].stat().st_size == size and file_digest(matches[0]) == checksum:
                    destination = Path(directory)/name
                    matches[0].replace(destination)
                    return destination
                last_error = RuntimeError("downloaded remote volume size or checksum did not match")
            except (RuntimeError, subprocess.SubprocessError) as error:
                last_error = error
        if attempt < 2:
            time.sleep(2*(attempt+1))
    detail = ": "+str(last_error) if last_error else ""
    raise RuntimeError("remote volume verification failed after three attempts"+detail)


def upload_verified(config, path, remote, remote_first=False):
    size, checksum = path.stat().st_size, file_digest(path)
    last_error = None
    for attempt in range(3):
        if remote_first:
            try:
                with tempfile.TemporaryDirectory(prefix="verify-", dir=path.parent) as directory:
                    remote_download(config, remote, directory, path.name, size, checksum)
                return {"name": path.name, "bytes": size, "sha256": checksum, "remote_path": remote}
            except (RuntimeError, subprocess.SubprocessError) as error:
                last_error = error

        try:
            if remote.startswith("r2:"):
                run(["rclone", "copyto", str(path), remote, "--retries", "3", "--low-level-retries", "10"],
                    timeout=max(900, size//(2 << 20)+900))
            else:
                run([config["BAIDU_CLI"], "upload", "-p", "1", "-l", "1", "--norapid", "--policy", "overwrite", str(path), remote.rsplit("/", 1)[0]+"/"], timeout=max(900, size//(2 << 20)+900))
        except (RuntimeError, subprocess.SubprocessError) as error:
            # A timed-out final response can follow a committed remote upload.
            # Only downloading the expected bytes can prove it completed.
            last_error = error
        try:
            with tempfile.TemporaryDirectory(prefix="verify-", dir=path.parent) as directory:
                remote_download(config, remote, directory, path.name, size, checksum)
            return {"name": path.name, "bytes": size, "sha256": checksum, "remote_path": remote}
        except (RuntimeError, subprocess.SubprocessError) as error:
            last_error = error
            if attempt < 2:
                time.sleep(5*(attempt+1))
    detail = ": "+str(last_error) if last_error else ""
    raise RuntimeError("remote volume verification failed after three upload attempts"+detail)


def decrypt_process(config, paths):
    source = subprocess.Popen(["cat", *map(str, paths)], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    decrypt = subprocess.Popen(["age", "-d", "-i", config["AGE_KEY"]], stdin=source.stdout, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    source.stdout.close()
    return source, decrypt


def import_encrypted(config, paths, expected_digest, content_only=False, archive_id=""):
    # Validate the entire age stream before any viewing-cache transaction can
    # commit. No decrypted archive is written to disk, even for large day packs.
    source, decrypt = decrypt_process(config, paths)
    digest = hashlib.sha256()
    for data in iter(lambda: decrypt.stdout.read(1 << 20), b""):
        digest.update(data)
    decrypt.stdout.close()
    decrypt_status, source_status = decrypt.wait(), source.wait()
    if decrypt_status or source_status or digest.hexdigest() != expected_digest:
        raise RuntimeError("encrypted archive integrity check failed")
    source, decrypt = decrypt_process(config, paths)
    with tempfile.TemporaryFile() as output:
        arguments = ["import"]
        if content_only:
            if not re.fullmatch(r"[a-f0-9]{32}", archive_id) or not re.fullmatch(r"[a-f0-9]{64}", expected_digest):
                raise RuntimeError("content-only import requires a verified archive identity")
            arguments.extend(["--content-only", "--id", archive_id, "--digest", expected_digest])
        arguments.append("/dev/stdin")
        imported = subprocess.run(audit_command(config, *arguments, input_stream=True), stdin=decrypt.stdout, stdout=output, stderr=output)
        decrypt.stdout.close()
        if imported.returncode:
            if decrypt.poll() is None:
                decrypt.kill()
            if source.poll() is None:
                source.kill()
        decrypt_status, source_status = decrypt.wait(), source.wait()
        if imported.returncode or decrypt_status or source_status:
            output.seek(0, os.SEEK_END)
            output.seek(max(0, output.tell()-DIAGNOSTIC_BYTES*4))
            detail = diagnostic_text(output.read())
            suffix = ": "+detail if detail else ""
            raise RuntimeError("archive import rejected"+suffix)


def replenish_previous_packages(config, work):
    for item in cli(config, "needed"):
        paths = []
        with tempfile.TemporaryDirectory(prefix="previous-", dir=work) as directory:
            for volume in item["volumes"]:
                paths.append(remote_download(config, volume["remote_path"], directory, volume["name"], volume["bytes"], volume["sha256"]))
            import_encrypted(config, paths, item["archive"]["digest"], content_only=True, archive_id=item["archive"]["id"])


def resume_archive(config, work, resume, stage=None, remote_first=False):
    archive = resume.get("archive") or {}
    archive_id, digest = archive.get("id", ""), archive.get("digest", "")
    manifest_name = resume.get("manifest_name", "")
    volumes = resume.get("volumes") or []
    if not re.fullmatch(r"[a-f0-9]{32}", archive_id) or not re.fullmatch(r"[a-f0-9]{64}", digest):
        raise RuntimeError("resume state has an invalid archive identity")
    if not NAME.fullmatch(manifest_name) or not manifest_name.endswith(".volumes.json") or not volumes:
        raise RuntimeError("resume state has an invalid volume manifest")

    proofs = []
    for entry in volumes:
        name, size, checksum = entry.get("name", ""), entry.get("bytes", 0), entry.get("sha256", "")
        if not NAME.fullmatch(name) or not re.fullmatch(r"[a-f0-9]{64}", checksum) or not isinstance(size, int) or size <= 0:
            raise RuntimeError("resume state has an invalid encrypted volume")
        remote = config["REMOTE_ROOT"].rstrip("/")+"/"+name
        path = Path(work)/name
        if path.is_file() and not path.is_symlink():
            if path.stat().st_size != size or file_digest(path) != checksum:
                raise RuntimeError("saved encrypted volume failed its local checksum")
            proof = upload_verified(config, path, remote, remote_first=remote_first)
        else:
            with tempfile.TemporaryDirectory(prefix="resume-", dir=work) as directory:
                remote_download(config, remote, directory, name, size, checksum)
            proof = {"name": name, "bytes": size, "sha256": checksum, "remote_path": remote}
        proofs.append(proof)

    descriptor = {"format": 1, "archive": archive, "volumes": proofs}
    manifest = Path(work)/manifest_name
    write_json(manifest, descriptor)
    manifest_remote = config["REMOTE_ROOT"].rstrip("/")+"/"+manifest_name
    manifest_proof = upload_verified(config, manifest, manifest_remote, remote_first=remote_first)
    verified_volumes = Path(work)/"verified-volumes.json"
    write_json(verified_volumes, proofs)
    if resume.get("acknowledge", True):
        cli(config, "verify", "--id", archive_id, "--digest", digest,
            "--volumes", container_path(config, verified_volumes))
    if stage:
        shutil.copy2(manifest, Path(stage)/"prompt-audit-day.json")
    shutil.rmtree(work)
    return {"archive": archive_id, "volumes": len(proofs), "recovery_complete": True,
            "acknowledged": bool(resume.get("acknowledge", True)), "manifest": manifest_proof}


def resume_pending_archives(config):
    root = Path(config["HOST_ROOT"])
    pending = [path for path in sorted(root.glob("export-*"))
               if path.is_dir() and not path.is_symlink()
               and re.fullmatch(r"export-[a-f0-9]{32}", path.name)
               and (path/"resume.json").is_file() and not (path/"resume.json").is_symlink()]
    if not pending:
        return
    catalog = cli(config, "archives")
    known = {item["archive"]["id"]: item["archive"] for item in catalog
             if isinstance(item, dict) and isinstance(item.get("archive"), dict) and item["archive"].get("id")}
    for work in pending:
        resume_path = work/"resume.json"
        resume = json.loads(resume_path.read_text())
        archive_id = (resume.get("archive") or {}).get("id", "")
        archived = known.get(archive_id)
        # The list contains only the newest 400 archives. An older pending
        # archive is still checked by the transactional verify command below.
        if archived and archived.get("digest") != (resume.get("archive") or {}).get("digest"):
            raise RuntimeError(f"resumable archive {archive_id} no longer matches the catalog; encrypted files retained")
        if archived and archived.get("status") == "verified":
            shutil.rmtree(work)
            continue
        try:
            print(f"resuming verified upload for prompt audit archive {archive_id}", flush=True)
            resume_archive(config, work, resume, remote_first=True)
        except Exception as error:
            resume["updated_at"] = int(time.time())
            resume["last_error"] = diagnostic_text(str(error))
            write_json(resume_path, resume)
            raise


def export_log_tail(path):
    try:
        with Path(path).open("rb") as file:
            file.seek(0, os.SEEK_END)
            file.seek(max(0, file.tell()-DIAGNOSTIC_BYTES))
            return diagnostic_text(file.read())
    except OSError:
        return ""


def archive_window(config, created_from, created_before):
    root = Path(config["HOST_ROOT"])
    work = root/("export-"+uuid.uuid4().hex)
    work.mkdir(mode=0o700)
    archive_path, log_path = work/"archive.tar.zst", work/"export.log"
    exporter = encrypt = None
    split = False
    try:
        if shutil.disk_usage(root).free < (1536 << 20):
            raise RuntimeError("insufficient disk headroom for a prompt audit window")
        day = dt.datetime.fromtimestamp(created_from, dt.timezone(dt.timedelta(hours=8))).strftime("%Y-%m-%d")
        with log_path.open("wb") as output:
            os.chmod(log_path, 0o600)
            exporter = subprocess.Popen(audit_command(config, "export", "--out", container_path(config, archive_path),
                                        "--day", day, "--created-from", str(created_from), "--created-before", str(created_before)),
                                        stdout=output, stderr=output)
            while exporter.poll() is None:
                if shutil.disk_usage(root).free < (1536 << 20):
                    raise RuntimeError("prompt audit window stopped before disk headroom was exhausted")
                if archive_path.exists() and archive_path.stat().st_size > WINDOW_ARCHIVE_BYTES:
                    split = True
                    break
                time.sleep(1)
        if not split:
            if exporter.returncode:
                raise RuntimeError("prompt audit window export failed: "+export_log_tail(log_path))
            archive = None
            for line in reversed(log_path.read_text(errors="replace").splitlines()):
                try:
                    value = json.loads(line)
                    if isinstance(value, dict) and value.get("id"):
                        archive = value
                        break
                except ValueError:
                    continue
            if not archive or not archive_path.is_file():
                raise RuntimeError("prompt audit window returned no archive catalog entry")
            if archive.get("record_count", 0) == 0:
                return {"status": "unchanged", "records": 0}
            split = archive_path.stat().st_size > WINDOW_ARCHIVE_BYTES
        if not split:
            if file_digest(archive_path) != archive.get("digest") or archive_path.stat().st_size != archive.get("bytes"):
                raise RuntimeError("prompt audit window failed its local archive checksum")
            prefix = "audit-"+day+"-window-"+str(created_from)+"-"+uuid.uuid4().hex
            recipient = run(["age-keygen", "-y", config["AGE_KEY"]], timeout=30).decode().strip()
            volumes = []
            with archive_path.open("rb") as source:
                encrypt = subprocess.Popen(["age", "-r", recipient], stdin=source, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                for number in range(1, 10001):
                    part = work/(prefix+f".tar.zst.age.part-{number:06d}")
                    count = 0
                    with part.open("wb") as output:
                        os.chmod(part, 0o600)
                        while count < VOLUME_BYTES:
                            data = encrypt.stdout.read(min(1 << 16, VOLUME_BYTES-count))
                            if not data:
                                break
                            output.write(data)
                            count += len(data)
                            if shutil.disk_usage(root).free < (1536 << 20):
                                raise RuntimeError("insufficient disk headroom to encrypt prompt audit window")
                    if count == 0:
                        part.unlink()
                        break
                    volumes.append({"name": part.name, "bytes": count, "sha256": file_digest(part)})
                    if count < VOLUME_BYTES:
                        break
                encrypt.stdout.close()
                if encrypt.wait():
                    raise RuntimeError("prompt audit window encryption failed")
            if not volumes:
                raise RuntimeError("prompt audit window produced no encrypted volumes")
            archive_path.unlink()
            resume = {"format": 1, "archive": archive, "manifest_name": prefix+".volumes.json", "volumes": volumes,
                      "acknowledge": True, "created_at": int(time.time()), "updated_at": int(time.time())}
            write_json(work/"resume.json", resume)
            result = resume_archive(config, work, resume)
            if not result.get("acknowledged"):
                raise RuntimeError("prompt audit window was not acknowledged after remote verification")
            return {"status": "verified", "archive": archive["id"], "records": archive["record_count"],
                    "bytes": sum(volume["bytes"] for volume in volumes)}
    finally:
        if encrypt is not None and encrypt.poll() is None:
            encrypt.kill()
            encrypt.wait()
        if exporter is not None and exporter.poll() is None:
            exporter.terminate()
            try:
                exporter.wait(timeout=15)
            except subprocess.TimeoutExpired:
                exporter.kill()
                exporter.wait()
        cleanup_workers(config)
        if work.exists() and not (work/"resume.json").exists():
            shutil.rmtree(work)
    if created_before-created_from <= 1:
        raise RuntimeError(f"prompt audit window {created_from}-{created_before} exceeds its safe size limit; original bodies retained")
    middle = (created_from+created_before)//2
    first = archive_window(config, created_from, middle)
    second = archive_window(config, middle, created_before)
    return {"status": "split", "records": first["records"]+second["records"], "children": [first, second]}


def archive_windows(config, window_seconds=WINDOW_SECONDS):
    cutoff = int(time.time())
    # This host adapter targets the PostgreSQL deployment. Export checks the
    # current fingerprint in every window, including changes to older events.
    query = ("SELECT (created_at/"+str(window_seconds)+")*"+str(window_seconds)+", count(*) "
             "FROM prompt_audits WHERE content_manifest IS NOT NULL AND content_manifest <> '' "
             "AND (archived_digest = '' OR updated_at > archived_at) "
             "AND created_at < "+str(cutoff)+" GROUP BY 1 ORDER BY 1")
    output = run(["docker", "exec", config["DB_CONTAINER"], "psql", "-X", "-v", "ON_ERROR_STOP=1", "-qAt",
                  "-U", config["DB_USER"], "-d", config["DB_NAME"], "-F", "|", "-c", query], timeout=60)
    windows = []
    for line in output.decode().splitlines():
        start, separator, count = line.partition("|")
        if not separator or not start.isdecimal() or not count.isdecimal():
            raise RuntimeError("invalid prompt audit archive window plan")
        windows.append(int(start))
    print(json.dumps({"phase": "window-archives", "windows": len(windows), "cutoff": cutoff}), flush=True)
    total = 0
    for index, start in enumerate(windows, 1):
        result = archive_window(config, start, min(start+window_seconds, cutoff))
        total += result["records"]
        print(json.dumps({"phase": "window-archive", "index": index, "total": len(windows), "from": start,
                          "before": min(start+window_seconds, cutoff), **result}), flush=True)
    return {"windows": len(windows), "records": total, "cutoff": cutoff}


def backup(config, stage, defer_cleanup=False, archive_only=False, window_seconds=WINDOW_SECONDS):
    root = Path(config["HOST_ROOT"])
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    resume_pending_archives(config)
    with tempfile.TemporaryDirectory(prefix="previous-", dir=root) as work:
        replenish_previous_packages(config, work)
    if defer_cleanup:
        result = backup_snapshot(config, stage, defer_cleanup, archive_only)
    else:
        lifecycle_managed = remote_expiry_managed(config)
        windows = archive_windows(config, window_seconds)
        if archive_only:
            result = {"recovery_complete": True, **windows}
        else:
            print(json.dumps({"phase": "consistent-database-snapshot"}), flush=True)
            result = backup_snapshot(config, stage)
        if lifecycle_managed:
            print(json.dumps({"phase": "r2-lifecycle-managed-remote-expiry"}), flush=True)
        print(json.dumps({"phase": "verified-body-cleanup"}), flush=True)
        cleanup = cli(config, "cleanup", "--batch", "500")
        verify_prompt_audit_content_integrity(config)
        result["cleanup"] = cleanup
        if lifecycle_managed:
            result["remote_expiry"] = "r2-lifecycle"
    print(json.dumps(result), flush=True)
    return result


def backup_snapshot(config, stage, defer_cleanup=False, archive_only=False):
    root = Path(config["HOST_ROOT"])
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    work = root/("export-"+uuid.uuid4().hex)
    work.mkdir(mode=0o700)
    release, state, fifo = work/"release", work/"snapshot.json", work/"archive.pipe"
    exporter = encrypt = None
    failure_detail = None
    try:
        if shutil.disk_usage(root).free < (1536 << 20):
            raise RuntimeError("insufficient space for a verified prompt audit archive volume")
        os.mkfifo(fifo, 0o600)
        day = dt.datetime.now(dt.timezone(dt.timedelta(hours=8))).strftime("%Y-%m-%d")
        prefix = "audit-"+day+"-"+uuid.uuid4().hex
        recipient = run(["age-keygen", "-y", config["AGE_KEY"]]).decode().strip()
        with (work/"export.log").open("wb") as export_log:
            pipe_fd = os.open(fifo, os.O_RDONLY | os.O_NONBLOCK)
            exporter = subprocess.Popen(audit_command(config, "export", "--out", container_path(config, fifo), "--day", day, "--snapshot-state", container_path(config, state), "--release-file", container_path(config, release)), stdout=export_log, stderr=export_log)
            deadline = time.monotonic()+120
            while not state.exists():
                if exporter.poll() is not None or time.monotonic() > deadline:
                    os.close(pipe_fd)
                    raise RuntimeError("archive exporter could not open its database snapshot")
                time.sleep(0.1)
            os.set_blocking(pipe_fd, True)
            with os.fdopen(pipe_fd, "rb") as source:
                encrypt = subprocess.Popen(["age", "-r", recipient], stdin=source, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                volumes = []
                total_bytes = 0
                for number in range(1, 10001):
                    path = work/(prefix+f".tar.zst.age.part-{number:06d}")
                    count = 0
                    last_space_check = 0
                    with path.open("wb") as file:
                        os.chmod(path, 0o600)
                        while count < VOLUME_BYTES:
                            data = encrypt.stdout.read(min(1 << 16, VOLUME_BYTES-count))
                            if not data:
                                break
                            file.write(data); count += len(data)
                            if count-last_space_check >= SPACE_CHECK_BYTES:
                                if shutil.disk_usage(root).free < (1536 << 20):
                                    raise RuntimeError("insufficient disk headroom to stage encrypted archive parts; original bodies retained")
                                last_space_check = count
                    if not count:
                        path.unlink(); break
                    total_bytes += count
                    if total_bytes > LIMIT:
                        raise RuntimeError("snapshot delta exceeds 2 GiB; retry bounded window archives before the database snapshot")
                    if shutil.disk_usage(root).free < (1536 << 20):
                        raise RuntimeError("insufficient disk headroom to stage encrypted archive parts; original bodies retained")
                    volumes.append({"name": path.name, "bytes": count, "sha256": file_digest(path)})
                    if count < VOLUME_BYTES:
                        break
                encrypt.stdout.close()
                if encrypt.wait():
                    raise RuntimeError("archive encryption failed")
            deadline = time.monotonic()+120
            snapshot = json.loads(state.read_text())
            while snapshot["status"] == "writing" and exporter.poll() is None and time.monotonic() < deadline:
                time.sleep(0.1)
                snapshot = json.loads(state.read_text())
            if snapshot["status"] != "ready" or not snapshot["recovery_complete"] or not snapshot["snapshot"]:
                raise RuntimeError("archive recovery coverage is incomplete")
            if not archive_only:
                exclusions = ["--exclude-table-data="+table for table in snapshot["exclude_table_data"]]
                dump = Path(stage)/"newapi-postgres.dump"
                with dump.open("wb") as file:
                    os.chmod(dump, 0o600)
                    result = subprocess.run(maintenance_command(config, "pg-dump", "--snapshot="+snapshot["snapshot"], *exclusions), stdout=file, stderr=subprocess.DEVNULL)
                if result.returncode or not dump.stat().st_size:
                    raise RuntimeError("consistent database snapshot backup failed")
            release.touch(mode=0o600)
            if exporter.wait(timeout=60):
                raise RuntimeError("archive catalog could not be recorded")
        for name in ("snapshot.json", "release", "export.log", "archive.pipe"):
            (work/name).unlink(missing_ok=True)
        resume = {"format": 1, "archive": snapshot["archive"], "manifest_name": prefix+".volumes.json",
                  "volumes": volumes, "acknowledge": not defer_cleanup,
                  "created_at": int(time.time()), "updated_at": int(time.time())}
        write_json(work/"resume.json", resume)
        result = resume_archive(config, work, resume, stage)
        result.pop("manifest", None)
        return result
    except Exception as error:
        failure_detail = str(error)
        detail = export_log_tail(work/"export.log")
        if detail:
            raise RuntimeError(f"{error}; exporter: {detail}") from error
        raise
    finally:
        if work.exists() and exporter is not None and exporter.poll() is None:
            release.touch(mode=0o600)
        if encrypt and encrypt.poll() is None:
            encrypt.kill(); encrypt.wait()
        if exporter and exporter.poll() is None:
            try:
                exporter.wait(timeout=10)
            except subprocess.TimeoutExpired:
                exporter.terminate()
                try:
                    exporter.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    exporter.kill(); exporter.wait()
        cleanup_workers(config)
        resume_path = work/"resume.json"
        if work.exists() and (not resume_path.is_file() or resume_path.is_symlink()):
            if failure_detail and (work/"export.log").exists():
                write_json(work/"failure.json", {"error": failure_detail, "created_at": int(time.time())})
                for part in work.glob("*.tar.zst.age.part-*"):
                    part.unlink(missing_ok=True)
                (work/"release").unlink(missing_ok=True)
                (work/"archive.pipe").unlink(missing_ok=True)
            else:
                shutil.rmtree(work)


def import_jobs(config):
    root = Path(config["HOST_ROOT"])/"imports"
    root.mkdir(parents=True, exist_ok=True, mode=0o700)
    now = time.time()
    upload_lock = root/".uploading"
    if upload_lock.exists() and now-upload_lock.stat().st_mtime > 86400:
        shutil.rmtree(upload_lock)
    for directory in sorted(root.iterdir()):
        if not directory.is_dir() or directory.name.startswith("."):
            continue
        ready, status = directory/"ready.json", directory/"status.json"
        if not ready.exists():
            if now-directory.stat().st_mtime > 86400:
                shutil.rmtree(directory)
            continue
        if status.exists():
            previous = json.loads(status.read_text())
            if previous.get("status") in ("done", "failed"):
                if now-status.stat().st_mtime > 86400:
                    shutil.rmtree(directory)
                continue
            if now-directory.stat().st_mtime > 86400:
                shutil.rmtree(directory)
                continue
        job = json.loads(ready.read_text())
        job["status"] = "running"; write_json(status, job)
        try:
            files = {entry["name"]: entry for entry in job["files"]}
            manifests = [name for name in files if name.endswith(".volumes.json")]
            if not manifests:
                raise RuntimeError("the downloaded volume manifest is required")
            total = sum(entry["bytes"] for entry in files.values())
            if total > LIMIT:
                raise RuntimeError("archive upload exceeds 2 GiB")
            for name, entry in files.items():
                path = directory/name
                if not NAME.fullmatch(name) or path.is_symlink() or path.stat().st_size != entry["bytes"] or file_digest(path) != entry["sha256"]:
                    raise RuntimeError("uploaded archive checksum mismatch")
            used = set(manifests)
            packages = []
            for name in manifests:
                if files[name]["bytes"] > 1 << 20:
                    raise RuntimeError("invalid volume manifest")
                descriptor = json.loads((directory/name).read_text())
                if descriptor.get("format") != 1 or not descriptor.get("volumes"):
                    raise RuntimeError("invalid volume manifest")
                paths = []
                for volume in descriptor["volumes"]:
                    entry = files.get(volume["name"])
                    if not entry or entry["bytes"] != volume["bytes"] or entry["sha256"] != volume["sha256"]:
                        raise RuntimeError("missing or damaged archive volume")
                    paths.append(directory/volume["name"]); used.add(volume["name"])
                packages.append((paths, descriptor["archive"]["digest"]))
            if used != set(files):
                raise RuntimeError("unrecognized extra archive files")
            for paths, digest in packages:
                import_encrypted(config, paths, digest)
            job["status"] = "done"
        except (OSError, ValueError, KeyError, RuntimeError, subprocess.SubprocessError) as error:
            job["status"], job["message"] = "failed", str(error)
        write_json(status, job)
        for entry in job["files"]:
            if NAME.fullmatch(entry["name"]):
                (directory/entry["name"]).unlink(missing_ok=True)


def disk_alert_decision(state, usage, now):
    # Warn at 80% because the scheduled backup requires substantial staging
    # headroom. Raise a second alert at 92% if the disk keeps filling.
    if usage < 80:
        state["armed"] = True
        state["tier"] = 0
    tier = 2 if usage >= 92 else 1 if usage >= 80 else 0
    if tier > state.get("tier", 0) or (tier and now-state.get("last_alert", 0) >= 86400):
        state["armed"], state["tier"], state["last_alert"] = False, tier, now
        return tier
    return 0


def disk_check(config):
    root = Path(config["HOST_ROOT"]); root.mkdir(parents=True, exist_ok=True, mode=0o700)
    state_path = root/"disk-alert.json"
    state = json.loads(state_path.read_text()) if state_path.exists() else {"armed": True}
    lines = run(["df", "-P", "-B1", config["DISK_PATH"]]).decode().splitlines()
    columns = lines[-1].split(); usage, available = int(columns[-2].rstrip("%")), int(columns[3])
    now = int(time.time())
    detail = "正文统计暂不可用；归档积压暂不可用"
    try:
        stats = cli(config, "stats-lite")
        body = stats["stored_bytes"]+stats["legacy_bytes"]
        previous = state.get("sample", {"time": now, "body": body})
        growth = max(0, body-previous["body"])*86400/max(1, now-previous["time"])
        state["sample"] = {"time": now, "body": body}
        detail = f"正文逻辑占用 {body/(1<<30):.2f} GiB；近期增长约 {growth/(1<<30):.2f} GiB/天；待归档 {stats['archive_backlog']} 条"
    except (RuntimeError, KeyError, ValueError, subprocess.SubprocessError):
        pass
    tier = disk_alert_decision(state, usage, now)
    if tier == 2:
        notify(config, "fail", f"New-API 磁盘使用率 {usage}%（严重）：剩余 {available/(1<<30):.2f} GiB；{detail}")
    elif tier == 1:
        notify(config, "warn", f"New-API 磁盘使用率 {usage}%（备份余量即将不足）：剩余 {available/(1<<30):.2f} GiB；{detail}")
    write_json(state_path, state)


def verify_prompt_audit_content_integrity(config):
    query = "SELECT count(*) FROM prompt_audit_contents WHERE data IS NULL AND ref_count > 0"
    output = run([
        "docker", "exec", config["DB_CONTAINER"], "psql", "-X", "-v", "ON_ERROR_STOP=1",
        "-qAt", "-U", config["DB_USER"], "-d", config["DB_NAME"], "-c", query,
    ]).decode("utf-8", "replace").strip()
    try:
        missing = int(output)
    except ValueError as error:
        raise RuntimeError("prompt audit content integrity check returned an invalid count") from error
    if missing:
        raise RuntimeError(f"prompt audit storage has {missing} referenced content blocks with missing bodies; restore a verified archive before maintenance")


def maintenance_resources_available():
    memory = Path("/proc/meminfo")
    if memory.exists():
        for line in memory.read_text().splitlines():
            if line.startswith("MemAvailable:") and int(line.split()[1])*1024 < MAINTENANCE_FREE_BYTES:
                return False
    return os.getloadavg()[0] < max(1, os.cpu_count() or 1)*1.5


def acquire_host_lock(host_lock, wait_seconds):
    # Maintenance jobs wait instead of reporting success after skipping work.
    deadline = time.monotonic()+wait_seconds
    waiting = False
    while True:
        try:
            fcntl.flock(host_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            return
        except BlockingIOError:
            if time.monotonic() >= deadline:
                raise
            if not waiting:
                print(f"prompt-audit {Path(host_lock.name).name} is busy; waiting", file=sys.stderr, flush=True)
                waiting = True
            time.sleep(5)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("command", choices=["backup", "import-jobs", "disk-check", "stats", "cleanup", "compact-manifests", "worker", "cleanup-workers", "database-backup"])
    parser.add_argument("--stage")
    parser.add_argument("--defer-cleanup", action="store_true", help="retain local bodies while validating the initial recovery backup")
    parser.add_argument("--archive-only", action="store_true", help="upload a verified prompt audit archive without a full database dump")
    parser.add_argument("--window-seconds", type=int, default=WINDOW_SECONDS, help="creation window size for independently verified archives")
    parser.add_argument("--host-lock-fd", type=int, help="backup lock descriptor inherited from the full-server backup")
    parser.add_argument("--role", choices=["cli", "pg-dump"])
    parser.add_argument("--worker-config")
    args, arguments = parser.parse_known_args()
    if args.archive_only and args.command != "backup":
        parser.error("--archive-only requires backup")
    if args.host_lock_fd is not None and args.command != "backup":
        parser.error("--host-lock-fd requires backup")
    if not 60 <= args.window_seconds <= 3600:
        parser.error("--window-seconds must be between 60 and 3600")
    config = configuration()
    if args.command == "worker" and args.worker_config:
        values = json.loads(Path(args.worker_config).read_text())
        config.update({key: value for key, value in values.items() if key in DEFAULTS})
    root = Path(config["HOST_ROOT"]); root.mkdir(parents=True, exist_ok=True, mode=0o700)
    if args.command == "worker":
        if not args.role:
            parser.error("worker requires --role")
        try:
            maintenance_worker(config, args.role, arguments[1:] if arguments[:1] == ["--"] else arguments)
        finally:
            if args.worker_config:
                Path(args.worker_config).unlink(missing_ok=True)
        return
    if arguments:
        parser.error("unexpected maintenance arguments")
    if args.command == "cleanup-workers":
        cleanup_workers(config, os.environ.get("INVOCATION_ID") or None)
        return
    cleanup_workers(config)
    if args.command == "database-backup":
        if not args.stage:
            parser.error("database-backup requires --stage")
        path = Path(args.stage)/"newapi-postgres.dump"
        if not maintenance_resources_available() or shutil.disk_usage(root).free < 1536 << 20:
            raise RuntimeError("full database backup requires host headroom")
        process = None
        try:
            with path.open("wb") as file:
                os.chmod(path, 0o600)
                process = subprocess.Popen(maintenance_command(config, "pg-dump"), stdout=file, stderr=subprocess.DEVNULL)
                while process.poll() is None:
                    if shutil.disk_usage(root).free < 1536 << 20:
                        raise RuntimeError("full database backup stopped before disk headroom was exhausted")
                    time.sleep(1)
            if process.returncode or not path.stat().st_size:
                raise RuntimeError("bounded full database backup failed")
            if shutil.disk_usage(root).free < path.stat().st_size+(1536 << 20):
                raise RuntimeError("insufficient space to encrypt the complete core backup")
        finally:
            if process is not None and process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill(); process.wait()
            cleanup_workers(config)
        return
    # Backup and viewing imports share one heavy-task lock; disk alerts still run.
    task_lock_names = {"disk-check": "disk-check.lock", "stats": "stats.lock"}
    lock_name = task_lock_names.get(args.command, "body-maintenance.lock")
    with (root/lock_name).open("w") as lock, (root/"host-backup.lock").open("w") as host_lock:
        wait_seconds = {
            "backup": HOST_LOCK_WAIT_SECONDS,
            "cleanup": HOST_LOCK_WAIT_SECONDS,
            "stats": 300,
        }.get(args.command, 0)
        deadline = time.monotonic()+wait_seconds
        try:
            # Every task takes the host lock before its own lock. A cleanup
            # waiting for a full backup must leave the body lock available to
            # that backup's inner archive process.
            if args.command != "disk-check":
                if args.host_lock_fd is not None:
                    inherited = os.fstat(args.host_lock_fd)
                    expected = os.fstat(host_lock.fileno())
                    if (inherited.st_dev, inherited.st_ino) != (expected.st_dev, expected.st_ino):
                        raise RuntimeError("inherited backup lock does not match the maintenance lock")
                    fcntl.flock(args.host_lock_fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
                else:
                    acquire_host_lock(host_lock, max(0, deadline-time.monotonic()))
            acquire_host_lock(lock, max(0, deadline-time.monotonic()))
        except BlockingIOError:
            if args.command in ("backup", "cleanup"):
                message = f"prompt-audit {args.command} could not acquire the maintenance locks within {wait_seconds}s"
                notify(config, "fail", message)
                raise RuntimeError(message)
            return
        try:
            if args.command != "disk-check":
                now = time.time()
                for previous in root.glob("export-*"):
                    resumable = (previous/"resume.json").is_file() and not (previous/"resume.json").is_symlink()
                    if re.fullmatch(r"export-[a-f0-9]{32}", previous.name) and previous.is_dir() and not previous.is_symlink() and not resumable and now-previous.stat().st_mtime > 86400:
                        shutil.rmtree(previous)
            if args.command in ("backup", "import-jobs", "stats", "cleanup", "compact-manifests") and not maintenance_resources_available():
                if args.command == "backup":
                    raise RuntimeError("host memory or load has insufficient headroom; original bodies retained")
                if args.command == "cleanup":
                    raise RuntimeError("host memory or load has insufficient headroom; cleanup will retry on the next timer")
                return
            if args.command in ("backup", "stats", "cleanup", "compact-manifests"):
                verify_prompt_audit_content_integrity(config)
            if args.command == "backup":
                if not args.stage:
                    parser.error("backup requires --stage")
                backup(config, args.stage, args.defer_cleanup, args.archive_only, args.window_seconds)
            elif args.command == "import-jobs":
                import_jobs(config)
                resume_pending_archives(config)
            elif args.command == "stats":
                cli(config, "stats")
            elif args.command == "cleanup":
                remote_expiry_managed(config)
                result = cli(config, "cleanup", "--batch", "500")
                verify_prompt_audit_content_integrity(config)
                print(json.dumps({"cleanup": result}), flush=True)
            elif args.command == "compact-manifests":
                cli(config, "compact-manifests", "--batch", "500")
            else:
                disk_check(config)
        except Exception as error:
            if args.command in ("backup", "import-jobs", "stats", "cleanup", "compact-manifests"):
                notify(config, "fail", "提示词存储维护失败："+str(error))
            raise


if __name__ == "__main__":
    os.nice(max(0, 15-os.nice(0)))
    main()
