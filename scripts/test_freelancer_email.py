import imaplib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))

from freelancer_email import (
    EmailError,
    EmailStore,
    QQMailClient,
    atomic_write,
    extract_project_urls,
    is_freelancer_sender,
    load_json_lines,
    load_qq_authorization_code,
    merge_unified_leads,
    normalize_message,
    rebuild_unified_leads,
    render_unified_leads,
)


class CredentialTest(unittest.TestCase):
    def test_environment_code_takes_precedence(self):
        run = unittest.mock.Mock()
        code = load_qq_authorization_code({"QQ_EMAIL_AUTH_CODE": "  private-code  "}, run=run)
        self.assertEqual(code, "private-code")
        run.assert_not_called()

    def test_keychain_code_is_returned_without_echoing_it(self):
        run = unittest.mock.Mock(return_value=subprocess.CompletedProcess([], 0, "private-code\n", ""))
        code = load_qq_authorization_code({}, run=run)
        self.assertEqual(code, "private-code")
        self.assertNotIn("private-code", str(run.call_args))

    def test_missing_code_fails_without_secret_text(self):
        run = unittest.mock.Mock(side_effect=RuntimeError("private-code"))
        with self.assertRaises(EmailError) as error:
            load_qq_authorization_code({}, run=run)
        self.assertNotIn("private-code", str(error.exception))


class FilterTest(unittest.TestCase):
    def test_sender_requires_actual_freelancer_domain(self):
        self.assertTrue(is_freelancer_sender("Notifications <alerts@mail.freelancer.com>"))
        self.assertTrue(is_freelancer_sender("no-reply@FREELANCER.COM"))
        self.assertFalse(is_freelancer_sender("Freelancer <alerts@freelancer.com.evil.test>"))
        self.assertFalse(is_freelancer_sender("alerts@evilfreelancer.com"))
        self.assertFalse(is_freelancer_sender("Freelancer <alerts@example.test>"))

    def test_urls_accept_official_project_slug_without_numeric_id(self):
        urls = extract_project_urls("https://www.freelancer.com/projects/python/slug-only")
        self.assertEqual(urls, ["https://www.freelancer.com/projects/python/slug-only"])

    def test_urls_accept_official_numeric_project_path_segment(self):
        urls = extract_project_urls(
            "https://www.freelancer.com/projects/python/12345 "
            "https://www.freelancer.com/projects/12346/")
        self.assertEqual(urls, [
            "https://www.freelancer.com/projects/python/12345",
            "https://www.freelancer.com/projects/12346/",
        ])

    def test_urls_are_official_https_project_links_with_unique_ids(self):
        urls = extract_project_urls(
            "https://www.freelancer.com/projects/python/build-portal-12345 "
            "https://www.freelancer.com/projects/python/build-portal-12345 "
            "http://www.freelancer.com/projects/python/http-link-12346 "
            "https://freelancer.com.evil.test/projects/python/evil-12347 "
            "https://www.freelancer.com/about "
            "https://www.freelancer.com/projects/python/slug-only")
        self.assertEqual(urls, [
            "https://www.freelancer.com/projects/python/build-portal-12345",
            "https://www.freelancer.com/projects/python/slug-only",
        ])


