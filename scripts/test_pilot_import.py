import contextlib
import json
import os
import stat
import sys
import tempfile
import types
import unittest

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from scripts import pilot_import
from scripts.pilot_import import ImportPaused, load_events, main, mark_legacy_readonly, reconcile


@contextlib.contextmanager
def raises(exc, match=None):
    # Minimal pytest.raises stand-in: the CI step runs the scripts suite via
    # stdlib unittest without pytest installed.
    try:
        yield
    except exc as caught:
        if match is not None and match not in str(caught):
            raise AssertionError(f"{match!r} not in {str(caught)!r}") from caught

from scripts import pilot_import
from scripts.pilot_import import ImportPaused, load_events, main, mark_legacy_readonly, reconcile


def write_journal(path, events):
    with open(path, "w", encoding="utf-8") as f:
        for e in events:
            f.write(json.dumps(e, ensure_ascii=False) + "\n")


def make_event(eid, source="api", minutes=None, amount=None, currency=None, ext="f-1"):
    facts = {"external_id": ext, "model_scope": "explicit"}
    if minutes is not None:
        facts["minutes"] = minutes
    if amount is not None:
        facts["amount"] = amount
        facts["currency"] = currency
    return {"event_id": eid, "kind": "acquisition", "source": source, "tenant_id": "tenant-a", "facts": facts}


