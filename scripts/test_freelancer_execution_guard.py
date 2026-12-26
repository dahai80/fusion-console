import json
import tempfile
import unittest
from pathlib import Path

from scripts.freelancer_execution_guard import ExecutionGuardError, require_execution


class ExecutionGuardTests(unittest.TestCase):
    def setUp(self):
        self.tempdir = tempfile.TemporaryDirectory()
        self.root = Path(self.tempdir.name)
        self.path = self.root / "business-team" / "ownership" / "freelancer_account" / "default.json"
        self.path.parent.mkdir(parents=True)
        self.floor = self.path.with_suffix(".state.json")

    def tearDown(self):
        self.tempdir.cleanup()

    def write_lease(self, lease, epoch=1, status="active"):
        self.path.write_text(json.dumps(lease), encoding="utf-8")
        self.floor.write_text(json.dumps({"resource_type": "freelancer_account", "resource_key": "default", "epoch_floor": epoch, "status": status, "manager": "test-operator"}), encoding="utf-8")

    def test_legacy_entry_denies_invalid_lease(self):
        cases = [
            ("missing", None),
            ("malformed", "{"),
            ("expired", {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 1000, "status": "active"}),
            ("draining", {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 2000, "status": "draining"}),
            ("wrong publisher", {"resource_type": "freelancer_account", "resource_key": "default", "owner": "legacy", "epoch": 1, "lease_until": 2000, "status": "active"}),
            ("rollback", {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 0, "lease_until": 2000, "status": "active"}),
        ]
        for name, document in cases:
            with self.subTest(name=name):
                if document is None:
                    self.path.unlink(missing_ok=True)
                    self.floor.unlink(missing_ok=True)
                elif document == "{":
                    self.path.write_text(document, encoding="utf-8")
                    self.floor.unlink(missing_ok=True)
                else:
                    self.write_lease(document)
                with self.assertRaises(ExecutionGuardError):
                    require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000)

    def test_legacy_entry_requires_snapshot_on_pre_effect_check(self):
        lease = {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 2000, "status": "active"}
        self.write_lease(lease)
        snapshot = require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000)
        self.assertEqual(snapshot["epoch"], 1)
        revoked = dict(lease)
        revoked["status"] = "revoked"
        self.write_lease(revoked, status="revoked")
        with self.assertRaises(ExecutionGuardError) as caught:
            require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000, snapshot=snapshot)
        self.assertEqual(caught.exception.code, "ownership_revoked")

    def test_legacy_entry_accepts_valid_lease(self):
        self.write_lease({"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 1001, "status": "active"})
        snapshot = require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000)
        self.assertEqual(snapshot["resource_type"], "freelancer_account")
        require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000, snapshot=snapshot)

    def test_legacy_entry_rejects_unsafe_resource_path(self):
        with self.assertRaises(ExecutionGuardError) as caught:
            require_execution(self.root, "freelancer_account", "../default", "legacy-bid", now=1000)
        self.assertEqual(caught.exception.code, "ownership_resource_invalid")

    def test_legacy_entry_rejects_non_account_resource_type(self):
        for resource_type in ("freelancer_project", "upwork_account", "team", "generic"):
            with self.subTest(resource_type=resource_type):
                with self.assertRaises(ExecutionGuardError) as caught:
                    require_execution(self.root, resource_type, "default", "legacy-bid", now=1000)
                self.assertEqual(caught.exception.code, "ownership_resource_invalid")


    def test_legacy_entry_rejects_missing_epoch_floor(self):
        lease = {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 2000, "status": "active"}
        self.write_lease(lease)
        self.floor.unlink()
        with self.assertRaises(ExecutionGuardError) as caught:
            require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000)
        self.assertEqual(caught.exception.code, "ownership_malformed")

    def test_legacy_entry_rejects_zero_epoch_floor(self):
        lease = {"resource_type": "freelancer_account", "resource_key": "default", "owner": "fusion-console", "epoch": 1, "lease_until": 2000, "status": "active"}
        self.write_lease(lease, epoch=0)
        with self.assertRaises(ExecutionGuardError) as caught:
            require_execution(self.root, "freelancer_account", "default", "legacy-bid", now=1000)
        self.assertEqual(caught.exception.code, "ownership_malformed")
    def test_business_team_dry_run_does_not_require_ownership(self):
        from scripts.freelancer_business_team import main

        self.assertEqual(main([]), 0)

    def test_business_team_apply_requires_ownership_before_daemon_mutation(self):
        from scripts import freelancer_business_team as team

        class Client:
            def __init__(self, socket_path):
                raise AssertionError("daemon client must not be constructed before ownership check")

        original = team.StudioClient
        team.StudioClient = Client
        try:
            result = team.main(["--apply", "--console-dir", str(self.root)])
        finally:
            team.StudioClient = original
        self.assertEqual(result, 1)

    def test_business_team_apply_rechecks_snapshot_before_every_mutation(self):
        from scripts import freelancer_business_team as team
        from test_freelancer_business_team import FakeStudio

        lease = {"resource_type": "freelancer_account", "resource_key": "freelancer:authenticated-user", "owner": "fusion-console", "epoch": 1, "lease_until": 2000000000, "status": "active"}
        self.path = self.root / "business-team" / "ownership" / "freelancer_account" / "freelancer:authenticated-user.json"
        self.floor = self.path.with_suffix(".state.json")
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self.write_lease(lease)
        self.floor.write_text(json.dumps({"resource_type": "freelancer_account", "resource_key": "freelancer:authenticated-user", "epoch_floor": 1, "status": "active", "manager": "test-operator"}), encoding="utf-8")
        client = FakeStudio()
        client.login = lambda: None
        calls = 0
        original_client = team.StudioClient
        original_bootstrap = team.bootstrap

        def guarded_bootstrap(studio, create_team=True, mutation_guard=None):
            nonlocal calls

            def mutate_snapshot():
                nonlocal calls
                calls += 1
                mutation_guard()
                if calls == 1:
                    changed = dict(lease)
                    changed["epoch"] = 2
                    self.write_lease(changed, epoch=2)
                    self.floor.write_text(json.dumps({"resource_type": "freelancer_account", "resource_key": "freelancer:authenticated-user", "epoch_floor": 2, "status": "active", "manager": "test-operator"}), encoding="utf-8")
                else:
                    mutation_guard()

            return original_bootstrap(studio, create_team=create_team, mutation_guard=mutate_snapshot)

        team.StudioClient = lambda socket_path: client
        team.bootstrap = guarded_bootstrap
        try:
            result = team.main(["--apply", "--console-dir", str(self.root)])
        finally:
            team.StudioClient = original_client
            team.bootstrap = original_bootstrap
        self.assertEqual(result, 1)
        self.assertEqual(len(client.agents), 1)
        self.assertEqual(client.teams, {})
        self.assertEqual(client.calls.count("agent.create"), 1)


if __name__ == "__main__":
    unittest.main()
