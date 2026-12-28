import copy
from datetime import datetime, timezone
import hashlib
import imaplib
import json
import logging
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
from email import policy
from email.parser import BytesParser
from email.utils import parseaddr
import fcntl
from html.parser import HTMLParser
from urllib.parse import urlsplit, urlunsplit

import business_mail_policy

logger = logging.getLogger("freelancer_email")
PROJECT_URL_PATTERN = re.compile(r"https?://[^\s<>\"']+", re.IGNORECASE)
BODY_LIMIT = 200000
ROUTING_FETCH = "(BODY.PEEK[HEADER.FIELDS (FROM TO CC SUBJECT DATE MESSAGE-ID)])"
BODY_FETCH = "(BODY.PEEK[])"


class EmailError(RuntimeError):
    pass


class TextHTMLParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.parts = []
        self.ignored = 0
        self.links = []

    def handle_starttag(self, tag, attrs):
        if tag in ("script", "style"):
            self.ignored += 1
        if tag == "a":
            for name, value in attrs:
                if name == "href" and value:
                    self.links.append(value)
        if tag in ("p", "br", "div", "li", "tr"):
            self.parts.append("\n")

    def handle_endtag(self, tag):
        if tag in ("script", "style") and self.ignored:
            self.ignored -= 1

    def handle_data(self, data):
        if not self.ignored:
            self.parts.append(data)


def load_qq_authorization_code(environ=None, run=subprocess.run):
    environ = os.environ if environ is None else environ
    code = environ.get("QQ_EMAIL_AUTH_CODE", "").strip()
    if code:
        logger.info("Using QQ email authorization code from environment")
        return code
    try:
        result = run([
            "security", "find-generic-password", "-s", "fusion-console",
            "-a", "qq-email-auth-code", "-w",
        ], capture_output=True, text=True, timeout=10, check=True)
        code = result.stdout.strip()
        if not code:
            raise EmailError("QQ email keychain authorization code is empty")
        logger.info("Using QQ email authorization code from macOS keychain")
        return code
    except EmailError:
        raise
    except Exception as exc:
        raise EmailError(
            "QQ email authorization code is missing or unavailable; "
            "set QQ_EMAIL_AUTH_CODE or the fusion-console/qq-email-auth-code keychain entry"
        ) from exc


def is_freelancer_sender(address):
    domain = parseaddr(address)[1].rsplit("@", 1)[-1].lower().rstrip(".")
    return domain == "freelancer.com" or domain.endswith(".freelancer.com")


def canonical_project_url(value):
    try:
        parts = urlsplit(value.strip().rstrip(".,;:!?)"))
    except ValueError:
        return None
    if parts.scheme.lower() != "https" or parts.username or parts.password:
        return None
    hostname = (parts.hostname or "").lower().rstrip(".")
    if hostname not in ("freelancer.com", "www.freelancer.com"):
        return None
    path = re.sub(r"/{2,}", "/", parts.path)
    if not re.fullmatch(r"/projects/[^/]+(?:/[^/]+)*/?", path):
        return None
    return urlunsplit(("https", "www.freelancer.com", path, "", ""))


def extract_project_urls(text):
    found = []
    seen = set()
    for match in PROJECT_URL_PATTERN.finditer(text or ""):
        canonical = canonical_project_url(match.group(0))
        if canonical and canonical not in seen:
            seen.add(canonical)
            found.append(canonical)
    return found


def html_text(value):
    parser = TextHTMLParser()
    try:
        parser.feed(value)
        parser.close()
    except Exception as exc:
        logger.warning("HTML text extraction degraded: %s", type(exc).__name__)
        return value, []
    return "".join(parser.parts), parser.links


def part_text(part):
    try:
        content = part.get_content()
    except (LookupError, UnicodeDecodeError):
        payload = part.get_payload(decode=True) or b""
        content = payload.decode(part.get_content_charset() or "utf-8", errors="replace")
    if not isinstance(content, str):
        return "", []
    if part.get_content_subtype() == "html":
        return html_text(content)
    return content, []


def body_parts(message):
    parts = message.iter_parts() if message.is_multipart() else [message]
    for part in parts:
        if part.get_content_disposition() == "attachment" or part.get_filename():
            continue
        if part.is_multipart():
            yield from body_parts(part)
        elif part.get_content_type() in ("text/plain", "text/html"):
            yield part


