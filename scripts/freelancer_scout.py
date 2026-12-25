import argparse
import json
import logging
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid
from urllib.parse import urlencode, urlsplit
from urllib.request import HTTPRedirectHandler, Request, build_opener

import freelancer_email

logger = logging.getLogger("freelancer_scout")
API_URL = "https://www.freelancer.com/api/projects/0.1/projects/active/"
PROJECT_URL = "https://www.freelancer.com/projects/"

# Projects quoted in these currencies are dropped at collection time before
# they ever reach the lead queue (operator rule 2026-12-23: no INR bids).
EXCLUDED_CURRENCIES = {"INR"}


class APIError(RuntimeError):
    pass


class SafeRedirectHandler(HTTPRedirectHandler):
    def redirect_request(self, request, file_pointer, code, message, headers, new_url):
        redirected = super().redirect_request(request, file_pointer, code, message, headers, new_url)
        if redirected is None:
            return None
        original_host = (urlsplit(request.full_url).hostname or "").lower()
        new_host = (urlsplit(redirected.full_url).hostname or "").lower()
        sensitive = "freelancer-oauth-v1"
        if original_host != new_host:
            supplied_headers = dict(request.headers)
            supplied_headers.update(request.unredirected_hdrs)
            if sensitive in {name.lower() for name in supplied_headers}:
                redirected.remove_header("Freelancer-OAuth-V1")
                redirected.headers.pop("Freelancer-oauth-v1", None)
            if any(name.lower() == sensitive for name in redirected.headers) or \
                    any(name.lower() == sensitive for name in redirected.unredirected_hdrs):
                raise APIError("Cross-origin redirect contains a sensitive header")
        return redirected


class FreelancerClient:
    def __init__(self, token=None, transport=None, timeout=30):
        self.token = token
        self.transport = transport or self._transport
        self.timeout = timeout

    def _transport(self, request, timeout):
        try:
            with build_opener(SafeRedirectHandler()).open(request, timeout=timeout) as response:
                return response.read()
        except Exception as exc:
            raise APIError("Freelancer HTTPS request failed: %s" % type(exc).__name__) from exc

    def fetch_page(self, query, limit, offset, min_budget, max_budget):
        params = {
            "query": query,
            "limit": limit,
            "offset": offset,
            "full_description": "true",
            "job_details": "true",
        }
        if min_budget is not None:
            params["min_avg_price"] = min_budget
        if max_budget is not None:
            params["max_avg_price"] = max_budget
        headers = {"User-Agent": "fusion-console-business-team-scout/1.0"}
        if self.token:
            headers["Freelancer-OAuth-V1"] = self.token
        request = Request(API_URL + "?" + urlencode(params), headers=headers, method="GET")
        logger.info("Fetching active projects: offset=%d limit=%d", offset, limit)
        try:
            raw = self.transport(request, self.timeout)
        except APIError:
            raise
        except Exception as exc:
            raise APIError("Freelancer API transport failed: %s" % type(exc).__name__) from exc
        try:
            data = json.loads(raw)
        except (UnicodeDecodeError, json.JSONDecodeError) as exc:
            raise APIError("Freelancer API returned invalid JSON") from exc
        if not isinstance(data, dict):
            raise APIError("Freelancer API response is not an object")
        if data.get("status") != "success":
            raise APIError("Freelancer API error: %s" % (data.get("message") or "unknown error"))
        result = data.get("result")
        if not isinstance(result, dict) or not isinstance(result.get("projects"), list):
            raise APIError("Freelancer API response has no project list")
        return raw, data


