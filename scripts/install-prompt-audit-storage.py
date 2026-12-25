#!/usr/bin/env python3
"""Prepare CCS integration; --apply writes it, --activate enables daily archives."""
import argparse
import datetime as dt
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import uuid


def patch_backup(text):
    invocation = '    /usr/local/bin/ccs-prompt-audit-storage.py backup --stage "$STAGE"'
    bounded = '    systemd-run --quiet --wait --pipe --collect -p MemoryHigh=384M -p MemoryMax=512M -p CPUQuota=50% -p RuntimeMaxSec=7200 -p Nice=15 -p IOSchedulingClass=idle /usr/local/bin/ccs-prompt-audit-storage.py backup --stage "$STAGE"'
    if "# prompt-audit independent daily archive" in text:
        text = text.replace(bounded, invocation)
    else:
        dump = '  docker exec newapi-postgres pg_dump -U newapi -d newapi 2>/dev/null | gzip > "$STAGE/newapi-postgres.sql.gz"'
        replacement = '''  # prompt-audit independent daily archive (the existing 03:00 timer is retained)
  if [ -f /etc/ccs-prompt-audit-storage.enabled ]; then
    /usr/local/bin/ccs-prompt-audit-storage.py backup --stage "$STAGE" || { rm -rf "$WORK"; exit 1; }
  else
    docker exec newapi-postgres pg_dump -U newapi -d newapi 2>/dev/null | gzip > "$STAGE/newapi-postgres.sql.gz"
  fi'''
        sanity = 'if [ ! -s "$STAGE/newapi-postgres.sql.gz" ] || [ ! -d "$STAGE/etc/caddy" ]; then'
        revised = 'if { [ ! -s "$STAGE/newapi-postgres.sql.gz" ] && [ ! -s "$STAGE/newapi-postgres.dump" ]; } || [ ! -d "$STAGE/etc/caddy" ]; then'
        if text.count(dump) != 1 or text.count(sanity) != 1:
            raise RuntimeError("the existing CCS backup script differs from the reviewed version")
        text = text.replace(dump, replacement).replace(sanity, revised)
    inherited_invocation = invocation.replace('backup --stage', 'backup --host-lock-fd 9 --stage')
    if invocation in text:
        if text.count(invocation) != 1:
            raise RuntimeError("the prompt audit backup command is ambiguous")
        text = text.replace(invocation, inherited_invocation)
    elif inherited_invocation not in text:
        raise RuntimeError("the prompt audit backup command could not be identified")
    successful_skip = '  rm -rf "$WORK"\n  exit 0\nfi'
    failed_skip = '  rm -rf "$WORK"\n  exit 1\nfi'
    if text.count(successful_skip) == 2:
        text = text.replace(successful_skip, failed_skip)
    elif text.count(successful_skip) or text.count(failed_skip) != 2:
        raise RuntimeError("the low-disk backup skip branches differ from the reviewed version")
    legacy_dump = '    docker exec newapi-postgres pg_dump -U newapi -d newapi 2>/dev/null | gzip > "$STAGE/newapi-postgres.sql.gz"'
    full_dump = '    /usr/local/bin/ccs-prompt-audit-storage.py database-backup --stage "$STAGE" || { rm -rf "$WORK"; exit 1; }'
    if legacy_dump in text:
        text = text.replace(legacy_dump, full_dump)
    elif full_dump not in text:
        raise RuntimeError("the reviewed full database backup branch could not be identified")
    if "# prompt-audit verified transfer adapter" not in text:
        transfer = 'BPC="/usr/local/bin/BaiduPCS-Go"'
        if text.count(transfer) != 1:
            raise RuntimeError("the CCS backup transfer command differs from the reviewed version")
        text = text.replace(transfer, transfer+'''
# prompt-audit verified transfer adapter (other invocations retain their configuration)
if [ -f /etc/ccs-prompt-audit-storage.enabled ] && [ -x /usr/local/bin/ccs-prompt-audit-baidu ]; then
  BPC="/usr/local/bin/ccs-prompt-audit-baidu"
fi''')
    if "# prompt-audit no-proxy transfers" not in text:
        adapter = '  BPC="/usr/local/bin/ccs-prompt-audit-baidu"\nfi'
        if text.count(adapter) != 1:
            raise RuntimeError("the CCS direct-transfer adapter could not be identified")
        text = text.replace(adapter, adapter+'''
# Baidu PCS connects directly; the host proxy tunnel is unreliable.
# prompt-audit no-proxy transfers
BPC_DIRECT=(env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u http_proxy -u https_proxy -u all_proxy)''')
    transfers = (
        ('UP_OUT=$(timeout "$tmo" "$BPC" upload', 'UP_OUT=$(timeout "$tmo" "${BPC_DIRECT[@]}" "$BPC" upload'),
        ('mapfile -t OLD < <("$BPC" ls', 'mapfile -t OLD < <("${BPC_DIRECT[@]}" "$BPC" ls'),
        ('&& "$BPC" rm "$REMOTE_DIR/$f"', '&& "${BPC_DIRECT[@]}" "$BPC" rm "$REMOTE_DIR/$f"'),
    )
    for original, direct in transfers:
        if original in text:
            if text.count(original) != 1:
                raise RuntimeError("the CCS backup transfer command is ambiguous")
            text = text.replace(original, direct)
        elif direct not in text:
            raise RuntimeError("a Baidu PCS transfer command could not be identified")
    if "# prompt-audit recovery configuration" not in text:
        database = 'if docker ps --format \'{{.Names}}\' | grep -qx "newapi-postgres"; then'
        if text.count(database) != 1:
            raise RuntimeError("the CCS database backup branch differs from the reviewed version")
        text = text.replace(database, '''# prompt-audit recovery configuration (the viewing cache is recreated by import)
if [ -f /etc/ccs-prompt-audit-storage.conf ]; then
  mkdir -p "$STAGE/prompt-audit-host"
  for path in /opt/new-api/docker-compose.override.yml \\
    /usr/local/bin/ccs-backup.sh /usr/local/bin/ccs-backup-notify.sh \\
    /usr/local/bin/ccs-prompt-audit-storage.py /usr/local/bin/ccs-prompt-audit-baidu \\
    /usr/local/bin/pa-delete-evicted.sh /usr/local/bin/pa-weekly-compact.sh \\
    /etc/ccs-prompt-audit-storage.conf /etc/ccs-prompt-audit-storage.enabled \\
    /etc/ccs-prompt-audit-baidu /etc/systemd/system/ccs-prompt-audit-* \\
    /etc/systemd/system/ccs-backup.service.d /etc/systemd/system/ccs-backup.timer; do
    [ -e "$path" ] && cp -a --parents "$path" "$STAGE/prompt-audit-host/"
  done
fi
'''+database)
    if "# prompt-audit host maintenance lock" not in text:
        transfer = 'BPC="/usr/local/bin/BaiduPCS-Go"'
        if text.count(transfer) != 1:
            raise RuntimeError("the CCS backup transfer command differs from the reviewed version")
        text = text.replace(transfer, '''# prompt-audit host maintenance lock (one heavy job on this host)
if [ -f /etc/ccs-prompt-audit-storage.conf ]; then
  mkdir -p /opt/new-api/data/prompt-audit-maintenance
  exec 9>/opt/new-api/data/prompt-audit-maintenance/host-backup.lock
  if ! flock -w "${PROMPT_AUDIT_BACKUP_LOCK_WAIT_SECONDS:-21600}" 9; then
    echo "CCS backup failed: prompt audit maintenance remained busy" >&2
    if [ -x /usr/local/bin/ccs-backup-notify.sh ]; then
      /usr/local/bin/ccs-backup-notify.sh fail "提示词维护锁持续占用，备份未完成，将由 systemd 重试" || true
    fi
    exit 1
  fi
fi
'''+transfer)
    return text


