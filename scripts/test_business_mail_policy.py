"""Tests for the shared mailbox header-first routing policy (V2.2.1 Task 18)."""

import json
import os
import sys
import tempfile
import time
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))

import business_mail_policy as bmp


class HeaderRouteTest(unittest.TestCase):
    def test_prohibited_sender_skips_with_no_persist(self):
        route = bmp.header_route(
            account="ops@example.com",
            ownership={"owner": "alice", "resource": "imap"},
            headers={"From": "noreply@spam.example"},
            policy={"prohibited_senders": ["spam.example"]},
        )
        self.assertEqual(route["action"], "skip")
        self.assertFalse(route["persist"])

    def test_unowned_resource_skips_with_no_persist(self):
        route = bmp.header_route(
            account="ops@example.com",
            ownership=None,
            headers={"From": "notifications@freelancer.com"},
            policy={},
        )
        self.assertEqual(route["action"], "skip")
        self.assertEqual(route["reason"], "unowned_resource")
        self.assertFalse(route["persist"])

    def test_not_addressed_to_shared_account_skips(self):
        route = bmp.header_route(
            account="ops@example.com",
            ownership={"owner": "alice", "resource": "imap"},
            headers={"From": "notifications@freelancer.com",
                     "To": "someone-else@example.com"},
            policy={},
        )
        self.assertEqual(route["action"], "skip")
        self.assertFalse(route["persist"])

    def test_addressed_message_processes_body(self):
        route = bmp.header_route(
            account="ops@example.com",
            ownership={"owner": "alice", "resource": "imap"},
            headers={"From": "notifications@freelancer.com",
                     "To": "ops@example.com"},
            policy={"prohibited_senders": ["spam.example"]},
        )
        self.assertEqual(route["action"], "process_body")
        self.assertTrue(route["persist"])

    def test_cc_addressed_message_processes_body(self):
        route = bmp.header_route(
            account="ops@example.com",
            ownership={"owner": "alice", "resource": "imap"},
            headers={"From": "notifications@freelancer.com",
                     "Cc": "ops@example.com"},
            policy={},
        )
        self.assertEqual(route["action"], "process_body")

    def test_route_decision_uses_headers_only(self):
        # The routing decision must be derivable without any body content:
        # header_route accepts a plain header mapping, never raw MIME bytes.
        self.assertNotIn("raw", bmp.header_route.__code__.co_varnames)


class UidvalidityGateTest(unittest.TestCase):
    def test_first_scan_proceeds(self):
        gate = bmp.uidvalidity_gate(current=100, stored=None)
        self.assertFalse(gate["stop"])
        self.assertFalse(gate["operator_required"])

    def test_same_uidvalidity_proceeds(self):
        gate = bmp.uidvalidity_gate(current=100, stored=100)
        self.assertFalse(gate["stop"])

    def test_changed_uidvalidity_stops_auto_rescan(self):
        gate = bmp.uidvalidity_gate(current=200, stored=100)
        self.assertTrue(gate["stop"])
        self.assertTrue(gate["operator_required"])
        self.assertTrue(gate["reason"])


class StructuralQuarantineTest(unittest.TestCase):
    def test_fewer_than_three_failures_no_quarantine(self):
        self.assertFalse(bmp.structural_quarantine(2, "p1", "p1"))

    def test_three_consecutive_same_parser_failures_quarantine(self):
        self.assertTrue(bmp.structural_quarantine(3, "p1", "p1"))

    def test_three_failures_from_different_parser_version_no_quarantine(self):
        self.assertFalse(bmp.structural_quarantine(3, "p1", "p0"))

    def test_reset_on_success_is_caller_duty(self):
        # The function is stateless: a success resets the counter by the
        # caller passing 0 again.
        self.assertFalse(bmp.structural_quarantine(0, "p1", "p1"))


