import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))

import freelancer_bidder
from freelancer_analyst import analyze_lead, write_artifact
from freelancer_bidder import (
    QuoteError,
    build_draft,
    quote_artifact_path,
    run,
)
from freelancer_execution_guard import ExecutionGuardError


def make_analysis(cid="freelancer:1001", **over):
    base = {
        "canonical_id": cid,
        "project_id": 1001,
        "title": "AI chatbot",
        "description": "Build it",
        "currency": "USD",
        "url": "https://www.freelancer.com/projects/x",
        "jobs": [{"name": "AI Chatbot"}, {"name": "Python"}],
        "budget": {"minimum": 300, "maximum": 600},
        "bid_stats": {"bid_count": 4},
    }
    base.update(over)
    return analyze_lead(base)


class BuildDraftTests(unittest.TestCase):
    def test_valid(self):
        analysis = make_analysis()
        draft = build_draft(analysis, 480.0, "usd", 7, "Will deliver in 7 days", "dahai")
        self.assertEqual(draft["canonical_id"], "freelancer:1001")
        self.assertEqual(draft["amount"], 480.0)
        self.assertEqual(draft["currency"], "USD")
        self.assertEqual(draft["status"], "draft_only")
        self.assertEqual(draft["submission"], "not_submitted")
        self.assertEqual(draft["human_gate"], "quote_approval_required")
        self.assertEqual(draft["approved_by"], "dahai")
        self.assertEqual(draft["fit_tier"], analysis["fit_tier"])

    def test_zero_amount_rejected(self):
        with self.assertRaises(QuoteError):
            build_draft(make_analysis(), 0, "USD", 5, "x", "u")

    def test_zero_duration_rejected(self):
        with self.assertRaises(QuoteError):
            build_draft(make_analysis(), 100, "USD", 0, "x", "u")

    def test_blank_pitch_rejected(self):
        with self.assertRaises(QuoteError):
            build_draft(make_analysis(), 100, "USD", 5, "   ", "u")

    def test_blank_approver_rejected(self):
        with self.assertRaises(QuoteError):
            build_draft(make_analysis(), 100, "USD", 5, "x", "  ")


class RunTests(unittest.TestCase):
    def test_missing_analysis(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            with self.assertRaises(QuoteError):
                run(base / "a", base / "q", "freelancer:9", 100, "USD", 5, "p", "u")

    def test_writes_draft(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            analysis_root = base / "analysis"
            quote_root = base / "quotes"
            write_artifact(analysis_root, make_analysis())
            out = run(analysis_root, quote_root, "freelancer:1001", 500, "USD", 10, "Ready to start", "dahai")
            path = quote_artifact_path(quote_root, "freelancer:1001")
            self.assertEqual(out["written"], str(path))
            data = json.loads(path.read_text(encoding="utf-8"))
            self.assertEqual(data["amount"], 500)
            self.assertEqual(data["duration_days"], 10)
            self.assertEqual(data["submission"], "not_submitted")
            self.assertEqual(data["status"], "draft_only")


class ExecutionGuardTests(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory()
        self.root = Path(self.tempdir.name)
        self.analysis_root = self.root / "analysis"
        self.quote_root = self.root / "quotes"
        self.console_dir = self.root / "console"
        self.argv = [
            "--lead-id", "freelancer:1001",
            "--amount", "500",
            "--duration-days", "10",
            "--pitch", "Ready to start",
            "--approved-by", "test-approver",
            "--analysis-root", str(self.analysis_root),
            "--quote-root", str(self.quote_root),
            "--console-dir", str(self.console_dir),
        ]

    def tearDown(self):
        self.tempdir.cleanup()

    def test_main_denies_missing_ownership_before_reading_analysis(self):
        error = ExecutionGuardError("ownership_missing")
        with (
            patch.object(freelancer_bidder, "require_execution", side_effect=error) as guard,
            patch.object(freelancer_bidder, "load_analysis") as load,
            patch("sys.argv", ["freelancer_bidder.py", *self.argv]),
        ):
            self.assertEqual(freelancer_bidder.main(self.argv), 1)
        self.assertEqual(guard.call_args.args, (
            self.console_dir, "freelancer_account", "freelancer:authenticated-user", "bidder.draft",
        ))
        load.assert_not_called()
        self.assertFalse(self.quote_root.exists())

    def test_main_denies_epoch_change_before_writing_draft(self):
        write_artifact(self.analysis_root, make_analysis())
        snapshot = {"epoch": 1}
        calls = []

        def fake_guard(*args, **kwargs):
            calls.append((args, kwargs))
            if kwargs.get("snapshot") is not None:
                raise ExecutionGuardError("ownership_epoch_changed")
            return snapshot

        with (
            patch.object(freelancer_bidder, "require_execution", side_effect=fake_guard),
            patch("sys.argv", ["freelancer_bidder.py", *self.argv]),
        ):
            self.assertEqual(freelancer_bidder.main(self.argv), 1)
        self.assertEqual(len(calls), 2)
        self.assertIs(calls[1][1]["snapshot"], snapshot)
        self.assertFalse(self.quote_root.exists())

    def test_main_writes_draft_with_valid_ownership(self):
        write_artifact(self.analysis_root, make_analysis())
        snapshot = {"epoch": 1}
        calls = []

        def fake_guard(*args, **kwargs):
            calls.append((args, kwargs))
            return snapshot

        with (
            patch.object(freelancer_bidder, "require_execution", side_effect=fake_guard),
            patch.object(freelancer_bidder, "write_draft", wraps=freelancer_bidder.write_draft) as write,
            patch("sys.argv", ["freelancer_bidder.py", *self.argv]),
        ):
            self.assertEqual(freelancer_bidder.main(self.argv), 0)
        self.assertEqual(len(calls), 2)
        self.assertIs(calls[1][1]["snapshot"], snapshot)
        self.assertTrue(write.called)
        self.assertTrue(quote_artifact_path(self.quote_root, "freelancer:1001").is_file())


if __name__ == "__main__":
    unittest.main()
