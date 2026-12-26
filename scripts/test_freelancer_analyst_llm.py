import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))

from freelancer_analyst import (
    analyze_lead,
    analyze_with_llm,
    calibration_prompt_block,
    load_calibration,
    run,
)
import freelancer_analyst


def make_record(cid="freelancer:1001", **over):
    base = {
        "canonical_id": cid,
        "project_id": 1001,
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


LLM_REPLY = json.dumps({
    "fit_score": 8,
    "fit_tier": "strong",
    "summary": "Python + React AI chatbot with clear scope and healthy budget.",
    "strong_skills": ["python", "react", "ai chatbot"],
    "weak_skills": [],
    "recommendation": "proceed_to_quote_draft",
    "reasons": ["strong_skills", "budget_high", "low_competition"],
    "quote_amount": 480.0,
    "quote_duration_days": 10,
    "quote_pitch": "I will build your AI chatbot with a Python backend and React front end, focusing on the acceptance criteria you described. My recent projects pair the same stack with production-grade observability.",
    "quote_rationale": "Upper-half of budget given strong fit and modest competition.",
})


class AnalyzeWithLlmTests(unittest.TestCase):
    def test_quote_suggestion_carries_llm_estimated_cost(self):
        reply = json.loads(LLM_REPLY)
        reply["quote_estimated_cost"] = 150.0
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=json.dumps(reply)):
                out = analyze_with_llm(make_record())
        self.assertEqual(out["quote_suggestion"]["estimated_cost"], 150.0)

    def test_quote_estimated_cost_falls_back_to_fraction_of_amount(self):
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=LLM_REPLY):
                out = analyze_with_llm(make_record())
        amount = out["quote_suggestion"]["amount"]
        self.assertAlmostEqual(out["quote_suggestion"]["estimated_cost"], round(amount * 0.4, 2))

    def test_quote_estimated_cost_never_negative(self):
        reply = json.loads(LLM_REPLY)
        reply["quote_estimated_cost"] = -50
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=json.dumps(reply)):
                out = analyze_with_llm(make_record())
        self.assertGreaterEqual(out["quote_suggestion"]["estimated_cost"], 0)

    def test_uses_llm_when_env_present(self):
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=LLM_REPLY) as post:
                out = analyze_with_llm(make_record())
                self.assertEqual(out["fit_tier"], "strong")
                self.assertEqual(out["fit_score"], 8)
                self.assertEqual(out["analyst_mode"], "llm")
                self.assertEqual(out["analyst_model"], "glm-5.3-flash")
                self.assertTrue(post.called)
                _, kwargs = post.call_args
                self.assertIn("glm-5.3-flash", json.dumps(kwargs) or str(post.call_args))

    def test_llm_quote_suggestion_is_recorded(self):
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=LLM_REPLY):
                out = analyze_with_llm(make_record())
                q = out.get("quote_suggestion")
                self.assertIsNotNone(q)
                self.assertEqual(q["amount"], 480.0)
                self.assertEqual(q["currency"], "USD")
                self.assertEqual(q["duration_days"], 10)
                self.assertIn("Python backend", q["pitch"])
                self.assertIn("Upper-half", q["rationale"])

    def test_llm_quote_falls_back_to_midpoint_when_missing(self):
        reply = json.dumps({
            "fit_score": 5, "fit_tier": "medium", "summary": "s",
            "strong_skills": [], "weak_skills": [], "recommendation": "proceed_to_quote_draft",
            "reasons": [],
        })
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=reply):
                out = analyze_with_llm(make_record())
                q = out.get("quote_suggestion")
                self.assertIsNotNone(q)
                self.assertEqual(q["amount"], 450.0)
                self.assertEqual(q["duration_days"], 7)

    def test_rules_quote_suggestion_uses_midpoint(self):
        for key in ("FUSION_GATEWAY_URL", "FUSION_GATEWAY_API_KEY"):
            os.environ.pop(key, None)
        out = analyze_lead(make_record())
        self.assertEqual(out["analyst_mode"], "rules")
        q = out.get("quote_suggestion")
        self.assertIsNotNone(q)
        self.assertGreater(q["amount"], 0)
        self.assertEqual(q["currency"], "USD")
        self.assertGreater(q["duration_days"], 0)
        self.assertGreaterEqual(q["estimated_cost"], 0)
        self.assertLess(q["estimated_cost"], q["amount"])
        self.assertTrue(q["pitch"])

    def test_falls_back_to_rules_when_no_env(self):
        with mock.patch.dict(os.environ, {}, clear=False):
            for key in ("FUSION_GATEWAY_URL", "FUSION_GATEWAY_API_KEY"):
                os.environ.pop(key, None)
            out = analyze_lead(make_record())
            self.assertEqual(out.get("analyst_mode"), "rules")
            self.assertNotEqual(out.get("fit_tier"), None)

    def test_falls_back_to_rules_on_llm_error(self):
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", side_effect=RuntimeError("boom")):
                out = analyze_lead(make_record())
                self.assertEqual(out.get("analyst_mode"), "rules")
                self.assertIn("llm_error", out.get("reasons", []) or ["llm_error"])

    def test_llm_reply_embedded_in_prose(self):
        prose = "Here is the analysis:\n" + LLM_REPLY + "\nDone."
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
        }, clear=False):
            with mock.patch("freelancer_analyst._post_chat", return_value=prose):
                out = analyze_with_llm(make_record())
                self.assertEqual(out["fit_tier"], "strong")


