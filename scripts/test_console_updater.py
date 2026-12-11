import hashlib
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import console_updater as update


class UpdaterTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        (self.root / "settings.json").write_text(json.dumps(dict(
            url="http://127.0.0.1:11480", bin=str(self.root / "bin"), job="gui/501/test", gh="gh")))
        (self.root / "drain.key").write_text("a" * 32)
        self.worker = update.Updater(self.root)
        self.sha = "1" * 40
        self.archive = io.BytesIO()
        with zipfile.ZipFile(self.archive, "w") as z:
            z.writestr("fusion-console-darwin-arm64", b"binary")
            z.writestr("sidecar/harnessd.py", b"sidecar")
            z.writestr("../unrequested", b"extra")
        self.data = self.archive.getvalue()
        self.artifact = dict(name="fusion-console-darwin-arm64", expired=False,
                             workflow_run=dict(head_sha=self.sha, id=7), id=23,
                             digest="sha256:" + hashlib.sha256(self.data).hexdigest())

    def stage(self):
        with patch.object(self.worker, "github", return_value={"artifacts": [self.artifact]}), \
             patch.object(update.platform, "machine", return_value="arm64"), \
             patch.object(update, "fetch", side_effect=lambda args, path: path.write_bytes(self.data)):
            return self.worker.stage(self.sha, 7)

    def test_matching_digest_and_exact_files(self):
        stage = self.stage()
        self.assertEqual((stage / "fusion-console").read_bytes(), b"binary")
        self.assertEqual((stage / "sidecar/harnessd.py").read_bytes(), b"sidecar")
        self.assertFalse((self.root / "unrequested").exists())

    def test_invalid_digest_leaves_installed_files_alone(self):
        self.artifact["digest"] = "sha256:" + "0" * 64
        with self.assertRaisesRegex(RuntimeError, "SHA-256"):
            self.stage()
        self.assertFalse((self.root / "artifact-stage").exists())

    def test_artifact_from_another_run_is_rejected(self):
        self.artifact["workflow_run"]["id"] = 90
        with self.assertRaises(RuntimeError):
            self.stage()

    def test_newer_local_head_never_downgrades(self):
        self.worker.pref["auto"] = True
        with patch.object(self.worker, "health", return_value={"revision": "2" * 40}), \
             patch.object(self.worker, "newest", return_value=(self.sha, "main", 7)), \
             patch.object(self.worker, "github", return_value={"status": "behind"}), \
             patch.object(self.worker, "stage") as stage:
            self.worker.tick()
        stage.assert_not_called()
        self.assertFalse(self.worker.snapshot()["available"])

    def build(self, error):
        with patch.object(self.worker, "health", return_value={"revision": "2" * 40}), \
             patch.object(self.worker, "newest", return_value=(self.sha, "main", 7)), \
             patch.object(self.worker, "github", return_value={"status": "ahead"}), \
             patch.object(self.worker, "stage", side_effect=error):
            self.worker.tick()

    def test_network_drop_during_download_retries_next_cycle(self):
        self.worker.pref["target"] = self.sha
        for error in (update.subprocess.CalledProcessError(1, ["gh"]), update.subprocess.TimeoutExpired(["gh"], 180)):
            with self.assertRaises(update.TransientError):
                self.build(error)
            self.assertNotIn("failed", self.worker.pref)
            self.assertEqual(self.worker.pref["target"], self.sha)
        with patch.object(self.worker, "health", return_value={"revision": "2" * 40}), \
             patch.object(self.worker, "stage", side_effect=RuntimeError("stop")) as stage:
            with self.assertRaises(RuntimeError):
                self.worker.tick()
        stage.assert_called_once()

    def fetch(self, script, **kw):
        path = self.root / "download"
        update.fetch([update.sys.executable, "-c", script], path, poll=0.05, **kw)
        return path.read_bytes()

    def test_slow_download_keeps_going_while_it_makes_progress(self):
        script = "import sys,time\nfor _ in range(8):\n sys.stdout.write('x'); sys.stdout.flush(); time.sleep(0.1)"
        self.assertEqual(self.fetch(script, stall=0.5, limit=10), b"x" * 8)

    def test_stalled_download_is_cut_off(self):
        script = "import sys,time\nsys.stdout.write('x'); sys.stdout.flush(); time.sleep(30)"
        with self.assertRaises(update.subprocess.TimeoutExpired):
            self.fetch(script, stall=0.3, limit=10)

    def test_download_that_trickles_past_the_ceiling_is_cut_off(self):
        script = "import sys,time\nwhile True:\n sys.stdout.write('x'); sys.stdout.flush(); time.sleep(0.05)"
        with self.assertRaises(update.subprocess.TimeoutExpired):
            self.fetch(script, stall=5, limit=0.4)

    def test_failed_download_reports_exit_code(self):
        with self.assertRaises(update.subprocess.CalledProcessError):
            self.fetch("raise SystemExit(3)", stall=5, limit=10)

    def test_unusable_build_is_marked_failed(self):
        self.worker.pref["target"] = self.sha
        with self.assertRaises(RuntimeError):
            self.build(RuntimeError("此版本的 macOS 构建不可用或已过期"))
        self.assertEqual(self.worker.pref["failed"], self.sha)
        self.assertNotIn("target", self.worker.pref)

    def test_restart_reloads_agent_so_btm_records_new_program(self):
        plist = self.root / "test.plist"
        plist.write_text("<plist/>")
        self.worker.config["plist"] = str(plist)
        calls = []
        def run(args, **kw):
            calls.append(args)
            if args[1] == "bootstrap" and len([c for c in calls if c[1] == "bootstrap"]) == 1:
                raise update.subprocess.CalledProcessError(5, args)
        with patch.object(update.subprocess, "run", side_effect=run), patch.object(update.time, "sleep"):
            self.worker.restart()
        self.assertEqual(calls[0], ["/bin/launchctl", "bootout", "gui/501/test"])
        self.assertEqual(calls[1:], [["/bin/launchctl", "bootstrap", "gui/501", str(plist)]] * 2)
        self.assertFalse(any(c[1] == "kickstart" for c in calls))

    def test_restart_without_plist_falls_back_to_kickstart(self):
        self.worker.config["plist"] = str(self.root / "missing.plist")
        calls = []
        with patch.object(update.subprocess, "run", side_effect=lambda args, **kw: calls.append(args)):
            self.worker.restart()
        self.assertEqual(calls, [["/bin/launchctl", "kickstart", "-k", "gui/501/test"]])

    def test_default_plist_follows_job_label(self):
        self.assertEqual(self.worker.plist(), Path.home() / "Library" / "LaunchAgents" / "test.plist")


if __name__ == "__main__":
    unittest.main()