class ScoutStore:
    def __init__(self, root):
        self.root = Path(root).expanduser()
        self.raw_dir = self.root / "raw"
        self.root.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.raw_dir.mkdir(exist_ok=True, mode=0o700)
        self.email_store = freelancer_email.EmailStore(self.root)

    def _write(self, path, content, exclusive=False):
        if exclusive and path.exists():
            raise APIError("Refusing to overwrite existing raw evidence: %s" % path.name)
        handle, temporary = tempfile.mkstemp(prefix=".scout-", dir=path.parent)
        try:
            with os.fdopen(handle, "w", encoding="utf-8") as stream:
                os.chmod(temporary, 0o600)
                stream.write(content)
                stream.flush()
                os.fsync(stream.fileno())
            if exclusive and path.exists():
                os.unlink(temporary)
                raise APIError("Refusing to overwrite existing raw evidence: %s" % path.name)
            os.replace(temporary, path)
        except BaseException:
            try:
                os.unlink(temporary)
            except FileNotFoundError:
                pass
            raise

    def _existing(self):
        leads = {}
        for lead in freelancer_email.load_json_lines(self.root / "leads.jsonl"):
            leads[lead["project_id"]] = lead
        return leads

    def collect(self, client, query, limit, pages, min_budget, max_budget, model_scope=None):
        collected = []
        raw_pages = []
        project_pages = []
        seen_this_run = set()
        previous_page_raw = None
        for page in range(pages):
            raw, data = client.fetch_page(query, limit, page * limit, min_budget, max_budget)
            projects = data["result"]["projects"]
            raw_pages.append(raw)
            project_pages.append([])
            for project in projects:
                project_id = project.get("id") if isinstance(project, dict) else None
                if isinstance(project_id, bool) or not isinstance(project_id, int):
                    raise APIError("Freelancer project has no numeric id")
                if project_id in seen_this_run:
                    logger.info("Skipping duplicate project in current response: id=%d", project_id)
                    continue
                seen_this_run.add(project_id)
                currency = project.get("currency") if isinstance(project, dict) else None
                code = currency.get("code") if isinstance(currency, dict) else None
                if code in EXCLUDED_CURRENCIES:
                    logger.info("Skipping excluded-currency project: id=%d currency=%s", project_id, code)
                    continue
                project_pages[-1].append(project)
                collected.append(project)
            logger.info("Fetched project page: page=%d projects=%d", page + 1, len(projects))
            if len(projects) < limit:
                break
        collected_at = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
        run_id = uuid.uuid4().hex
        raw_names = []
        created_raw = []
        for index, raw in enumerate(raw_pages):
            name = "raw/%s-%s-%03d.json" % (
                time.strftime("%Y%m%dT%H%M%S", time.gmtime()), run_id, index)
            self._write(self.root / name, raw.decode("utf-8"), exclusive=True)
            created_raw.append(name)
            raw_names.extend([name] * len(project_pages[index]))
        latest = []
        for index, project in enumerate(collected):
            seo_url = project.get("seo_url")
            lead = {
                "project_id": project["id"],
                "url": PROJECT_URL + seo_url if seo_url else None,
                "title": project.get("title"),
                "description": project.get("description") or project.get("preview_description"),
                "preview_description": project.get("preview_description"),
                "currency": project.get("currency"),
                "budget": project.get("budget"),
                "hourly_project_info": project.get("hourly_project_info"),
                "type": project.get("type"),
                "jobs": project.get("jobs"),
                "status": project.get("status"),
                "submitdate": project.get("submitdate"),
                "time_submitted": project.get("time_submitted"),
                "time_updated": project.get("time_updated"),
                "bid_stats": project.get("bid_stats"),
                "owner_id": project.get("owner_id"),
                "collected_at": collected_at,
                "raw_file": raw_names[index],
            }
            latest.append(lead)
        self.email_store._lock()
        try:
            existing = self._existing()
            previous_unified = freelancer_email.load_json_lines(
                self.root / "unified_leads.jsonl", quarantine=True)
            prior_email_leads = freelancer_email.load_json_lines(
                self.root / "email_leads.jsonl", quarantine=True)
            known_canonical_ids = freelancer_email.unified_canonical_ids(previous_unified)
            known_canonical_ids.update(freelancer_email.canonical_lead_keys(
                list(existing.values()), prior_email_leads))
            new = sum(1 for project in collected
                      if "freelancer:%d" % project["id"] not in known_canonical_ids)
            updated = len(collected) - new
            for lead in latest:
                existing[lead["project_id"]] = lead
            writes = [
                (self.root / "leads.jsonl", "".join(
                    json.dumps(existing[key], ensure_ascii=False, sort_keys=True) + "\n"
                    for key in sorted(existing))),
                (self.root / "latest.json", json.dumps({
                    "source": "freelancer",
                    "collected_at": collected_at,
                    "query": query,
                    "leads": latest,
                }, ensure_ascii=False, indent=2) + "\n"),
                (self.root / "state.json", json.dumps({
                    "last_success_at": collected_at,
                    "seen_project_ids": sorted(existing),
                    "last_query": query,
                }, ensure_ascii=False, indent=2) + "\n"),
            ]
            previous = []
            new_outputs = []
            try:
                for path, content in writes:
                    if path.exists():
                        previous.append((path, path.read_bytes()))
                    else:
                        new_outputs.append(path)
                    self._write(path, content)
                unified = freelancer_email.render_unified_leads(
                    list(existing.values()), prior_email_leads, previous_unified,
                    model_scope=model_scope)
                unified_path = self.root / "unified_leads.jsonl"
                if unified_path.exists():
                    previous.append((unified_path, unified_path.read_bytes()))
                else:
                    new_outputs.append(unified_path)
                self._write(unified_path, unified)
            except BaseException:
                for path, content in reversed(previous):
                    self._write(path, content.decode("utf-8"))
                for path in new_outputs:
                    path.unlink(missing_ok=True)
                for path in created_raw:
                    (self.root / path).unlink(missing_ok=True)
                raise
        except BaseException:
            for path in created_raw:
                (self.root / path).unlink(missing_ok=True)
            raise
        finally:
            self.email_store._unlock()
        logger.info("Saved leads: collected=%d new=%d updated=%d total=%d",
                    len(collected), new, updated, len(existing))
        return {"collected": len(collected), "new": new, "updated": updated,
                "pages": len(raw_pages), "total": len(existing)}


