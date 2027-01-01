import json
import logging
import shutil
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))

import freelancer_acceptor
from freelancer_acceptor import next_version_dir, run_checks, write_reports
from freelancer_execution_guard import ExecutionGuardError


def make_builder_vdir(root: Path, version: str, files: dict, with_summary: bool = True,
                      with_log: bool = True, log_text: str = "done\n") -> Path:
    vdir = root / "builder" / version
    vdir.mkdir(parents=True, exist_ok=True)
    (vdir / "deliverables.json").write_text(json.dumps({"files": list(files.keys())}), encoding="utf-8")
    for name, content in files.items():
        target = vdir / name
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(content, encoding="utf-8")
    if files:
        first = next(iter(files))
        acceptance = [{"criterion": "deliverable exists", "evidence": first}]
        (vdir / "acceptance.json").write_text(json.dumps(acceptance), encoding="utf-8")
    if with_summary:
        (vdir / "summary.en.md").write_text("English summary", encoding="utf-8")
        (vdir / "summary.zh.md").write_text("中文摘要", encoding="utf-8")
    if with_log:
        (vdir / "run.log").write_text(log_text, encoding="utf-8")
    return vdir


class NextVersionDirTests(unittest.TestCase):
    def test_empty(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertEqual(next_version_dir(Path(tmp) / "builder"), "v001")

    def test_increments(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "builder"
            root.mkdir(parents=True)
            (root / "v001").mkdir()
            (root / "v003").mkdir()
            self.assertEqual(next_version_dir(root), "v004")


class RunChecksTests(unittest.TestCase):
    def test_pass_full_mode(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "pass", result)

    def test_fail_missing_deliverable_file(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (vdir / "output" / "report.md").unlink()
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            self.assertTrue(any(not c["ok"] for c in result["checks"]))

    def test_fail_missing_english_summary(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "x"})
            (vdir / "summary.en.md").unlink()
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_fail_fatal_in_log(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"out.txt": "x"}, log_text="FATAL: crash\n")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_light_mode_skips_log_check(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"out.txt": "x"}, log_text="FATAL: crash\n")
            result = run_checks(root, light=True)
            self.assertEqual(result["status"], "pass", result)

    def test_picks_highest_version(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"old.txt": "old"})
            make_builder_vdir(root, "v002", {"new.txt": "new"})
            result = run_checks(root, light=False)
            self.assertEqual(result["version"], "v002")

    def test_fail_empty_deliverable(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"out.txt": ""})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_fail_no_builder_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            result = run_checks(Path(tmp), light=False)
            self.assertEqual(result["status"], "fail")

    def test_fail_declared_path_escaping_version_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            vdir = root / "builder" / "v001"
            (vdir / "deliverables.json").write_text(
                json.dumps({"files": ["output/report.md", "../evil.txt"]}), encoding="utf-8"
            )
            (root / "evil.txt").write_text("outside", encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            escape_checks = [c for c in result["checks"] if "escape" in c["detail"]]
            self.assertTrue(escape_checks, result["checks"])

    def test_fail_empty_declared_path_escaping_version_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"out.txt": "x"})
            vdir = root / "builder" / "v001"
            (vdir / "deliverables.json").write_text(
                json.dumps({"files": ["../evil.txt"]}), encoding="utf-8"
            )
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")