def patch_compose(text):
    key = "      PROMPT_AUDIT_IMPORT_DIR: /data/prompt-audit-maintenance/imports"
    pattern = re.compile(r"(^  new-api:\n(?:(?!^  \S).)*?^    environment:\n)", re.M | re.S)
    matches = list(pattern.finditer(text))
    if len(matches) != 1:
        raise RuntimeError("the new-api environment mapping could not be identified")
    begin = matches[0].end()
    end = re.search(r"^    \S|^  \S", text[begin:], re.M)
    finish = begin+end.start() if end else len(text)
    section = text[begin:finish]
    existing = re.compile(r"^      PROMPT_AUDIT_IMPORT_DIR:.*$", re.M)
    section = existing.sub(key, section) if existing.search(section) else key+"\n"+section
    return text[:begin]+section+text[finish:]


def unit(command, timeout=7200):
    start_limits = "StartLimitIntervalSec=6h\nStartLimitBurst=3\n" if command == "cleanup" else ""
    restart = "Restart=on-failure\nRestartSec=10min\n" if command == "cleanup" else ""
    return f'''[Unit]
Description=New-API prompt audit {command}
After=docker.service
{start_limits}

[Service]
Type=oneshot
UMask=0077
Nice=15
IOSchedulingClass=idle
MemoryHigh=384M
MemoryMax=512M
MemorySwapMax=0
CPUQuota=50%
{restart}
ExecStart=/usr/local/bin/ccs-prompt-audit-storage.py {command}
ExecStopPost=/usr/local/bin/ccs-prompt-audit-storage.py cleanup-workers
TimeoutStartSec={timeout}
'''


