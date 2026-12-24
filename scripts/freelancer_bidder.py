"""Deterministic Freelancer quote-drafting stage.

Reads a previously written analysis artifact, applies an explicit human-approved
quote amount, and emits a quote-draft JSON artifact under
`<root>/quotes/<canonical_id>.json`. The artifact is a local draft only; no
network, no email, no bid submission. Human approval is a hard precondition.
"""
from __future__ import annotations

import argparse
import json
import logging
import os
import sys
from datetime import datetime, timezone
from pathlib import Path
from typing import Any

from freelancer_analyst import artifact_path as analysis_artifact_path
from freelancer_analyst import canonical_basename
from freelancer_execution_guard import ExecutionGuardError, require_execution

LOG = logging.getLogger("freelancer_bidder")

QUOTE_SCHEMA_VERSION = 1


class QuoteError(RuntimeError):
    pass


def load_analysis(analysis_root: Path, canonical_id: str) -> dict[str, Any]:
    path = analysis_artifact_path(analysis_root, canonical_id)
    if not path.exists():
        raise QuoteError(f"analysis missing for {canonical_id}")
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as exc:
        raise QuoteError(f"analysis unreadable for {canonical_id}: {exc}") from exc


def quote_artifact_path(root: Path, canonical_id: str) -> Path:
    return root / f"{canonical_basename(canonical_id)}.json"


def build_draft(
    analysis: dict[str, Any],
    amount: float,
    currency: str,
    duration_days: int,
    pitch: str,
    approved_by: str,
) -> dict[str, Any]:
    if amount <= 0:
        raise QuoteError("amount must be positive")
    if duration_days <= 0:
        raise QuoteError("duration_days must be positive")
    if not pitch.strip():
        raise QuoteError("pitch is required")
    if not approved_by.strip():
        raise QuoteError("approved_by is required")
    canonical_id = str(analysis.get("canonical_id") or "").strip()
    if not canonical_id:
        raise QuoteError("analysis missing canonical_id")
    return {
        "schema_version": QUOTE_SCHEMA_VERSION,
        "canonical_id": canonical_id,
        "project_id": analysis.get("project_id"),
        "title": analysis.get("title"),
        "currency": currency.upper().strip(),
        "amount": round(float(amount), 2),
        "duration_days": int(duration_days),
        "pitch": pitch.strip(),
        "fit_tier": analysis.get("fit_tier"),
        "fit_score": analysis.get("fit_score"),
        "approved_by": approved_by.strip(),
        "drafted_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "status": "draft_only",
        "submission": "not_submitted",
        "human_gate": "quote_approval_required",
    }


def write_draft(root: Path, draft: dict[str, Any]) -> Path:
    root.mkdir(parents=True, exist_ok=True)
    path = quote_artifact_path(root, str(draft["canonical_id"]))
    path.write_text(json.dumps(draft, ensure_ascii=False, sort_keys=True, indent=2) + "\n", encoding="utf-8")
    return path


def run(
    analysis_root: Path,
    quote_root: Path,
    canonical_id: str,
    amount: float,
    currency: str,
    duration_days: int,
    pitch: str,
    approved_by: str,
    console_dir: Path | None = None,
    snapshot: dict[str, Any] | None = None,
) -> dict[str, Any]:
    analysis = load_analysis(analysis_root, canonical_id)
    draft = build_draft(analysis, amount, currency, duration_days, pitch, approved_by)
    if console_dir is not None:
        require_execution(console_dir, "freelancer_account", "freelancer:authenticated-user", "bidder.draft", snapshot=snapshot)
    path = write_draft(quote_root, draft)
    LOG.info("bidder: wrote draft canonical=%s amount=%s %s", canonical_id, draft["amount"], draft["currency"])
    return {"written": str(path), "canonical_id": canonical_id, "status": draft["status"]}


def main(argv: list[str]) -> int:
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(name)s: %(message)s")
    parser = argparse.ArgumentParser(description="Draft a Freelancer quote after human approval (local-only)")
    parser.add_argument("--lead-id", required=True)
    parser.add_argument("--amount", type=float, required=True)
    parser.add_argument("--currency", default="USD")
    parser.add_argument("--duration-days", type=int, required=True)
    parser.add_argument("--pitch", required=True)
    parser.add_argument("--approved-by", required=True)
    parser.add_argument("--analysis-root", type=Path, default=None)
    parser.add_argument("--quote-root", type=Path, default=None)
    parser.add_argument("--console-dir", type=Path, default=Path(os.environ.get("FUSION_CONSOLE_DIR", "~/.fusion/fusion-console")).expanduser())
    args = parser.parse_args(argv)
    console_dir = args.console_dir.expanduser()
    analysis_root = args.analysis_root or (console_dir / "business-team" / "analysis")
    quote_root = args.quote_root or (console_dir / "business-team" / "quotes")
    try:
        snapshot = require_execution(console_dir, "freelancer_account", "freelancer:authenticated-user", "bidder.draft")
        summary = run(
            analysis_root, quote_root, args.lead_id, args.amount,
            args.currency, args.duration_days, args.pitch, args.approved_by,
            console_dir=console_dir, snapshot=snapshot,
        )
    except (ExecutionGuardError, QuoteError) as exc:
        LOG.error("bidder execution denied or invalid: %s", exc)
        print(json.dumps({"error": str(exc)}), file=sys.stderr)
        return 1
    print(json.dumps(summary, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
