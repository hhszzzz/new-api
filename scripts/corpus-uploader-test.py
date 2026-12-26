#!/usr/bin/env python3
import importlib.util
import json
import os
import sys
import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import Mock, patch


SPEC = importlib.util.spec_from_file_location("corpus_uploader", Path(__file__).with_name("corpus-uploader.py"))
uploader = importlib.util.module_from_spec(SPEC)
sys.modules[SPEC.name] = uploader
SPEC.loader.exec_module(uploader)


class CorpusUploaderTests(unittest.TestCase):
    def config(self, root):
        return uploader.Config({
            **uploader.DEFAULTS,
            "CORPUS_ROOT": str(root),
            "AGE_KEY": "age1recipient",
            "NOTIFY": str(root / "notify"),
            "HOT_RETENTION_HOURS": "48",
            "MAX_HOT_BYTES": "1000000",
        })

    def test_upload_checks_meta_without_download_and_moves_plaintext_to_hot(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            ready = root / "ready"
            ready.mkdir()
            tar = ready / "corpus-2026-12-26-001.tar"
            tar.write_bytes(b"training corpus")
            meta = ready / (tar.name + ".meta.json")
            meta.write_text(json.dumps({"format": "prompt-audit-corpus-v1"}))
            config = self.config(root)

            class FakeAge:
                returncode = 0

                def __init__(self, _arguments, **kwargs):
                    kwargs["stdout"].write(b"encrypted corpus")

                def communicate(self):
                    return b"", b""

            responses = [Mock(stdout=b"", returncode=0), Mock(stdout=b'{"size": 16}', returncode=0)]
            with patch.object(uploader.subprocess, "Popen", FakeAge), \
                    patch.object(uploader, "run_command", side_effect=responses) as command, \
                    patch.object(uploader.shutil, "disk_usage", return_value=Mock(free=uploader.MIN_FREE_BYTES)):
                uploader.upload_one(config, meta)
            self.assertEqual(command.call_count, 2)
            self.assertEqual(command.call_args_list[1].args[0][1], "meta")
            self.assertFalse(any("download" in str(call) for call in command.call_args_list))
            self.assertEqual((root / "hot" / tar.name).read_bytes(), b"training corpus")
            self.assertTrue((root / "hot" / meta.name).exists())
            self.assertFalse(tar.exists())

    def test_age_identity_file_is_converted_to_public_recipient(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            tar = root / "corpus-2026-12-26-pack.tar"
            tar.write_bytes(b"training corpus")
            identity = root / "keys.txt"
            identity.write_text("AGE-SECRET-KEY-1example")
            config = self.config(root)
            config.values["AGE_KEY"] = str(identity)

            class FakeAge:
                returncode = 0
                last_arguments = None

                def __init__(self, arguments, **kwargs):
                    type(self).last_arguments = arguments
                    kwargs["stdout"].write(b"encrypted corpus")

                def communicate(self):
                    return b"", b""

            commands = Mock(return_value=Mock(stdout=b"age1derivedrecipient\n"))
            with patch.object(uploader.subprocess, "Popen", FakeAge), \
                    patch.object(uploader, "run_command", commands), \
                    patch.object(uploader.shutil, "disk_usage", return_value=Mock(free=uploader.MIN_FREE_BYTES)):
                encrypted = uploader.encrypt_tar(config, tar)
            self.assertEqual(commands.call_args.args[0], ["age-keygen", "-y", str(identity)])
            self.assertEqual(FakeAge.last_arguments[:3], ["age", "-r", "age1derivedrecipient"])
            self.assertTrue(encrypted.is_file())

    def test_empty_age_key_is_rejected_before_starting_age(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            tar = root / "corpus.tar"
            tar.write_bytes(b"sample")
            config = self.config(root)
            config.values["AGE_KEY"] = ""
            with patch.object(uploader.subprocess, "Popen") as popen:
                with self.assertRaisesRegex(RuntimeError, "AGE_KEY is required"):
                    uploader.encrypt_tar(config, tar)
            popen.assert_not_called()

    def test_rclone_upload_uses_copyto_and_size_json(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            ready = root / "ready"
            ready.mkdir()
            tar = ready / "corpus-2026-12-26-pack.tar"
            tar.write_bytes(b"training corpus")
            meta = ready / (tar.name + ".meta.json")
            meta.write_text("{}")
            config = self.config(root)
            config.values["RCLONE_REMOTE"] = "cold:corpus"

            class FakeAge:
                returncode = 0

                def __init__(self, _arguments, **kwargs):
                    kwargs["stdout"].write(b"encrypted corpus")

                def communicate(self):
                    return b"", b""

            commands = [Mock(stdout=b"", returncode=0), Mock(stdout=b'{"bytes":16}', returncode=0)]
            with patch.object(uploader.subprocess, "Popen", FakeAge), \
                    patch.object(uploader, "run_command", side_effect=commands) as run, \
                    patch.object(uploader.shutil, "disk_usage", return_value=Mock(free=uploader.MIN_FREE_BYTES)):
                uploader.upload_one(config, meta)
            self.assertEqual(run.call_args_list[0].args[0][0:2], ["rclone", "copyto"])
            self.assertEqual(run.call_args_list[1].args[0][0:3], ["rclone", "size", "--json"])
            self.assertFalse(any("BaiduPCS-Go" in str(call) for call in run.call_args_list))

    def test_age_key_is_required_and_hot_package_parts_share_a_base_name(self):
        self.assertEqual(uploader.DEFAULTS["CORPUS_ROOT"], "/data/prompt-audit-corpus")
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            hot = root / "hot"
            hot.mkdir()
            (hot / "corpus-pack.tar").write_bytes(b"tar")
            (hot / "corpus-pack.tar.meta.json").write_text("{}")
            (hot / "corpus-other.tar").write_bytes(b"tar")
            config = self.config(root)
            packages = uploader.hot_packages(config)
            self.assertEqual(len(packages), 2)
            pair = next(package for package in packages if len(package) == 2)
            self.assertEqual({path.name for path in pair}, {"corpus-pack.tar", "corpus-pack.tar.meta.json"})

    def test_notify_passes_level_and_message_to_configured_script(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            config = self.config(root)
            with patch.object(uploader.subprocess, "run") as run:
                uploader.notify(config, "error", "corpus upload failed")
            self.assertEqual(run.call_args.args[0], [config.NOTIFY, "error", "corpus upload failed"])

    def test_failed_upload_notifies_and_hot_cleanup_still_evicts_oldest_bytes(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            ready = root / "ready"
            ready.mkdir()
            (ready / "corpus-pending.tar").write_bytes(b"pending")
            (ready / "corpus-pending.tar.meta.json").write_text("{}")
            hot = root / "hot"
            hot.mkdir()
            old = hot / "corpus-old.tar"
            recent = hot / "corpus-recent.tar"
            old.write_bytes(b"old")
            recent.write_bytes(b"recent")
            os.utime(old, (1, 1))
            os.utime(recent, (2, 2))
            config = self.config(root)
            config.values["MAX_HOT_BYTES"] = "6"
            config.values["HOT_RETENTION_HOURS"] = "100000000"
            with patch.object(uploader, "upload_one", side_effect=RuntimeError("BDUSS expired")), \
                    patch.object(uploader, "notify") as notify:
                self.assertEqual(uploader.process(config), 1)
            notify.assert_called_once_with(config, "error", "corpus upload failed: BDUSS expired")
            self.assertFalse(old.exists())
            self.assertTrue(recent.exists())

    def test_status_reports_packages_and_state(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root / "ready").mkdir()
            (root / "hot").mkdir()
            (root / "ready" / "corpus-a.tar").write_bytes(b"abc")
            (root / "ready" / "corpus-a.tar.meta.json").write_text("{}")
            (root / "hot" / "corpus-b.tar").write_bytes(b"abc")
            (root / "hot" / "corpus-b.tar.meta.json").write_text("{}")
            config = self.config(root)
            uploader.save_state(config, {"last_upload_time": "now", "last_error": "old"})
            value = uploader.status(config)
            self.assertEqual(value["pending"]["count"], 1)
            self.assertEqual(value["hot"]["count"], 1)
            self.assertEqual(value["last_error"], "old")

    def test_meta_size_parses_baidu_chinese_file_size(self):
        self.assertEqual(uploader.meta_size("文件大小          267700216, 255.30MB".encode()), 267700216)


if __name__ == "__main__":
    unittest.main()