def normalize_message(raw, uid, uidvalidity, collected_at):
    message = BytesParser(policy=policy.default).parsebytes(raw)
    sender = str(message.get("From", ""))
    if not is_freelancer_sender(sender):
        return None
    texts = []
    links = []
    attachments = []
    parts = message.iter_parts() if message.is_multipart() else [message]
    for part in parts:
        if part.get_content_disposition() == "attachment" or part.get_filename():
            filename = part.get_filename()
            if filename:
                attachments.append(str(filename))
            continue
        if part.is_multipart():
            if part.get_content_maintype() == "multipart":
                for nested in body_parts(part):
                    text, extracted = part_text(nested)
                    texts.append(text)
                    links.extend(extracted)
            continue
        if part.get_content_type() in ("text/plain", "text/html"):
            text, extracted = part_text(part)
            texts.append(text)
            links.extend(extracted)
    body = "\n".join(texts).strip()[:BODY_LIMIT]
    urls = extract_project_urls("\n".join(texts + links))
    if not urls:
        return None
    message_id = str(message.get("Message-ID", "")).strip() or None
    identity = message_id[1:-1].strip().lower() if message_id and \
        message_id.startswith("<") and message_id.endswith(">") else message_id
    if identity:
        lead_id = identity
    else:
        lead_id = "uid-%d-%d" % (uidvalidity, uid)
    project_ids = sorted({
        int(match.group(1))
        for url in urls
        for match in [re.search(r"(?:^|[-/])(\d+)/?$", urlsplit(url).path)]
        if match is not None
    })
    logger.info("Normalized Freelancer email: uid=%d project_ids=%s", uid, project_ids)
    return {
        "schema_version": 1,
        "source": "freelancer_email",
        "lead_id": lead_id,
        "message_id": message_id,
        "uid": uid,
        "uidvalidity": uidvalidity,
        "from": sender,
        "subject": str(message.get("Subject", "")),
        "date": str(message.get("Date", "")),
        "body": body,
        "project_urls": urls,
        "project_ids": project_ids,
        "attachments": attachments,
        "collected_at": collected_at,
        "raw_file": "raw/email/%s.eml" % hashlib.sha256(lead_id.encode()).hexdigest(),
    }


def atomic_write(path, content):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    handle, temporary = tempfile.mkstemp(prefix=".email-scout-", dir=path.parent)
    try:
        with os.fdopen(handle, "wb") as stream:
            os.chmod(temporary, 0o600)
            if isinstance(content, str):
                content = content.encode("utf-8")
            stream.write(content)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    except BaseException:
        try:
            os.unlink(temporary)
        except FileNotFoundError:
            pass
        raise


def publish_outputs(writes):
    published = []
    previous = []
    new_files = []
    try:
        for path, content in writes:
            path = Path(path)
            path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            if path.exists():
                previous.append((path, path.read_bytes()))
            else:
                new_files.append(path)
            atomic_write(path, content)
            published.append(path)
    except BaseException:
        for path, content in reversed(previous):
            atomic_write(path, content)
        for path in new_files:
            path.unlink(missing_ok=True)
        raise


def load_json_lines(path, quarantine=False):
    path = Path(path)
    if not path.exists():
        return []
    records = []
    malformed = []
    for line_number, line in enumerate(path.read_text(encoding="utf-8").split("\n"), 1):
        if not line.strip():
            continue
        try:
            record = json.loads(line)
            if not isinstance(record, dict):
                raise ValueError("JSONL record must be an object")
            records.append(record)
        except (TypeError, ValueError) as exc:
            if not quarantine:
                raise ValueError("Malformed JSONL evidence file=%s line=%d" % (
                    path.name, line_number)) from exc
            malformed.append((line_number, line))
            logger.warning("Quarantined malformed JSONL evidence file=%s line=%d",
                           path.name, line_number)
    if malformed:
        directory = path.parent / "quarantine"
        directory.mkdir(parents=True, exist_ok=True, mode=0o700)
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        atomic_write(directory / (path.stem + "-" + digest[:16] + ".jsonl"), "".join(
            json.dumps({"source_file": path.name, "line": line_number, "raw": line},
                       ensure_ascii=False) + "\n"
            for line_number, line in malformed))
    return records


def message_body_for_prefilter(message):
    text = []
    for part in body_parts(message):
        content = part.get_content()
        if isinstance(content, str):
            text.append(content)
    return "\n".join(text)


