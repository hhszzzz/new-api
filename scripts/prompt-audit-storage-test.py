#!/usr/bin/env python3
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch


def load_script(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


storage = load_script("audit_storage", "prompt-audit-storage.py")
installer = load_script("audit_installer", "install-prompt-audit-storage.py")


class PromptAuditHostContracts(unittest.TestCase):
    def test_command_failures_include_bounded_redacted_stderr(self):
        failed = Mock(returncode=17, stderr=b"connection failed\npostgres://operator:db-secret@db/audit token=api-secret")
        with patch.object(storage.subprocess, "run", return_value=failed):
            with self.assertRaisesRegex(RuntimeError, "docker exited 17") as raised:
                storage.run(["/usr/bin/docker", "inspect", "newapi"])
        message = str(raised.exception)
        self.assertIn("connection failed", message)
        self.assertIn("[redacted]", message)
        self.assertNotIn("db-secret", message)
        self.assertNotIn("api-secret", message)

    def test_diagnostics_redact_authorization_schemes_and_cookie_headers(self):
        message = storage.diagnostic_text(
            "Authorization: Bearer oauth-secret\nCookie: session=session-secret\n"
            "access_token=api-secret"
        )
        self.assertNotIn("oauth-secret", message)
        self.assertNotIn("session-secret", message)
        self.assertNotIn("api-secret", message)
        self.assertEqual(message.count("[redacted]"), 3)

    def test_command_timeouts_include_stderr_without_arguments(self):
        timeout = storage.subprocess.TimeoutExpired(["/usr/bin/BaiduPCS-Go", "upload", "secret-path"], 15,
                                                    stderr=b"network timeout token=api-secret")
        with patch.object(storage.subprocess, "run", side_effect=timeout):
            with self.assertRaisesRegex(RuntimeError, "BaiduPCS-Go timed out after 15s") as raised:
                storage.run(["/usr/bin/BaiduPCS-Go", "upload", "secret-path"], timeout=15)
        self.assertIn("network timeout", str(raised.exception))
        self.assertNotIn("secret-path", str(raised.exception))
        self.assertNotIn("api-secret", str(raised.exception))

    def test_baidu_commands_drop_proxy_environment(self):
        environment = {name: "http://unstable-tunnel" for name in storage.PROXY_ENVIRONMENT}
        with patch.dict(os.environ, environment), patch.object(storage.subprocess, "run", return_value=Mock(returncode=0, stdout=b"", stderr=b"")) as command:
            storage.run(["/usr/local/bin/BaiduPCS-Go", "ls"])
        child_environment = command.call_args.kwargs["env"]
        self.assertTrue(all(name not in child_environment for name in storage.PROXY_ENVIRONMENT))

    def test_cli_and_dump_workers_bound_resources_and_keep_credentials_private(self):
        app = {"Image": "sha256:app", "Config": {"Env": ["SQL_DSN=postgres://operator:fake-secret@database/audits?sslmode=require", "SESSION_SECRET=unused"]},
               "NetworkSettings": {"Networks": {"shared": {}}},
               "Mounts": [{"Type": "bind", "Source": "/host/data", "Destination": "/data", "RW": True}]}
        database = {"Image": "sha256:postgres", "NetworkSettings": {"Networks": {"shared": {}}}}
        for role in ("cli", "pg-dump"):
            with self.subTest(role=role), tempfile.TemporaryDirectory() as directory:
                config = dict(storage.DEFAULTS, HOST_ROOT=directory)
                forwarded = storage.maintenance_command(config, role, "stats")
                configuration = Path(forwarded[forwarded.index("--worker-config")+1])
                self.assertEqual(json.loads(configuration.read_text())["HOST_ROOT"], directory)
                self.assertEqual(configuration.stat().st_mode & 0o777, 0o600)
                captured = []

                def start(arguments):
                    environment = Path(arguments[arguments.index("--env-file")+1])
                    self.assertEqual(environment.stat().st_mode & 0o777, 0o600)
                    self.assertIn("fake-secret", environment.read_text())
                    self.assertNotIn("unused", environment.read_text())
                    self.assertNotIn("fake-secret", " ".join(arguments))
                    self.assertEqual(arguments[arguments.index("--cpus")+1], "0.35")
                    memory = "512m" if role == "cli" else "256m"
                    self.assertEqual(arguments[arguments.index("--memory")+1], memory)
                    self.assertEqual(arguments[arguments.index("--memory-swap")+1], memory)
                    self.assertEqual(arguments[arguments.index("--log-driver")+1], "none")
                    self.assertEqual(arguments[arguments.index("--network")+1], "shared")
                    self.assertIn("/host/data:/data:"+("rw" if role == "cli" else "ro"), arguments)
                    if role == "pg-dump":
                        self.assertIn("PGSSLMODE=require", environment.read_text())
                        self.assertIn("--snapshot=fixture-snapshot", arguments)
                    captured.append(arguments)
                    process = Mock()
                    process.wait.return_value = 0
                    process.poll.return_value = 0
                    return process

                replies = [json.dumps([app]).encode(), json.dumps([database]).encode()]
                with patch.object(storage, "run", side_effect=replies), patch.object(storage.subprocess, "Popen", side_effect=start), patch.object(storage, "cleanup_workers") as cleaned:
                    storage.maintenance_worker(config, role, ["stats"] if role == "cli" else ["--snapshot=fixture-snapshot"])
                self.assertEqual(len(captured), 1)
                self.assertTrue(cleaned.call_args.kwargs["worker_name"].startswith("audit-worker-"))

    def test_worker_completion_does_not_kill_live_snapshot_or_unrelated_container(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            root = Path(directory)/"workers"; root.mkdir()
            exporter, dump = "audit-worker-"+"a"*32, "audit-worker-"+"b"*32
            for name in (exporter, dump):
                storage.write_json(root/(name+".json"), {"pid": os.getpid(), "invocation": "same-unit"})
                (root/(name+".env")).write_text("private environment")
            inspected = Mock(returncode=0, stdout=json.dumps([{"Id": "owned-dump", "Config": {"Labels": {"new-api.prompt-audit-worker": dump}}}]).encode())
            with patch.object(storage.subprocess, "run", side_effect=[inspected, Mock(returncode=0)]) as command:
                storage.cleanup_workers(config, worker_name=dump)
            self.assertEqual(command.call_args_list[1].args[0], ["docker", "rm", "-f", "owned-dump"])
            self.assertTrue((root/(exporter+".json")).exists())
            self.assertTrue((root/(exporter+".env")).exists())
            self.assertFalse((root/(dump+".json")).exists())
            unrelated = Mock(returncode=0, stdout=json.dumps([{"Id": "unrelated", "Config": {"Labels": None}}]).encode())
            with patch.object(storage.subprocess, "run", return_value=unrelated) as command:
                storage.cleanup_workers(config, invocation="same-unit")
            self.assertEqual(command.call_count, 1)
            self.assertTrue((root/(exporter+".json")).exists())
            unavailable = Mock(returncode=1, stdout=b"", stderr=b"Cannot connect to the Docker daemon")
            with patch.object(storage.subprocess, "run", return_value=unavailable):
                with self.assertRaisesRegex(RuntimeError, "cleanup marker retained"):
                    storage.cleanup_workers(config, invocation="same-unit")
            self.assertTrue((root/(exporter+".env")).exists())

    def test_busy_host_defers_maintenance_without_changing_jobs(self):
        with patch.object(storage.os, "getloadavg", return_value=(8, 3, 1)), patch.object(storage.os, "cpu_count", return_value=3):
            self.assertFalse(storage.maintenance_resources_available())
        memory = Mock()
        memory.exists.return_value = True
        memory.read_text.return_value = "MemAvailable: 262144 kB\n"
        with patch.object(storage, "Path", return_value=memory), patch.object(storage.os, "getloadavg", return_value=(0, 0, 0)), patch.object(storage.os, "cpu_count", return_value=3):
            self.assertFalse(storage.maintenance_resources_available())
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            expired = Path(directory)/("export-"+"a"*32)
            expired.mkdir(); (expired/"day.age").write_bytes(b"staged encrypted volume")
            os.utime(expired, (1, 1))
            resumable = Path(directory)/("export-"+"c"*32); resumable.mkdir()
            storage.write_json(resumable/"resume.json", {"archive": {"id": "a"*32}})
            os.utime(resumable, (1, 1))
            recent = Path(directory)/("export-"+"b"*32); recent.mkdir()
            unrelated = Path(directory)/"export-user-files"; unrelated.mkdir()
            os.utime(unrelated, (1, 1))
            with patch.object(storage, "configuration", return_value=config), patch.object(storage, "maintenance_resources_available", return_value=False), patch.object(storage, "import_jobs") as imported, patch("sys.argv", ["maintenance", "import-jobs"]):
                storage.main()
            imported.assert_not_called()
            self.assertFalse(expired.exists())
            self.assertTrue(resumable.exists())
            self.assertTrue(recent.exists())
            self.assertTrue(unrelated.exists())
            with patch.object(storage, "configuration", return_value=config), patch.object(storage, "maintenance_resources_available", return_value=False), patch.object(storage, "backup") as backup, patch.object(storage, "notify") as notify, patch("sys.argv", ["maintenance", "backup", "--stage", directory]):
                with self.assertRaisesRegex(RuntimeError, "original bodies retained"):
                    storage.main()
            backup.assert_not_called()
            self.assertEqual(notify.call_count, 1)

    def test_backup_and_import_share_a_lock_but_disk_checks_continue(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            with (Path(directory)/"body-maintenance.lock").open("w") as lock:
                storage.fcntl.flock(lock, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
                with patch.object(storage, "configuration", return_value=config), patch.object(storage, "import_jobs") as imported, patch("sys.argv", ["maintenance", "import-jobs"]):
                    storage.main()
                imported.assert_not_called()
                with patch.object(storage, "configuration", return_value=config), patch.object(storage, "HOST_LOCK_WAIT_SECONDS", 0), patch.object(storage, "backup") as backup, patch.object(storage, "notify"), patch("sys.argv", ["maintenance", "backup", "--stage", directory]):
                    with self.assertRaisesRegex(RuntimeError, "could not acquire the maintenance locks"):
                        storage.main()
                backup.assert_not_called()
                with patch.object(storage, "configuration", return_value=config), patch.object(storage, "disk_check") as checked, patch("sys.argv", ["maintenance", "disk-check"]):
                    storage.main()
                checked.assert_called_once()
            with (Path(directory)/"host-backup.lock").open("w") as lock:
                storage.fcntl.flock(lock, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
                with patch.object(storage, "configuration", return_value=config), patch.object(storage, "import_jobs") as imported, patch("sys.argv", ["maintenance", "import-jobs"]):
                    storage.main()
                imported.assert_not_called()
                with patch.object(storage, "configuration", return_value=config), patch.object(storage, "disk_check") as checked, patch("sys.argv", ["maintenance", "disk-check"]):
                    storage.main()
                checked.assert_called_once()
            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "maintenance_resources_available", return_value=True), \
                    patch.object(storage, "import_jobs") as imported, \
                    patch.object(storage, "resume_pending_archives") as resumed, \
                    patch("sys.argv", ["maintenance", "import-jobs"]):
                storage.main()
            imported.assert_called_once_with(config)
            resumed.assert_called_once_with(config)

    def test_cleanup_waits_for_shared_lock_and_reports_a_bounded_timeout(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "maintenance_resources_available", return_value=True), \
                    patch.object(storage, "acquire_host_lock") as acquire, \
                    patch.object(storage, "verify_prompt_audit_content_integrity") as integrity, \
                    patch.object(storage, "cli", return_value={"evicted": 3}) as command, \
                    patch("sys.argv", ["maintenance", "cleanup"]):
                storage.main()
            self.assertEqual(acquire.call_count, 2)
            self.assertEqual(Path(acquire.call_args_list[0].args[0].name).name, "host-backup.lock")
            self.assertEqual(Path(acquire.call_args_list[1].args[0].name).name, "body-maintenance.lock")
            self.assertTrue(all(0 < call.args[1] <= storage.HOST_LOCK_WAIT_SECONDS for call in acquire.call_args_list))
            self.assertEqual(integrity.call_count, 2)
            command.assert_called_once_with(config, "cleanup", "--batch", "500")

            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "acquire_host_lock", side_effect=BlockingIOError), \
                    patch.object(storage, "notify") as notify, \
                    patch("sys.argv", ["maintenance", "cleanup"]):
                with self.assertRaisesRegex(RuntimeError, "could not acquire the maintenance locks"):
                    storage.main()
            notify.assert_called_once()
            self.assertIn("cleanup", notify.call_args.args[2])

    def test_cleanup_leaves_body_lock_available_while_waiting_for_full_backup(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            with (Path(directory)/"host-backup.lock").open("w") as held:
                storage.fcntl.flock(held, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)

                def finish_full_backup(seconds):
                    with (Path(directory)/"body-maintenance.lock").open("w") as body:
                        storage.fcntl.flock(body, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
                    storage.fcntl.flock(held, storage.fcntl.LOCK_UN)

                with patch.object(storage, "configuration", return_value=config), \
                        patch.object(storage, "maintenance_resources_available", return_value=True), \
                        patch.object(storage.time, "sleep", side_effect=finish_full_backup) as waiting, \
                        patch.object(storage, "verify_prompt_audit_content_integrity"), \
                        patch.object(storage, "cli", return_value={"evicted": 3}) as command, \
                        patch("sys.argv", ["maintenance", "cleanup"]):
                    storage.main()
                waiting.assert_called_once_with(5)
                command.assert_called_once_with(config, "cleanup", "--batch", "500")

    def test_backup_uses_and_preserves_the_outer_backup_lock(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            for inherited in (False, True):
                with self.subTest(inherited=inherited), (Path(directory)/"host-backup.lock").open("w") as held:
                    arguments = ["maintenance", "backup", "--stage", directory]
                    if inherited:
                        storage.fcntl.flock(held, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
                        arguments.extend(["--host-lock-fd", str(held.fileno())])

                    def backup_while_locked(*args):
                        for name in ("host-backup.lock", "body-maintenance.lock"):
                            with (Path(directory)/name).open("w") as competing:
                                with self.assertRaises(BlockingIOError):
                                    storage.fcntl.flock(competing, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)

                    with patch.object(storage, "configuration", return_value=config), \
                            patch.object(storage, "maintenance_resources_available", return_value=True), \
                            patch.object(storage, "verify_prompt_audit_content_integrity"), \
                            patch.object(storage, "backup", side_effect=backup_while_locked) as backup, \
                            patch("sys.argv", arguments):
                        storage.main()
                    backup.assert_called_once_with(config, directory, False, False, 900)
                    with (Path(directory)/"host-backup.lock").open("w") as competing:
                        if inherited:
                            with self.assertRaises(BlockingIOError):
                                storage.fcntl.flock(competing, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
                        else:
                            storage.fcntl.flock(competing, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)

    def test_backup_rejects_an_inherited_lock_for_another_file(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            with (Path(directory)/"unrelated.lock").open("w") as unrelated:
                with patch.object(storage, "configuration", return_value=config), \
                        patch.object(storage, "backup") as backup, \
                        patch("sys.argv", ["maintenance", "backup", "--stage", directory, "--host-lock-fd", str(unrelated.fileno())]):
                    with self.assertRaisesRegex(RuntimeError, "does not match"):
                        storage.main()
                backup.assert_not_called()

    def test_host_lock_waits_until_the_existing_job_releases_it(self):
        with tempfile.TemporaryDirectory() as directory:
            lock_path = Path(directory)/"host-backup.lock"
            held = lock_path.open("w")
            storage.fcntl.flock(held, storage.fcntl.LOCK_EX | storage.fcntl.LOCK_NB)
            waiting = lock_path.open("w")
            released_after = []

            def release_existing_lock(seconds):
                released_after.append(seconds)
                storage.fcntl.flock(held, storage.fcntl.LOCK_UN)

            with patch.object(storage.time, "sleep", side_effect=release_existing_lock):
                storage.acquire_host_lock(waiting, 15)
            self.assertEqual(released_after, [5])
            storage.fcntl.flock(waiting, storage.fcntl.LOCK_UN)
            held.close()
            waiting.close()

    def test_maintenance_blocks_missing_live_prompt_audit_bodies(self):
        config = dict(storage.DEFAULTS)
        with patch.object(storage, "run", return_value=b"0") as command:
            storage.verify_prompt_audit_content_integrity(config)
        self.assertIn("data IS NULL AND ref_count > 0", command.call_args.args[0][-1])
        with patch.object(storage, "run", return_value=b"1"):
            with self.assertRaisesRegex(RuntimeError, "referenced content blocks with missing bodies"):
                storage.verify_prompt_audit_content_integrity(config)
        with patch.object(storage, "run", return_value=b"not a count"):
            with self.assertRaisesRegex(RuntimeError, "integrity check returned an invalid count"):
                storage.verify_prompt_audit_content_integrity(config)

    def test_alert_threshold_daily_limit_and_recovery(self):
        state = {}
        cases = [(79, 100, 0), (80, 200, 1), (89, 300, 0), (92, 400, 2),
                 (95, 40399, 0), (95, 86801, 2), (79, 86802, 0), (80, 86803, 1)]
        for usage, now, expected in cases:
            with self.subTest(usage=usage, now=now):
                self.assertEqual(storage.disk_alert_decision(state, usage, now), expected)

    def test_statistics_failure_still_sends_df_alert(self):
        for usage, level in ((81, "warn"), (95, "fail")):
            with self.subTest(usage=usage), tempfile.TemporaryDirectory() as directory:
                config = dict(storage.DEFAULTS, HOST_ROOT=directory)
                report = f"Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/test 1000 950 50 {usage}% /"
                with patch.object(storage, "run", return_value=report.encode()), \
                        patch.object(storage, "cli", side_effect=RuntimeError("offline")), \
                        patch.object(storage, "notify") as notify:
                    storage.disk_check(config)
                notify.assert_called_once()
                self.assertEqual(notify.call_args.args[1], level)
                self.assertIn(f"{usage}%", notify.call_args.args[2])
                self.assertIn("正文统计暂不可用", notify.call_args.args[2])

    def test_installer_allows_large_archive_backup_to_finish(self):
        installer_source = Path(installer.__file__).read_text()
        self.assertIn("TimeoutStartSec=43200", installer_source)

    def test_upload_download_checksum_failure_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            file = Path(directory)/"day.part-000001"
            file.write_bytes(b"complete encrypted volume")
            config = dict(storage.DEFAULTS)

            def commands(arguments, **kwargs):
                if arguments[1] == "download":
                    destination = Path(arguments[arguments.index("--saveto")+1])
                    (destination/file.name).write_bytes(b"damaged encrypted volume!")
                return b""

            with patch.object(storage, "run", side_effect=commands), patch.object(storage.time, "sleep"):
                with self.assertRaisesRegex(RuntimeError, "verification failed"):
                    storage.upload_verified(config, file, config["REMOTE_ROOT"]+"/"+file.name)
            self.assertTrue(file.exists(), "a failed proof must not discard the staged volume")

    def test_remote_verification_retries_empty_and_damaged_downloads(self):
        with tempfile.TemporaryDirectory() as directory:
            expected = Path(directory)/"expected.age"
            expected.write_bytes(b"verified remote ciphertext")
            checksum = storage.file_digest(expected)
            config = dict(storage.DEFAULTS)
            destinations = []

            def download(arguments, **kwargs):
                destination = Path(arguments[arguments.index("--saveto")+1])
                destinations.append(destination)
                if len(destinations) == 2:
                    (destination/"day.age").write_bytes(b"damaged remote ciphertext!")
                elif len(destinations) == 3:
                    (destination/"day.age").write_bytes(expected.read_bytes())
                return b""

            with patch.object(storage, "run", side_effect=download), patch.object(storage.time, "sleep"):
                result = storage.remote_download(config, config["REMOTE_ROOT"]+"/day.age", directory, "day.age", expected.stat().st_size, checksum)
            self.assertEqual(result.read_bytes(), expected.read_bytes())
            self.assertEqual(len(set(destinations)), 3)
            self.assertTrue(all(not path.exists() for path in destinations))

    def test_r2_download_uses_rclone_and_verifies_size_and_checksum(self):
        with tempfile.TemporaryDirectory() as directory:
            expected = Path(directory)/"expected.age"
            expected.write_bytes(b"verified R2 archive volume")
            config = dict(storage.DEFAULTS, REMOTE_ROOT="r2:ccs-backups/prompt-audit")
            remote = config["REMOTE_ROOT"]+"/archive.age"
            calls = []

            def copy(arguments, **kwargs):
                calls.append(arguments)
                self.assertEqual(arguments[0:2], ["rclone", "copyto"])
                self.assertEqual(arguments[2], remote)
                payload = b"incomplete R2 volume" if len(calls) == 1 else expected.read_bytes()
                Path(arguments[3]).write_bytes(payload)
                return b""

            with patch.object(storage, "run", side_effect=copy):
                result = storage.remote_download(config, remote, directory, "archive.age", expected.stat().st_size,
                                                 storage.file_digest(expected))
            self.assertEqual(result.read_bytes(), expected.read_bytes())
            self.assertEqual(len(calls), 2)

    def test_r2_upload_requires_verified_rclone_readback(self):
        with tempfile.TemporaryDirectory() as directory:
            archive = Path(directory)/"archive.age"
            archive.write_bytes(b"complete encrypted R2 archive")
            config = dict(storage.DEFAULTS, REMOTE_ROOT="r2:ccs-backups/prompt-audit")
            remote = config["REMOTE_ROOT"]+"/"+archive.name
            remote_content = None
            calls = []

            def copy(arguments, **kwargs):
                nonlocal remote_content
                calls.append(arguments)
                self.assertEqual(arguments[0:2], ["rclone", "copyto"])
                if arguments[2] == str(archive):
                    remote_content = archive.read_bytes()
                else:
                    self.assertEqual(arguments[2], remote)
                    Path(arguments[3]).write_bytes(remote_content)
                return b""

            with patch.object(storage, "run", side_effect=copy):
                proof = storage.upload_verified(config, archive, remote)
            self.assertEqual(len(calls), 2)
            self.assertEqual(proof["name"], archive.name)
            self.assertEqual(proof["bytes"], archive.stat().st_size)
            self.assertEqual(proof["sha256"], storage.file_digest(archive))

    def test_r2_lifecycle_mode_keeps_local_body_cleanup(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(
                storage.DEFAULTS,
                HOST_ROOT=directory,
                REMOTE_ROOT="r2:ccs-backups/prompt-audit",
                R2_LIFECYCLE_ONLY="true",
            )
            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "maintenance_resources_available", return_value=True), \
                    patch.object(storage, "verify_prompt_audit_content_integrity"), \
                    patch.object(storage, "cli", return_value={"evicted": 4}) as command, \
                    patch("sys.argv", ["maintenance", "cleanup"]):
                storage.main()
            command.assert_called_once_with(config, "cleanup", "--batch", "500")
            self.assertTrue(storage.remote_expiry_managed(config))
            config["REMOTE_ROOT"] = "baidu:/ccs-backup/prompt-audit"
            with self.assertRaisesRegex(RuntimeError, "requires an R2 REMOTE_ROOT"):
                storage.remote_expiry_managed(config)

    def test_upload_timeout_requires_remote_proof_and_can_resume(self):
        for committed_before_timeout in (False, True):
            with self.subTest(committed_before_timeout=committed_before_timeout), tempfile.TemporaryDirectory() as directory:
                file = Path(directory)/"day.age"
                file.write_bytes(b"complete encrypted archive")
                config = dict(storage.DEFAULTS)
                uploads = 0
                remote_content = None

                def transfer(arguments, **kwargs):
                    nonlocal uploads, remote_content
                    if arguments[1] == "upload":
                        uploads += 1
                        if uploads == 1:
                            if committed_before_timeout:
                                remote_content = file.read_bytes()
                            raise storage.subprocess.TimeoutExpired(arguments, 1)
                        remote_content = file.read_bytes()
                    elif remote_content is not None:
                        destination = Path(arguments[arguments.index("--saveto")+1])
                        (destination/file.name).write_bytes(remote_content)
                    return b""

                with patch.object(storage, "run", side_effect=transfer), patch.object(storage.time, "sleep"):
                    proof = storage.upload_verified(config, file, config["REMOTE_ROOT"]+"/"+file.name)
                self.assertEqual(uploads, 1 if committed_before_timeout else 2)
                self.assertEqual(proof["sha256"], storage.file_digest(file))
                self.assertEqual(proof["bytes"], file.stat().st_size)
                self.assertTrue(file.exists())

    def test_upload_verifies_existing_remote_copy_before_reuploading(self):
        with tempfile.TemporaryDirectory() as directory:
            file = Path(directory)/"day.age"
            file.write_bytes(b"already committed encrypted archive")
            config = dict(storage.DEFAULTS)
            uploads = []

            def transfer(arguments, **kwargs):
                if arguments[1] == "upload":
                    uploads.append(arguments)
                else:
                    destination = Path(arguments[arguments.index("--saveto")+1])
                    (destination/file.name).write_bytes(file.read_bytes())
                return b""

            with patch.object(storage, "run", side_effect=transfer):
                proof = storage.upload_verified(config, file, config["REMOTE_ROOT"]+"/"+file.name, remote_first=True)
            self.assertEqual(uploads, [])
            self.assertEqual(proof["sha256"], storage.file_digest(file))

    def test_backup_replenishes_only_archive_content(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)/"export"
            work.mkdir()
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            item = {
                "archive": {"id": "d"*32, "digest": "a"*64},
                "volumes": [{"name": "previous.age", "bytes": 7, "sha256": "b"*64,
                             "remote_path": config["REMOTE_ROOT"]+"/previous.age"}],
            }

            def download(config, remote, target, name, size, checksum):
                path = Path(target)/name
                path.write_bytes(b"archive")
                return path

            with patch.object(storage, "cli", return_value=[item]), \
                    patch.object(storage, "remote_download", side_effect=download), \
                    patch.object(storage, "import_encrypted") as imported:
                storage.replenish_previous_packages(config, work)

            imported.assert_called_once()
            arguments, options = imported.call_args
            self.assertEqual(arguments[0], config)
            self.assertEqual(Path(arguments[1][0]).name, "previous.age")
            self.assertEqual(arguments[2], "a"*64)
            self.assertTrue(options["content_only"])
            self.assertEqual(options["archive_id"], "d"*32)

    def test_archive_only_backup_option_skips_full_database_dump(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            stage = str(Path(directory)/"stage")
            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "cleanup_workers"), \
                    patch.object(storage, "maintenance_resources_available", return_value=True), \
                    patch.object(storage, "verify_prompt_audit_content_integrity"), \
                    patch.object(storage, "backup") as backup, \
                    patch("sys.argv", ["maintenance", "backup", "--stage", stage, "--archive-only"]):
                storage.main()

            backup.assert_called_once_with(config, stage, False, True, 900)

    def test_backup_cleans_only_after_every_archive_and_snapshot_succeeds(self):
        for failure in (None, "resume", "replenish", "windows", "snapshot", "cleanup", "integrity"):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as directory:
                config = dict(storage.DEFAULTS, HOST_ROOT=directory)
                events = []

                def step(name, result=None):
                    def run(*args, **kwargs):
                        events.append(name)
                        if failure == name:
                            raise RuntimeError(name+" failed")
                        return result
                    return run

                with patch.object(storage, "resume_pending_archives", side_effect=step("resume")), \
                        patch.object(storage, "replenish_previous_packages", side_effect=step("replenish")), \
                        patch.object(storage, "archive_windows", side_effect=step("windows", {"records": 2})), \
                        patch.object(storage, "backup_snapshot", side_effect=step("snapshot", {"acknowledged": True})), \
                        patch.object(storage, "cli", side_effect=step("cleanup", {"evicted": 2})), \
                        patch.object(storage, "verify_prompt_audit_content_integrity", side_effect=step("integrity")):
                    if failure:
                        with self.assertRaisesRegex(RuntimeError, failure+" failed"):
                            storage.backup(config, directory)
                    else:
                        result = storage.backup(config, directory)
                        self.assertEqual(result["cleanup"], {"evicted": 2})
                expected = ["resume", "replenish", "windows", "snapshot", "cleanup", "integrity"]
                if failure:
                    expected = expected[:expected.index(failure)+1]
                self.assertEqual(events, expected)

    def test_window_archives_split_and_retain_encrypted_retry_state(self):
        for upload_fails in (False, True):
            with self.subTest(upload_fails=upload_fails), tempfile.TemporaryDirectory() as directory:
                config = dict(storage.DEFAULTS, HOST_ROOT=directory, CONTAINER_ROOT=directory)
                exported = []
                verified = []

                def start(arguments, **kwargs):
                    process = Mock(returncode=0)
                    process.poll.return_value = 0
                    process.wait.return_value = 0
                    if arguments[0] == "fixture-export":
                        start = int(arguments[arguments.index("--created-from")+1])
                        before = int(arguments[arguments.index("--created-before")+1])
                        exported.append((start, before))
                        archive_path = Path(arguments[arguments.index("--out")+1])
                        archive_path.write_bytes(b"x"*((before-start)*16))
                        archive = {"id": storage.uuid.uuid4().hex, "digest": storage.file_digest(archive_path),
                                   "record_count": before-start, "bytes": archive_path.stat().st_size}
                        kwargs["stdout"].write(json.dumps(archive).encode()+b"\n")
                    else:
                        self.assertEqual(arguments[0], "age")
                        process.stdout = io.BytesIO(b"encrypted archive")
                    return process

                def upload(config, path, remote, remote_first=False):
                    self.assertFalse((path.parent/"archive.tar.zst").exists())
                    if upload_fails:
                        raise RuntimeError("network unavailable")
                    return {"name": path.name, "bytes": path.stat().st_size,
                            "sha256": storage.file_digest(path), "remote_path": remote}

                def verify(config, *arguments):
                    self.assertEqual(arguments[0], "verify")
                    verified.append(arguments)
                    return {"verified": True}

                with patch.object(storage, "WINDOW_ARCHIVE_BYTES", 32), \
                        patch.object(storage, "VOLUME_BYTES", 16), \
                        patch.object(storage.shutil, "disk_usage", return_value=Mock(free=10 << 30)), \
                        patch.object(storage, "audit_command", side_effect=lambda config, *args: ["fixture-export", *args]), \
                        patch.object(storage.subprocess, "Popen", side_effect=start), \
                        patch.object(storage, "run", return_value=b"age1fixture"), \
                        patch.object(storage, "cleanup_workers"), \
                        patch.object(storage, "upload_verified", side_effect=upload), \
                        patch.object(storage, "cli", side_effect=verify):
                    if upload_fails:
                        with self.assertRaisesRegex(RuntimeError, "network unavailable"):
                            storage.archive_window(config, 100, 104)
                    else:
                        result = storage.archive_window(config, 100, 104)
                        self.assertEqual(result["status"], "split")
                        self.assertEqual(result["records"], 4)
                if upload_fails:
                    self.assertEqual(exported, [(100, 104), (100, 102)])
                    pending = list(Path(directory).glob("export-*/resume.json"))
                    self.assertEqual(len(pending), 1)
                    resume = json.loads(pending[0].read_text())
                    self.assertEqual(len(resume["volumes"]), 2)
                    self.assertFalse((pending[0].parent/"archive.tar.zst").exists())
                    self.assertTrue(all((pending[0].parent/entry["name"]).is_file() for entry in resume["volumes"]))
                    self.assertEqual(verified, [])
                else:
                    self.assertEqual(exported, [(100, 104), (100, 102), (102, 104)])
                    self.assertEqual(len(verified), 2)
                    self.assertEqual(list(Path(directory).iterdir()), [])

    def test_pending_archive_older_than_the_catalog_page_is_still_verified(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            work = Path(directory)/("export-"+"c"*32)
            work.mkdir()
            volume = work/"old.age"
            volume.write_bytes(b"saved encrypted archive")
            archive = {"id": "a"*32, "digest": "b"*64}
            resume = {"archive": archive, "manifest_name": "old.volumes.json",
                      "volumes": [{"name": volume.name, "bytes": volume.stat().st_size, "sha256": storage.file_digest(volume)}]}
            storage.write_json(work/"resume.json", resume)
            with patch.object(storage, "cli", side_effect=[[], {"verified": True}]) as command, \
                    patch.object(storage, "upload_verified", return_value={}):
                storage.resume_pending_archives(config)
            self.assertEqual(command.call_args.args[1:6], ("verify", "--id", archive["id"], "--digest", archive["digest"]))
            self.assertFalse(work.exists())

    def test_manifest_compaction_command_uses_the_locked_maintenance_cli(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            with patch.object(storage, "configuration", return_value=config), \
                    patch.object(storage, "cleanup_workers"), \
                    patch.object(storage, "maintenance_resources_available", return_value=True), \
                    patch.object(storage, "verify_prompt_audit_content_integrity"), \
                    patch.object(storage, "cli") as command, \
                    patch("sys.argv", ["maintenance", "compact-manifests"]):
                storage.main()

            command.assert_called_once_with(config, "compact-manifests", "--batch", "500")

    def test_archive_import_reports_bounded_child_error_and_content_only_flag(self):
        class Process:
            def __init__(self):
                self.stdout = io.BytesIO(b"encrypted archive")

            def poll(self):
                return 0

            def wait(self):
                return 0

        config = dict(storage.DEFAULTS)
        processes = [(Process(), Process()), (Process(), Process())]
        archive_digest = storage.hashlib.sha256(b"encrypted archive").hexdigest()

        def failed_import(*arguments, **kwargs):
            kwargs["stdout"].write(b"ignored="+b"x"*10000+b"\narchive exceeds cache limit token=private-value")
            return Mock(returncode=1)

        with patch.object(storage, "decrypt_process", side_effect=processes), \
                patch.object(storage, "audit_command", return_value=["new-api"]) as command, \
                patch.object(storage.subprocess, "run", side_effect=failed_import):
            with self.assertRaises(RuntimeError) as raised:
                storage.import_encrypted(config, [Path("archive.age")], archive_digest, content_only=True, archive_id="a"*32)

        self.assertIn("archive import rejected", str(raised.exception))
        self.assertIn("archive exceeds cache limit", str(raised.exception))
        self.assertNotIn("private-value", str(raised.exception))
        self.assertLess(len(str(raised.exception)), 2200)
        command.assert_called_once_with(config, "import", "--content-only", "--id", "a"*32,
                                        "--digest", archive_digest, "/dev/stdin", input_stream=True)

    def test_pending_archive_resume_keeps_encrypted_parts_until_verified(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            work = Path(directory)/("export-"+"c"*32)
            work.mkdir()
            volume_name = "audit-2026-11-21-"+"d"*32+".tar.zst.age.part-000001"
            payload = b"complete encrypted volume"
            (work/volume_name).write_bytes(payload)
            archive = {"id": "a"*32, "digest": "b"*64}
            resume = {"format": 1, "archive": archive,
                      "manifest_name": "audit-2026-11-21-"+"d"*32+".volumes.json",
                      "volumes": [{"name": volume_name, "bytes": len(payload), "sha256": storage.file_digest(work/volume_name)}],
                      "acknowledge": True}
            storage.write_json(work/"resume.json", resume)
            catalog = [{"archive": dict(archive, status="ready")}]
            proof = dict(resume["volumes"][0], remote_path=config["REMOTE_ROOT"]+"/"+volume_name)
            with patch.object(storage, "cli", side_effect=[catalog, None]) as command, \
                    patch.object(storage, "upload_verified", return_value=proof) as upload:
                storage.resume_pending_archives(config)
            self.assertFalse(work.exists())
            self.assertEqual(upload.call_count, 2)
            self.assertEqual(command.call_args.args[1], "verify")

        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            work = Path(directory)/("export-"+"c"*32)
            work.mkdir()
            volume_name = "audit-2026-11-21-"+"d"*32+".tar.zst.age.part-000001"
            payload = b"complete encrypted volume"
            (work/volume_name).write_bytes(payload)
            archive = {"id": "a"*32, "digest": "b"*64}
            resume = {"format": 1, "archive": archive,
                      "manifest_name": "audit-2026-11-21-"+"d"*32+".volumes.json",
                      "volumes": [{"name": volume_name, "bytes": len(payload), "sha256": storage.file_digest(work/volume_name)}]}
            storage.write_json(work/"resume.json", resume)
            with patch.object(storage, "cli", return_value=[{"archive": dict(archive, status="ready")}]), \
                    patch.object(storage, "upload_verified", side_effect=RuntimeError("network unavailable")):
                with self.assertRaisesRegex(RuntimeError, "network unavailable"):
                    storage.resume_pending_archives(config)
            self.assertTrue(work.exists())
            self.assertEqual(json.loads((work/"resume.json").read_text())["last_error"], "network unavailable")

        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            work = Path(directory)/("export-"+"c"*32)
            work.mkdir()
            storage.write_json(work/"resume.json", {"archive": {"id": "a"*32, "digest": "b"*64}})
            with patch.object(storage, "cli", return_value=[{"archive": {"id": "a"*32, "digest": "c"*64, "status": "verified"}}]):
                with self.assertRaisesRegex(RuntimeError, "no longer matches"):
                    storage.resume_pending_archives(config)
            self.assertTrue(work.exists(), "a digest mismatch must retain the local recovery state")

    def test_interrupted_import_resumes_and_extra_files_are_rejected_before_import(self):
        with tempfile.TemporaryDirectory() as directory:
            config = dict(storage.DEFAULTS, HOST_ROOT=directory)
            job_dir = Path(directory)/"imports"/"job-1"
            job_dir.mkdir(parents=True)
            volume = job_dir/"day.part-000001"
            volume.write_bytes(b"ciphertext")
            descriptor = job_dir/"day.volumes.json"
            item = {"name": volume.name, "bytes": volume.stat().st_size, "sha256": storage.file_digest(volume)}
            storage.write_json(descriptor, {"format": 1, "archive": {"digest": "a"*64}, "volumes": [item]})
            files = [item, {"name": descriptor.name, "bytes": descriptor.stat().st_size, "sha256": storage.file_digest(descriptor)}]
            job = {"id": "job-1", "status": "running", "files": files}
            storage.write_json(job_dir/"ready.json", job)
            storage.write_json(job_dir/"status.json", job)
            with patch.object(storage, "import_encrypted") as imported:
                storage.import_jobs(config)
            self.assertEqual(imported.call_count, 1)
            self.assertEqual(json.loads((job_dir/"status.json").read_text())["status"], "done")

            job_dir = Path(directory)/"imports"/"job-2"
            job_dir.mkdir()
            volume = job_dir/"day.part-000001"; volume.write_bytes(b"ciphertext")
            descriptor = job_dir/"day.volumes.json"
            storage.write_json(descriptor, {"format": 1, "archive": {"digest": "a"*64}, "volumes": [item]})
            extra = job_dir/"extra.age"; extra.write_bytes(b"unused")
            files = [{"name": file.name, "bytes": file.stat().st_size, "sha256": storage.file_digest(file)} for file in (volume, descriptor, extra)]
            storage.write_json(job_dir/"ready.json", {"id": "job-2", "status": "queued", "files": files})
            with patch.object(storage, "import_encrypted") as imported:
                storage.import_jobs(config)
            imported.assert_not_called()
            self.assertEqual(json.loads((job_dir/"status.json").read_text())["status"], "failed")

    def test_backup_patch_keeps_other_service_backup_and_is_idempotent(self):
        original = '''#!/bin/bash
BPC="/usr/local/bin/BaiduPCS-Go"
if [ shortage ]; then
  echo "SKIP backup: free insufficient"
  rm -rf "$WORK"
  exit 0
fi
if [ encryption_shortage ]; then
  echo "SKIP backup: free insufficient for encryption"
  rm -rf "$WORK"
  exit 0
fi
if docker ps --format '{{.Names}}' | grep -qx "newapi-postgres"; then
  docker exec newapi-postgres pg_dump -U newapi -d newapi 2>/dev/null | gzip > "$STAGE/newapi-postgres.sql.gz"
fi
other service backup
upload_to_baidu() {
  UP_OUT=$(timeout "$tmo" "$BPC" upload "$archive" "$REMOTE_DIR/" 2>&1)
}
mapfile -t OLD < <("$BPC" ls "$REMOTE_DIR" 2>/dev/null | sort | head -1)
for f in "${OLD[@]}"; do
  [ -n "$f" ] && "$BPC" rm "$REMOTE_DIR/$f" >/dev/null 2>&1
done
if [ ! -s "$STAGE/newapi-postgres.sql.gz" ] || [ ! -d "$STAGE/etc/caddy" ]; then
suffix
'''
        patched = installer.patch_backup(original)
        self.assertIn("other service backup", patched)
        self.assertIn("newapi-postgres.dump", patched)
        self.assertIn("/opt/new-api/docker-compose.override.yml", patched)
        self.assertIn("/usr/local/bin/pa-weekly-compact.sh", patched)
        self.assertIn("/usr/local/bin/pa-delete-evicted.sh", patched)
        self.assertIn("/etc/ccs-prompt-audit-baidu", patched)
        self.assertIn('cp -a --parents "$path" "$STAGE/prompt-audit-host/"', patched)
        self.assertIn('[ -f /etc/ccs-prompt-audit-storage.enabled ] && [ -x /usr/local/bin/ccs-prompt-audit-baidu ]', patched)
        self.assertIn('BPC_DIRECT=(env -u HTTP_PROXY -u HTTPS_PROXY -u ALL_PROXY -u http_proxy -u https_proxy -u all_proxy)', patched)
        self.assertIn('timeout "$tmo" "${BPC_DIRECT[@]}" "$BPC" upload', patched)
        self.assertIn('mapfile -t OLD < <("${BPC_DIRECT[@]}" "$BPC" ls', patched)
        self.assertIn('&& "${BPC_DIRECT[@]}" "$BPC" rm', patched)
        self.assertIn("exec 9>/opt/new-api/data/prompt-audit-maintenance/host-backup.lock", patched)
        self.assertIn('flock -w "${PROMPT_AUDIT_BACKUP_LOCK_WAIT_SECONDS:-21600}" 9', patched)
        self.assertIn('backup --host-lock-fd 9 --stage "$STAGE"', patched)
        self.assertIn("CCS backup failed: prompt audit maintenance remained busy", patched)
        self.assertNotIn('echo "SKIP backup: free insufficient"\n  rm -rf "$WORK"\n  exit 0', patched)
        self.assertEqual(patched.count('  rm -rf "$WORK"\n  exit 1\nfi'), 2)
        self.assertEqual(installer.patch_backup(patched), patched)
        with self.assertRaises(RuntimeError):
            installer.patch_backup("unreviewed script")

    def test_compose_patch_only_changes_app_import_environment(self):
        original = "services:\n  new-api:\n    image: ghcr.io/hhszzzz/new-api:main\n    environment:\n      EXISTING: preserved\n    labels:\n      label: preserved\n  new-api-updater:\n    image: updater\n"
        patched = installer.patch_compose(original)
        self.assertIn("      EXISTING: preserved", patched)
        self.assertTrue(patched.endswith("  new-api-updater:\n    image: updater\n"))
        self.assertEqual(installer.patch_compose(patched), patched)

    def test_cleanup_unit_is_hourly_and_bounded(self):
        service = installer.unit("cleanup", 43200)
        timer = installer.timer("cleanup", 60)
        self.assertIn("ExecStart=/usr/local/bin/ccs-prompt-audit-storage.py cleanup", service)
        self.assertIn("TimeoutStartSec=43200", service)
        self.assertIn("Restart=on-failure", service)
        self.assertIn("StartLimitBurst=3", service)
        self.assertIn("OnUnitActiveSec=60min", timer)
        self.assertIn("Persistent=true", installer.timer("cleanup", 60))
        self.assertIn("OnCalendar=*-*-* 19:30:00 UTC", installer.timer("cleanup", 60, 30, 19))

    def test_weekly_compaction_uses_shared_lock_and_current_schema(self):
        script = Path(__file__).with_name("pa-weekly-compact.sh").read_text()
        self.assertIn('flock -w "$LOCK_WAIT_SECONDS" 9', script)
        self.assertIn("prompt_audit_contents", script)
        self.assertIn("WHERE data IS NULL AND ref_count > 0", script)
        self.assertIn("to_regclass", script)
        self.assertNotIn("prompt_audit_content_refs", script)
        self.assertIn("exit 2", script)
        self.assertIn("PA_COMPACT_DRY_RUN", script)
        self.assertIn("OnFailure=ccs-backup-notify@%n.service", installer.compact_unit())
        self.assertIn("Persistent=true", installer.compact_timer())

    def test_installer_disables_legacy_retention_before_enabling_current_timers(self):
        replies = [Mock(returncode=0), Mock(returncode=0, stdout="/etc/systemd/system/ccs-prompt-audit-retention.timer\n"),
                   Mock(returncode=0), Mock(returncode=0, stdout="/etc/systemd/system/ccs-prompt-audit-cleanup.timer\n"),
                   Mock(returncode=0), Mock(returncode=0)]
        with patch.object(installer.subprocess, "run", side_effect=replies) as command:
            installer.activate_systemd_timers()
        calls = [item.args[0] for item in command.call_args_list]
        self.assertEqual(calls[0], ["systemctl", "daemon-reload"])
        self.assertEqual(calls[2], ["systemctl", "disable", "--now", "ccs-prompt-audit-retention.timer"])
        self.assertEqual(calls[4], ["systemctl", "disable", "--now", "ccs-prompt-audit-cleanup.timer"])
        self.assertEqual(calls[5][0:2], ["systemctl", "enable"])
        self.assertNotIn("ccs-prompt-audit-cleanup.timer", calls[5])
        self.assertIn("ccs-prompt-audit-compact.timer", calls[5])

    def test_installer_skips_missing_legacy_retention_unit(self):
        replies = [Mock(returncode=0), Mock(returncode=0, stdout=""),
                   Mock(returncode=0, stdout=""), Mock(returncode=0)]
        with patch.object(installer.subprocess, "run", side_effect=replies) as command:
            installer.activate_systemd_timers()
        calls = [item.args[0] for item in command.call_args_list]
        self.assertEqual(len(calls), 4)
        self.assertFalse(any("disable" in call for call in calls))

    def test_storage_jobs_have_hourly_timers_and_own_timeouts(self):
        commands = ("stats", "disk-check")
        self.assertTrue(all("OnUnitActiveSec=60min" in installer.timer(command, 60) for command in commands))
        self.assertTrue(all("TimeoutStartSec=900" in installer.unit(command, 900) for command in commands))
        self.assertIn("TimeoutStartSec=43200", installer.unit("cleanup", 43200))
        self.assertIn("TimeoutStartSec=43200", Path(installer.__file__).read_text())
        self.assertIn("fcntl.flock(host_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)", Path(__file__).with_name("prompt-audit-storage.py").read_text())



if __name__ == "__main__":
    unittest.main()
