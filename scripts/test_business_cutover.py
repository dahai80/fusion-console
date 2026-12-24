import logging
import unittest

from business_cutover import (
    AuthorityRegister,
    CutoverController,
    CutoverDenied,
    CutoverManifest,
    delayed_script_claim,
    detect_duplicate_scheduler,
    detect_interrupted_migration,
    guard_old_binary,
    partial_new_state,
    post_rollback_late_run,
    shadow_compare,
    validate_declaration,
)

logger = logging.getLogger(__name__)


def full_gates(**overrides):
    gates = {
        "acquisitions_stopped": True,
        "runs_drained": True,
        "schedules_disabled": True,
        "manual_entries_disabled": True,
        "old_epoch_revoked": True,
        "credentials_isolated": True,
        "old_paths_fail_closed": True,
        "reconciliation_matched": True,
    }
    gates.update(overrides)
    return gates


def manifest(**overrides):
    fields = {
        "resource_type": "imap",
        "resource_key": "mailbox-a",
        "account": "acct-a",
        "epoch": 2,
        "gates": full_gates(),
        "declaration_hash": "d" * 64,
        "database_hash": "b" * 64,
    }
    fields.update(overrides)
    return CutoverManifest(**fields)


class TestIssueGate(unittest.TestCase):
    def test_new_publisher_cannot_issue_before_all_gates(self):
        ctl = CutoverController()
        for gate in full_gates():
            m = manifest(gates=full_gates(**{gate: False}))
            with self.assertRaises(CutoverDenied) as ei:
                ctl.issue(m)
            self.assertIn(gate, str(ei.exception))

    def test_issue_succeeds_with_all_gates(self):
        ctl = CutoverController()
        m = ctl.issue(manifest())
        self.assertEqual(m.status, "issued")

    def test_missing_declaration_blocks_issue(self):
        ctl = CutoverController()
        with self.assertRaises(CutoverDenied):
            ctl.issue(manifest(declaration_hash=""))

    def test_corrupt_declaration_blocks_issue(self):
        self.assertFalse(validate_declaration({"hash": "d" * 64}, declared="z" * 64))
        self.assertFalse(validate_declaration(None, declared="d" * 64))
        self.assertTrue(validate_declaration({"hash": "d" * 64}, declared="d" * 64))
        with self.assertRaises(CutoverDenied):
            CutoverController().issue(manifest(declaration_hash="z" * 64))


class TestEpochAuthority(unittest.TestCase):
    def test_delayed_old_publisher_with_larger_epoch_cannot_regain_authority(self):
        reg = AuthorityRegister()
        reg.record("mailbox-a", epoch=2, owner="new")
        # Old publisher claims a HIGHER number but is not the issued owner.
        with self.assertRaises(CutoverDenied) as ei:
            reg.claim("mailbox-a", epoch=99, owner="old")
        self.assertIn("stale", str(ei.exception))

    def test_current_owner_claim_accepted(self):
        reg = AuthorityRegister()
        reg.record("mailbox-a", epoch=2, owner="new")
        reg.claim("mailbox-a", epoch=2, owner="new")


class TestShadow(unittest.TestCase):
    def test_shadow_compare_is_read_only_and_matches_stable_ids(self):
        old_items = [{"id": "m1", "class": "lead", "dedupe": "h1", "decision": "skip"}]
        new_items = [{"id": "m1", "class": "lead", "dedupe": "h1", "decision": "skip"}]
        report = shadow_compare(old_items, new_items)
        self.assertTrue(report["matched"])
        self.assertEqual(report["effects_duplicated"], 0)

    def test_shadow_reports_mismatches(self):
        report = shadow_compare(
            [{"id": "m1", "class": "lead"}],
            [{"id": "m1", "class": "notice"}],
        )
        self.assertFalse(report["matched"])
        self.assertEqual(len(report["mismatches"]), 1)


