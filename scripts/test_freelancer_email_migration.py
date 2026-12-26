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


    unittest.main()