class NormalizationTest(unittest.TestCase):
    def test_multipart_message_decodes_text_headers_links_and_attachments(self):
        raw = (
            b"From: Freelancer Alerts <alerts@mail.freelancer.com>\r\n"
            b"To: 121743945@qq.com\r\n"
            b"Message-ID: <Project-123@mail.freelancer.com>\r\n"
            b"Date: Mon, 22 Dec 2026 10:00:00 +0800\r\n"
            b"Subject: =?utf-8?b?5paw6aG555uu55qE5rWL6K+V6aG555uu?=\r\n"
            b"MIME-Version: 1.0\r\n"
            b"Content-Type: multipart/mixed; boundary=outer\r\n\r\n"
            b"--outer\r\n"
            b"Content-Type: multipart/alternative; boundary=inner\r\n\r\n"
            b"--inner\r\n"
            b"Content-Type: text/plain; charset=utf-8\r\n\r\n"
            b"View https://www.freelancer.com/projects/python/build-api-987654321\r\n"
            b"--inner\r\n"
            b"Content-Type: text/html; charset=utf-8\r\n\r\n"
            b"<html><body><p>HTML project</p><script>ignored()</script>"
            b"<a href='https://freelancer.com/projects/web/build-site-876543210'>Open</a>"
            b"</body></html>\r\n"
            b"--inner--\r\n"
            b"--outer\r\n"
            b"Content-Type: application/pdf; name=requirements.pdf\r\n"
            b"Content-Disposition: attachment; filename=requirements.pdf\r\n\r\n"
            b"do-not-execute\r\n"
            b"--outer--\r\n"
        )
        lead = normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z")
        self.assertEqual(lead["lead_id"], "project-123@mail.freelancer.com")
        self.assertEqual(lead["message_id"], "<Project-123@mail.freelancer.com>")
        self.assertEqual(lead["uid"], 42)
        self.assertEqual(lead["uidvalidity"], 99)
        self.assertEqual(lead["from"], "Freelancer Alerts <alerts@mail.freelancer.com>")
        self.assertEqual(lead["subject"], "新项目的测试项目")
        self.assertEqual(lead["project_ids"], [876543210, 987654321])
        self.assertEqual(lead["attachments"], ["requirements.pdf"])
        self.assertNotIn("ignored", lead["body"])
        self.assertNotIn("do-not-execute", lead["body"])

    def test_numeric_project_path_normalizes_to_project_id(self):
        raw = (
            b"From: alerts@freelancer.com\r\n"
            b"Subject: Numeric project path\r\n"
            b"Content-Type: text/html; charset=utf-8\r\n\r\n"
            b"<a href='https://www.freelancer.com/projects/python/12345'>View</a>"
        )
        lead = normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z")
        self.assertEqual(lead["project_ids"], [12345])

    def test_slug_only_project_link_stays_provisional(self):
        raw = (
            b"From: alerts@freelancer.com\r\n"
            b"Subject: Provisional project\r\n"
            b"Content-Type: text/plain; charset=utf-8\r\n\r\n"
            b"https://www.freelancer.com/projects/python/slug-only"
        )
        lead = normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z")
        self.assertEqual(lead["project_urls"], ["https://www.freelancer.com/projects/python/slug-only"])
        self.assertEqual(lead["project_ids"], [])

    def test_missing_message_id_uses_uidvalidity_identity(self):
        raw = (
            b"From: alerts@freelancer.com\r\n"
            b"Subject: Project\r\n"
            b"Content-Type: text/plain; charset=utf-8\r\n\r\n"
            b"https://www.freelancer.com/projects/python/build-api-12345"
        )
        lead = normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z")
        self.assertEqual(lead["lead_id"], "uid-99-42")
        self.assertIsNone(lead["message_id"])

    def test_unrelated_sender_with_project_link_is_not_a_lead(self):
        raw = (
            b"From: Freelancer Copy <alerts@freelancer.com.evil.test>\r\n"
            b"Subject: Freelancer project\r\n\r\n"
            b"https://www.freelancer.com/projects/python/build-api-12345"
        )
        self.assertIsNone(normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z"))

    def test_freelancer_sender_without_project_link_is_not_a_lead(self):
        raw = (
            b"From: alerts@freelancer.com\r\n"
            b"Subject: Account notification\r\n\r\n"
            b"Visit https://www.freelancer.com/about"
        )
        self.assertIsNone(normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z"))


class FakeIMAP:
    def __init__(self, messages, uidvalidity=99, empty_bodies=()):
        self.messages = messages
        self.uidvalidity = uidvalidity
        self.empty_bodies = set(empty_bodies)
        self.commands = []
        self.response = self._response

    def _response(self, command):
        if command == "UIDVALIDITY":
            self.commands.append(("response", "UIDVALIDITY"))
            return "UIDVALIDITY", [str(self.uidvalidity).encode()]
        return None

    def login(self, address, code):
        self.commands.append(("login", address))
        return "OK", [b"Logged in"]

    def select(self, mailbox, readonly=False):
        self.commands.append(("select", mailbox, readonly))
        assert readonly is True
        return "OK", [str(len(self.messages)).encode()]

    def uid(self, operation, *arguments):
        self.commands.append(("uid", operation) + arguments)
        if operation == "search":
            return "OK", [" ".join(str(uid) for uid in sorted(self.messages)).encode()]
        uid = int(arguments[0])
        if uid not in self.messages:
            return "OK", [(b"1 (UID %d FLAGS ()" % uid, b""), b")"]
        raw = self.messages[uid]
        headers = raw.split(b"\r\n\r\n", 1)[0]
        if "BODY.PEEK[HEADER.FIELDS" in arguments[1]:
            return "OK", [(b"1 (UID %d BODY[HEADER.FIELDS]" % uid, headers), b")"]
        if uid in self.empty_bodies:
            return "OK", [(b"1 (UID %d BODY[]" % uid, b""), b")"]
        return "OK", [(b"1 (UID %d BODY[]" % uid, raw), b")"]

    def logout(self):
        self.commands.append(("logout",))
        return "BYE", [b"Logged out"]


def fake_factory(mailbox):
    def factory(host, port, timeout=30):
        mailbox.host = host
        mailbox.port = port
        mailbox.timeout = timeout
        return mailbox
    return factory


def message(message_id, uid, sender="alerts@freelancer.com", project_id=12345):
    return (
        ("From: %s\r\nTo: 121743945@qq.com\r\nMessage-ID: <%s>\r\nSubject: Project\r\n"
         "Content-Type: text/plain; charset=utf-8\r\n\r\n"
         "https://www.freelancer.com/projects/python/build-api-%d") %
        (sender, message_id, project_id)
    ).encode()


class IMAPClientTest(unittest.TestCase):
    def test_prefilter_accepts_html_only_project_link(self):
        raw = (
            b"From: alerts@notifications.freelancer.com\r\n"
            b"Subject: Project\r\n"
            b"Content-Type: text/html; charset=utf-8\r\n\r\n"
            b"<html><body><a href=\"https://www.freelancer.com/projects/python/12345\">View</a></body></html>"
        )
        self.assertTrue(QQMailClient._header_prefilter(raw))

        mailbox = FakeIMAP({
            1: message("one@example", 1),
            2: message("two@example", 2, sender="spam@example.test"),
            3: message("three@example", 3),
        })
        with patch("freelancer_email.normalize_message", side_effect=[
            {"lead_id": "three@example", "uidvalidity": 99, "uid": 3, "project_ids": [12345]},
            {"lead_id": "one@example", "uidvalidity": 99, "uid": 1, "project_ids": [12345]},
        ]):
            observations = QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                                        ownership={"owner": "tester", "resource": "imap"}).collect(
                scan_limit=2, fetch_limit=1)
        leads = observations["messages"]
        self.assertEqual(leads, [{"lead_id": "three@example", "uidvalidity": 99, "uid": 3,
                                  "project_ids": [12345], "raw": mailbox.messages[3]}])
        self.assertEqual(mailbox.host, "imap.qq.com")
        self.assertEqual(mailbox.port, 993)
        self.assertEqual(mailbox.commands[0], ("login", "121743945@qq.com"))
        self.assertEqual(mailbox.commands[1], ("select", "INBOX", True))
        self.assertEqual([entry[2] for entry in mailbox.commands if entry[:2] == ("uid", "fetch")], ["3", "3"])
        specs = [entry[3] for entry in mailbox.commands if entry[:2] == ("uid", "fetch")]
        self.assertTrue(specs[0].startswith("(BODY.PEEK[HEADER.FIELDS"))
        self.assertEqual(specs[1], "(BODY.PEEK[])")
        self.assertFalse(any(entry[0] in ("store", "copy", "move", "expunge", "append")
                             for entry in mailbox.commands))
        self.assertEqual(mailbox.commands[-1], ("logout",))

    def test_fetch_limit_scans_beyond_rejected_messages(self):
        mailbox = FakeIMAP({
            1: message("one@example", 1),
            2: message("two@example", 2, sender="spam@example.test"),
            3: message("three@example", 3, sender="spam@example.test"),
        })
        observations = QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                                        ownership={"owner": "tester", "resource": "imap"}).collect(
            scan_limit=3, fetch_limit=1)
        self.assertEqual([lead["uid"] for lead in observations["messages"]], [1])
        self.assertEqual(observations["scanned_uids"], [3, 2, 1])
        self.assertFalse(observations["truncated"])

    def test_uidvalidity_is_recorded(self):
        mailbox = FakeIMAP({1: message("one@example", 1)}, uidvalidity=100)
        QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                                        ownership={"owner": "tester", "resource": "imap"}).collect(
            scan_limit=1, fetch_limit=0)
        self.assertTrue(any(entry == ("response", "UIDVALIDITY") for entry in mailbox.commands))

    def test_rejected_messages_have_scan_metadata_without_becoming_leads(self):
        mailbox = FakeIMAP({
            1: message("one@example", 1),
            2: message("two@example", 2, sender="spam@example.test"),
            3: b"From: alerts@freelancer.com\r\nTo: 121743945@qq.com\r\nSubject: Project notice\r\n\r\nhttps://www.freelancer.com/projects/python/other-54321",
        })
        client = QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                              ownership={"owner": "tester", "resource": "imap"})
        observations = client.collect(scan_limit=3, fetch_limit=3)
        self.assertEqual([lead["uid"] for lead in observations["messages"]], [3, 1])
        self.assertEqual(observations["uidvalidity"], 99)
        self.assertEqual(observations["scanned_uids"], [3, 2, 1])
        self.assertEqual(observations["rejected_uids"], [2])
        self.assertEqual(observations["truncated"], False)

    def test_fetch_limit_reports_scan_truncation(self):
        mailbox = FakeIMAP({1: message("one@example", 1), 2: message("two@example", 2)})
        client = QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                              ownership={"owner": "tester", "resource": "imap"})
        observations = client.collect(scan_limit=2, fetch_limit=1)
        self.assertEqual(observations["selected_uids"], [2, 1])
        self.assertEqual(observations["scanned_uids"], [2])
        self.assertTrue(observations["truncated"])

    def test_transport_failure_does_not_expose_credentials(self):
        mailbox = FakeIMAP({})
        mailbox.select = lambda name, readonly: (_ for _ in ()).throw(imaplib.IMAP4.error("private-code"))
        with self.assertRaises(EmailError) as error:
            QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                                        ownership={"owner": "tester", "resource": "imap"}).collect()
        self.assertNotIn("private-code", str(error.exception))


