import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import scripts.freelancer_email as freelancer_email
from scripts.freelancer_email import merge_unified_leads


class UnifiedMigrationTests(unittest.TestCase):
    def test_preserves_replaced_api_observation(self):
        unified = merge_unified_leads([], [{
            "project_id": 7,
            "title": "old title",
            "collected_at": "2026-12-01T00:00:00Z",
        }], [])
        unified = merge_unified_leads(unified, [{
            "project_id": 7,
            "title": "new title",
            "collected_at": "2026-12-23T00:00:00Z",
        }], [])
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-01T00:00:00Z")
        self.assertEqual(len(unified[0]["sources"]["api"]), 2)
        self.assertEqual(unified[0]["sources"]["api"][0]["title"], "old title")

    def test_preserves_replaced_email_observation(self):
        first = {"lead_id": "message@example.com", "subject": "old", "project_ids": [7],
                 "collected_at": "2026-12-01T00:00:00Z"}
        second = dict(first, subject="new", collected_at="2026-12-23T00:00:00Z")
        unified = merge_unified_leads([], [], [first])
        unified = merge_unified_leads(unified, [], [second])
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-01T00:00:00Z")
        self.assertEqual([item["subject"] for item in unified[0]["sources"]["email"]], ["old", "new"])

    def test_rehomes_provisional_history_after_api_project_record_exists(self):
        old = {"lead_id": "message@example.com", "subject": "old", "project_ids": [7],
               "collected_at": "2026-12-01T00:00:00Z", "superseded": True}
        unified = merge_unified_leads([], [], [old])
        api = [{"project_id": 7, "title": "API project", "collected_at": "2026-12-23T00:00:00Z"}]
        unified = merge_unified_leads(unified, api, [])
        self.assertEqual([record["canonical_id"] for record in unified], ["freelancer:7"])
        self.assertEqual([item["subject"] for item in unified[0]["sources"]["email"]], ["old"])
        self.assertTrue(unified[0]["sources"]["email"][0]["superseded"])

    def test_rehomes_provisional_identity_without_alias(self):
        old = {"lead_id": "message@example.com", "subject": "project", "project_ids": [],
               "collected_at": "2026-12-01T00:00:00Z"}
        new = dict(old, project_ids=[7], collected_at="2026-12-23T00:00:00Z")
        unified = merge_unified_leads(merge_unified_leads([], [], [old]), [], [new])
        self.assertEqual([record["canonical_id"] for record in unified], ["freelancer:7"])
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-01T00:00:00Z")
        self.assertEqual(len(unified[0]["sources"]["email"]), 2)

    def test_empty_legacy_sources_migrate_collected_at(self):
        prior = {"canonical_id": "freelancer:7", "project_id": 7, "title": "old",
                 "collected_at": "2026-12-01T00:00:00Z", "sources": {"api": [], "email": []}}
        unified = merge_unified_leads([prior], [{"project_id": 7, "title": "new",
            "collected_at": "2026-12-23T00:00:00Z"}], [])
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-01T00:00:00Z")

    def test_multiple_projects_do_not_duplicate_or_cross_copy(self):
        email = {"lead_id": "message@example.com", "project_ids": [7, 8],
                 "collected_at": "2026-12-23T00:00:00Z"}
        api = [{"project_id": 7, "collected_at": "2026-12-23T00:00:00Z"},
               {"project_id": 8, "collected_at": "2026-12-23T00:00:00Z"}]
        unified = merge_unified_leads([], api, [email])
        unified = merge_unified_leads(unified, api, [email])
        self.assertEqual([record["canonical_id"] for record in unified], ["freelancer:7", "freelancer:8"])
        self.assertTrue(all(len(record["sources"]["email"]) == 1 for record in unified))
        self.assertTrue(all(len(record["sources"]["api"]) == 1 for record in unified))


class CombinedScoutBaselineTests(unittest.TestCase):
    def test_combined_run_includes_existing_source_stores_without_unified(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            with (root / "email_leads.jsonl").open("w", encoding="utf-8") as handle:
                handle.write(json.dumps({"lead_id": "message@example.com", "project_ids": [7],
                    "uid": 1, "uidvalidity": 1, "collected_at": "2026-12-01T00:00:00Z"}) + "\n")
            with patch("scripts.freelancer_scout.FreelancerClient", return_value=FakeClient()), \
                    patch("freelancer_email.QQMailClient") as mail_class, \
                    patch("freelancer_email.load_qq_authorization_code", return_value="fake-code"), \
                    patch("scripts.freelancer_scout.load_token", return_value=None), \
                    patch("builtins.print") as output:
                mail_class.return_value.collect.return_value = []
                from scripts.freelancer_scout import main
                self.assertEqual(main(["--data-dir", str(root), "--email"]), 0)
                summary = json.loads(output.call_args.args[0])
                self.assertEqual(summary["email"]["new"], 0)
                self.assertEqual(summary["email"]["total"], 1)


class FakeClient:
    def fetch_page(self, query, limit, offset, min_budget, max_budget):
        raw = json.dumps({"result": {"projects": []}}).encode()
        return raw, json.loads(raw)


if __name__ == "__main__":
    unittest.main()
