import json
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))

from freelancer_analyst import (
    analyze_lead,
    artifact_path,
    canonical_basename,
    run,
)


def make_record(cid="freelancer:1001", **over):
    base = {
        "canonical_id": cid,
        "project_id": 1001 if cid.startswith("freelancer:") else None,
        "title": "AI chatbot integration",
        "description": "Need AI chatbot with Python backend and React front.",
        "currency": "USD",
        "url": "https://www.freelancer.com/projects/x",
        "jobs": [{"name": "AI Chatbot"}, {"name": "Python"}, {"name": "React"}],
        "budget": {"minimum": 300, "maximum": 600},
        "bid_stats": {"bid_count": 4, "bid_avg": 380.0},
    }
    base.update(over)
    return base


class CanonicalBasenameTests(unittest.TestCase):
    def test_api_id(self):
        self.assertEqual(canonical_basename("freelancer:42"), "freelancer_42")

    def test_email_id(self):
        self.assertEqual(canonical_basename("freelancer_email:a@b"), "freelancer_email_a@b")

    def test_invalid(self):
        with self.assertRaises(ValueError):
            canonical_basename("bogus")

    def test_email_id_colon_collapses(self):
        self.assertEqual(canonical_basename("freelancer_email:a:b"), "freelancer_email_a_b")

    def test_email_id_dotdot_rejected(self):
        with self.assertRaises(ValueError):
            canonical_basename("freelancer_email:../etc")

    def test_email_id_inner_dotdot_rejected(self):
        with self.assertRaises(ValueError):
            canonical_basename("freelancer_email:a..b")

    def test_email_id_unicode_collapses(self):
        self.assertEqual(canonical_basename("freelancer_email:café@b"), "freelancer_email_caf_@b")

    def test_email_id_trailing_ws_rejected(self):
        with self.assertRaises(ValueError):
            canonical_basename("freelancer_email:abc ")


class AnalyzeTests(unittest.TestCase):
    def test_strong_fit(self):
        out = analyze_lead(make_record())
        self.assertEqual(out["canonical_id"], "freelancer:1001")
        self.assertEqual(out["fit_tier"], "strong")
        self.assertGreaterEqual(out["fit_score"], 7)
        self.assertEqual(out["recommendation"], "proceed_to_quote_draft")
        self.assertIn("ai chatbot", out["strong_skills"])
        self.assertEqual(out["budget_midpoint"], 450.0)
        self.assertEqual(out["bid_count"], 4)
        self.assertEqual(out["schema_version"], 1)

    def test_weak_fit_design_only(self):
        record = make_record(
            jobs=[{"name": "Graphic Design"}, {"name": "Logo Design"}],
            budget={"minimum": 5, "maximum": 20},
            bid_stats={"bid_count": 60},
        )
        out = analyze_lead(record)
        self.assertEqual(out["fit_tier"], "weak")
        self.assertEqual(out["recommendation"], "skip")

    def test_missing_budget_and_bid(self):
        record = make_record(budget=None, bid_stats=None, jobs=[])
        out = analyze_lead(record)
        self.assertIsNone(out["budget_midpoint"])
        self.assertIsNone(out["bid_count"])
        self.assertIn("budget_unknown", out["reasons"])

    def test_email_canonical(self):
        record = make_record(cid="freelancer_email:noreply@x", project_id=None)
        out = analyze_lead(record)
        self.assertEqual(out["canonical_id"], "freelancer_email:noreply@x")


class RunTests(unittest.TestCase):
    def test_writes_and_reports(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            scout = base / "scout"
            scout.mkdir(parents=True)
            records = [make_record(cid="freelancer:1", project_id=1), make_record(cid="freelancer:2", project_id=2)]
            with (scout / "unified_leads.jsonl").open("w", encoding="utf-8") as handle:
                for r in records:
                    handle.write(json.dumps(r) + "\n")
            analysis_root = base / "analysis"
            summary = run(analysis_root, ["freelancer:1", "freelancer:2", "freelancer:missing"])
            self.assertEqual(len(summary["written"]), 2)
            self.assertEqual(summary["missing"], ["freelancer:missing"])
            for cid in ("freelancer:1", "freelancer:2"):
                path = artifact_path(analysis_root, cid)
                self.assertTrue(path.exists(), str(path))
                data = json.loads(path.read_text(encoding="utf-8"))
                self.assertEqual(data["canonical_id"], cid)

    def test_duplicate_canonical_evidence_fails_without_writing(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            scout = base / "scout"
            scout.mkdir(parents=True)
            records = [
                make_record(title="Reviewed project"),
                make_record(title="Conflicting duplicate"),
            ]
            with (scout / "unified_leads.jsonl").open("w", encoding="utf-8") as handle:
                for record in records:
                    handle.write(json.dumps(record) + "\n")
            analysis_root = base / "analysis"
            with self.assertRaisesRegex(ValueError, "duplicate canonical_id"):
                run(analysis_root, ["freelancer:1001"])
            self.assertFalse(artifact_path(analysis_root, "freelancer:1001").exists())


if __name__ == "__main__":
    unittest.main()


class HardRequirementScreenTests(unittest.TestCase):
    """Location-locked or in-person leads are a hard kill, not a fit score."""

    def test_llm_error_fallback_still_applies_hard_requirements(self):
        record = make_record(
            description="Applicants must be physically based in the United States. State your city and state."
        )
        with patch("freelancer_analyst._llm_config", return_value=("http://gateway.invalid", "fake", "fake-model")), \
             patch("freelancer_analyst.analyze_with_llm", side_effect=RuntimeError("fake gateway failure")):
            out = analyze_lead(record)
        self.assertEqual(out["analyst_mode"], "rules")
        self.assertEqual(out["recommendation"], "skip")
        self.assertIsNone(out["quote_suggestion"])
        self.assertIn("location_locked_or_in_person_requirement", out["reasons"])
        self.assertIn("llm_error", out["reasons"])

    def test_us_physical_presence_requirement_skips(self):
        record = make_record(
            description="Applicants must be physically based in the United States and have a US address "
                        "capable of receiving nursery deliveries. Please state your city and state in your bid."
        )
        out = analyze_lead(record)
        self.assertEqual(out["recommendation"], "skip")
        self.assertIsNone(out["quote_suggestion"])
        self.assertIn("location_locked_or_in_person_requirement", out["reasons"])

    def test_in_person_demonstration_skips(self):
        record = make_record(
            title="Healthcare Sales Executives",
            description="Visit clinics where doctors requested an in-person demonstration of the app.",
        )
        out = analyze_lead(record)
        self.assertEqual(out["recommendation"], "skip")
        self.assertIsNone(out["quote_suggestion"])

    def test_warehouse_parcel_visit_skips(self):
        record = make_record(
            title="Urgent Milan Warehouse Parcel Visit",
            description="I need a clear, reliable report from the visit. At the counter, please confirm the parcel status.",
        )
        out = analyze_lead(record)
        self.assertEqual(out["recommendation"], "skip")

    def test_remote_lead_not_flagged(self):
        out = analyze_lead(make_record())
        self.assertNotIn("location_locked_or_in_person_requirement", out["reasons"])
        self.assertNotEqual(out["recommendation"], "skip")