class TestRollback(unittest.TestCase):
    def test_one_account_rollback_cannot_touch_other_account(self):
        ctl = CutoverController()
        ctl.issue(manifest())
        with self.assertRaises(CutoverDenied) as ei:
            ctl.rollback("acct-a", resource_key="mailbox-b", shared=False)
        self.assertIn("not owned", str(ei.exception))

    def test_shared_resource_never_global_rollback(self):
        ctl = CutoverController()
        ctl.issue(manifest())
        for shared in ("shared_imap", "global_budget"):
            with self.assertRaises(CutoverDenied) as ei:
                ctl.rollback("acct-a", resource_key=shared, shared=True)
            self.assertIn("shared", str(ei.exception))

    def test_rollback_restores_only_intended_owner_and_marks_read_only(self):
        ctl = CutoverController()
        m = ctl.issue(manifest())
        receipt = ctl.rollback("acct-a", resource_key="mailbox-a", shared=False)
        self.assertEqual(receipt["restored_owner"], "old")
        self.assertTrue(receipt["legacy_read_only"])
        self.assertEqual(m.status, "rolled_back")
        self.assertTrue(receipt["unknown_state_read_only"])

    def test_rollback_reconciles_increments(self):
        ctl = CutoverController()
        ctl.issue(manifest())
        receipt = ctl.rollback(
            "acct-a", resource_key="mailbox-a", shared=False, increments={"messages": 3}
        )
        self.assertEqual(receipt["reconciled_increments"], {"messages": 3})


class TestFaultMatrix(unittest.TestCase):
    def test_expired_lease_denied(self):
        reg = AuthorityRegister()
        reg.record("m", epoch=1, owner="new")
        with self.assertRaises(CutoverDenied):
            reg.claim("m", epoch=1, owner="new", lease_expired=True)

    def test_old_binary_without_guard_denied(self):
        self.assertFalse(guard_old_binary(None))
        self.assertFalse(guard_old_binary({"epoch_guard": False}))
        self.assertTrue(guard_old_binary({"epoch_guard": True}))

    def test_delayed_script_claim_denied(self):
        with self.assertRaises(CutoverDenied):
            delayed_script_claim(published_after_cutover=True, epoch_guard=True)

    def test_interrupted_migration_is_manual_verify(self):
        state = detect_interrupted_migration(journal_rows=10, migrated_rows=7)
        self.assertEqual(state, "manual_verify")
        self.assertEqual(
            detect_interrupted_migration(journal_rows=10, migrated_rows=10), "complete"
        )

    def test_duplicate_scheduler_is_manual_verify(self):
        self.assertEqual(
            detect_duplicate_scheduler(schedulers=["new", "old"]), "manual_verify"
        )
        self.assertEqual(detect_duplicate_scheduler(schedulers=["new"]), "clean")

    def test_partial_new_state_is_manual_verify(self):
        self.assertEqual(
            partial_new_state(issued=True, manifest_ok=False), "manual_verify"
        )
        self.assertEqual(partial_new_state(issued=True, manifest_ok=True), "clean")

    def test_post_rollback_late_run_denied(self):
        with self.assertRaises(CutoverDenied):
            post_rollback_late_run(rolled_back=True)

    def test_journal_migration_requires_exact_reconciliation(self):
        ctl = CutoverController()
        ctl.issue(manifest())
        with self.assertRaises(CutoverDenied):
            ctl.migrate_journal(
                "acct-a",
                old_count=10,
                old_minutes=100,
                old_currency="USD",
                new_count=9,
                new_minutes=100,
                new_currency="USD",
            )
        receipt = ctl.migrate_journal(
            "acct-a",
            old_count=10,
            old_minutes=100,
            old_currency="USD",
            new_count=10,
            new_minutes=100,
            new_currency="USD",
        )
        self.assertTrue(receipt["legacy_read_only"])
        self.assertEqual(receipt["reconciled"], True)


class TestReviewHardening(unittest.TestCase):
    def test_manual_entries_gate_required(self):
        ctl = CutoverController()
        gates = full_gates()
        gates.pop("manual_entries_disabled")
        m = manifest(gates=gates)
        with self.assertRaises(CutoverDenied):
            ctl.issue(m)

    def test_unknown_gate_key_fails_visible(self):
        ctl = CutoverController()
        gates = full_gates(bogus_gate=False)
        m = manifest(gates=gates)
        with self.assertRaises(CutoverDenied):
            ctl.issue(m)

    def test_shared_resource_type_never_issues(self):
        ctl = CutoverController()
        m = manifest(resource_type="global_budget", resource_key="budget-global")
        with self.assertRaises(CutoverDenied):
            ctl.issue(m)

    def test_post_rollback_claim_denied_by_authority_register(self):
        ctl = CutoverController()
        m = manifest()
        ctl.issue(m)
        ctl.rollback("acct-a", "mailbox-a", shared=False, increments={"rows": 3})
        with self.assertRaises(CutoverDenied):
            ctl.authority.claim("mailbox-a", epoch=2, owner="new")
        with self.assertRaises(CutoverDenied):
            ctl.authority.claim("mailbox-a", epoch=3, owner="new")


if __name__ == "__main__":
    unittest.main()
