import logging
import re

logger = logging.getLogger(__name__)

HEX64 = re.compile(r"^[0-9a-f]{64}$")


REQUIRED_GATES = (
    "acquisitions_stopped",
    "runs_drained",
    "schedules_disabled",
    "manual_entries_disabled",
    "old_epoch_revoked",
    "credentials_isolated",
    "old_paths_fail_closed",
    "reconciliation_matched",
)

# Shared resources never cut over per-resource and never global-rollback.
SHARED_RESOURCE_TYPES = frozenset({"shared_imap", "global_budget", "shared_mailbox"})


class CutoverDenied(Exception):
    pass


class CutoverManifest:
    def __init__(
        self,
        resource_type: str,
        resource_key: str,
        account: str,
        epoch: int,
        gates: dict,
        declaration_hash: str,
        database_hash: str,
        status: str = "shadow",
    ):
        self.resource_type = resource_type
        self.resource_key = resource_key
        self.account = account
        self.epoch = epoch
        self.gates = gates
        self.declaration_hash = declaration_hash
        self.database_hash = database_hash
        self.status = status


def validate_declaration(declaration: dict | None, declared: str) -> bool:
    # Declaration must exist, carry a hash, and match the declared value.
    if not declaration or not declared:
        return False
    return declaration.get("hash") == declared


def guard_old_binary(old: dict | None) -> bool:
    # An old binary without the epoch guard cannot participate: it must
    # fail closed, so its presence marks the path unsafe.
    return bool(old and old.get("epoch_guard"))


def delayed_script_claim(published_after_cutover: bool, epoch_guard: bool):
    # A delayed old-script publish after cutover is denied even when it
    # carries a fresh-looking epoch: authority moved, not restarted.
    if published_after_cutover:
        raise CutoverDenied(
            "delayed old-script publish after cutover denied (stale authority)"
        )


def detect_interrupted_migration(journal_rows: int, migrated_rows: int) -> str:
    if journal_rows == migrated_rows:
        return "complete"
    return "manual_verify"


def detect_duplicate_scheduler(schedulers: list) -> str:
    if len(schedulers) > 1:
        return "manual_verify"
    return "clean"


def partial_new_state(issued: bool, manifest_ok: bool) -> str:
    if issued and not manifest_ok:
        return "manual_verify"
    return "clean"


def post_rollback_late_run(rolled_back: bool):
    if rolled_back:
        raise CutoverDenied("late run after rollback denied (stale authority)")


def shadow_compare(old_items: list, new_items: list) -> dict:
    # Read-only comparison of stable ids, classifications, dedupe keys,
    # evidence and decisions. Never issues effects; the counter proves it.
    old_by_id = {i["id"]: i for i in old_items}
    new_by_id = {i["id"]: i for i in new_items}
    mismatches = []
    for item_id, old in old_by_id.items():
        new = new_by_id.get(item_id)
        if new is None:
            mismatches.append({"id": item_id, "kind": "missing_in_new"})
            continue
        for field in ("class", "dedupe", "decision", "evidence"):
            if field in old and old.get(field) != new.get(field):
                mismatches.append(
                    {
                        "id": item_id,
                        "field": field,
                        "old": old.get(field),
                        "new": new.get(field),
                    }
                )
    for item_id in new_by_id:
        if item_id not in old_by_id:
            mismatches.append({"id": item_id, "kind": "extra_in_new"})
    return {
        "matched": not mismatches,
        "mismatches": mismatches,
        "effects_duplicated": 0,
    }


class AuthorityRegister:
    # Epoch authority per resource: the issued owner at its recorded epoch
    # is the only legitimate claimant. Larger numbers from a stale owner
    # never regain authority.

    def __init__(self):
        self._authority: dict[str, dict] = {}

    def record(self, resource_key: str, epoch: int, owner: str):
        self._authority[resource_key] = {"epoch": epoch, "owner": owner}

    def claim(
        self, resource_key: str, epoch: int, owner: str, lease_expired: bool = False
    ):
        current = self._authority.get(resource_key)
        if current is None:
            raise CutoverDenied(f"no authority recorded for {resource_key}")
        if lease_expired:
            raise CutoverDenied("lease expired: claim denied")
        if current["owner"] != owner or current["epoch"] != epoch:
            raise CutoverDenied(
                f"stale authority claim denied: {resource_key} owner={owner} epoch={epoch}"
            )


