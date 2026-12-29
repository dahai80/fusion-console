"""Pilot journal import (Auto Business V2.2.1).

Reconciles a pilot journal (events.jsonl written by the fusion-console
pilot) into domain-factory-facing totals. Offline tool: it reads the journal,
dedupes by stable event ID, merges canonical opportunities, and reconciles
counts / minutes / currency totals against an expected summary. The legacy
journal is made read-only only after an exact totals match.

Exit codes: 0 match, 1 mismatch, 2 import paused (checkpoint or conflict).
"""

import argparse
import hashlib
import json
import os
import sys

PAUSE_EXIT = 2
MISMATCH_EXIT = 1


class ImportPaused(Exception):
    """Import must stop and wait for operator resolution."""


def _content_hash(event):
    canonical = json.dumps(event, sort_keys=True, ensure_ascii=False)
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()


def load_events(journal_path, state):
    """Read journal lines after the checkpoint cursor.

    Contract (fusion-console#204, aligned with fusion-evidence#1): the
    journal re-observes the same fact id with evolved content as a
    lifecycle update, so same-id/different-content above the cursor is a
    revision — recorded and returned, never a pause; totals dedupe
    first-seen-wins so a revision never double-counts. The
    diverging-evidence pause is reserved for actual tampering: every line
    below the cursor is hash-verified against the persisted raw-line
    ledger (state["line_hashes"]); a changed, reordered, or corrupted
    already-imported line pauses. A checkpoint that predates the
    line-hash ledger also pauses (re-baseline required). Quarantines
    malformed lines without advancing the cursor. Returns
    (events, revisions, new_cursor, quarantine).
    """
    events = []
    revisions = []
    with open(journal_path, "r", encoding="utf-8") as f:
        data = f.read()
    lines = data.split("\n")
    cursor = state.get("cursor", 0)
    seen = state.get("event_hashes", {})
    line_hashes = state.get("line_hashes", {})
    quarantine = []
    processed = cursor
    for idx, line in enumerate(lines):
        if idx < cursor:
            if not line.strip():
                continue
            recorded = line_hashes.get(str(idx))
            if recorded is None:
                raise ImportPaused(
                    "line %d below checkpoint has no recorded hash; "
                    "checkpoint predates the line-hash ledger; re-baseline "
                    "required" % idx
                )
            if recorded != _content_hash(line):
                raise ImportPaused(
                    "line %d below checkpoint changed after import; "
                    "import paused for operator resolution" % idx
                )
            continue
        if not line.strip():
            if idx == len(lines) - 1:
                break  # trailing newline, not a torn record
            continue
        try:
            event = json.loads(line)
        except json.JSONDecodeError as err:
            quarantine.append({"line_index": idx, "error": str(err), "bytes": line[:200]})
            state.setdefault("quarantined", []).extend(quarantine)
            return events, revisions, processed, quarantine
        event_id = event.get("event_id") or _content_hash(event)
        content_hash = _content_hash(event)
        if event_id in seen and seen[event_id] != content_hash:
            revisions.append({"event_id": event_id, "line_index": idx})
        seen[event_id] = content_hash
        state["event_hashes"] = seen
        line_hashes[str(idx)] = _content_hash(line)
        state["line_hashes"] = line_hashes
        events.append(event)
        processed = idx + 1
    return events, revisions, processed, quarantine


APPROVED_MODEL_SCOPES = frozenset({"auto", "local_first", "cloud_first", "cloud_only", "explicit"})


def _scope_block_reason(facts):
    """Contract 01: materials with no_llm, strict local-only, restricted
    data, or unknown scope are intercepted before pilot import."""
    if facts.get("restricted") is True:
        return "restricted"
    scope = facts.get("model_scope")
    if scope is None or scope == "":
        return "unknown_scope"
    if scope == "no_llm":
        return "no_llm"
    if scope == "local_only":
        return "local_only"
    if scope not in APPROVED_MODEL_SCOPES:
        return "unknown_scope"
    return None


# P2 cutover (fusion-guard#62): guard is the single material-scope
# admission authority. The local duplicate above is retained only until
# the guard client path is verified in production, then deleted.
def legacy_admit(kind, facts, source):
    """Deprecated local duplicate of the guard gate (kept only for the
    --scope-admit legacy escape hatch and tests until P2 cleanup)."""
    reason = _scope_block_reason(facts or {})
    if reason is None:
        return {"decision": "admit"}
    return {"decision": "blocked_scope", "reason": reason}


def build_guard_admit(tenant="default", socket_path=None):
    """Build an admit(kind, facts, source) callable backed by the
    fusion-guard daemon (fg-pyo3 NativeGuardClient over UDS). Requires a
    reachable guard daemon (FUSION_GUARD_SOCK / FUSION_GUARD_SHARED_SECRET)."""
    from fusion_guard import NativeGuardClient

    if socket_path:
        client = NativeGuardClient(sock_path=socket_path)
    else:
        client = NativeGuardClient()

    def admit(kind, facts, source):
        return client.admit_material(tenant, source, kind=kind, facts=facts)

    return admit