class JSONStoreTest(unittest.TestCase):
    def test_load_json_lines_preserves_unicode_separators_inside_strings(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "email_leads.jsonl"
            body = "First line\u2028second line\u2029third line"
            path.write_text(json.dumps({"lead_id": "one@example", "body": body},
                                      ensure_ascii=False) + "\n")
            self.assertEqual(load_json_lines(path), [{"lead_id": "one@example", "body": body}])

    def test_load_json_lines_quarantines_only_malformed_records(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            path = root / "unified_leads.jsonl"
            path.write_text(
                json.dumps({"canonical_id": "freelancer:1"}) + "\n"
                + '{"canonical_id": "freelancer_email:broken", "body": "truncated\n'
                + "unquoted continuation\n"
                + json.dumps({"canonical_id": "freelancer:2"}) + "\n")
            with self.assertLogs("freelancer_email", level="WARNING") as logs:
                records = load_json_lines(path, quarantine=True)
            self.assertEqual([record["canonical_id"] for record in records],
                             ["freelancer:1", "freelancer:2"])
            self.assertIn("line=2", "\n".join(logs.output))
            self.assertIn("line=3", "\n".join(logs.output))
            self.assertEqual(len(list((root / "quarantine").glob("*.jsonl"))), 1)

    def test_load_json_lines_default_remains_strict(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "bad.jsonl"
            path.write_text('{"broken":\n')
            with self.assertRaises(ValueError):
                load_json_lines(path)

    def test_rebuild_quarantines_malformed_evidence_and_recovers_valid_rows(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            EmailStore(root)
            (root / "unified_leads.jsonl").write_text(
                json.dumps({"canonical_id": "freelancer:1"}) + "\n{broken\n")
            records = rebuild_unified_leads(root)
            self.assertEqual([record["canonical_id"] for record in records], ["freelancer:1"])
            self.assertEqual(len(list((root / "quarantine").glob("*.jsonl"))), 1)

    def test_rebuild_waits_for_the_shared_evidence_lock(self):
        import multiprocessing
        import time
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            store = EmailStore(root)
            store._lock()
            self.addCleanup(store._unlock)
            process = multiprocessing.get_context("fork").Process(
                target=rebuild_unified_leads, args=(root,))
            process.start()
            process.join(0.2)
            try:
                self.assertTrue(process.is_alive(), "rebuild bypassed the shared evidence lock")
            finally:
                store._unlock()
                process.join(5)
            self.assertFalse(process.is_alive(), "rebuild did not finish after unlock")
            self.assertEqual(process.exitcode, 0)

    def test_atomic_write_never_truncates_the_previous_file(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "unified_leads.jsonl"
            path.write_bytes(b'{"canonical_id":"freelancer:1"}\n')
            original_open = os.open
            def direct_write_guard(file, flags, mode=0o777):
                if file == path and flags & os.O_WRONLY:
                    raise AssertionError("direct destination write")
                return original_open(file, flags, mode)
            with patch("freelancer_email.os.replace", side_effect=OSError("injected replace failure")):
                with self.assertRaisesRegex(OSError, "injected replace failure"):
                    atomic_write(path, '{"canonical_id":"freelancer:2"}\n')
            self.assertEqual(json.loads(path.read_text())["canonical_id"], "freelancer:1")
            with patch("freelancer_email.os.open", side_effect=direct_write_guard):
                atomic_write(path, '{"canonical_id":"freelancer:2"}\n')
            self.assertEqual(json.loads(path.read_text())["canonical_id"], "freelancer:2")


class HeaderFirstCollectionTest(unittest.TestCase):
    """V2.2.1 Task 18: header-first routing, no body fetch before policy allows."""

    OWNERSHIP = {"owner": "tester", "resource": "imap", "status": "active"}

    def client(self, mailbox, **kwargs):
        kwargs.setdefault("ownership", self.OWNERSHIP)
        return QQMailClient("121743945@qq.com", "private-code",
                            factory=fake_factory(mailbox), **kwargs)

    def fetch_specs(self, mailbox):
        return [entry[3] for entry in mailbox.commands if entry[:2] == ("uid", "fetch")]

    def test_headers_fetched_before_body_and_body_only_after_route(self):
        mailbox = FakeIMAP({1: message("one@example", 1), 2: message("two@example", 2)})
        observations = self.client(mailbox).collect(scan_limit=2, fetch_limit=2)
        specs = self.fetch_specs(mailbox)
        # Every uid gets a HEADER.FIELDS fetch first; BODY.PEEK[] arrives only
        # after the header route authorizes processing.
        self.assertTrue(specs[0].startswith("(BODY.PEEK[HEADER.FIELDS"))
        self.assertEqual(len([spec for spec in specs if "HEADER.FIELDS" in spec]), 2)
        self.assertEqual(len([spec for spec in specs if spec == "(BODY.PEEK[])"]), 2)
        self.assertEqual([lead["uid"] for lead in observations["messages"]], [2, 1])

    def test_policy_rejected_message_never_fetches_body(self):
        mailbox = FakeIMAP({
            1: message("one@example", 1),
            2: message("two@example", 2, sender="spam@blocked.test"),
        })
        observations = self.client(
            mailbox, policy={"prohibited_senders": ["blocked.test"]}
        ).collect(scan_limit=2, fetch_limit=2)
        specs = self.fetch_specs(mailbox)
        self.assertEqual(len([spec for spec in specs if "HEADER.FIELDS" in spec]), 2)
        body_fetches = [spec for spec in specs if spec == "(BODY.PEEK[])"]
        self.assertEqual(len(body_fetches), 1)
        self.assertEqual([lead["uid"] for lead in observations["messages"]], [1])
        self.assertEqual(observations["skipped_by_policy"], 1)

    def test_unowned_resource_fetches_no_body_and_persists_nothing(self):
        mailbox = FakeIMAP({1: message("one@example", 1)})
        observations = QQMailClient(
            "121743945@qq.com", "private-code", factory=fake_factory(mailbox),
        ).collect(scan_limit=1, fetch_limit=1)
        self.assertEqual(observations["messages"], [])
        self.assertEqual(observations["skipped_by_policy"], 1)
        self.assertFalse(any(spec == "(BODY.PEEK[])" for spec in self.fetch_specs(mailbox)))

    def test_uidvalidity_change_stops_rescan_for_operator(self):
        mailbox = FakeIMAP({1: message("one@example", 1)}, uidvalidity=200)
        with self.assertRaises(EmailError) as error:
            self.client(mailbox).collect(scan_limit=1, fetch_limit=1, known_uidvalidity=100)
        self.assertIn("operator", str(error.exception))
        self.assertFalse(any(spec == "(BODY.PEEK[])" for spec in self.fetch_specs(mailbox)))

    def test_first_scan_without_known_uidvalidity_proceeds(self):
        mailbox = FakeIMAP({1: message("one@example", 1)}, uidvalidity=100)
        observations = self.client(mailbox).collect(scan_limit=1, fetch_limit=1,
                                                    known_uidvalidity=None)
        self.assertEqual(len(observations["messages"]), 1)

    def test_three_consecutive_structural_failures_quarantine(self):
        mailbox = FakeIMAP({1: message("one@example", 1), 2: message("two@example", 2),
                            3: message("three@example", 3)})
        boom = EmailError("structural parser failure")
        with patch("freelancer_email.normalize_message", side_effect=[boom, boom, boom]):
            with self.assertRaises(EmailError) as error:
                self.client(mailbox).collect(scan_limit=3, fetch_limit=3)
        self.assertIn("quarantine", str(error.exception))
        self.assertEqual(len(mailbox.messages), 3)

    def test_success_resets_structural_failure_streak(self):
        mailbox = FakeIMAP({1: message("one@example", 1), 2: message("two@example", 2),
                            3: message("three@example", 3)})
        good = {"lead_id": "two@example", "uidvalidity": 99, "uid": 2, "project_ids": [12345]}
        with patch("freelancer_email.normalize_message",
                   side_effect=[EmailError("structural"), good, EmailError("structural")]):
            observations = self.client(mailbox).collect(scan_limit=3, fetch_limit=3)
        self.assertEqual([lead["uid"] for lead in observations["messages"]], [2])
        self.assertEqual(observations["structural_failures"], 1)

    def test_cursor_advances_only_across_contiguous_prefix(self):
        mailbox = FakeIMAP({
            1: message("one@example", 1),
            2: message("two@example", 2),
            3: message("three@example", 3, sender="spam@blocked.test"),
            4: message("four@example", 4),
        }, empty_bodies=(2,))  # vanished message body: gap
        observations = self.client(
            mailbox, policy={"prohibited_senders": ["blocked.test"]}
        ).collect(scan_limit=4, fetch_limit=4)
        # Scan is newest-first: uid4 stored, uid3 skipped by policy, uid2 gap
        # stops the prefix before uid1.
        self.assertEqual(observations["cursor"], 2)
        self.assertEqual(observations["states_by_uid"],
                         {4: "stored", 3: "skipped", 2: "gap", 1: "stored"})


class EmailStoreTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.store = EmailStore(self.root)
        self.raw = message("one@example", 1)
        self.lead = normalize_message(self.raw, 1, 99, "2026-12-22T02:00:00Z")
        self.lead["raw"] = self.raw

    def test_save_quarantines_malformed_prior_email_evidence(self):
        prior = {key: value for key, value in self.lead.items() if key != "raw"}
        (self.root / "email_leads.jsonl").write_text(
            json.dumps(prior) + "\n{broken\n")
        result = self.store.save([])
        self.assertEqual(result["total"], 1)
        self.assertEqual(len(load_json_lines(self.root / "email_leads.jsonl")), 1)
        self.assertEqual(len(list((self.root / "quarantine").glob("*.jsonl"))), 1)

    def test_identity_reuse_across_uidvalidity_fails_visible(self):
        # Live failure observed read-only in production: the same message
        # identity reappearing under a different UIDVALIDITY must never merge
        # evidence silently — it fails visible instead.
        prior = {key: value for key, value in self.lead.items() if key != "raw"}
        (self.root / "email_leads.jsonl").write_text(json.dumps(prior) + "\n")
        changed = dict(self.lead)
        changed["uidvalidity"] = 777
        with self.assertRaises(EmailError) as error:
            self.store.save([changed])
        self.assertIn("UIDVALIDITY", str(error.exception))

    def test_save_persists_cumulative_skipped_by_policy_count(self):
        # Policy-rejected messages persist no per-message data; only the
        # aggregate count is written, cumulatively, in the state transaction.
        scan = {"uidvalidity": 99, "selected_uids": [1], "scanned_uids": [1],
                "rejected_uids": [], "truncated": False, "skipped_by_policy": 2}
        self.store.save(scan)
        scan = {"uidvalidity": 99, "selected_uids": [1], "scanned_uids": [1],
                "rejected_uids": [], "truncated": False, "skipped_by_policy": 3}
        result = self.store.save(scan)
        state = json.loads((self.root / "email_state.json").read_text())
        self.assertEqual(state["skipped_by_policy_count"], 5)
        self.assertEqual(result["skipped_by_policy_count"], 5)

    def test_concurrent_email_saves_preserve_both_messages(self):
        code = r"""
import sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
from freelancer_email import EmailStore, normalize_message
root = Path(sys.argv[2])
uid = int(sys.argv[3])
raw = (
    b"From: alerts@freelancer.com\r\nMessage-ID: <known-" + sys.argv[3].encode() + b"@example>\r\n"
    b"Subject: Project\r\nContent-Type: text/plain\r\n\r\n"
    + ("https://www.freelancer.com/projects/python/build-api-%d" % uid).encode()
)
lead = normalize_message(raw, uid, 1, "2026-12-24T00:00:00Z")
lead["raw"] = raw
EmailStore(root).save([lead])
"""
        for uid in (101, 102):
            result = subprocess.run(
                [sys.executable, "-c", code, str(Path(__file__).resolve().parent), str(self.root), str(uid)],
                capture_output=True, text=True, timeout=10)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        leads = load_json_lines(self.root / "email_leads.jsonl")
        self.assertEqual(sorted(lead["uid"] for lead in leads), [101, 102])

    def test_save_preserves_raw_bytes_dedupes_and_writes_private_outputs(self):
        summary = self.store.save([self.lead])
        self.assertEqual(summary["accepted"], 1)
        self.assertEqual(summary["new"], 1)
        self.assertEqual(summary["updated"], 0)
        saved = json.loads((self.root / "email_leads.jsonl").read_text())
        self.assertEqual(saved["lead_id"], "one@example")
        self.assertEqual((self.root / saved["raw_file"]).read_bytes(), self.raw)
        self.assertNotIn("raw", saved)
        for path in self.root.rglob("*"):
            if path.is_file():
                self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.assertEqual(self.store.save([self.lead])["new"], 0)
        self.assertEqual(len((self.root / "email_leads.jsonl").read_text().splitlines()), 1)

    def test_email_store_first_seen_survives_rescan(self):
        first = self.store.save([self.lead])
        self.assertEqual(first["new"], 1)
        unified = rebuild_unified_leads(self.root)
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-22T02:00:00Z")
        raw_before = (self.root / self.lead["raw_file"]).read_bytes()
        later = dict(self.lead)
        later["collected_at"] = "2026-12-23T02:00:00Z"
        later["raw"] = self.raw
        second = self.store.save([later])
        self.assertEqual(second["new"], 0)
        self.assertEqual(second["accepted"], 1)
        saved = json.loads((self.root / "email_leads.jsonl").read_text())
        self.assertEqual((saved["lead_id"], saved["uid"], saved["uidvalidity"]),
                         ("one@example", 1, 99))
        self.assertEqual((self.root / saved["raw_file"]).read_bytes(), raw_before)
        rescanned = rebuild_unified_leads(self.root)
        self.assertEqual(rescanned[0]["first_seen_at"], "2026-12-22T02:00:00Z")
        mailbox = FakeIMAP({1: self.raw})
        client = QQMailClient("121743945@qq.com", "private-code", factory=fake_factory(mailbox),
                              ownership={"owner": "tester", "resource": "imap"})
        observations = client.collect(scan_limit=1, fetch_limit=1)
        self.assertEqual(self.store.save(observations)["new"], 0)
        self.assertEqual(mailbox.commands[1], ("select", "INBOX", True))
        specs = [entry[3] for entry in mailbox.commands if entry[:2] == ("uid", "fetch")]
        self.assertTrue(specs[0].startswith("(BODY.PEEK[HEADER.FIELDS"))
        self.assertEqual(specs[1], "(BODY.PEEK[])")

    def test_email_store_canonical_new_uses_previous_unified_evidence(self):
        (self.root / "leads.jsonl").write_text(json.dumps({
            "project_id": 12345, "title": "Known API project",
            "collected_at": "2026-12-21T02:00:00Z", "raw_file": "raw/api.json",
        }) + "\n")
        self.assertEqual(self.store.save([])["new"], 0)
        summary = self.store.save([self.lead])
        self.assertEqual(summary["accepted"], 1)
        self.assertEqual(summary["new"], 0)
        self.assertEqual(summary["total"], 1)
        self.assertEqual(len(rebuild_unified_leads(self.root)), 1)

    def test_email_store_canonical_new_counts_api_only_combined_addition(self):
        baseline = [{"canonical_id": "freelancer:99", "project_id": 99,
                     "first_seen_at": "2026-12-20T02:00:00Z",
                     "sources": {"api": [], "email": []}}]
        (self.root / "leads.jsonl").write_text(json.dumps({
            "project_id": 12345, "title": "API-only project",
            "collected_at": "2026-12-21T02:00:00Z", "raw_file": "raw/api.json",
        }) + "\n")
        summary = self.store.save([], previous_unified=baseline)
        self.assertEqual(summary["new"], 1)
        records = rebuild_unified_leads(self.root)
        self.assertEqual([record["canonical_id"] for record in records], [
            "freelancer:12345", "freelancer:99"])

    def test_email_store_canonical_new_uses_unified_evidence_without_source_files(self):
        (self.root / "unified_leads.jsonl").write_text(json.dumps({
            "canonical_id": "freelancer:12345", "project_id": 12345,
            "first_seen_at": "2026-12-20T02:00:00Z",
            "sources": {"api": [], "email": []},
        }) + "\n")
        summary = self.store.save([self.lead], previous_unified=[
            {"canonical_id": "freelancer:12345", "project_id": 12345,
             "first_seen_at": "2026-12-20T02:00:00Z", "sources": {"api": [], "email": []}},
        ])
        self.assertEqual(summary["new"], 0)
        unified = rebuild_unified_leads(self.root)
        self.assertEqual(unified[0]["first_seen_at"], "2026-12-20T02:00:00Z")

    def test_same_message_id_with_different_content_preserves_both_raw_messages(self):
        self.store.save([self.lead])
        changed_raw = self.raw.replace(b"build-api-12345", b"build-api-54321")
        changed = normalize_message(changed_raw, 2, 99, "2026-12-22T03:00:00Z")
        changed["raw"] = changed_raw
        with self.assertRaises(EmailError):
            self.store.save([changed])
        self.assertEqual((self.root / self.lead["raw_file"]).read_bytes(), self.raw)

    def test_uidvalidity_change_does_not_reuse_old_identity(self):
        self.store.save([self.lead])
        replacement = normalize_message(message("different@example", 1), 1, 100,
                                        "2026-12-22T03:00:00Z")
        replacement["raw"] = message("different@example", 1)
        summary = self.store.save([replacement])
        self.assertEqual(summary["new"], 0)
        self.assertEqual(summary["total"], 2)
        state = json.loads((self.root / "email_state.json").read_text())
        self.assertEqual(state["uidvalidity"], 100)
        self.assertEqual(state["processed_uids"], [1])
        self.assertFalse((self.root / self.lead["raw_file"]).read_bytes() == replacement["raw"])

    def test_empty_scan_does_not_clear_previous_processed_uids(self):
        self.store.save([self.lead])
        self.store.save([])
        state = json.loads((self.root / "email_state.json").read_text())
        self.assertEqual(state["processed_uids"], [1])

    def test_rejected_scan_metadata_does_not_cross_uidvalidity(self):
        self.store.save([self.lead])
        self.store.save({
            "messages": [], "uidvalidity": 99, "selected_uids": [3, 2],
            "scanned_uids": [3, 2], "rejected_uids": [3, 2], "truncated": False,
        })
        state = json.loads((self.root / "email_state.json").read_text())
        self.assertEqual(state["processed_uids"], [1, 2, 3])
        self.assertEqual(state["last_scan"], {
            "selected_uids": [3, 2], "scanned_uids": [3, 2],
            "rejected_uids": [3, 2], "truncated": False,
        })
        self.store.save({
            "messages": [], "uidvalidity": 100, "selected_uids": [1],
            "scanned_uids": [1], "rejected_uids": [1], "truncated": False,
        })
        state = json.loads((self.root / "email_state.json").read_text())
        self.assertEqual(state["uidvalidity"], 100)
        self.assertEqual(state["processed_uids"], [1])
        self.assertEqual(state["last_scan"]["rejected_uids"], [1])

    def test_uidvalidity_reset_marks_previous_identity_superseded(self):
        self.store.save([self.lead])
        replacement = normalize_message(message("different@example", 1), 1, 100,
                                        "2026-12-22T03:00:00Z")
        replacement["raw"] = message("different@example", 1)
        self.store.save([replacement])
        unified = rebuild_unified_leads(self.root)
        old = next(item for item in unified if item["canonical_id"] == "freelancer:12345")
        old_source = next(source for source in old["sources"]["email"]
                          if source["lead_id"] == "one@example")
        self.assertTrue(old_source["superseded"])

    def test_failed_save_preserves_existing_normalized_output(self):
        self.store.save([self.lead])
        before = (self.root / "email_leads.jsonl").read_bytes()
        invalid = dict(self.lead)
        invalid["lead_id"] = None
        with self.assertRaises(EmailError):
            self.store.save([invalid])
        self.assertEqual((self.root / "email_leads.jsonl").read_bytes(), before)

    def test_attached_message_and_inline_filename_do_not_supply_project_links(self):
        nested = (
            b"From: alerts@freelancer.com\r\n"
            b"Message-ID: <nested@example>\r\nSubject: Attachment\r\n"
            b"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=outer\r\n\r\n"
            b"--outer\r\nContent-Type: text/plain\r\n\r\nAccount notice\r\n"
            b"--outer\r\nContent-Type: message/rfc822\r\n"
            b"Content-Disposition: attachment; filename=attached.eml\r\n\r\n"
            b"From: alerts@freelancer.com\r\nContent-Type: text/plain\r\n\r\n"
            b"https://www.freelancer.com/projects/python/nested-12345\r\n"
            b"--outer--\r\n"
        )
        inline = nested.replace(
            b"Content-Type: message/rfc822\r\nContent-Disposition: attachment; filename=attached.eml",
            b"Content-Type: text/plain\r\nContent-Disposition: inline; filename=note.txt")
        for raw in (nested, inline):
            self.assertIsNone(normalize_message(raw, 42, 99, "2026-12-22T02:00:00Z"))
            self.assertFalse(QQMailClient._header_prefilter(raw))

    def test_failed_derived_write_preserves_previous_consistent_generation(self):
        self.store.save([self.lead])
        names = ("email_leads.jsonl", "email_latest.json", "email_state.json", "unified_leads.jsonl")
        before = {name: (self.root / name).read_bytes() for name in names}
        before_raw = {path.name: path.read_bytes() for path in (self.root / "raw" / "email").iterdir()}
        replacement = normalize_message(message("different@example", 2), 2, 99,
                                        "2026-12-22T03:00:00Z")
        replacement["raw"] = message("different@example", 2)
        original = __import__("freelancer_email").atomic_write
        calls = []
        unified_writes = 0
        def fail_unified(path, content):
            nonlocal unified_writes
            calls.append(Path(path).name)
            if Path(path).name == "unified_leads.jsonl":
                unified_writes += 1
                if unified_writes == 1:
                    raise OSError("injected disk failure")
            return original(path, content)
        with patch("freelancer_email.atomic_write", side_effect=fail_unified):
            with self.assertRaisesRegex(OSError, "injected disk failure"):
                self.store.save([replacement])
        self.assertIn("unified_leads.jsonl", calls)
        self.assertEqual({name: (self.root / name).read_bytes() for name in names}, before)
        self.assertEqual({path.name: path.read_bytes() for path in (self.root / "raw" / "email").iterdir()}, before_raw)

    def test_repeated_identical_collection_has_no_updated_records(self):
        self.store.save([self.lead])
        repeated = dict(self.lead)
        repeated["raw"] = self.raw
        summary = self.store.save([repeated])
        self.assertEqual((summary["new"], summary["updated"]), (0, 0))

    def test_different_lead_id_with_identical_content_is_separate_observation(self):
        self.store.save([self.lead])
        duplicate = dict(self.lead)
        duplicate["lead_id"] = "copy@example"
        duplicate["message_id"] = "<copy@example>"
        duplicate["uid"] = 2
        duplicate["raw"] = self.raw
        duplicate["raw_file"] = "raw/email/duplicate.eml"
        summary = self.store.save([duplicate])
        self.assertEqual(summary["new"], 0)
        self.assertEqual(len(list((self.root / "raw" / "email").glob("*.eml"))), 2)

    def test_api_and_email_observations_merge_only_by_project_id(self):
        self.store.save([self.lead])
        (self.root / "leads.jsonl").write_text(json.dumps({
            "project_id": 12345, "title": "API title", "description": "API requirements",
            "raw_file": "raw/api-page.json", "collected_at": "2026-12-22T01:00:00Z",
        }) + "\n")
        unified = rebuild_unified_leads(self.root)
        self.assertEqual(len(unified), 1)
        record = unified[0]
        self.assertEqual(record["canonical_id"], "freelancer:12345")
        self.assertEqual(record["title"], "API title")
        self.assertEqual(record["description"], "API requirements")
        self.assertEqual(record["sources"]["api"][0]["raw_file"], "raw/api-page.json")
        self.assertEqual(record["sources"]["email"][0]["lead_id"], "one@example")
        self.assertEqual(record["sources"]["email"][0]["raw_file"], self.lead["raw_file"])

    def test_unified_leads_api_and_email_share_one_canonical_project(self):
        api = {
            "project_id": 42, "title": "API project", "description": "Requirements",
            "collected_at": "2026-12-22T01:00:00Z", "raw_file": "raw/api.json",
        }
        email = {
            "lead_id": "project@example", "project_ids": [42], "subject": "Email project",
            "body": "Email requirements", "collected_at": "2026-12-22T02:00:00Z",
            "raw_file": "raw/email.eml",
        }
        records = merge_unified_leads([], [api], [email])
        self.assertEqual(len(records), 1)
        self.assertEqual(records[0]["canonical_id"], "freelancer:42")
        self.assertEqual(len(records[0]["sources"]["api"]), 1)
        self.assertEqual(len(records[0]["sources"]["email"]), 1)
        self.assertEqual(sum(len(record["sources"][name]) for record in records
                             for name in ("api", "email")), 2)

    def test_unified_leads_preserve_platform_observations(self):
        platform = {
            "canonical_id": "freelancer:40886300", "project_id": 40886300,
            "title": "Platform lead", "description": "Build a dashboard",
            "budget": {"minimum": 250, "maximum": 900},
            "sources": {"platform": [{"source": "domain-factory", "lead_id": "lead-p2",
                                       "raw_sha256": "c" * 64,
                                       "collected_at": "2026-12-28T02:00:00Z"}]},
        }
        records = merge_unified_leads([platform], [], [])
        self.assertEqual(len(records), 1)
        record = records[0]
        self.assertEqual(record["canonical_id"], "freelancer:40886300")
        self.assertEqual(len(record["sources"]["platform"]), 1)
        self.assertEqual(record["sources"]["platform"][0]["lead_id"], "lead-p2")
        self.assertEqual(record["title"], "Platform lead")
        # A second merge round must stay idempotent for platform records.
        records = merge_unified_leads(records, [], [])
        self.assertEqual(len(records[0]["sources"]["platform"]), 1)

    def test_unified_leads_model_scope_stamped_from_argument(self):
        api = {"project_id": 42, "collected_at": "2026-12-22T01:00:00Z"}
        records = merge_unified_leads([], [api], [], model_scope="auto")
        self.assertEqual(records[0]["model_scope"], "auto")
        # Legacy default: no scope argument -> no field (old wire shape).
        plain = merge_unified_leads([], [dict(api)], [])
        self.assertNotIn("model_scope", plain[0])
        # Existing records keep their original stamp on re-merge; a scope
        # change applies to records that do not carry one yet.
        restamped = merge_unified_leads(records, [dict(api)], [], model_scope="explicit")
        self.assertEqual(restamped[0]["model_scope"], "auto")
        fresh = merge_unified_leads([], [dict(api, project_id=43)], [], model_scope="explicit")
        self.assertEqual(fresh[0]["model_scope"], "explicit")

    def test_unified_leads_first_seen_survives_late_and_reordered_evidence(self):
        api = {"project_id": 42, "collected_at": "2026-12-20T01:00:00Z"}
        newer_email = {
            "lead_id": "newer@example", "project_ids": [42],
            "collected_at": "2026-12-22T01:00:00Z",
        }
        newer = merge_unified_leads([], [], [newer_email])
        self.assertEqual(newer[0]["first_seen_at"], "2026-12-22T01:00:00Z")
        late = merge_unified_leads(newer, [api], [newer_email])
        self.assertEqual(late[0]["first_seen_at"], "2026-12-20T01:00:00Z")
        reordered = merge_unified_leads([], [api], [newer_email])
        self.assertEqual(reordered[0]["first_seen_at"], late[0]["first_seen_at"])
        later = merge_unified_leads(late, [], [dict(newer_email, collected_at="2026-12-23T01:00:00Z")])
        self.assertEqual(later[0]["first_seen_at"], "2026-12-20T01:00:00Z")

    def test_unified_leads_legacy_first_seen_uses_earliest_valid_source(self):
        existing = [{
            "canonical_id": "freelancer:42", "project_id": 42,
            "sources": {
                "api": [{"project_id": 42, "collected_at": "invalid"}],
                "email": [{"lead_id": "old@example", "project_ids": [42],
                           "collected_at": "2026-12-20T01:00:00Z"}],
            },
        }]
        with patch("freelancer_email.time.gmtime", return_value=__import__("time").gmtime(1790000000)):
            migrated = merge_unified_leads(existing, [], [])
        self.assertEqual(migrated[0]["first_seen_at"], "2026-12-20T01:00:00Z")
        without_timestamp = [{
            "canonical_id": "freelancer_email:undated@example", "sources": {"api": [], "email": []},
        }]
        with patch("freelancer_email.time.gmtime", return_value=__import__("time").gmtime(1780000000)):
            fallback = merge_unified_leads(without_timestamp, [], [])
        self.assertEqual(fallback[0]["first_seen_at"], "2026-05-28T20:26:40Z")
        self.assertNotEqual(fallback[0]["first_seen_at"], "original-discovery")

    def test_email_without_project_id_stays_provisional(self):
        lead = dict(self.lead)
        lead["project_ids"] = []
        lead["raw"] = self.raw
        self.store.save([lead])
        unified = rebuild_unified_leads(self.root)
        self.assertEqual(unified[0]["canonical_id"], "freelancer_email:one@example")
        self.assertNotIn("project_id", unified[0])

    def test_one_email_links_multiple_projects_without_copying_raw(self):
        lead = dict(self.lead)
        lead["project_ids"] = [12345, 54321]
        lead["raw"] = self.raw
        self.store.save([lead])
        unified = rebuild_unified_leads(self.root)
        self.assertEqual([item["canonical_id"] for item in unified], [
            "freelancer:12345", "freelancer:54321"])
        self.assertEqual(len(list((self.root / "raw" / "email").glob("*.eml"))), 1)
        self.assertEqual(unified[0]["sources"]["email"], unified[1]["sources"]["email"])


if __name__ == "__main__":
    unittest.main()