def timer(command, interval, minute=None, hour=None):
    # Two hourly jobs that share the maintenance lock must not fire in the same
    # second. Cleanup records and alerts on a wait timeout instead of silently skipping.
    if hour is not None:
        schedule = f"OnCalendar=*-*-* {hour:02d}:{minute:02d}:00 UTC"
    elif minute is not None:
        schedule = f"OnCalendar=*-*-* *:{minute:02d}:00"
    else:
        schedule = f"OnBootSec={interval}min\nOnUnitActiveSec={interval}min"
    persistent = "Persistent=true\n" if command == "cleanup" else ""
    return f'''[Unit]
Description=New-API prompt audit {command} every {interval} minutes

[Timer]
{schedule}
{persistent}Unit=ccs-prompt-audit-{command}.service

[Install]
WantedBy=timers.target
'''


def compact_unit():
    return '''[Unit]
Description=New-API prompt audit weekly compaction (delete evicted rows, VACUUM FULL)
After=docker.service
Wants=docker.service
OnFailure=ccs-backup-notify@%n.service

[Service]
Type=oneshot
UMask=0077
Nice=15
IOSchedulingClass=idle
MemoryHigh=768M
MemoryMax=1024M
MemorySwapMax=0
CPUQuota=80%
ExecStart=/usr/local/bin/pa-weekly-compact.sh
TimeoutStartSec=14400
'''


def compact_timer():
    return '''[Unit]
Description=New-API prompt audit weekly compaction (Sunday 05:00 Asia/Shanghai)

[Timer]
OnCalendar=Sun *-*-* 21:00:00 UTC
Persistent=true
Unit=ccs-prompt-audit-compact.service

[Install]
WantedBy=timers.target
'''