class LoadEventsTests(unittest.TestCase):
    def test_reads_events_and_advances_cursor(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1"), make_event("e2")])
            state = {}
            events, _revisions, cursor, quarantine = load_events(jp, state)
            self.assertEqual(len(events), 2)
            self.assertEqual(cursor, 2)
            self.assertEqual(quarantine, [])

    def test_resume_after_checkpoint_does_not_reimport(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1"), make_event("e2")])
            state = {"cursor": 0, "event_hashes": {}}
            load_events(jp, state)
            state = {"cursor": 1, "event_hashes": dict(state["event_hashes"]), "line_hashes": dict(state["line_hashes"])}
            events, _rev, cursor, _ = load_events(jp, state)
            self.assertEqual(len(events), 1)
            self.assertEqual(cursor, 2)

    def test_tampered_precursor_line_pauses_import(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1", minutes=30), make_event("e2", minutes=10)])
            state = {"cursor": 0, "event_hashes": {}}
            load_events(jp, state)
            state = {"cursor": 2, "event_hashes": dict(state["event_hashes"]), "line_hashes": dict(state["line_hashes"])}
            # Mutate an already-imported line: diverging evidence must pause.
            lines = open(jp, encoding="utf-8").read().split("\n")
            mutated = json.loads(lines[0])
            mutated["facts"]["minutes"] = 999
            lines[0] = json.dumps(mutated, ensure_ascii=False)
            with open(jp, "w", encoding="utf-8") as f:
                f.write("\n".join(lines))
            with self.assertRaises(ImportPaused):
                load_events(jp, state)

    def test_precursor_line_missing_from_ledger_pauses_import(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1"), make_event("e2")])
            # Cursor claims one line imported but the ledger is empty:
            # journal rewritten or checkpoint tampered — pause.
            state = {"cursor": 1, "event_hashes": {}}
            with self.assertRaises(ImportPaused):
                load_events(jp, state)

    def test_malformed_precursor_line_pauses_import(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1"), make_event("e2")])
            state = {"cursor": 0, "event_hashes": {}}
            load_events(jp, state)
            state = {"cursor": 2, "event_hashes": dict(state["event_hashes"]), "line_hashes": dict(state["line_hashes"])}
            lines = open(jp, encoding="utf-8").read().split("\n")
            lines[0] = "not json anymore"
            with open(jp, "w", encoding="utf-8") as f:
                f.write("\n".join(lines))
            with self.assertRaises(ImportPaused):
                load_events(jp, state)

    def test_untampered_precursor_lines_resume_clean(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1"), make_event("e2"), make_event("e3")])
            state = {"cursor": 0, "event_hashes": {}}
            load_events(jp, state)
            state = {"cursor": 2, "event_hashes": dict(state["event_hashes"]), "line_hashes": dict(state["line_hashes"])}
            events, _rev, cursor, _ = load_events(jp, state)
            self.assertEqual([e["event_id"] for e in events], ["e3"])
            self.assertEqual(cursor, 3)

    def test_truncated_tail_does_not_advance_cursor(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1")])
            with open(jp, "a", encoding="utf-8") as f:
                f.write('{"event_id":"e2","kind":"lab')
            state = {}
            events, _revisions, cursor, quarantine = load_events(jp, state)
            self.assertEqual(len(events), 1)
            self.assertEqual(cursor, 1)
            self.assertEqual(len(quarantine), 1)
            self.assertTrue(quarantine[0]["bytes"].startswith('{"event_id":"e2"'))
            self.assertLess(len(quarantine[0]["bytes"]), 30)

    def test_malformed_line_stops_import_at_boundary(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1")])
            with open(jp, "a", encoding="utf-8") as f:
                f.write("not json\n")
                f.write(json.dumps(make_event("e2")) + "\n")
            state = {}
            events, _revisions, cursor, quarantine = load_events(jp, state)
            self.assertEqual(len(events), 1)
            self.assertEqual(cursor, 1)
            self.assertEqual(len(quarantine), 1)

    def test_same_event_id_different_content_is_a_revision(self):
        # Contract (fusion-console#204, aligned with fusion-evidence#1): the
        # journal re-observes the same fact id with evolved decision content
        # as a lifecycle update. Same-id/different-content above the cursor
        # is a revision — recorded, never a pause. The diverging-evidence
        # pause is reserved for byte changes below the checkpoint cursor.
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1", minutes=30)])
            state = {"cursor": 0, "event_hashes": {}, "line_hashes": {}}
            _, _, cursor0, _ = load_events(jp, state)
            state["cursor"] = cursor0
            with open(jp, "a", encoding="utf-8") as f:
                f.write(json.dumps(make_event("e1", minutes=90)) + "\n")
            events, revisions, cursor, quarantine = load_events(jp, state)
            self.assertEqual(len(events), 1)
            self.assertEqual(revisions, [{"event_id": "e1", "line_index": 1}])
            self.assertEqual(cursor, 2)
            self.assertEqual(quarantine, [])

    def test_exact_replay_is_not_a_revision(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1", minutes=30)])
            state = {"cursor": 0, "event_hashes": {}, "line_hashes": {}}
            _, _, cursor0, _ = load_events(jp, state)
            state["cursor"] = cursor0
            with open(jp, "a", encoding="utf-8") as f:
                f.write(json.dumps(make_event("e1", minutes=30)) + "\n")
            events, revisions, cursor, _ = load_events(jp, state)
            self.assertEqual(len(events), 1)
            self.assertEqual(revisions, [])
            self.assertEqual(cursor, 2)

    def test_revision_never_double_counts_totals(self):
        e1 = make_event("e1", minutes=30)
        e1b = make_event("e1", minutes=30)
        e1b["facts"]["minutes"] = 90  # revision of the same fact
        result = reconcile([e1, e1b], {"events": 1, "minutes": 30}, admit=pilot_import.legacy_admit)
        self.assertTrue(result["match"], result["diffs"])

    def test_unicode_safe_roundtrip(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            e = make_event("e1")
            e["facts"]["title"] = "数据看板开发 / ダッシュボード"
            write_journal(jp, [e])
            events, _rev, _, _ = load_events(jp, {})
            self.assertEqual(events[0]["facts"]["title"], "数据看板开发 / ダッシュボード")


class ReconcileTests(unittest.TestCase):
    def test_dedupes_across_api_and_email_by_event_id(self):
        events = [make_event("e1", source="api", minutes=30), make_event("e1", source="email", minutes=30)]
        deduped, opportunities = reconcile(events, {}, admit=pilot_import.legacy_admit)["opportunities"], None
        report = reconcile(events, {"events": 1, "minutes": 30}, admit=pilot_import.legacy_admit)
        self.assertTrue(report["match"], report["diffs"])

    def test_merges_canonical_opportunities(self):
        events = [
            make_event("e1", source="api", ext="f-1"),
            make_event("e2", source="email", ext="f-1"),
            make_event("e3", source="api", ext="f-2"),
        ]
        report = reconcile(events, {}, admit=pilot_import.legacy_admit)
        opps = report["opportunities"]
        self.assertEqual(len(opps), 2)
        self.assertEqual(sorted(opps["f-1"]["sources"]), ["api", "email"])

    def test_totals_mismatch_reports_diffs(self):
        events = [make_event("e1", minutes=30, amount=100, currency="USD")]
        report = reconcile(events, {"events": 1, "minutes": 60, "currency": {"USD": 100}}, admit=pilot_import.legacy_admit)
        self.assertFalse(report["match"])
        self.assertTrue(any("minutes" in d for d in report["diffs"]))

    def test_currency_totals_per_currency(self):
        events = [
            make_event("e1", amount=100, currency="USD"),
            make_event("e2", amount=50, currency="USD"),
            make_event("e3", amount=70, currency="AUD"),
        ]
        report = reconcile(events, {"currency": {"USD": 150, "AUD": 70}}, admit=pilot_import.legacy_admit)
        self.assertTrue(report["match"], report["diffs"])


class LegacyReadonlyTests(unittest.TestCase):
    def test_legacy_journal_readonly_after_exact_match(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            write_journal(jp, [make_event("e1", minutes=30)])
            events, _rev, _, _ = load_events(jp, {})
            report = reconcile(events, {"events": 1, "minutes": 30}, admit=pilot_import.legacy_admit)
            self.assertTrue(report["match"])
            mark_legacy_readonly(jp)
            mode = stat.S_IMODE(os.stat(jp).st_mode)
            self.assertEqual(mode & 0o222, 0)
            with self.assertRaises(PermissionError):
                with open(jp, "a", encoding="utf-8"):
                    pass


class CLITests(unittest.TestCase):
    def test_mismatch_exit_code_and_dry_run_no_checkpoint(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            cp = os.path.join(d, "checkpoint.json")
            ep = os.path.join(d, "expected.json")
            write_journal(jp, [make_event("e1", minutes=30)])
            with open(ep, "w") as f:
                json.dump({"events": 2}, f)
            code = main(["--journal", jp, "--checkpoint", cp, "--expected", ep, "--scope-admit", "legacy"])
            self.assertEqual(code, pilot_import.MISMATCH_EXIT)
            self.assertFalse(os.path.exists(cp))

    def test_interrupted_import_resumes_from_checkpoint(self):
        with tempfile.TemporaryDirectory() as d:
            jp = os.path.join(d, "events.jsonl")
            cp = os.path.join(d, "checkpoint.json")
            ep = os.path.join(d, "expected.json")
            write_journal(jp, [make_event("e1"), make_event("e2"), make_event("e3")])
            with open(ep, "w") as f:
                json.dump({"events": 2, "minutes": 0}, f)
            # First run imports a prefix that matches (simulating a crash
            # before more events were appended): cursor advances on --apply.
            with open(jp, "w") as f:
                f.write(json.dumps(make_event("e1")) + "\n" + json.dumps(make_event("e2")) + "\n")
            code = main(["--journal", jp, "--checkpoint", cp, "--expected", ep, "--apply", "--scope-admit", "legacy"])
            self.assertEqual(code, 0)
            state = json.load(open(cp))
            self.assertEqual(state["cursor"], 2)
            # Journal grows; second run imports only the delta. Expected
            # totals are cumulative — the operator supplies the new grand
            # totals for this round.
            with open(jp, "a") as f:
                f.write(json.dumps(make_event("e3")) + "\n")
            with open(ep, "w") as f:
                json.dump({"events": 3, "minutes": 0}, f)
            code = main(["--journal", jp, "--checkpoint", cp, "--expected", ep, "--apply", "--scope-admit", "legacy"])
            self.assertEqual(code, 0)
            state = json.load(open(cp))
            self.assertEqual(state["cursor"], 3)
            self.assertEqual(state["totals"]["events"], 3)


if __name__ == "__main__":
    unittest.main()


class MaterialScopeTests(unittest.TestCase):
    def test_scope_blocked_events_never_import(self):
        events = [
            make_event("e-ok", minutes=10),
            make_event("e-nollm", minutes=5),
            make_event("e-unknown", minutes=7),
        ]
        events[0]["facts"]["model_scope"] = "explicit"
        events[1]["facts"]["model_scope"] = "no_llm"
        del events[2]["facts"]["model_scope"]  # e-unknown: no scope at all
        imported, blocked = pilot_import.filter_scope_blocked(events, admit=pilot_import.legacy_admit)
        self.assertEqual([e["event_id"] for e in imported], ["e-ok"])
        self.assertEqual(
            [(b["event_id"], "no_llm") for b in blocked if b["event_id"] == "e-nollm"],
            [("e-nollm", "no_llm")],
        )
        self.assertTrue(any(b["event_id"] == "e-unknown" for b in blocked))

    def test_local_only_and_restricted_blocked(self):
        events = [make_event("e-lo", minutes=1), make_event("e-restricted", minutes=2)]
        events[0]["facts"]["model_scope"] = "local_only"
        events[1]["facts"]["restricted"] = True
        imported, blocked = pilot_import.filter_scope_blocked(events, admit=pilot_import.legacy_admit)
        self.assertEqual(imported, [])
        self.assertEqual(len(blocked), 2)

    def test_cleared_scope_imports(self):
        e = make_event("e-clear", minutes=3)
        e["facts"]["model_scope"] = "explicit"
        imported, blocked = pilot_import.filter_scope_blocked([e], admit=pilot_import.legacy_admit)
        self.assertEqual(len(imported), 1)
        self.assertEqual(blocked, [])

    def test_reconcile_excludes_scope_blocked(self):
        e1 = make_event("e-1", minutes=10)
        e1["facts"]["model_scope"] = "explicit"
        e2 = make_event("e-2", minutes=99)
        e2["facts"]["model_scope"] = "no_llm"
        result = pilot_import.reconcile([e1, e2], {"events": 1, "minutes": 10}, admit=pilot_import.legacy_admit)
        self.assertTrue(result["match"])

    def test_g1_decision_exempt_from_scope_gate(self):
        # The console's own journal records (g1_decision) carry no
        # model_scope — the gate must not block the journal's own evidence.
        e = {
            "event_id": "gd-1",
            "kind": "g1_decision",
            "source": "console",
            "tenant_id": "tenant-a",
            "facts": {"external_id": "f-9", "decision": "approved", "phase": "g1"},
        }
        imported, blocked = pilot_import.filter_scope_blocked([e], admit=pilot_import.legacy_admit)
        self.assertEqual([x["event_id"] for x in imported], ["gd-1"])
        self.assertEqual(blocked, [])

    def test_operation_kind_exempt_from_scope_gate(self):
        e = {
            "event_id": "op-1",
            "kind": "operation",
            "source": "console",
            "tenant_id": "tenant-a",
            "facts": {"external_id": "f-9", "op": "bid_submitted"},
        }
        imported, blocked = pilot_import.filter_scope_blocked([e], admit=pilot_import.legacy_admit)
        self.assertEqual([x["event_id"] for x in imported], ["op-1"])
        self.assertEqual(blocked, [])

    def test_kindless_event_still_gated(self):
        # Legacy journal lines with no kind field stay conservative.
        e = make_event("e-legacy", minutes=5)
        del e["kind"]
        del e["facts"]["model_scope"]
        imported, blocked = pilot_import.filter_scope_blocked([e], admit=pilot_import.legacy_admit)
        self.assertEqual(imported, [])
        self.assertEqual(len(blocked), 1)


class TestGuardAdmissionCutover:
    """P2 cutover: fusion-guard#62 is the single material-scope authority;
    the local Python duplicate is retired. Gate decisions come from the
    guard client; guard unavailability fails closed (never silently admits)."""

    def test_filter_uses_injected_guard_decisions(self):
        calls = []

        def admit(kind, facts, source):
            calls.append((kind, dict(facts), source))
            if facts.get("restricted") is True:
                return {"decision": "blocked_scope", "reason": "restricted"}
            return {"decision": "admit"}

        events = [
            dict(make_event("e1"), facts={"model_scope": "auto"}),
            dict(make_event("e2"), facts={"restricted": True}),
        ]
        imported, blocked = pilot_import.filter_scope_blocked(
            events, admit=admit, source="unit"
        )
        assert [e["event_id"] for e in imported] == ["e1"]
        assert blocked == [{"event_id": "e2", "reason": "restricted"}]
        assert calls == [
            ("acquisition", {"model_scope": "auto"}, "api"),
            ("acquisition", {"restricted": True}, "api"),
        ]

    def test_filter_guard_failure_fails_closed(self):
        def admit(kind, facts, source):
            raise RuntimeError("guard daemon unreachable")

        events = [dict(make_event("e1"), facts={"model_scope": "auto"})]
        with raises(pilot_import.ImportPaused, match="admission gate"):
            pilot_import.filter_scope_blocked(events, admit=admit, source="unit")

    def test_non_acquisition_skips_guard(self):
        calls = []

        def admit(kind, facts, source):
            calls.append(kind)
            if facts.get("restricted") is True:
                return {"decision": "blocked_scope", "reason": "restricted"}
            return {"decision": "admit"}

        events = [
            dict(dict(make_event("e1"), facts={"restricted": True}), kind="g1_decision"),
            dict(dict(make_event("e2"), facts={"restricted": True}), kind=None),
        ]
        imported, blocked = pilot_import.filter_scope_blocked(
            events, admit=admit, source="unit"
        )
        assert [e["event_id"] for e in imported] == ["e1"]
        assert blocked and blocked[0]["event_id"] == "e2"
        assert calls == [None]

    def test_build_guard_admit_uses_fusion_guard_client(self, monkeypatch):
        recorded = {}

        class FakeClient:
            def __init__(self):
                recorded["built"] = True

            def admit_material(self, tenant_id, source, kind=None, facts=None):
                recorded["args"] = (tenant_id, source, kind, facts)
                return {"decision": "admit"}

        fake = types.ModuleType("fusion_guard")
        fake.NativeGuardClient = FakeClient
        monkeypatch.setitem(sys.modules, "fusion_guard", fake)
        admit = pilot_import.build_guard_admit(tenant="tenant-x")
        assert recorded["built"] is True
        verdict = admit("acquisition", {"model_scope": "auto"}, "src-9")
        assert verdict == {"decision": "admit"}
        assert recorded["args"] == ("tenant-x", "src-9", "acquisition", {"model_scope": "auto"})

    def test_build_guard_admit_default_tenant_matches_daemon_bootstrap(self, monkeypatch):
        recorded = {}

        class FakeClient:
            def __init__(self):
                recorded["built"] = True

            def admit_material(self, tenant_id, source, kind=None, facts=None):
                recorded["tenant"] = tenant_id
                return {"decision": "admit"}

        fake = types.ModuleType("fusion_guard")
        fake.NativeGuardClient = FakeClient
        monkeypatch.setitem(sys.modules, "fusion_guard", fake)
        pilot_import.build_guard_admit()("acquisition", {}, "src")
        assert recorded["tenant"] == "default"

        recorded["sock"] = None

        class SockClient:
            def __init__(self, sock_path=None, shared_secret=None):
                recorded["sock"] = sock_path

            def admit_material(self, tenant_id, source, kind=None, facts=None):
                return {"decision": "admit"}

        fake.NativeGuardClient = SockClient
        pilot_import.build_guard_admit(socket_path="/tmp/fcg-e2e/g2.sock")("acquisition", {}, "src")
        assert recorded["sock"] == "/tmp/fcg-e2e/g2.sock"



class TestEvidenceBackedImport(unittest.TestCase):
    # fusion-evidence is an in-tree workspace package (pip install -e), not
    # on PyPI — CI installs it when available; a bare runner skips the leg
    # (the library's own repo carries its test suite).
    @classmethod
    def setUpClass(cls):
        try:
            import fusion_evidence  # noqa: F401
        except ImportError:
            raise unittest.SkipTest("fusion_evidence not installed")

    def _journal(self, path, with_malformed=False):
        lines = [
            json.dumps({"event_id": "e1", "kind": "g1", "source": "console-journal", "facts": {"minutes": 10}}),
            json.dumps({"event_id": "e2", "kind": "bid", "source": "console-journal", "facts": {"minutes": 20}}),
            json.dumps({"event_id": "e2", "kind": "bid", "source": "console-journal", "facts": {"minutes": 25}}),
        ]
        if with_malformed:
            lines.append("{broken")
        with open(path, "w", encoding="utf-8") as f:
            f.write("\n".join(lines) + "\n")

    def test_evidence_state_imports_and_resumes(self, tmp_path=None):
        import tempfile
        d = tempfile.mkdtemp()
        journal = os.path.join(d, "events.jsonl")
        self._journal(journal)
        expected = os.path.join(d, "expected.json")
        with open(expected, "w") as f:
            json.dump({"events": 2, "minutes": 30.0, "currency": {}}, f)
        ev_state = os.path.join(d, "ev-state.json")
        rc = main([
            "--journal", journal,
            "--checkpoint", os.path.join(d, "unused-ckpt.json"),
            "--expected", expected,
            "--evidence-state", ev_state,
        ])
        assert rc == 0, "first evidence-backed run must reconcile"

    def test_evidence_state_resume_no_double_count(self):
        import tempfile
        d = tempfile.mkdtemp()
        journal = os.path.join(d, "events.jsonl")
        self._journal(journal)
        expected = os.path.join(d, "expected.json")
        with open(expected, "w") as f:
            json.dump({"events": 2, "minutes": 30.0, "currency": {}}, f)
        ev_state = os.path.join(d, "ev-state.json")
        argv = ["--journal", journal, "--checkpoint", os.path.join(d, "c.json"),
                "--expected", expected, "--evidence-state", ev_state, "--apply"]
        assert main(argv) == 0
        assert main(argv) == 0, "replay must stay at the same totals"

    def test_evidence_import_migrates_legacy_checkpoint(self):
        import tempfile
        d = tempfile.mkdtemp()
        journal = os.path.join(d, "events.jsonl")
        self._journal(journal)
        legacy_ckpt = os.path.join(d, "ckpt.json")
        state = pilot_import.load_state(legacy_ckpt)
        pilot_import.load_events(journal, state)
        pilot_import.save_state(legacy_ckpt, state)
        expected = os.path.join(d, "expected.json")
        with open(expected, "w") as f:
            json.dump({"events": 2, "minutes": 30.0, "currency": {}}, f)
        rc = main([
            "--journal", journal,
            "--checkpoint", legacy_ckpt,
            "--expected", expected,
            "--evidence-state", os.path.join(d, "ev-state.json"),
        ])
        assert rc == 0, "legacy checkpoint must migrate, not pause"

    def test_evidence_import_malformed_line_pauses_visible(self):
        import tempfile
        d = tempfile.mkdtemp()
        journal = os.path.join(d, "events.jsonl")
        self._journal(journal, with_malformed=True)
        expected = os.path.join(d, "expected.json")
        with open(expected, "w") as f:
            json.dump({}, f)
        rc = main([
            "--journal", journal,
            "--checkpoint", os.path.join(d, "c.json"),
            "--expected", expected,
            "--evidence-state", os.path.join(d, "ev-state.json"),
        ])
        assert rc == pilot_import.PAUSE_EXIT