def filter_scope_blocked(events, admit=None, source="console-journal"):
    """Split events into (importable, scope_blocked) using the guard
    admission authority (fusion-guard#62). The gate applies to
    acquisition material only; kindless legacy lines stay gated
    (conservative). Guard unavailability fails closed — ImportPaused,
    never a silent admit. Blocked events carry {event_id, reason} and
    are excluded from totals and opportunities."""
    if admit is None:
        admit = build_guard_admit()
    imported = []
    blocked = []
    for e in events:
        kind = e.get("kind")
        if kind is not None and kind != "acquisition":
            imported.append(e)
            continue
        try:
            verdict = admit(kind, e.get("facts") or {}, e.get("source") or source)
        except Exception as err:
            raise ImportPaused(
                "material admission gate unavailable (fail closed): %s" % err
            ) from err
        if verdict.get("decision") != "blocked_scope":
            imported.append(e)
        else:
            blocked.append({
                "event_id": e.get("event_id") or _content_hash(e),
                "reason": verdict.get("reason") or "unknown_scope",
            })
    return imported, blocked


def load_events_evidence(journal_path, evidence_state, quarantine_dir=None):
    """Read journal lines through the fusion-evidence importer.

    P1 settlement cutover (dahai80/fusion-evidence#3): the cursor, raw-line
    tamper ledger and quarantine live in the evidence checkpoint, so the
    legacy duplicate in load_events retires. The evidence checkpoint is
    migrated one-shot from the retired pilot shape on first use (see
    main). Returns the same (events, revisions, new_cursor, quarantine)
    tuple the legacy reader returns; report shapes are mapped.
    """
    try:
        from fusion_evidence import checkpoint as ev_ckpt
        from fusion_evidence.adapters import ConsolePilotJournal
    except ImportError as err:
        raise ImportPaused(
            "evidence-backed import requires fusion-evidence in the venv: %s" % err
        )
    qdir = quarantine_dir or evidence_state + ".quarantine"
    result = ev_ckpt.Importer(ConsolePilotJournal(journal_path), evidence_state, qdir).run()
    revisions = [
        {"event_id": r["event_id"], "line_index": r["line_no"]}
        for r in result.revisions
    ]
    quarantine = [
        {"line_index": q.get("line_no"), "error": q.get("reason"), "bytes": str(q.get("raw") or "")[:200]}
        for q in result.quarantined
    ]
    return list(result.events), revisions, result.cursor, quarantine


def dedupe_and_merge(events):
    """Dedupe across API/email by event_id and merge canonical
    opportunities by external_id (first occurrence wins for facts)."""
    by_id = {}
    for e in events:
        eid = e.get("event_id") or _content_hash(e)
        if eid not in by_id:
            by_id[eid] = e
    opportunities = {}
    for e in by_id.values():
        facts = e.get("facts") or {}
        ext = facts.get("external_id")
        if ext is None:
            continue
        opp = opportunities.setdefault(ext, {"external_id": ext, "sources": set(), "events": 0})
        opp["sources"].add(e.get("source", "unknown"))
        opp["events"] += 1
    for opp in opportunities.values():
        opp["sources"] = sorted(opp["sources"])
    return list(by_id.values()), opportunities


def totals_of(events):
    """Totals over already-deduped events: count, minutes, per-currency."""
    minutes = 0.0
    currency = {}
    for e in events:
        facts = e.get("facts") or {}
        if "minutes" in facts:
            minutes += float(facts["minutes"])
        if "amount" in facts and "currency" in facts:
            cur = str(facts["currency"])
            currency[cur] = currency.get(cur, 0.0) + float(facts["amount"])
    return {"events": len(events), "minutes": minutes, "currency": currency}


def merge_totals(base, delta):
    out = {
        "events": base.get("events", 0) + delta.get("events", 0),
        "minutes": base.get("minutes", 0.0) + delta.get("minutes", 0.0),
        "currency": dict(base.get("currency") or {}),
    }
    for cur, amt in (delta.get("currency") or {}).items():
        out["currency"][cur] = out["currency"].get(cur, 0.0) + amt
    return out


def compare_totals(actual, expected):
    diffs = []
    for key in ("events", "minutes"):
        want = expected.get(key)
        if want is not None and abs(float(want) - float(actual[key])) > 1e-9:
            diffs.append("%s: expected %s, got %s" % (key, want, actual[key]))
    for cur, want in (expected.get("currency") or {}).items():
        got = actual["currency"].get(cur, 0.0)
        if abs(float(want) - got) > 1e-9:
            diffs.append("currency %s: expected %s, got %s" % (cur, want, got))
    return diffs


