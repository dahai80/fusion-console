import io
import json
import os
import subprocess
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit
from urllib.request import Request
from urllib.error import URLError

sys.path.insert(0, str(Path(__file__).resolve().parent))

import freelancer_scout as scout
from freelancer_scout import APIError, FreelancerClient, ScoutStore
import freelancer_email as email_scout


def envelope(project_id=101, description="Original full requirements"):
    return {
        "status": "success",
        "result": {
            "projects": [{
                "id": project_id,
                "title": "Build a customer portal",
                "seo_url": "python/build-customer-portal",
                "description": description,
                "preview_description": "Short preview",
                "currency": {"id": 1, "code": "USD"},
                "budget": {"minimum": 500, "maximum": 1000},
                "type": "fixed",
                "jobs": [{"id": 3, "name": "Python"}],
                "status": "active",
                "submitdate": 1780000000,
                "time_updated": 1780000100,
                "bid_stats": {"bid_count": 4, "bid_avg": 700},
            }],
            "total_count": 1,
        },
        "request_id": "req-1",
    }


def raw_envelope(project_id=101, description="Original full requirements"):
    return json.dumps(envelope(project_id, description)).encode()


class ClientTest(unittest.TestCase):
    def test_fetch_uses_read_only_official_request(self):
        requests = []

        def transport(request, timeout):
            requests.append((request, timeout))
            return raw_envelope()

        client = FreelancerClient(token="private-token", transport=transport)
        raw, data = client.fetch_page("portal", 20, 40, 500, 2000)
        request, timeout = requests[0]
        parts = urlsplit(request.full_url)
        params = parse_qs(parts.query)
        self.assertEqual((parts.scheme, parts.netloc, parts.path), (
            "https", "www.freelancer.com", "/api/projects/0.1/projects/active/"))
        self.assertEqual(params["query"], ["portal"])
        self.assertEqual(params["limit"], ["20"])
        self.assertEqual(params["offset"], ["40"])
        self.assertEqual(params["min_avg_price"], ["500"])
        self.assertEqual(params["max_avg_price"], ["2000"])
        self.assertEqual(params["full_description"], ["true"])
        self.assertEqual(params["job_details"], ["true"])
        self.assertEqual(request.get_method(), "GET")
        self.assertEqual(request.get_header("Freelancer-oauth-v1"), "private-token")
        self.assertEqual(timeout, 30)
        self.assertEqual(raw, raw_envelope())
        self.assertEqual(data["status"], "success")

    def test_anonymous_request_has_no_authorization_or_query_token(self):
        requests = []

        def transport(request, timeout):
            requests.append(request)
            return raw_envelope()

        FreelancerClient(transport=transport).fetch_page("", 10, 0, None, None)
        request = requests[0]
        self.assertIsNone(request.get_header("Freelancer-oauth-v1"))
        self.assertNotIn("token", parse_qs(urlsplit(request.full_url).query))

    def test_cross_origin_redirect_drops_oauth_and_blocks_sensitive_header(self):
        original = Request("https://www.freelancer.com/api/projects/0.1/projects/active/")
        original.add_header("Freelancer-OAuth-V1", "private-token")
        handler = scout.SafeRedirectHandler()
        result = handler.redirect_request(original, io.BytesIO(), 302, "Found", {},
                                         "https://cdn.example.test/projects.json")
        self.assertIsNone(result.get_header("Freelancer-oauth-v1"))
        self.assertIsNone(result.get_header("Authorization"))

    def test_network_error_does_not_expose_oauth_token(self):
        def transport(request, timeout):
            raise RuntimeError("private-token")
        with self.assertRaises(APIError) as error:
            FreelancerClient(token="private-token", transport=transport).fetch_page(
                "", 10, 0, None, None)
        self.assertNotIn("private-token", str(error.exception))

    def test_tls_dns_proxy_boundary_failure_is_visible_and_typed(self):
        # Live failure observed read-only in production: Freelancer HTTPS
        # request dies at the TLS/DNS/proxy boundary as URLError. Regression:
        # it must surface as a typed, visible APIError, never a silent skip.
        def transport(request, timeout):
            raise URLError("connection refused at TLS handshake")
        with self.assertRaisesRegex(APIError, "Freelancer API transport failed: URLError"):
            FreelancerClient(token="unused", transport=transport).fetch_page(
                "", 10, 0, None, None)

    def test_api_error_is_visible(self):
        def transport(request, timeout):
            return b'{"status":"error","message":"Permission denied"}'

        with self.assertRaisesRegex(APIError, "Permission denied"):
            FreelancerClient(transport=transport).fetch_page("", 10, 0, None, None)

    def test_malformed_json_is_visible(self):
        with self.assertRaisesRegex(APIError, "invalid JSON"):
            FreelancerClient(transport=lambda request, timeout: b"not-json").fetch_page(
                "", 10, 0, None, None)


class StoreTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.store = ScoutStore(self.root)

    def client(self, responses):
        client = unittest.mock.Mock()
        client.fetch_page.side_effect = [
            (json.dumps(item).encode(), item) for item in responses]
        return client

    def test_collect_preserves_raw_and_normalized_lead(self):
        summary = self.store.collect(
            self.client([envelope()]), "", 10, 1, None, None)
        self.assertEqual(summary["collected"], 1)
        self.assertEqual(summary["new"], 1)
        lead = json.loads((self.root / "leads.jsonl").read_text().strip())
        self.assertEqual(lead["project_id"], 101)
        self.assertEqual(lead["description"], "Original full requirements")
        self.assertEqual(lead["url"], "https://www.freelancer.com/projects/python/build-customer-portal")
        raw = json.loads((self.root / lead["raw_file"]).read_text())
        self.assertEqual(raw, envelope())
        self.assertEqual(len(list((self.root / "raw").glob("*.json"))), 1)

    def test_second_collection_preserves_unicode_line_separator_in_description(self):
        self.store.collect(self.client([envelope()]), "", 10, 1, None, None)
        summary = self.store.collect(
            self.client([envelope(description="First line\u2028second line")]),
            "", 10, 1, None, None)
        self.assertEqual(summary["updated"], 1)
        self.assertEqual(self.store._existing()[101]["description"],
                         "First line\u2028second line")

    def test_second_collection_updates_without_duplicate(self):
        self.store.collect(self.client([envelope()]), "", 10, 1, None, None)
        summary = self.store.collect(
            self.client([envelope(description="Updated requirements")]),
            "", 10, 1, None, None)
        self.assertEqual(summary["new"], 0)
        self.assertEqual(summary["updated"], 1)
        lines = (self.root / "leads.jsonl").read_text().splitlines()
        self.assertEqual(len(lines), 1)
        self.assertEqual(json.loads(lines[0])["description"], "Updated requirements")

    def test_collect_skips_excluded_currency_projects(self):
        usd = envelope(project_id=201)
        inr = envelope(project_id=202)
        inr["result"]["projects"][0]["currency"] = {"id": 104, "code": "INR"}
        summary = self.store.collect(
            self.client([{
                "status": "success",
                "result": {"projects": [inr["result"]["projects"][0], usd["result"]["projects"][0]], "total_count": 2},
                "request_id": "req-x",
            }]), "", 10, 1, None, None)
        self.assertEqual(summary["collected"], 1)
        self.assertEqual(summary["new"], 1)
        lines = (self.root / "leads.jsonl").read_text().splitlines()
        self.assertEqual([json.loads(line)["project_id"] for line in lines], [201])

    def test_scout_store_preserves_first_seen_and_reports_canonical_new(self):
        with patch.object(scout.time, "gmtime", return_value=scout.time.gmtime(1780000000)):
            first = self.store.collect(self.client([envelope(101)]), "", 10, 1, None, None)
        with patch.object(scout.time, "gmtime", return_value=scout.time.gmtime(1780000100)):
            second = self.store.collect(self.client([envelope(101)]), "", 10, 1, None, None)
        self.assertEqual((first["new"], second["new"]), (1, 0))
        unified = email_scout.load_json_lines(self.root / "unified_leads.jsonl")
        self.assertEqual(unified[0]["first_seen_at"], "2026-05-28T20:26:40Z")

        email_root = self.root / "email-known"
        email_store = email_scout.EmailStore(email_root)
        raw = (
            b"From: alerts@freelancer.com\r\nMessage-ID: <known@example>\r\n"
            b"Subject: Project\r\nContent-Type: text/plain\r\n\r\n"
            b"https://www.freelancer.com/projects/python/build-api-101"
        )
        lead = email_scout.normalize_message(raw, 1, 99, "2026-05-29T14:00:00Z")
        lead["raw"] = raw
        self.assertEqual(email_store.save([lead])["new"], 1)
        summary = ScoutStore(email_root).collect(self.client([envelope(101)]), "", 10, 1, None, None)
        self.assertEqual(summary["new"], 0)
        self.assertEqual(summary["collected"], 1)
        self.assertEqual(len(email_scout.load_json_lines(email_root / "unified_leads.jsonl")), 1)

    def test_short_and_empty_pages_stop_pagination(self):
        client = self.client([envelope()])
        summary = self.store.collect(client, "", 10, 5, None, None)
        self.assertEqual(summary["pages"], 1)
        client.fetch_page.assert_called_once()

    def test_invalid_project_id_fails_without_output(self):
        data = envelope()
        data["result"]["projects"][0]["id"] = "missing"
        with self.assertRaisesRegex(APIError, "numeric id"):
            self.store.collect(self.client([data]), "", 10, 1, None, None)
        self.assertFalse((self.root / "leads.jsonl").exists())
        self.assertFalse((self.root / "latest.json").exists())

    def test_failed_second_page_keeps_previous_good_output(self):
        self.store.collect(self.client([envelope()]), "", 10, 1, None, None)
        before = (self.root / "leads.jsonl").read_bytes()
        bad = envelope(102)
        bad["result"]["projects"][0]["id"] = None
        with self.assertRaises(APIError):
            self.store.collect(self.client([bad]), "", 10, 1, None, None)
        self.assertEqual((self.root / "leads.jsonl").read_bytes(), before)

    def test_raw_name_collision_never_overwrites_existing_evidence(self):
        with patch.object(scout.uuid, "uuid4", return_value=scout.uuid.UUID(int=1)):
            self.store.collect(self.client([envelope(101)]), "", 10, 1, None, None)
            with self.assertRaisesRegex(APIError, "Refusing to overwrite"):
                self.store.collect(self.client([envelope(102)]), "", 10, 1, None, None)
        raws = list((self.root / "raw").glob("*.json"))
        self.assertEqual(len(raws), 1)
        self.assertEqual(json.loads(raws[0].read_text())["result"]["projects"][0]["id"], 101)

    def test_failed_derived_write_preserves_previous_consistent_generation(self):
        self.store.collect(self.client([envelope(101)]), "", 10, 1, None, None)
        names = ("leads.jsonl", "latest.json", "state.json", "unified_leads.jsonl")
        before = {name: (self.root / name).read_bytes() for name in names}
        before_raw = {path.name: path.read_bytes() for path in (self.root / "raw").glob("*.json")}
        original = self.store._write
        unified_writes = 0
        def fail_unified(path, content, exclusive=False):
            nonlocal unified_writes
            if Path(path).name == "unified_leads.jsonl":
                unified_writes += 1
                if unified_writes == 1:
                    raise OSError("injected disk failure")
            return original(path, content, exclusive)
        with patch.object(self.store, "_write", side_effect=fail_unified):
            with self.assertRaisesRegex(OSError, "injected disk failure"):
                self.store.collect(self.client([envelope(102)]), "", 10, 1, None, None)
        self.assertEqual({name: (self.root / name).read_bytes() for name in names}, before)
        self.assertEqual({path.name: path.read_bytes() for path in (self.root / "raw").glob("*.json")}, before_raw)

    def test_private_file_modes(self):
        self.store.collect(self.client([envelope()]), "", 10, 1, None, None)
        for name in ("leads.jsonl", "latest.json", "state.json"):
            self.assertEqual((self.root / name).stat().st_mode & 0o777, 0o600)
        self.assertEqual(next((self.root / "raw").glob("*.json")).stat().st_mode & 0o777, 0o600)

    def test_empty_page_is_persisted_and_counted(self):
        data = {"status": "success", "result": {"projects": []}}
        summary = self.store.collect(self.client([data]), "", 10, 1, None, None)
        self.assertEqual(summary["pages"], 1)
        self.assertEqual(summary["collected"], 0)
        self.assertEqual(len(list((self.root / "raw").glob("*.json"))), 1)
        self.assertTrue((self.root / "state.json").exists())

    def test_cross_process_collect_never_loses_existing_evidence(self):
        import time
        code = r"""
import json, os, sys, time
from pathlib import Path
sys.path.insert(0, sys.argv[1])
from freelancer_scout import ScoutStore
root = Path(sys.argv[2])
store = ScoutStore(root)
if os.environ.get("SCOUT_TEST_BLOCK") == "1":
    original = store._write
    def delayed(path, content, exclusive=False):
        if path.name == "leads.jsonl":
            (root / "blocked").touch()
            while not (root / "continue").exists():
                time.sleep(0.005)
        return original(path, content, exclusive)
    store._write = delayed
class Client:
    def fetch_page(self, *args):
        data = json.loads(sys.argv[3])
        return json.dumps(data).encode(), data
store.collect(Client(), "", 10, 1, None, None)
"""
        environment = os.environ.copy()
        command = [sys.executable, "-c", code,
                   str(Path(__file__).resolve().parent), str(self.root),
                   json.dumps(envelope(101))]
        first = subprocess.run(command, env=environment, capture_output=True, text=True)
        self.assertEqual(first.returncode, 0, first.stdout + first.stderr)
        command[5] = json.dumps(envelope(102))
        environment["SCOUT_TEST_BLOCK"] = "1"
        child = subprocess.Popen(command, env=environment, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        self.addCleanup(lambda: child.poll() is None and child.kill())
        deadline = time.monotonic() + 5
        while not (self.root / "blocked").exists() and child.poll() is None:
            if time.monotonic() > deadline:
                break
            time.sleep(0.005)
        if child.poll() is not None:
            self.fail(child.stdout.read() + child.stderr.read())
        self.assertTrue((self.root / "blocked").exists(), "child not blocked")
        command[5] = json.dumps(envelope(103))
        environment["SCOUT_TEST_BLOCK"] = "0"
        third = subprocess.Popen(command, env=environment, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        self.addCleanup(lambda: third.poll() is None and third.kill())
        time.sleep(0.1)
        self.assertIsNone(third.poll(), "third writer must wait for the lock holder")
        (self.root / "continue").touch()
        stdout, stderr = child.communicate(timeout=10)
        self.assertEqual(child.returncode, 0, stdout + stderr)
        stdout, stderr = third.communicate(timeout=10)
        self.assertEqual(third.returncode, 0, stdout + stderr)
        ids = [json.loads(line)["project_id"] for line in (self.root / "leads.jsonl").read_text().splitlines()]
        self.assertEqual(ids, [101, 102, 103])

    def test_raw_pages_never_overwrite_and_project_keeps_page_association(self):
        first = envelope(101)
        first["result"]["projects"].append(dict(envelope(102)["result"]["projects"][0]))
        second = envelope(103)
        second["result"]["projects"].append(dict(envelope(104)["result"]["projects"][0]))
        third = envelope(105)
        client = self.client([first, second, third])
        with patch.object(scout.time, "gmtime", return_value=scout.time.gmtime(1780000000)):
            self.store.collect(client, "", 2, 3, None, None)
            self.store.collect(self.client([first]), "", 2, 1, None, None)
        leads = {lead["project_id"]: lead for lead in (
            json.loads(line) for line in (self.root / "leads.jsonl").read_text().splitlines())}
        self.assertEqual(json.loads((self.root / leads[101]["raw_file"]).read_text()), first)
        self.assertEqual(json.loads((self.root / leads[104]["raw_file"]).read_text()), second)
        self.assertEqual(len(list((self.root / "raw").glob("*.json"))), 4)


class CLITest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)

    def test_defaults_and_one_shot(self):
        args = scout.parse_args([])
        self.assertEqual(args.limit, 20)
        self.assertEqual(args.pages, 1)
        self.assertEqual(args.iterations, 1)
        self.assertEqual(args.interval, 7200)  # design: default collection cycle 120 minutes
        self.assertTrue(str(args.data_dir).endswith("business-team/scout"))
        client = unittest.mock.Mock()
        client.fetch_page.return_value = (raw_envelope(), envelope())
        with patch.object(scout, "FreelancerClient", return_value=client), \
             patch.dict(scout.os.environ, {}, clear=True):
            code = scout.main(["--data-dir", str(self.root)])
        self.assertEqual(code, 0)
        client.fetch_page.assert_called_once_with("", 20, 0, None, None)

    def test_bounded_iterations_sleep_between_collections(self):
        client = unittest.mock.Mock()
        client.fetch_page.return_value = (raw_envelope(), envelope())
        with patch.object(scout, "FreelancerClient", return_value=client), \
             patch.object(scout.time, "sleep") as sleep:
            code = scout.main([
                "--data-dir", str(self.root), "--iterations", "2",
                "--interval", "60", "--query", "django", "--min-budget", "500",
            ])
        self.assertEqual(code, 0)
        self.assertEqual(client.fetch_page.call_count, 2)
        sleep.assert_called_once_with(60)

    def test_zero_iterations_honors_interrupt(self):
        client = unittest.mock.Mock()
        client.fetch_page.return_value = (raw_envelope(), envelope())
        with patch.object(scout, "FreelancerClient", return_value=client), \
             patch.object(scout.time, "sleep", side_effect=KeyboardInterrupt):
            code = scout.main(["--data-dir", str(self.root), "--iterations", "0"])
        self.assertEqual(code, 0)

    def test_environment_token_is_used_without_logging_it(self):
        logs = io.StringIO()
        handler = scout.logging.StreamHandler(logs)
        scout.logger.addHandler(handler)
        self.addCleanup(scout.logger.removeHandler, handler)
        client = unittest.mock.Mock()
        client.fetch_page.return_value = (raw_envelope(), envelope())
        with patch.object(scout, "FreelancerClient", return_value=client) as factory, \
             patch.dict(scout.os.environ, {"FREELANCER_OAUTH_TOKEN": "do-not-log"}, clear=True):
            scout.main(["--data-dir", str(self.root)])
        self.assertEqual(factory.call_args.kwargs["token"], "do-not-log")
        self.assertNotIn("do-not-log", logs.getvalue())
        for path in self.root.rglob("*"):
            if path.is_file():
                self.assertNotIn("do-not-log", path.read_text())

    def test_keychain_is_optional_and_fail_visible(self):
        with patch.object(scout.subprocess, "run") as run:
            run.return_value = scout.subprocess.CompletedProcess([], 0, "keychain-token\n", "")
            self.assertEqual(scout.load_token(), "keychain-token")
            self.assertEqual(run.call_args.args[0], [
                "security", "find-generic-password", "-s", "freelancer",
                "-a", "oauth", "-w",
            ])
        with patch.dict(scout.os.environ, {}, clear=True), \
             patch.object(scout.subprocess, "run", side_effect=RuntimeError("keychain unavailable")):
            self.assertIsNone(scout.load_token())
        with patch.dict(scout.os.environ, {"FREELANCER_KEYCHAIN_REQUIRED": "1"}, clear=True), \
             patch.object(scout.subprocess, "run", side_effect=RuntimeError("private-token")):
            with self.assertRaises(APIError) as error:
                scout.load_token()
            self.assertNotIn("private-token", str(error.exception))
            self.assertIn("required", str(error.exception))

    def test_invalid_bounds_are_rejected(self):
        for args in (["--limit", "0"], ["--pages", "0"], ["--iterations", "-1"],
                     ["--min-budget", "100", "--max-budget", "50"]):
            with self.subTest(args=args), self.assertRaises(SystemExit):
                scout.parse_args(args)

    def test_email_opt_in_uses_bounds_and_continues_api_success(self):
        args = scout.parse_args(["--email", "--email-scan-limit", "100", "--email-fetch-limit", "2"])
        self.assertTrue(args.email)
        self.assertEqual(args.email_address, "121743945@qq.com")
        self.assertEqual(args.email_mailbox, "INBOX")
        self.assertEqual((args.email_scan_limit, args.email_fetch_limit), (100, 2))
        api_client = unittest.mock.Mock()
        api_client.fetch_page.return_value = (raw_envelope(), envelope())
        mail_client = unittest.mock.Mock()
        mail_client.collect.return_value = []
        with patch.object(scout, "FreelancerClient", return_value=api_client), \
             patch.object(email_scout, "QQMailClient", return_value=mail_client) as factory, \
             patch.object(email_scout, "load_qq_authorization_code", return_value="private-code"):
            code = scout.main(["--data-dir", str(self.root), "--email",
                               "--email-scan-limit", "100", "--email-fetch-limit", "2"])
        self.assertEqual(code, 0)
        mail_client.collect.assert_called_once_with(scan_limit=100, fetch_limit=2,
                                                    known_uidvalidity=None)
        self.assertEqual(factory.call_args.kwargs["address"], "121743945@qq.com")
        self.assertEqual(factory.call_args.kwargs["authorization_code"], "private-code")
        self.assertTrue((self.root / "unified_leads.jsonl").exists())

    def test_api_failure_preserves_previous_unified_output(self):
        previous = self.root / "unified_leads.jsonl"
        previous.write_text("previous-good-output\n")
        with patch.object(scout, "FreelancerClient", side_effect=APIError("offline")):
            code = scout.main(["--data-dir", str(self.root)])
        self.assertEqual(code, 1)
        self.assertEqual(previous.read_text(), "previous-good-output\n")

    def test_email_opt_in_continues_after_api_failure(self):
        mail_client = unittest.mock.Mock()
        mail_client.collect.return_value = []
        with patch.object(scout, "FreelancerClient", side_effect=APIError("offline")), \
             patch.object(email_scout, "QQMailClient", return_value=mail_client), \
             patch.object(email_scout, "load_qq_authorization_code", return_value="private-code"):
            code = scout.main(["--data-dir", str(self.root), "--email"])
        self.assertEqual(code, 1)
        mail_client.collect.assert_called_once()

    def test_email_failure_keeps_good_api_output_and_fails_visibly(self):
        api_client = unittest.mock.Mock()
        api_client.fetch_page.return_value = (raw_envelope(), envelope())
        with patch.object(scout, "FreelancerClient", return_value=api_client), \
             patch.object(email_scout, "QQMailClient", side_effect=email_scout.EmailError("QQ unavailable")), \
             patch.object(email_scout, "load_qq_authorization_code", return_value="private-code"):
            code = scout.main(["--data-dir", str(self.root), "--email"])
        self.assertEqual(code, 1)
        self.assertTrue((self.root / "leads.jsonl").exists())
        self.assertFalse((self.root / "email_leads.jsonl").exists())

    def test_email_operational_events_reach_private_scout_log(self):
        api_client = unittest.mock.Mock()
        api_client.fetch_page.return_value = (raw_envelope(), envelope())
        mail_client = unittest.mock.Mock()
        mail_client.collect.return_value = []
        with patch.object(scout, "FreelancerClient", return_value=api_client), \
             patch.object(email_scout, "QQMailClient", return_value=mail_client), \
             patch.object(email_scout, "load_qq_authorization_code", return_value="private-code"):
            self.assertEqual(scout.main(["--data-dir", str(self.root), "--email"]), 0)
        content = (self.root / "scout.log").read_text()
        self.assertIn("Saved email leads", content)
        self.assertNotIn("private-code", content)

    def test_invalid_email_bounds_are_rejected(self):
        for args in (["--email-scan-limit", "0"], ["--email-fetch-limit", "-1"]):
            with self.subTest(args=args), self.assertRaises(SystemExit):
                scout.parse_args(args)


if __name__ == "__main__":
    unittest.main()
