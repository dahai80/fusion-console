"""Shared mailbox header-first routing policy (Auto Business V2.2.1 Task 18).

Pure policy decisions for the read-only IMAP scout: header-only routing
before any body fetch, UIDVALIDITY operator gate, structural quarantine,
contiguous cursor advancement, and ownership lease validation. No network,
no mailbox mutation.
"""

import json
import logging
import os
import time
from pathlib import Path

logger = logging.getLogger(__name__)

PARSER_VERSION = "v2-header-first"

ROUTING_HEADER_FIELDS = ("FROM", "TO", "CC", "SUBJECT", "DATE", "MESSAGE-ID")

PROCESSED_STATES = ("stored", "skipped", "quarantined")


def header_route(account, ownership, headers, policy):
    """Decide body processing from headers only.

    Returns {"action": "process_body"|"skip", "reason": str, "persist": bool}.
    Policy-rejected and unowned messages persist nothing: no headers, no
    body, no summary, no per-message log — aggregate count only.
    """
    if not isinstance(ownership, dict) or not ownership.get("owner"):
        return {"action": "skip", "reason": "unowned_resource", "persist": False}
    prohibited = policy.get("prohibited_senders") or []
    sender = str(headers.get("From", "")).lower()
    for entry in prohibited:
        if str(entry).lower() in sender:
            return {"action": "skip", "reason": "prohibited_sender", "persist": False}
    targets = "\n".join(str(headers.get(key, "")) for key in ("To", "Cc", "Delivered-To"))
    if account.lower() not in targets.lower():
        return {"action": "skip", "reason": "not_addressed_to_account", "persist": False}
    return {"action": "process_body", "reason": "policy_allowed", "persist": True}


def uidvalidity_gate(current, stored):
    """UIDVALIDITY change stops automatic rescan and requires an operator."""
    if stored is None:
        return {"stop": False, "operator_required": False, "reason": "first_scan"}
    if current == stored:
        return {"stop": False, "operator_required": False, "reason": "unchanged"}
    return {
        "stop": True,
        "operator_required": True,
        "reason": "uidvalidity_changed_requires_operator_intervention",
    }


def structural_quarantine(consecutive_failures, parser_version, failing_parser_version):
    """Quarantine only after 3 consecutive structural failures of the same parser."""
    if consecutive_failures < 3:
        return False
    return failing_parser_version == parser_version


def contiguous_cursor(states):
    """Advance the cursor only across a contiguous processed prefix.

    stored/skipped/quarantined advance; anything else (gap, pending, unknown)
    stops advancement.
    """
    count = 0
    for state in states:
        if state in PROCESSED_STATES:
            count += 1
        else:
            break
    return count


def load_ownership(data_dir, resource_type, resource_key, now=None):
    """Load and validate an ownership lease; anything invalid is unowned."""
    if now is None:
        now = time.time()
    path = Path(data_dir).expanduser() / "business-team" / "ownership" / resource_type / ("%s.json" % resource_key)
    try:
        lease = json.loads(path.read_text())
    except (OSError, ValueError):
        logger.info("No readable ownership lease: resource_type=%s", resource_type)
        return None
    if not isinstance(lease, dict):
        return None
    if lease.get("resource_type") != resource_type or lease.get("resource_key") != resource_key:
        logger.warning("Ownership lease identity mismatch: resource_type=%s", resource_type)
        return None
    if lease.get("status") != "active":
        return None
    lease_until = lease.get("lease_until")
    if not isinstance(lease_until, (int, float)) or lease_until <= now:
        logger.warning("Ownership lease expired or invalid: resource_type=%s", resource_type)
        return None
    if not lease.get("owner"):
        return None
    return lease


def load_skipped_count(path):
    try:
        text = Path(path).read_text()
    except OSError:
        return 0
    first = text.split("\n")[0].strip()
    try:
        return int(first)
    except ValueError:
        logger.warning("Malformed skipped-count file, treating as zero")
        return 0


def record_skipped_count(path, increment):
    """Cumulative policy-rejected counter, persisted in one atomic transaction."""
    path = Path(path)
    total = load_skipped_count(path) + increment
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    temporary = path.with_name(path.name + ".tmp")
    descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        with os.fdopen(descriptor, "w") as stream:
            stream.write("%d\n" % total)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    except BaseException:
        try:
            os.unlink(temporary)
        except OSError:
            pass
        raise
    return total