def activate_systemd_timers():
    subprocess.run(["systemctl", "daemon-reload"], check=True)
    for timer_name in ("ccs-prompt-audit-retention.timer", "ccs-prompt-audit-cleanup.timer"):
        existing = subprocess.run(["systemctl", "show", "--property=FragmentPath", "--value", timer_name],
                                  check=True, capture_output=True, text=True)
        if existing.stdout.strip():
            subprocess.run(["systemctl", "disable", "--now", timer_name], check=True)
    subprocess.run(["systemctl", "enable", "--now", "ccs-prompt-audit-import-jobs.timer",
                    "ccs-prompt-audit-stats.timer", "ccs-prompt-audit-disk-check.timer",
                    "ccs-prompt-audit-compact.timer"], check=True)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", default="/", help="alternate root for a review fixture")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--activate", action="store_true", help="after migration and application restart")
    args = parser.parse_args()
    root = Path(args.root)
    changes = {
        "usr/local/bin/ccs-backup.sh": patch_backup((root/"usr/local/bin/ccs-backup.sh").read_text()),
        "opt/new-api/docker-compose.override.yml": patch_compose((root/"opt/new-api/docker-compose.override.yml").read_text()),
        "usr/local/bin/ccs-prompt-audit-storage.py": Path(__file__).with_name("prompt-audit-storage.py").read_text(),
        "usr/local/bin/pa-delete-evicted.sh": Path(__file__).with_name("pa-delete-evicted.sh").read_text(),
        "usr/local/bin/pa-weekly-compact.sh": Path(__file__).with_name("pa-weekly-compact.sh").read_text(),
        "etc/systemd/system/ccs-prompt-audit-compact.service": compact_unit(),
        "etc/systemd/system/ccs-prompt-audit-compact.timer": compact_timer(),
    }
    config = "etc/ccs-prompt-audit-storage.conf"
    if not (root/config).exists():
        changes[config] = "HOST_ROOT=/opt/new-api/data/prompt-audit-maintenance\nCONTAINER_ROOT=/data/prompt-audit-maintenance\nREMOTE_ROOT=/ccs-backup/prompt-audit\nR2_LIFECYCLE_ONLY=false\nAGE_KEY=/root/.config/age/keys.txt\n"
    for command, interval, timeout, minute, hour in (("import-jobs", 1, 7200, None, None), ("stats", 60, 900, 5, None), ("disk-check", 60, 900, None, None), ("cleanup", 60, 43200, 30, 19)):
        changes[f"etc/systemd/system/ccs-prompt-audit-{command}.service"] = unit(command, timeout)
        changes[f"etc/systemd/system/ccs-prompt-audit-{command}.timer"] = timer(command, interval, minute, hour)
    changes["etc/systemd/system/ccs-backup.service.d/prompt-audit.conf"] = "[Unit]\nStartLimitIntervalSec=6h\nStartLimitBurst=3\n\n[Service]\nMemoryHigh=384M\nMemoryMax=512M\nMemorySwapMax=0\nCPUQuota=50%\nNice=15\nIOSchedulingClass=idle\nTimeoutStartSec=43200\nRestart=on-failure\nRestartSec=10min\nExecStopPost=/usr/local/bin/ccs-prompt-audit-storage.py cleanup-workers\n"
    subprocess.run(["bash", "-n"], input=changes["usr/local/bin/ccs-backup.sh"], text=True, capture_output=True, check=True)
    if args.activate:
        if root != Path("/") or not args.apply:
            parser.error("--activate requires --apply on the host")
        spec = importlib.util.spec_from_file_location("audit_storage", Path(__file__).with_name("prompt-audit-storage.py"))
        storage = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(storage)
        config = storage.configuration()
        app = json.loads(storage.run(["docker", "inspect", config["APP_CONTAINER"]]))[0]
        if "PROMPT_AUDIT_IMPORT_DIR="+config["CONTAINER_ROOT"]+"/imports" not in app["Config"]["Env"]:
            raise RuntimeError("recreate the application with its import directory before activation")
        stats = storage.cli(config, "stats")
        if not stats["shared_enabled"] or stats["unmigrated"] or stats["legacy_bytes"]:
            raise RuntimeError("complete the second migration pass after restarting the application")
        changes["etc/ccs-prompt-audit-storage.enabled"] = "enabled after migration\n"
    print(json.dumps({"apply": args.apply, "activate": args.activate, "files": list(changes), "backup_time": "03:00 Asia/Shanghai (existing timer)"}))
    if not args.apply:
        return
    stamp = dt.datetime.now(dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
    backup = root/("opt/new-api/backups/prompt-audit-host-"+stamp+"-"+uuid.uuid4().hex[:8])
    backup.mkdir(parents=True, mode=0o700)
    for relative in changes:
        path = root/relative
        if path.exists():
            copy = backup/relative
            copy.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            shutil.copy2(path, copy)
    for relative, content in changes.items():
        path = root/relative
        path.parent.mkdir(parents=True, exist_ok=True)
        temporary = path.with_name(path.name+".prompt-audit.tmp")
        temporary.write_text(content)
        os.chmod(temporary, 0o700 if relative.startswith("usr/local/bin/") else 0o600 if relative.startswith("etc/ccs-") else 0o644)
        temporary.replace(path)
    if root == Path("/"):
        activate_systemd_timers()
    print(json.dumps({"configuration_backup": str(backup), "application_recreate_required": True}))


if __name__ == "__main__":
    main()