class ContiguousCursorTest(unittest.TestCase):
    def test_empty_states_zero(self):
        self.assertEqual(bmp.contiguous_cursor([]), 0)

    def test_all_processed_advances_to_len(self):
        states = ["stored", "skipped", "quarantined", "stored"]
        self.assertEqual(bmp.contiguous_cursor(states), 4)

    def test_gap_prevents_advancement(self):
        states = ["stored", "skipped", "gap", "stored"]
        self.assertEqual(bmp.contiguous_cursor(states), 2)

    def test_leading_gap_zero(self):
        self.assertEqual(bmp.contiguous_cursor(["gap", "stored"]), 0)

    def test_unknown_state_stops(self):
        self.assertEqual(bmp.contiguous_cursor(["stored", "pending"]), 1)


class LoadOwnershipTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="fc-biz-policy-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)

    def _write_lease(self, resource_type, resource_key, payload):
        directory = self.root / "business-team" / "ownership" / resource_type
        directory.mkdir(parents=True, exist_ok=True)
        (directory / ("%s.json" % resource_key)).write_text(json.dumps(payload))

    def test_missing_lease_is_unowned(self):
        self.assertIsNone(bmp.load_ownership(self.root, "imap", "ops@example.com"))

    def test_active_lease_returns_dict(self):
        self._write_lease("imap", "ops@example.com", {
            "resource_type": "imap", "resource_key": "ops@example.com",
            "owner": "alice", "epoch": 2,
            "lease_until": int(time.time()) + 600, "status": "active",
        })
        lease = bmp.load_ownership(self.root, "imap", "ops@example.com")
        self.assertEqual(lease["owner"], "alice")

    def test_expired_lease_is_unowned(self):
        self._write_lease("imap", "ops@example.com", {
            "resource_type": "imap", "resource_key": "ops@example.com",
            "owner": "alice", "epoch": 2,
            "lease_until": int(time.time()) - 10, "status": "active",
        })
        self.assertIsNone(bmp.load_ownership(self.root, "imap", "ops@example.com"))

    def test_inactive_status_is_unowned(self):
        self._write_lease("imap", "ops@example.com", {
            "resource_type": "imap", "resource_key": "ops@example.com",
            "owner": "alice", "epoch": 2,
            "lease_until": int(time.time()) + 600, "status": "released",
        })
        self.assertIsNone(bmp.load_ownership(self.root, "imap", "ops@example.com"))

    def test_malformed_lease_is_unowned(self):
        directory = self.root / "business-team" / "ownership" / "imap"
        directory.mkdir(parents=True, exist_ok=True)
        (directory / "ops@example.com.json").write_text("{not json")
        self.assertIsNone(bmp.load_ownership(self.root, "imap", "ops@example.com"))


class SkippedCounterTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="fc-biz-count-")
        self.addCleanup(self.tmp.cleanup)
        self.path = Path(self.tmp.name) / "skipped_by_policy_count.json"

    def test_missing_file_is_zero(self):
        self.assertEqual(bmp.load_skipped_count(self.path), 0)

    def test_record_persists_count_atomically(self):
        bmp.record_skipped_count(self.path, 5)
        self.assertEqual(bmp.load_skipped_count(self.path), 5)
        # No temp files left behind by the atomic write.
        leftovers = [name for name in os.listdir(self.path.parent)
                     if name != self.path.name]
        self.assertEqual(leftovers, [])

    def test_record_is_cumulative(self):
        bmp.record_skipped_count(self.path, 2)
        bmp.record_skipped_count(self.path, 3)
        self.assertEqual(bmp.load_skipped_count(self.path), 5)

    def test_file_content_is_line_tolerant(self):
        bmp.record_skipped_count(self.path, 7)
        # Readers use .split("\n") semantics: trailing newline tolerated.
        raw = self.path.read_text()
        self.assertEqual(int(raw.split("\n")[0]), 7)


if __name__ == "__main__":
    unittest.main()