def reconcile(events, expected, admit=None):
    """Reconcile delta totals: event count, minutes, and per-currency amounts.
    Scope-blocked events are excluded before dedupe (contract 01)."""
    imported, _blocked = filter_scope_blocked(events, admit=admit)
    deduped, opportunities = dedupe_and_merge(imported)
    actual = totals_of(deduped)
    diffs = compare_totals(actual, expected)
    return {
        "match": not diffs,
        "diffs": diffs,
        "actual": actual,
        "opportunities": opportunities,
    }


def _console_journal(journal_path):
    from fusion_evidence.adapters import ConsolePilotJournal
    return ConsolePilotJournal(journal_path)


def mark_legacy_readonly(journal_path):
    """Make the legacy journal read-only (bit is cleared on write attempts
    by the OS; the import tooling is the only writer before this point)."""
    os.chmod(journal_path, 0o400)


def load_state(checkpoint_path):
    if os.path.exists(checkpoint_path):
        with open(checkpoint_path, "r", encoding="utf-8") as f:
            return json.load(f)
    return {}


def save_state(checkpoint_path, state):
    tmp = checkpoint_path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(state, f, ensure_ascii=False, indent=2)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, checkpoint_path)


def main(argv=None):
    parser = argparse.ArgumentParser(description="Import pilot journal totals")
    parser.add_argument("--journal", required=True)
    parser.add_argument("--checkpoint", required=True)
    parser.add_argument("--expected", required=True, help="JSON file with expected totals")
    parser.add_argument("--apply", action="store_true", help="write checkpoint; without it, dry run")
    parser.add_argument(
        "--evidence-state",
        default=None,
        help="fusion-evidence importer checkpoint; when set, journal reading and the tamper ledger move to fusion-evidence (dahai80/fusion-evidence#3)",
    )
    parser.add_argument(
        "--evidence-quarantine",
        default=None,
        help="quarantine dir for the evidence importer (default: <evidence-state>.quarantine)",
    )
    parser.add_argument(
        "--scope-admit",
        choices=("guard", "legacy"),
        default="guard",
        help="material-scope admission authority: guard daemon (default) or the deprecated local duplicate (offline tests only)",
    )
    args = parser.parse_args(argv)
    admit = None
    if args.scope_admit == "legacy":
        admit = legacy_admit

    if args.evidence_state:
        try:
            from fusion_evidence import checkpoint as ev_ckpt
        except ImportError as err:
            print(json.dumps({"paused": "fusion-evidence unavailable: %s" % err}, ensure_ascii=False))
            return PAUSE_EXIT
        if not os.path.exists(args.evidence_state) and os.path.exists(args.checkpoint):
            ev_ckpt.migrate_pilot_state(
                args.checkpoint,
                _console_journal(args.journal),
                args.evidence_state,
                args.evidence_quarantine or args.evidence_state + ".quarantine",
            )
            print(json.dumps({"migrated_checkpoint": args.checkpoint, "evidence_state": args.evidence_state}, ensure_ascii=False))
        try:
            events, revisions, new_cursor, quarantine = load_events_evidence(
                args.journal, args.evidence_state, args.evidence_quarantine
            )
        except ev_ckpt.ImportPaused as err:
            print(json.dumps({"paused": str(err), "evidence_state": args.evidence_state}, ensure_ascii=False))
            return PAUSE_EXIT
        state = load_state(args.checkpoint)
    else:
        state = load_state(args.checkpoint)
        try:
            events, revisions, new_cursor, quarantine = load_events(args.journal, state)
        except ImportPaused as err:
            print(json.dumps({"paused": str(err), "cursor": state.get("cursor", 0)}, ensure_ascii=False))
            return PAUSE_EXIT
    with open(args.expected, "r", encoding="utf-8") as f:
        expected = json.load(f)
    # Cumulative reconciliation: expected totals cover everything imported
    # so far, so an interrupted import resumes by merging the delta into the
    # persisted totals and re-checking the grand totals. Revisions are
    # lifecycle re-observations: recorded in the report, collapsed by the
    # first-seen-wins dedupe so they never double-count.
    imported, scope_blocked = filter_scope_blocked(events, admit=admit)
    deduped, opportunities = dedupe_and_merge(imported)
    delta = totals_of(deduped)
    accumulated = merge_totals(state.get("totals") or {}, delta)
    diffs = compare_totals(accumulated, expected)
    report = {
        "match": not diffs,
        "diffs": diffs,
        "actual": accumulated,
        "delta": delta,
        "revisions": revisions,
        "opportunities": opportunities,
        "scope_blocked": scope_blocked,
        "quarantined": quarantine,
        "cursor": new_cursor if not diffs else state.get("cursor", 0),
        "journal_authority": "evidence" if args.evidence_state else "legacy",
    }
    print(json.dumps(report, ensure_ascii=False, indent=2))
    if not report["match"]:
        return MISMATCH_EXIT
    if args.apply:
        state["cursor"] = new_cursor
        state["totals"] = accumulated
        save_state(args.checkpoint, state)
    return 0


if __name__ == "__main__":
    sys.exit(main())