def load_token():
    token = os.environ.get("FREELANCER_OAUTH_TOKEN")
    if token:
        return token.strip()
    try:
        result = subprocess.run([
            "security", "find-generic-password", "-s", "freelancer",
            "-a", "oauth", "-w",
        ], capture_output=True, text=True, timeout=10, check=True)
        token = result.stdout.strip()
        if token:
            return token
        raise APIError("macOS keychain returned an empty Freelancer token")
    except Exception as exc:
        if os.environ.get("FREELANCER_KEYCHAIN_REQUIRED") == "1":
            raise APIError("Freelancer keychain token required but unavailable") from exc
        logger.info("No keychain token; using public read-only project access")
        return None


def load_mail_policy(data_dir):
    """Optional operator-managed policy: prohibited sender substrings."""
    path = Path(data_dir).expanduser() / "business-team" / "mail_policy.json"
    try:
        policy = json.loads(path.read_text())
    except (OSError, ValueError):
        return {"prohibited_senders": []}
    senders = policy.get("prohibited_senders")
    if not isinstance(senders, list) or not all(isinstance(item, str) for item in senders):
        logger.warning("Malformed mail_policy.json: using empty policy")
        return {"prohibited_senders": []}
    return {"prohibited_senders": senders}


def default_data_dir():
    console_dir = Path(os.environ.get("FUSION_CONSOLE_DIR", "~/.fusion/fusion-console"))
    return console_dir.expanduser() / "business-team" / "scout"


def positive(value):
    parsed = int(value)
    if parsed < 1:
        raise argparse.ArgumentTypeError("must be at least 1")
    return parsed


def nonnegative(value):
    parsed = int(value)
    if parsed < 0:
        raise argparse.ArgumentTypeError("must be at least 0")
    return parsed


def parse_args(argv=None):
    parser = argparse.ArgumentParser(description="Read-only Freelancer project lead collector")
    parser.add_argument("--query", default="")
    parser.add_argument("--limit", type=positive, default=20)
    parser.add_argument("--pages", type=positive, default=1)
    parser.add_argument("--interval", type=nonnegative, default=7200)
    parser.add_argument("--iterations", type=nonnegative, default=1)
    parser.add_argument("--data-dir", type=Path, default=default_data_dir())
    parser.add_argument("--min-budget", type=nonnegative)
    parser.add_argument("--max-budget", type=nonnegative)
    parser.add_argument("--email", action="store_true", help="also collect matching QQ email")
    parser.add_argument("--email-address", default="121743945@qq.com")
    parser.add_argument("--email-mailbox", default="INBOX")
    parser.add_argument("--email-scan-limit", type=positive, default=500)
    parser.add_argument("--email-fetch-limit", type=nonnegative, default=50)
    parser.add_argument("--model-scope", default="",
                        help="material scope stamped on every collected lead "
                             "(guard admission vocabulary; empty omits the field)")
    args = parser.parse_args(argv)
    if args.model_scope:
        try:
            freelancer_email.validate_model_scope(args.model_scope)
        except freelancer_email.EmailError as exc:
            parser.error(str(exc))
    if args.limit > 100:
        parser.error("--limit must be at most 100")
    if args.pages > 100:
        parser.error("--pages must be at most 100")
    if args.email_scan_limit > 10000:
        parser.error("--email-scan-limit must be at most 10000")
    if args.email_fetch_limit > 1000:
        parser.error("--email-fetch-limit must be at most 1000")
    if args.min_budget is not None and args.max_budget is not None \
            and args.min_budget > args.max_budget:
        parser.error("--min-budget cannot exceed --max-budget")
    return args