class QQMailClient:
    def __init__(self, address, authorization_code, host="imap.qq.com", port=993,
                 mailbox="INBOX", factory=imaplib.IMAP4_SSL, timeout=30,
                 ownership=None, policy=None):
        self.address = address
        self.authorization_code = authorization_code
        self.host = host
        self.port = port
        self.mailbox = mailbox
        self.factory = factory
        self.timeout = timeout
        # Fail-closed: without an active ownership lease nothing is processed.
        self.ownership = ownership
        self.policy = policy or {}

    @staticmethod
    def _ok(result, action):
        if result[0] != "OK":
            raise EmailError("QQ IMAP %s failed" % action)
        return result[1]

    @staticmethod
    def _uidvalidity(connection):
        try:
            result = connection.response("UIDVALIDITY")
            if result[0] in ("OK", "UIDVALIDITY") and result[1] and result[1][0]:
                match = re.search(rb"\d+", result[1][0])
                if match:
                    return int(match.group())
        except (AttributeError, TypeError, ValueError, imaplib.IMAP4.error):
            pass
        raise EmailError("QQ IMAP did not provide UIDVALIDITY")

    @staticmethod
    def _header_prefilter(raw):
        header = BytesParser(policy=policy.default).parsebytes(raw)
        if not is_freelancer_sender(str(header.get("From", ""))):
            return False
        text = str(header.get("Subject", ""))
        for key in ("List-Id", "References", "In-Reply-To", "X-Freelancer-Url"):
            text += "\n" + str(header.get(key, ""))
        try:
            body = message_body_for_prefilter(header)
        except (LookupError, UnicodeDecodeError):
            body = ""
        return bool(extract_project_urls(text + "\n" + body))

    def collect(self, scan_limit=500, fetch_limit=50, known_uidvalidity=None):
        if scan_limit < 1 or fetch_limit < 0:
            raise EmailError("QQ IMAP scan limit must be positive and fetch limit nonnegative")
        connection = None
        leads = []
        selected_uids = []
        scanned_uids = []
        rejected_uids = []
        states_by_uid = {}
        uidvalidity = None
        fetched = 0
        skipped_by_policy = 0
        structural_failures = 0
        try:
            connection = self.factory(self.host, self.port, timeout=self.timeout)
            self._ok(connection.login(self.address, self.authorization_code), "login")
            self._ok(connection.select(self.mailbox, readonly=True), "read-only EXAMINE")
            uidvalidity = self._uidvalidity(connection)
            gate = business_mail_policy.uidvalidity_gate(uidvalidity, known_uidvalidity)
            if gate["stop"]:
                logger.error("QQ UIDVALIDITY changed: stored=%s current=%s — operator intervention required",
                             known_uidvalidity, uidvalidity)
                raise EmailError("QQ UIDVALIDITY changed since last scan: operator intervention required")
            data = self._ok(connection.uid("search", None, "ALL"), "search")
            uids = [int(value) for value in data[0].split()] if data and data[0] else []
            selected_uids = sorted(uids, reverse=True)[:scan_limit]
            logger.info("Scanning bounded QQ messages: candidates=%d", len(selected_uids))
            for uid in selected_uids:
                if len(leads) >= fetch_limit:
                    break
                # Header-first: fetch only routing headers, then apply policy
                # before any body transfer.
                data = self._ok(connection.uid("fetch", str(uid), ROUTING_FETCH), "header fetch")
                header_raw = b"".join(item[1] for item in data if isinstance(item, tuple))
                scanned_uids.append(uid)
                header = BytesParser(policy=policy.default).parsebytes(header_raw or b"")
                headers = {key: str(header.get(key, ""))
                           for key in ("From", "To", "Cc", "Delivered-To")}
                route = business_mail_policy.header_route(
                    self.address, self.ownership, headers, self.policy)
                if route["action"] != "process_body":
                    logger.info("QQ message skipped by policy: uid=%d reason=%s", uid, route["reason"])
                    skipped_by_policy += 1
                    states_by_uid[uid] = "skipped"
                    continue
                data = self._ok(connection.uid("fetch", str(uid), BODY_FETCH), "message fetch")
                raw = b"".join(item[1] for item in data if isinstance(item, tuple))
                fetched += 1
                if not raw:
                    logger.warning("QQ IMAP returned empty message: uid=%d", uid)
                    rejected_uids.append(uid)
                    states_by_uid[uid] = "gap"
                    continue
                if not self._header_prefilter(raw):
                    rejected_uids.append(uid)
                    states_by_uid[uid] = "skipped"
                    continue
                try:
                    lead = normalize_message(raw, uid, uidvalidity,
                                             time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()))
                except (EmailError, ValueError, UnicodeDecodeError, LookupError) as exc:
                    structural_failures += 1
                    logger.warning("QQ message structural parse failure: uid=%d streak=%d error=%s",
                                   uid, structural_failures, type(exc).__name__)
                    states_by_uid[uid] = "quarantined"
                    if business_mail_policy.structural_quarantine(
                            structural_failures,
                            business_mail_policy.PARSER_VERSION,
                            business_mail_policy.PARSER_VERSION):
                        logger.error("QQ structural quarantine: %d consecutive same-parser failures",
                                     structural_failures)
                        raise EmailError(
                            "QQ structural quarantine: %d consecutive same-parser parse failures"
                            % structural_failures) from exc
                    continue
                structural_failures = 0
                if lead is not None:
                    lead["raw"] = raw
                    leads.append(lead)
                    states_by_uid[uid] = "stored"
                else:
                    rejected_uids.append(uid)
                    states_by_uid[uid] = "skipped"
            cursor = business_mail_policy.contiguous_cursor(
                [states_by_uid.get(uid, "gap") for uid in selected_uids if uid in states_by_uid
                 or uid in scanned_uids])
            logger.info("QQ mailbox header-first scan: fetched=%d accepted=%d skipped_by_policy=%d cursor=%d",
                        fetched, len(leads), skipped_by_policy, cursor)
            return {
                "messages": leads,
                "uidvalidity": uidvalidity,
                "selected_uids": selected_uids,
                "scanned_uids": scanned_uids,
                "rejected_uids": rejected_uids,
                "states_by_uid": states_by_uid,
                "skipped_by_policy": skipped_by_policy,
                "structural_failures": structural_failures,
                "cursor": cursor,
                "truncated": len(scanned_uids) < len(selected_uids),
            }
        except EmailError:
            raise
        except Exception as exc:
            raise EmailError("QQ IMAP collection failed: %s" % type(exc).__name__) from exc
        finally:
            if connection is not None:
                try:
                    connection.logout()
                except Exception as exc:
                    logger.warning("QQ IMAP logout failed: %s", type(exc).__name__)