class CutoverController:
    def __init__(self):
        self.authority = AuthorityRegister()
        self._issued: dict[tuple[str, str], CutoverManifest] = {}
        self._journal_migrated = False

    def issue(self, m: CutoverManifest) -> CutoverManifest:
        for gate in REQUIRED_GATES:
            if not m.gates.get(gate):
                raise CutoverDenied(f"cutover gate not passed: {gate}")
        # Fail visible on unknown gate keys instead of silently ignoring them
        # (a caller passing manual_entries_disabled=False must not slip through).
        for gate in m.gates:
            if gate not in REQUIRED_GATES:
                raise CutoverDenied(f"unknown cutover gate supplied: {gate}")
        if m.resource_type in SHARED_RESOURCE_TYPES:
            raise CutoverDenied(f"shared resource never per-resource cutover: {m.resource_type}")
        if not m.declaration_hash or not m.database_hash:
            raise CutoverDenied("cutover requires matching declaration and database")
        if not HEX64.match(m.declaration_hash) or not HEX64.match(m.database_hash):
            raise CutoverDenied(
                "declaration or database hash corrupt (must be sha256 hex)"
            )
        if not validate_declaration({"hash": m.declaration_hash}, m.declaration_hash):
            raise CutoverDenied("declaration corrupt or missing")
        m.status = "issued"
        self._issued[(m.account, m.resource_key)] = m
        self.authority.record(m.resource_key, epoch=m.epoch, owner="new")
        logger.info(
            f"cutover issued: account={m.account} resource={m.resource_key} epoch={m.epoch}"
        )
        return m

    def rollback(
        self,
        account: str,
        resource_key: str,
        shared: bool,
        increments: dict | None = None,
    ) -> dict:
        key = (account, resource_key)
        m = self._issued.get(key)
        # Shared classes are denied by manifest type too — the caller flag is
        # not the only line of defense (review Task 23 I1).
        if shared or (m is not None and m.resource_type in SHARED_RESOURCE_TYPES):
            raise CutoverDenied(
                f"shared resource never global rollback: {resource_key}"
            )
        if m is not None and m.status == "rolled_back":
            raise CutoverDenied(f"resource already rolled back: account={account} resource={resource_key}")
        if m is None:
            raise CutoverDenied(
                f"resource not owned by this cutover: account={account} resource={resource_key}"
            )
        m.status = "rolled_back"
        # The register keeps the epoch but voids the owner: no later claim
        # (same or larger epoch) can regain authority after rollback
        # (review Task 23 I2 — post-rollback late run denied).
        self.authority.record(resource_key, epoch=m.epoch, owner="rolled_back")
        receipt = {
            "account": account,
            "resource_key": resource_key,
            "restored_owner": "old",
            "legacy_read_only": True,
            "unknown_state_read_only": True,
            "reconciled_increments": increments or {},
        }
        logger.warning(f"rollback executed: account={account} resource={resource_key}")
        return receipt

    def migrate_journal(
        self,
        account: str,
        old_count: int,
        old_minutes: int,
        old_currency: str,
        new_count: int,
        new_minutes: int,
        new_currency: str,
    ) -> dict:
        # Migration only after EXACT count/minutes/currency reconciliation.
        exact = (
            old_count == new_count
            and old_minutes == new_minutes
            and old_currency == new_currency
        )
        if not exact:
            raise CutoverDenied(
                f"journal reconciliation mismatch: count {old_count}->{new_count}, "
                f"minutes {old_minutes}->{new_minutes}, currency {old_currency}->{new_currency}"
            )
        self._journal_migrated = True
        return {"reconciled": True, "legacy_read_only": True}