def main(argv=None):
    args = parse_args(argv)
    logging.basicConfig(level=logging.INFO, format="%(asctime)s %(levelname)s %(message)s")
    store = ScoutStore(args.data_dir)
    handler = logging.FileHandler(args.data_dir / "scout.log", encoding="utf-8")
    handler.setFormatter(logging.Formatter("%(asctime)s %(levelname)s %(message)s"))
    os.chmod(args.data_dir / "scout.log", 0o600)
    logger.addHandler(handler)
    logger.setLevel(logging.INFO)
    freelancer_email.logger.addHandler(handler)
    freelancer_email.logger.setLevel(logging.INFO)
    try:
        try:
            token = load_token()
            client = FreelancerClient(token=token)
        except APIError as exc:
            if not args.email:
                raise
            client = None
            initial_api_error = str(exc)
        else:
            initial_api_error = None
        completed = 0
        while args.iterations == 0 or completed < args.iterations:
            if not args.email:
                summary = store.collect(client, args.query, args.limit, args.pages,
                                        args.min_budget, args.max_budget)
                logger.info("Collection summary: %s", json.dumps(summary, sort_keys=True))
                print(json.dumps(summary, sort_keys=True))
                completed += 1
                if args.iterations == 0 or completed < args.iterations:
                    time.sleep(args.interval)
                continue
            output = {"api": None}
            previous_unified = freelancer_email.load_json_lines(args.data_dir / "unified_leads.jsonl", quarantine=True)
            known_canonical_ids = freelancer_email.unified_canonical_ids(previous_unified)
            known_canonical_ids.update(freelancer_email.canonical_lead_keys(
                freelancer_email.load_json_lines(args.data_dir / "leads.jsonl", quarantine=True),
                freelancer_email.load_json_lines(args.data_dir / "email_leads.jsonl", quarantine=True)))
            failed = False
            try:
                if client is None:
                    raise APIError(initial_api_error)
                output["api"] = store.collect(client, args.query, args.limit, args.pages,
                                              args.min_budget, args.max_budget,
                                              model_scope=args.model_scope or None)
            except (APIError, OSError, ValueError) as exc:
                logger.error("API collection failed: %s", exc)
                output["api"] = {"error": str(exc)}
                failed = True
            try:
                authorization_code = freelancer_email.load_qq_authorization_code()
                ownership = freelancer_email.business_mail_policy.load_ownership(
                    args.data_dir, "imap", args.email_address)
                if ownership is None:
                    logger.warning("IMAP resource has no active ownership lease: skipping collection")
                policy = load_mail_policy(args.data_dir)
                state_path = args.data_dir / "email_state.json"
                previous_uidvalidity = None
                if state_path.exists():
                    try:
                        previous_uidvalidity = json.loads(state_path.read_text()).get("uidvalidity")
                    except ValueError:
                        previous_uidvalidity = None
                mail = freelancer_email.QQMailClient(
                    address=args.email_address, authorization_code=authorization_code,
                    mailbox=args.email_mailbox, ownership=ownership, policy=policy)
                messages = mail.collect(
                    scan_limit=args.email_scan_limit, fetch_limit=args.email_fetch_limit,
                    known_uidvalidity=previous_uidvalidity)
                output["email"] = freelancer_email.EmailStore(args.data_dir).save(
                    messages, previous_unified=previous_unified,
                    previous_canonical_ids=known_canonical_ids,
                    model_scope=args.model_scope or None)
            except (freelancer_email.EmailError, OSError, ValueError) as exc:
                logger.error("QQ email collection failed: %s", exc)
                output["email"] = {"error": str(exc)}
                failed = True
            logger.info("Collection summary: %s", json.dumps(output, sort_keys=True))
            print(json.dumps(output, sort_keys=True))
            completed += 1
            if failed:
                return 1
            if args.iterations == 0 or completed < args.iterations:
                time.sleep(args.interval)
        return 0
    except KeyboardInterrupt:
        logger.info("Collection stopped by operator")
        return 0
    except (APIError, OSError, ValueError) as exc:
        logger.error("Collection failed: %s", exc)
        print("Scout failed: %s" % exc, file=sys.stderr)
        return 1
    finally:
        logger.removeHandler(handler)
        freelancer_email.logger.removeHandler(handler)
        handler.close()


if __name__ == "__main__":
    sys.exit(main())