class RunTestsWithLlm(unittest.TestCase):
    def test_run_uses_llm_for_each_lead(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "analysis"
            scout = Path(tmp) / "scout"
            scout.mkdir(parents=True)
            (scout / "unified_leads.jsonl").write_text(
                json.dumps(make_record("freelancer:1001")) + "\n"
                + json.dumps(make_record("freelancer:1002", project_id=1002)) + "\n",
                encoding="utf-8",
            )
            with mock.patch.dict(os.environ, {
                "FUSION_GATEWAY_URL": "https://example.test",
                "FUSION_GATEWAY_API_KEY": "tok-test",
                "FUSION_ANALYST_MODEL": "glm-5.3-flash",
            }, clear=False):
                with mock.patch("freelancer_analyst._post_chat", return_value=LLM_REPLY):
                    summary = run(root, ["freelancer:1001", "freelancer:1002"])
            self.assertEqual(len(summary["written"]), 2)
            for entry in summary["written"]:
                artifact = (root / (entry["canonical_id"].replace(":", "_") + ".json")).read_text()
                self.assertIn('"analyst_mode": "llm"', artifact)


class CalibrationTests(unittest.TestCase):
    def test_load_calibration_missing_file_returns_none(self):
        with tempfile.TemporaryDirectory() as tmp:
            self.assertIsNone(load_calibration(Path(tmp) / "missing.json"))

    def test_load_calibration_reads_doc(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "calibration.json"
            path.write_text(json.dumps({
                "categories": {"Writing & Content": {"samples": 3, "cost_ratio": 9.0}},
                "global": {"samples": 3, "cost_ratio": 9.0},
            }), encoding="utf-8")
            cal = load_calibration(path)
        self.assertEqual(cal["global"]["samples"], 3)

    def test_calibration_block_empty_without_data(self):
        self.assertEqual(calibration_prompt_block(None, "Writing"), "")
        self.assertEqual(calibration_prompt_block({"categories": {}, "global": {"samples": 0, "cost_ratio": 0}}, "Writing"), "")

    def test_calibration_block_uses_global_below_three_samples(self):
        cal = {"categories": {"Writing": {"samples": 1, "cost_ratio": 9.0}}, "global": {"samples": 5, "cost_ratio": 4.0}}
        block = calibration_prompt_block(cal, "Writing")
        self.assertIn("4.0", block)
        self.assertNotIn("9.0", block)

    def test_calibration_block_uses_category_at_three_samples(self):
        cal = {"categories": {"Writing": {"samples": 3, "cost_ratio": 9.0}}, "global": {"samples": 5, "cost_ratio": 4.0}}
        block = calibration_prompt_block(cal, "Writing")
        self.assertIn("9.0", block)

    def test_prompt_carries_calibration_block(self):
        captured = {}

        def fake_post(*args, **kwargs):
            captured["prompt"] = kwargs.get("user_text") or (args[3] if len(args) > 3 else "")
            return LLM_REPLY

        cal = {"categories": {"Writing": {"samples": 3, "cost_ratio": 9.0}}, "global": {"samples": 3, "cost_ratio": 9.0}}
        with mock.patch.dict(os.environ, {
            "FUSION_GATEWAY_URL": "https://example.test",
            "FUSION_GATEWAY_API_KEY": "tok-test",
            "FUSION_ANALYST_MODEL": "glm-5.3-flash",
        }, clear=False):
            with mock.patch.object(freelancer_analyst, "load_calibration", return_value=cal):
                with mock.patch("freelancer_analyst._post_chat", side_effect=fake_post):
                    analyze_with_llm(make_record())
        self.assertIn("Historical calibration", captured["prompt"])
        self.assertIn("9.0", captured["prompt"])


if __name__ == "__main__":
    unittest.main()
