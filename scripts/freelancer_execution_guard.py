import fcntl
import json
import logging
import re
import time
from pathlib import Path


PUBLISHER = "fusion-console"
SAFE_RESOURCE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$")
# Mirrors Go validBusinessOwnershipResource: only the freelancer account
# resource is execution-guarded. Any other resource type fails closed.
ALLOWED_RESOURCE_TYPES = frozenset({"freelancer_account"})
logger = logging.getLogger(__name__)


class ExecutionGuardError(RuntimeError):
    def __init__(self, code):
        super().__init__(code)
        self.code = code


def _read_document(path, allowed):
    if not path.exists():
        return {}
    try:
        if not path.is_file():
            raise ValueError("not a regular file")
        with path.open(encoding="utf-8") as handle:
            document = json.load(handle)
        if not isinstance(document, dict) or set(document) - allowed:
            raise ValueError("unexpected ownership field")
        return document
    except (OSError, ValueError, TypeError, json.JSONDecodeError) as error:
        raise ExecutionGuardError("ownership_malformed") from error


def require_execution(data_dir, resource_type, resource_key, action, now=None, snapshot=None):
    if resource_type not in ALLOWED_RESOURCE_TYPES:
        raise ExecutionGuardError("ownership_resource_invalid")
    if not data_dir or not SAFE_RESOURCE.fullmatch(resource_type) or not SAFE_RESOURCE.fullmatch(resource_key) or resource_key in (".", ".."):
        raise ExecutionGuardError("ownership_resource_invalid")
    if now is None:
        now = int(time.time())
    current = int(now)
    root = Path(data_dir) / "business-team" / "ownership" / resource_type
    base = root / resource_key
    lock_path = Path(str(base) + ".state.json.lock")
    try:
        root.mkdir(parents=True, exist_ok=True)
        with lock_path.open("a+b") as lock:
            fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
            lease = _read_document(Path(str(base) + ".json"), {"resource_type", "resource_key", "owner", "epoch", "lease_until", "status"})
            floor = _read_document(Path(str(base) + ".state.json"), {"resource_type", "resource_key", "epoch_floor", "status", "manager"})
    except ExecutionGuardError:
        raise
    except OSError as error:
        raise ExecutionGuardError("ownership_lock_unavailable") from error
    if not lease:
        if floor.get("status") == "revoked":
            raise ExecutionGuardError("ownership_revoked")
        raise ExecutionGuardError("ownership_missing")
    if lease.get("resource_type") != resource_type or lease.get("resource_key") != resource_key:
        raise ExecutionGuardError("ownership_mismatch")
    if not floor:
        raise ExecutionGuardError("ownership_malformed")
    if floor.get("resource_type") != resource_type or floor.get("resource_key") != resource_key:
        raise ExecutionGuardError("ownership_mismatch")
    if lease.get("owner") != PUBLISHER:
        raise ExecutionGuardError("ownership_mismatch")
    epoch = lease.get("epoch")
    if isinstance(epoch, bool) or not isinstance(epoch, int) or epoch <= 0:
        raise ExecutionGuardError("ownership_epoch_invalid")
    floor_epoch = floor.get("epoch_floor", 0)
    if isinstance(floor_epoch, bool) or not isinstance(floor_epoch, int) or floor_epoch <= 0:
        raise ExecutionGuardError("ownership_malformed")
    if epoch < floor_epoch:
        raise ExecutionGuardError("ownership_epoch_rollback")
    if floor.get("status") == "revoked":
        raise ExecutionGuardError("ownership_revoked")
    if snapshot is not None:
        if snapshot.get("resource_type") != resource_type or snapshot.get("resource_key") != resource_key or snapshot.get("owner") != PUBLISHER:
            raise ExecutionGuardError("ownership_mismatch")
        if snapshot.get("epoch") != epoch:
            raise ExecutionGuardError("ownership_epoch_changed")
    lease_until = lease.get("lease_until")
    if isinstance(lease_until, bool) or not isinstance(lease_until, int) or lease_until <= current:
        raise ExecutionGuardError("ownership_expired")
    if lease.get("status") != "active" or (floor and floor.get("status") != "active"):
        raise ExecutionGuardError("ownership_not_active")
    logger.info("business execution ownership accepted resource=%s/%s epoch=%s action=%s", resource_type, resource_key, epoch, action)
    return lease