class EmailStore:
    def __init__(self, root):
        self.root = Path(root).expanduser()
        (self.root / "raw" / "email").mkdir(parents=True, exist_ok=True, mode=0o700)
        self._lock_file = None

    def _lock(self):
        if self._lock_file is not None:
            raise EmailError("Evidence store operation is already active")
        path = self.root / ".evidence-store.lock"
        self._lock_file = os.open(path, os.O_RDWR | os.O_CREAT, 0o600)
        try:
            os.chmod(path, 0o600)
            fcntl.flock(self._lock_file, fcntl.LOCK_EX)
        except BaseException:
            os.close(self._lock_file)
            self._lock_file = None
            raise
        logger.info("Acquired evidence store lock: root=%s", self.root)

    def _unlock(self):
        if self._lock_file is None:
            return
        try:
            fcntl.flock(self._lock_file, fcntl.LOCK_UN)
        finally:
            os.close(self._lock_file)
            self._lock_file = None
            logger.info("Released evidence store lock: root=%s", self.root)

    def save(self, messages, previous_unified=None, previous_canonical_ids=None, model_scope=None):
        if isinstance(messages, dict):
            scan = messages
            messages = scan.get("messages", [])
        else:
            scan = None
        self._lock()
        try:
            return self._save_locked(messages, scan, previous_unified, previous_canonical_ids, model_scope)
        finally:
            self._unlock()

    def _save_locked(self, messages, scan=None, previous_unified=None, previous_canonical_ids=None, model_scope=None):
        if previous_unified is None:
            previous_unified = load_json_lines(self.root / "unified_leads.jsonl", quarantine=True)
            previous_canonical_ids = unified_canonical_ids(previous_unified)
            prior_email_leads = load_json_lines(self.root / "email_leads.jsonl", quarantine=True)
            previous_canonical_ids.update(canonical_lead_keys(
                load_json_lines(self.root / "leads.jsonl"), prior_email_leads))
        else:
            if previous_canonical_ids is None:
                previous_canonical_ids = unified_canonical_ids(previous_unified)
            prior_email_leads = load_json_lines(self.root / "email_leads.jsonl", quarantine=True)
        existing = {lead["lead_id"]: lead for lead in prior_email_leads}
        previous_state_path = self.root / "email_state.json"
        previous_existing = {identity: dict(lead) for identity, lead in existing.items()}
        previous_state = json.loads(previous_state_path.read_text()) if previous_state_path.exists() else {}
        previous_uidvalidity = previous_state.get("uidvalidity")
        prepared = []
        created_raw = []
        latest = []
        new = 0
        updated = 0
        for message in messages:
            lead = {key: value for key, value in message.items() if key != "raw"}
            identity = lead.get("lead_id")
            raw = message.get("raw")
            if not isinstance(identity, str) or not identity or not isinstance(raw, bytes):
                raise EmailError("Email lead has no stable identity or raw message bytes")
            digest = hashlib.sha256(raw).hexdigest()
            lead["raw_sha256"] = digest
            previous = existing.get(identity)
            if previous is not None:
                if previous.get("uidvalidity") != lead.get("uidvalidity"):
                    raise EmailError("Email identity was reused across UIDVALIDITY values")
                if previous.get("uid") != lead.get("uid"):
                    raise EmailError("Email identity was reused with a different UID")
                if previous != lead:
                    updated += 1
            else:
                new += 1
            raw_path = self.root / lead["raw_file"]
            conflicting = next((item for item in existing.values()
                                if item.get("raw_file") == lead["raw_file"] and
                                item.get("lead_id") != identity), None)
            if conflicting is not None:
                raise EmailError("Email evidence filename is already bound to another identity")
            raw_path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
            try:
                descriptor = os.open(raw_path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            except FileExistsError:
                if raw_path.read_bytes() != raw:
                    raise EmailError("Email evidence filename collision")
            else:
                with os.fdopen(descriptor, "wb") as stream:
                    stream.write(raw)
                created_raw.append(raw_path)
            prepared.append((raw_path, raw))
            existing[identity] = lead
            latest.append(lead)
        collected_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        uidvalidities = sorted({lead.get("uidvalidity") for lead in latest}, reverse=True)
        current_uidvalidity = uidvalidities[0] if uidvalidities else previous_uidvalidity
        if previous_uidvalidity is not None and current_uidvalidity != previous_uidvalidity:
            for lead in existing.values():
                if lead.get("uidvalidity") != current_uidvalidity:
                    lead["superseded"] = True
        for identity, lead in existing.items():
            previous = previous_existing.get(identity)
            if previous != lead and previous is not None:
                lead["last_updated_at"] = collected_at
        current_leads = list(existing.values()) if not messages else latest
        if scan is not None:
            current_uidvalidity = scan.get("uidvalidity")
            if not isinstance(current_uidvalidity, int) or isinstance(current_uidvalidity, bool):
                raise EmailError("QQ scan has no valid UIDVALIDITY")
            if current_uidvalidity != previous_uidvalidity:
                for lead in existing.values():
                    if lead.get("uidvalidity") != current_uidvalidity:
                        lead["superseded"] = True
                current_leads = latest
            processed_uids = set(scan.get("scanned_uids", []))
            if current_uidvalidity == previous_uidvalidity:
                processed_uids.update(lead["uid"] for lead in existing.values()
                                      if lead.get("uidvalidity") == current_uidvalidity)
        else:
            processed_uids = {lead["uid"] for lead in current_leads}
        skipped_delta = 0
        cursor = None
        if scan is not None:
            delta = scan.get("skipped_by_policy")
            if isinstance(delta, int) and not isinstance(delta, bool) and delta > 0:
                skipped_delta = delta
            if isinstance(scan.get("cursor"), int) and not isinstance(scan.get("cursor"), bool):
                cursor = scan["cursor"]
        skipped_total = previous_state.get("skipped_by_policy_count", 0) + skipped_delta
        if not isinstance(skipped_total, int) or isinstance(skipped_total, bool):
            skipped_total = skipped_delta
        state = {
            "last_success_at": collected_at,
            "uidvalidity": current_uidvalidity,
            "processed_uids": sorted(processed_uids),
            "accepted_identities": sorted({lead["lead_id"] for lead in existing.values()}),
            "skipped_by_policy_count": skipped_total,
        }
        if cursor is not None:
            state["cursor"] = cursor
        if scan is not None:
            state["last_scan"] = {
                key: scan[key] for key in ("selected_uids", "scanned_uids", "rejected_uids", "truncated")
            }
        writes = [
            (self.root / "email_leads.jsonl", "".join(
                json.dumps(existing[key], ensure_ascii=False, sort_keys=True) + "\n"
                for key in sorted(existing))),
            (self.root / "email_latest.json", json.dumps({
                "source": "freelancer_email", "collected_at": collected_at, "leads": latest,
            }, ensure_ascii=False, indent=2) + "\n"),
            (self.root / "email_state.json", json.dumps(state, indent=2, sort_keys=True) + "\n"),
        ]
        writes.append((self.root / "unified_leads.jsonl", render_unified_leads(
            load_json_lines(self.root / "leads.jsonl", quarantine=True), list(existing.values()),
            previous_unified, model_scope=model_scope)))
        unified_records = merge_unified_leads(
            previous_unified, load_json_lines(self.root / "leads.jsonl", quarantine=True),
            list(existing.values()), model_scope=model_scope)
        new = sum(1 for record in unified_records
                  if record["canonical_id"] not in previous_canonical_ids)
        try:
            publish_outputs(writes)
        except BaseException:
            for path in created_raw:
                path.unlink(missing_ok=True)
            raise
        logger.info("Saved email leads: accepted=%d new=%d updated=%d", len(messages), new, updated)
        return {"accepted": len(messages), "new": new, "updated": updated, "total": len(existing),
                "skipped_by_policy_count": skipped_total}


def canonical_lead_keys(api_leads=(), email_leads=()):
    keys = set()
    for lead in api_leads:
        project_id = lead.get("project_id")
        if isinstance(project_id, bool) or not isinstance(project_id, int) or project_id <= 0:
            raise EmailError("API lead has invalid project ID")
        keys.add("freelancer:%d" % project_id)
    for lead in email_leads:
        project_ids = lead.get("project_ids") or []
        if not isinstance(project_ids, list):
            raise EmailError("Email lead has invalid project IDs")
        valid_ids = []
        for project_id in project_ids:
            if isinstance(project_id, bool) or not isinstance(project_id, int) or project_id <= 0:
                raise EmailError("Email lead has invalid project ID")
            valid_ids.append(project_id)
            keys.add("freelancer:%d" % project_id)
        if not valid_ids:
            identity = lead.get("lead_id")
            if not isinstance(identity, str) or not identity:
                raise EmailError("Email lead has no stable identity")
            keys.add("freelancer_email:%s" % identity)
    return keys


def unified_canonical_ids(records):
    keys = set()
    for record in records:
        canonical_id = record.get("canonical_id")
        project_id = record.get("project_id")
        if isinstance(canonical_id, str) and canonical_id:
            keys.add(canonical_id)
        elif isinstance(project_id, int) and not isinstance(project_id, bool) and project_id > 0:
            keys.add("freelancer:%d" % project_id)
        sources = record.get("sources") or {}
        keys.update(canonical_lead_keys(
            api_leads=[item for item in sources.get("api") or []
                       if isinstance(item.get("project_id"), int) and
                       not isinstance(item.get("project_id"), bool) and item.get("project_id") > 0],
            email_leads=sources.get("email") or []))
    return keys


MODEL_SCOPES = ("auto", "local_first", "cloud_first", "cloud_only", "explicit")


def validate_model_scope(value):
    # The fusion-guard admission vocabulary (contract 01). Fail visible at
    # collection time — a typo must not silently rule every lead
    # unknown_scope at the guard gate later.
    if value not in MODEL_SCOPES:
        raise EmailError("model_scope must be one of %s, got %r" % (", ".join(MODEL_SCOPES), value))
    return value


def merge_unified_leads(existing_unified, api_leads, email_leads, model_scope=None):
    records = {}
    seen_times = {}
    email_targets = {}
    latest_email_observations = {}

    def project_key(project_id):
        if isinstance(project_id, bool) or not isinstance(project_id, int) or project_id <= 0:
            raise EmailError("Unified lead has invalid project ID")
        return "freelancer:%d" % project_id

    def ensure(canonical_id):
        record = records.setdefault(canonical_id, {
            "canonical_id": canonical_id,
            "sources": {"api": [], "email": [], "platform": []},
        })
        record.setdefault("sources", {}).setdefault("api", [])
        record["sources"].setdefault("email", [])
        record["sources"].setdefault("platform", [])
        seen_times.setdefault(canonical_id, [])
        if canonical_id.startswith("freelancer:"):
            record["project_id"] = int(canonical_id.split(":", 1)[1])
        return record

    def add_observation(canonical_id, source_name, observation):
        record = ensure(canonical_id)
        observations = record["sources"][source_name]
        if source_name == "email" and observation.get("lead_id"):
            lead_id = observation["lead_id"]
            for index, item in enumerate(observations):
                if item.get("lead_id") != lead_id:
                    continue
                current_updated = observation.get("last_updated_at")
                prior_updated = item.get("last_updated_at")
                same_content = (item.get("collected_at") == observation.get("collected_at") and
                                item.get("subject") == observation.get("subject") and
                                item.get("raw_sha256") == observation.get("raw_sha256"))
                if same_content:
                    if observation.get("superseded") is True and item.get("superseded") is not True:
                        observations[index] = copy.deepcopy(observation)
                    break
                if current_updated is not None and prior_updated is not None and \
                        current_updated > prior_updated:
                    observations[index] = copy.deepcopy(observation)
                    break
            else:
                observations.append(copy.deepcopy(observation))
            email_targets.setdefault(lead_id, set()).add(canonical_id)
            latest_email_observations[lead_id] = copy.deepcopy(observation)
        elif not any(item == observation for item in observations):
            observations.append(copy.deepcopy(observation))

    def move_record(source_id, target_ids):
        source = records.pop(source_id, None)
        if source is None:
            return
        source_times = seen_times.pop(source_id, [])
        for target_id in target_ids:
            target = ensure(target_id)
            seen_times[target_id].extend(source_times)
            if source.get("first_seen_at"):
                seen_times[target_id].append(source["first_seen_at"])
            for key, value in source.items():
                if key not in ("canonical_id", "project_id", "sources", "first_seen_at"):
                    target.setdefault(key, copy.deepcopy(value))
            for source_name in ("api", "email"):
                for observation in (source.get("sources") or {}).get(source_name) or []:
                    add_observation(target_id, source_name, observation)
            for observations in (source.get("sources") or {}).values():
                for observation in observations:
                    lead_id = observation.get("lead_id")
                    if lead_id in email_targets:
                        email_targets[lead_id].discard(source_id)
                        email_targets[lead_id].add(target_id)

    for original in existing_unified:
        prior = copy.deepcopy(original)
        sources = prior.get("sources") or {}
        api_sources = sources.get("api") or []
        email_sources = sources.get("email") or []
        platform_sources = sources.get("platform") or []
        canonical_id = prior.get("canonical_id")
        if not canonical_id and isinstance(prior.get("project_id"), int):
            canonical_id = project_key(prior["project_id"])
        if not canonical_id:
            keys = unified_canonical_ids([prior])
            canonical_id = sorted(keys)[0] if keys else None
        if not isinstance(canonical_id, str) or not canonical_id:
            raise EmailError("Unified lead has no canonical identity")
        target_ids = {canonical_id}
        if canonical_id.startswith("freelancer_email:"):
            discovered = {project_key(project_id) for observation in email_sources
                          for project_id in observation.get("project_ids") or []}
            if discovered:
                target_ids = discovered | {canonical_id}
        for target_id in target_ids:
            target = ensure(target_id)
            if prior.get("first_seen_at"):
                seen_times[target_id].append(prior["first_seen_at"])
            for key, value in prior.items():
                if key not in ("canonical_id", "project_id", "sources", "first_seen_at"):
                    target[key] = copy.deepcopy(value)
        for observation in api_sources:
            project_id = observation.get("project_id", prior.get("project_id"))
            add_observation(project_key(project_id), "api", observation)
        for observation in platform_sources:
            add_observation(canonical_id, "platform", observation)
        for observation in email_sources:
            targets = {project_key(project_id) for project_id in observation.get("project_ids") or []}
            if canonical_id.startswith("freelancer:"):
                targets.add(canonical_id)
            if not targets:
                targets = set(target_ids)
            for target_id in targets:
                add_observation(target_id, "email", observation)
        if not api_sources and not email_sources and not platform_sources:
            legacy = {key: copy.deepcopy(value) for key, value in prior.items()
                      if key not in ("canonical_id", "project_id", "sources", "first_seen_at")}
            if canonical_id.startswith("freelancer:"):
                legacy["project_id"] = int(canonical_id.split(":", 1)[1])
                for target_id in target_ids:
                    add_observation(target_id, "api", legacy)
            elif prior.get("lead_id") or canonical_id.startswith("freelancer_email:"):
                legacy.setdefault("lead_id", canonical_id.split(":", 1)[1])
                for target_id in target_ids:
                    add_observation(target_id, "email", legacy)

    for lead in api_leads:
        canonical_id = project_key(lead.get("project_id"))
        record = ensure(canonical_id)
        for key, value in lead.items():
            if key not in ("canonical_id", "sources", "first_seen_at"):
                record[key] = copy.deepcopy(value)
        add_observation(canonical_id, "api", lead)

    for lead in email_leads:
        lead_id = lead.get("lead_id")
        if not isinstance(lead_id, str) or not lead_id:
            raise EmailError("Email lead has no stable identity")
        target_ids = {project_key(project_id) for project_id in lead.get("project_ids") or []}
        if not target_ids:
            target_ids = {"freelancer_email:%s" % lead_id}
        previous_targets = email_targets.get(lead_id, set())
        provisional = [key for key in previous_targets if key.startswith("freelancer_email:")]
        if target_ids != {"freelancer_email:%s" % lead_id}:
            for source_id in provisional:
                move_record(source_id, target_ids)
            latest = latest_email_observations.get(lead_id)
            if latest is not None:
                for canonical_id in target_ids:
                    add_observation(canonical_id, "email", latest)
        elif previous_targets:
            target_ids = set(previous_targets)
        target_ids.update(key for key in previous_targets if key.startswith("freelancer:"))
        for canonical_id in target_ids:
            record = ensure(canonical_id)
            record.setdefault("title", lead.get("subject"))
            record.setdefault("description", lead.get("body"))
            add_observation(canonical_id, "email", lead)

    write_time = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    for canonical_id, record in records.items():
        candidates = [parsed for value in seen_times.get(canonical_id, [])
                      for parsed in [parse_observation_time(value)] if parsed is not None]
        prior_first_seen = parse_observation_time(record.get("first_seen_at"))
        if prior_first_seen is not None:
            candidates.append(prior_first_seen)
        for source_name in ("api", "email"):
            for observation in record["sources"][source_name]:
                observed_at = parse_observation_time(observation.get("collected_at"))
                if observed_at is not None:
                    candidates.append(observed_at)
        earliest = min(candidates) if candidates else parse_observation_time(write_time)
        record["first_seen_at"] = earliest.strftime("%Y-%m-%dT%H:%M:%SZ")
        record["canonical_id"] = canonical_id
    if model_scope:
        validate_model_scope(model_scope)
        for record in records.values():
            # Existing stamps win (a lead keeps the scope it was collected
            # under); only scopeless records pick up the current declaration.
            record.setdefault("model_scope", model_scope)
    return [records[key] for key in sorted(records)]


def parse_observation_time(value):
    if not isinstance(value, str) or not value.strip():
        return None
    try:
        parsed = datetime.fromisoformat(value.strip().replace("Z", "+00:00"))
    except ValueError:
        return None
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    parsed = parsed.astimezone(timezone.utc)
    return parsed


def render_unified_leads(api_leads, email_leads, existing_unified=(), model_scope=None):
    unified = merge_unified_leads(existing_unified, api_leads, email_leads, model_scope=model_scope)
    return "".join(json.dumps(record, ensure_ascii=False, sort_keys=True) + "\n" for record in unified)


def rebuild_unified_leads(root):
    store = EmailStore(root)
    store._lock()
    try:
        content = render_unified_leads(
            load_json_lines(store.root / "leads.jsonl", quarantine=True),
            load_json_lines(store.root / "email_leads.jsonl", quarantine=True),
            load_json_lines(store.root / "unified_leads.jsonl", quarantine=True))
        atomic_write(store.root / "unified_leads.jsonl", content)
        unified = load_json_lines(store.root / "unified_leads.jsonl")
        logger.info("Rebuilt unified leads: total=%d", len(unified))
        return unified
    finally:
        store._unlock()