class WriteReportsTests(unittest.TestCase):
    def test_records_canonical_id(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            result = {"status": "pass", "version": "v001", "checks": []}
            write_reports(root, "v001", result, canonical_id="freelancer:40877696")
            report = json.loads((root / "acceptor" / "v001" / "report.json").read_text(encoding="utf-8"))
            self.assertEqual(report["canonical_id"], "freelancer:40877696")


class ExecutionGuardTests(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory()
        self.root = Path(self.tempdir.name)
        self.project_dir = self.root / "project"
        make_builder_vdir(self.project_dir, "v001", {"out.txt": "result"})
        self.console_dir = self.root / "console"
        self.argv = [
            "freelancer_acceptor.py",
            "--project-dir", str(self.project_dir),
            "--canonical-id", "freelancer:1001",
            "--console-dir", str(self.console_dir),
        ]

    def tearDown(self):
        self.tempdir.cleanup()

    def test_main_denies_missing_ownership_before_checks(self):
        error = ExecutionGuardError("ownership_missing")
        with (
            patch.object(freelancer_acceptor, "require_execution", side_effect=error) as guard,
            patch.object(freelancer_acceptor, "run_checks") as checks,
            patch("sys.argv", self.argv),
        ):
            self.assertEqual(freelancer_acceptor.main(), 1)
        self.assertEqual(guard.call_args.args, (
            self.console_dir, "freelancer_account", "freelancer:authenticated-user", "acceptor.report",
        ))
        checks.assert_not_called()
        self.assertFalse((self.project_dir / "acceptor").exists())

    def test_main_denies_epoch_change_before_writing_reports(self):
        snapshot = {"epoch": 1}
        calls = []

        def fake_guard(*args, **kwargs):
            calls.append((args, kwargs))
            if kwargs.get("snapshot") is not None:
                raise ExecutionGuardError("ownership_epoch_changed")
            return snapshot

        with (
            patch.object(freelancer_acceptor, "require_execution", side_effect=fake_guard),
            patch("sys.argv", self.argv),
        ):
            self.assertEqual(freelancer_acceptor.main(), 1)
        self.assertEqual(len(calls), 2)
        self.assertIs(calls[1][1]["snapshot"], snapshot)
        self.assertFalse((self.project_dir / "acceptor").exists())

    def test_main_writes_report_with_valid_ownership_from_environment(self):
        snapshot = {"epoch": 1}
        calls = []

        def fake_guard(*args, **kwargs):
            calls.append((args, kwargs))
            return snapshot

        argv = self.argv[:-2]
        with (
            patch.object(freelancer_acceptor, "require_execution", side_effect=fake_guard),
            patch.object(freelancer_acceptor, "write_reports", wraps=freelancer_acceptor.write_reports) as write,
            patch.dict(os.environ, {"FUSION_CONSOLE_DIR": str(self.console_dir)}),
            patch("sys.argv", argv),
            self.assertLogs("freelancer_acceptor", level=logging.INFO),
        ):
            self.assertEqual(freelancer_acceptor.main(), 0)
        self.assertEqual(len(calls), 2)
        self.assertEqual(calls[0][0][0], self.console_dir)
        self.assertIs(calls[1][1]["snapshot"], snapshot)
        self.assertTrue(write.called)
        self.assertTrue((self.project_dir / "acceptor" / "v001" / "report.json").is_file())


if __name__ == "__main__":
    unittest.main()


class AcceptanceManifestTests(unittest.TestCase):
    """acceptance.json binds every quoted criterion to an evidence file."""

    def test_fail_missing_acceptance_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (root / "builder" / "v001" / "acceptance.json").unlink()
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            check = next(c for c in result["checks"] if c["name"] == "acceptance_manifest")
            self.assertFalse(check["ok"])

    def test_fail_unreadable_acceptance_manifest(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (vdir / "acceptance.json").write_text("{not json", encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_fail_acceptance_evidence_missing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (vdir / "acceptance.json").write_text(json.dumps(
                [{"criterion": "tests pass", "evidence": "output/test-run.txt"}]), encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            check = next(c for c in result["checks"] if c["name"] == "acceptance_evidence")
            self.assertIn("missing", check["detail"])

    def test_fail_acceptance_evidence_empty(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "# Report", "output/run.txt": ""})
            (vdir / "acceptance.json").write_text(json.dumps(
                [{"criterion": "run recorded", "evidence": "output/run.txt"}]), encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            check = next(c for c in result["checks"] if c["name"] == "acceptance_evidence")
            self.assertIn("empty", check["detail"])

    def test_fail_acceptance_criterion_empty(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            vdir = make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (vdir / "acceptance.json").write_text(json.dumps(
                [{"criterion": "  ", "evidence": "output/report.md"}]), encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_fail_acceptance_evidence_escapes_version_dir(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            vdir = root / "builder" / "v001"
            (vdir / "acceptance.json").write_text(json.dumps(
                [{"criterion": "c", "evidence": "../../secret.txt"}]), encoding="utf-8")
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")

    def test_light_mode_skips_acceptance(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            (root / "builder" / "v001" / "acceptance.json").unlink()
            result = run_checks(root, light=True)
            self.assertEqual(result["status"], "pass", result)

    def test_pass_evidence_with_trailing_prose(self):
        # Agents keep writing "output/x.md — description prose" into the
        # evidence field (seen live in the 2027-01-01 E2E rehearsal). The
        # file existence check is the substance; accept the leading path
        # and ignore the prose instead of spending a full rebuild.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            vdir = root / "builder" / "v001"
            (vdir / "acceptance.json").write_text(json.dumps([
                {"criterion": "c", "evidence": "output/report.md — the report demonstrates the criterion"},
                {"criterion": "d", "evidence": "output/report.md (and its siblings) — H.264 streams"},
                {"criterion": "e", "evidence": "output/report.md (see others) for detail"},
            ]), encoding="utf-8")
            result = run_checks(root, light=False)
            check = next(c for c in result["checks"] if c["name"] == "acceptance_evidence")
            self.assertTrue(check["ok"], check)

    def test_fail_prose_path_still_must_exist(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            vdir = root / "builder" / "v001"
            (vdir / "acceptance.json").write_text(json.dumps(
                [{"criterion": "c", "evidence": "output/missing.md — prose"}]), encoding="utf-8")
            result = run_checks(root, light=False)
            check = next(c for c in result["checks"] if c["name"] == "acceptance_evidence")
            self.assertFalse(check["ok"], check)


class FunctionalCompileTests(unittest.TestCase):
    """Declared code must at least compile — an empty shell cannot pass."""

    def test_fail_python_syntax_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"tool/main.py": "def broken(:\n"})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            check = next(c for c in result["checks"] if c["name"] == "functional_compile")
            self.assertFalse(check["ok"], check)

    def test_pass_compilable_python(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"tool/main.py": "print('ok')\n"})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "pass", result)
            check = next(c for c in result["checks"] if c["name"] == "functional_compile")
            self.assertTrue(check["ok"], check)

    def test_no_code_files_passes_without_compile(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"output/report.md": "# Report"})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "pass", result)
            check = next(c for c in result["checks"] if c["name"] == "functional_compile")
            self.assertTrue(check["ok"], check)
            self.assertIn("no runnable", check["detail"])

    def test_light_mode_skips_compile(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"tool/main.py": "def broken(:\n"})
            result = run_checks(root, light=True)
            self.assertEqual(result["status"], "pass", result)

    @unittest.skipUnless(shutil.which("node"), "node not installed")
    def test_fail_javascript_syntax_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            make_builder_vdir(root, "v001", {"app/index.js": "function {{{\n"})
            result = run_checks(root, light=False)
            self.assertEqual(result["status"], "fail")
            check = next(c for c in result["checks"] if c["name"] == "functional_compile")
            self.assertFalse(check["ok"], check)
