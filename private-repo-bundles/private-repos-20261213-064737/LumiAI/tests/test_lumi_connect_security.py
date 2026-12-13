"""Offline security regressions; all keys, identities and OAuth results are synthetic."""
from __future__ import annotations

import json
import io
import os
import socket
import tempfile
import threading
import time
import unittest
from contextlib import nullcontext, redirect_stdout
from pathlib import Path
from unittest.mock import Mock, patch
from urllib.parse import parse_qs, urlsplit

import jwt
from cryptography.hazmat.primitives.asymmetric import rsa
from jwt.algorithms import RSAAlgorithm

from toxicai import lumi_connect as connect


class IdentityValidationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.private_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        cls.jwk = json.loads(RSAAlgorithm.to_jwk(cls.private_key.public_key()))
        cls.jwk["kid"] = "offline-security-test"

    def setUp(self):
        self.claims = {
            "iss": connect.ISSUER, "aud": "oaiapp_test", "sub": "synthetic-user",
            "iat": time.time(), "exp": time.time() + 3600, "nonce": "synthetic-nonce",
        }
        discovery = patch.object(connect, "_discovery", return_value={"jwks_uri": connect.ISSUER + "/.well-known/jwks.json"})
        request = patch.object(connect, "_json_request", return_value={"keys": [self.jwk]})
        discovery.start()
        request.start()
        self.addCleanup(discovery.stop)
        self.addCleanup(request.stop)

    def signed(self, claims=None, key=None):
        return jwt.encode(
            self.claims if claims is None else claims,
            self.private_key if key is None else key,
            algorithm="RS256", headers={"kid": self.jwk["kid"]},
        )

    def validate(self, token, **kwargs):
        return connect._validate_id_token(token, "oaiapp_test", "synthetic-nonce", **kwargs)

    def test_valid_signed_identity_is_accepted(self):
        self.assertEqual(self.validate(self.signed())["sub"], "synthetic-user")

    def test_wrong_signature_is_rejected(self):
        other_key = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        with self.assertRaises(connect.ConnectError):
            self.validate(self.signed(key=other_key))

    def test_unsigned_and_wrong_algorithm_tokens_are_rejected(self):
        for algorithm, key in (("none", ""), ("HS256", "synthetic-test-key-" * 4)):
            with self.subTest(algorithm=algorithm), self.assertRaises(connect.ConnectError):
                token = jwt.encode(self.claims, key, algorithm=algorithm, headers={"kid": self.jwk["kid"]})
                self.validate(token)

    def test_issuer_audience_expiry_nonce_and_authorized_party_are_checked(self):
        for change in (
            {"iss": "https://untrusted.invalid"}, {"aud": "other-client"},
            {"exp": time.time() - 120}, {"nonce": "wrong-nonce"},
            {"azp": "other-client"}, {"aud": ["oaiapp_test", "other-client"]},
            {"aud": ["oaiapp_test", "other-client"], "azp": "other-client"},
        ):
            with self.subTest(change=change), self.assertRaises(connect.ConnectError):
                self.validate(self.signed({**self.claims, **change}))

    def test_multiple_audiences_require_matching_authorized_party(self):
        claims = {**self.claims, "aud": ["oaiapp_test", "other-client"], "azp": "oaiapp_test"}
        self.assertEqual(self.validate(self.signed(claims))["sub"], "synthetic-user")

    def test_missing_required_claims_or_nonce_are_rejected(self):
        for name in ("iss", "aud", "exp", "iat", "sub", "nonce"):
            claims = dict(self.claims)
            claims.pop(name)
            with self.subTest(name=name), self.assertRaises(connect.ConnectError):
                self.validate(self.signed(claims))

    def test_returning_account_cannot_change_subject(self):
        with self.assertRaises(connect.ConnectError):
            self.validate(self.signed(), subject="another-user")


class CallbackValidationTests(unittest.TestCase):
    def callback(self, query, *, host="127.0.0.1:1455", path="/auth/callback", client_id=""):
        return connect._callback_values(path + "?" + query, host, 1455, "test-state", client_id)

    def test_new_registration_requires_issued_client_and_matching_state(self):
        self.assertEqual(
            self.callback("code=synthetic-code&state=test-state&client_id=oaiapp_test"),
            ("synthetic-code", "oaiapp_test"),
        )
        for query in (
            "code=x&state=test-state", "code=x&state=test-state&client_id=dynamic_agent_client",
            "code=x&state=wrong&client_id=oaiapp_test", "code=x&client_id=oaiapp_test",
            "code=x&state=%C3%A9&client_id=oaiapp_test",
            "code=x&state=test-state&state=test-state&client_id=oaiapp_test",
            "code=x&code=y&state=test-state&client_id=oaiapp_test",
            "code=x&state=test-state&client_id=a&client_id=b", "state=test-state&client_id=oaiapp_test",
        ):
            with self.subTest(query=query), self.assertRaises(connect.ConnectError):
                self.callback(query)

    def test_returning_registration_retains_exact_client_id(self):
        self.assertEqual(self.callback("code=x&state=test-state", client_id="oaiapp_test"), ("x", "oaiapp_test"))
        with self.assertRaises(connect.ConnectError):
            self.callback("code=x&state=test-state&client_id=other", client_id="oaiapp_test")

    def test_callback_host_path_and_request_target_are_bound(self):
        query = "code=x&state=test-state&client_id=oaiapp_test"
        for changes in (
            {"host": "localhost:1455"}, {"host": "127.0.0.1:1456"},
            {"host": "evil.invalid:1455"}, {"path": "/callback"},
            {"path": "https://evil.invalid/auth/callback"},
        ):
            with self.subTest(changes=changes), self.assertRaises(connect.ConnectError):
                self.callback(query, **changes)

    def test_oauth_denial_does_not_exchange_code(self):
        with self.assertRaises(connect.ConnectError):
            self.callback("error=access_denied&state=test-state&code=x&client_id=oaiapp_test")

    def test_partial_loopback_request_does_not_prevent_cancel(self):
        cancelled = threading.Event()
        sockets, errors = [], []
        opened = threading.Event()

        def open_browser(url):
            params = parse_qs(urlsplit(url).query)
            redirect = urlsplit(params["redirect_uri"][0])
            self.assertEqual(redirect.hostname, "127.0.0.1")
            connection = socket.create_connection((redirect.hostname, redirect.port), timeout=1)
            sockets.append(connection)
            connection.sendall(b"GET /auth/callback HTTP/1.1\r\nHost: ")
            opened.set()
            return True

        def run():
            try:
                connect._sign_in(None, cancelled)
            except Exception as exc:
                errors.append(exc)

        with (
            patch.object(connect, "_locked", side_effect=lambda: nullcontext()),
            patch.object(connect, "_load", return_value={"host_id": "urn:uuid:synthetic", "active_account": "", "accounts": {}}),
            patch.object(connect, "_save"),
            patch.object(connect, "_open_sign_in", side_effect=open_browser),
            patch.object(connect, "_json_request") as network,
        ):
            worker = threading.Thread(target=run, daemon=True)
            worker.start()
            try:
                self.assertTrue(opened.wait(2), "The callback listener did not open")
                # Let the server begin reading the deliberately incomplete headers.
                time.sleep(0.1)
                cancelled.set()
                worker.join(timeout=3)
                self.assertFalse(worker.is_alive(), "Cancel is blocked by a partial callback request")
                self.assertEqual(len(errors), 1)
                self.assertIsInstance(errors[0], connect.ConnectError)
                self.assertIn("cancel", str(errors[0]).lower())
                network.assert_not_called()
            finally:
                cancelled.set()
                for connection in sockets:
                    connection.close()
                worker.join(timeout=3)


class ResponseStreamSecurityTests(unittest.TestCase):
    @staticmethod
    def lines(*events):
        return [line for event in events for line in ("data: " + json.dumps(event), "")]

    def test_completed_text_and_refusals_are_preserved(self):
        for kind in ("response.output_text.delta", "response.refusal.delta"):
            with self.subTest(kind=kind):
                text = connect._read_stream(self.lines(
                    {"type": kind, "delta": "The complete answer"}, {"type": "response.completed"},
                ))
                self.assertEqual(text, "The complete answer")

    def test_partial_incomplete_and_done_only_streams_never_succeed(self):
        partial = {"type": "response.output_text.delta", "delta": "partial answer"}
        for lines in (
            self.lines(partial), self.lines(partial, {"type": "response.incomplete"}),
            self.lines(partial) + ["data: [DONE]", ""], self.lines({"type": "response.completed"}),
        ):
            with self.subTest(lines=lines), self.assertRaises(connect.ConnectError):
                connect._read_stream(lines)

    def test_late_plan_limit_errors_reject_partial_output(self):
        for code in ("subscription_sharing_usage_limit_exceeded", "subscription_sharing_usage_unavailable"):
            with self.subTest(code=code), self.assertRaisesRegex(connect.ConnectError, "plan usage"):
                connect._read_stream(self.lines(
                    {"type": "response.output_text.delta", "delta": "partial answer"},
                    {"type": "response.failed", "response": {"error": {"code": code}}},
                ))

    def test_malformed_stream_is_not_a_success(self):
        for lines in (["data: not-json", ""], ["data: []", ""], self.lines({"type": "response.output_text.delta", "delta": {"bad": "type"}})):
            with self.subTest(lines=lines), self.assertRaises(connect.ConnectError):
                connect._read_stream(lines)

    def test_error_messages_do_not_echo_provider_detail(self):
        with self.assertRaises(connect.ConnectError) as raised:
            connect._read_stream(self.lines({"type": "error", "error": {"code": "unknown", "message": "private prompt and token"}}))
        self.assertNotIn("private prompt", str(raised.exception))


class AuthorizationRequestTests(unittest.TestCase):
    def authorization(self, previous=None):
        previous = previous or {}
        data = {"host_id": "urn:uuid:synthetic-host", "active_account": "account" if previous else "",
                "accounts": {"account": previous} if previous else {}}
        cancelled = threading.Event()
        captured = []

        def browser(url):
            captured.append(url)
            cancelled.set()
            return True

        with (
            patch.object(connect, "_locked", side_effect=lambda: nullcontext()),
            patch.object(connect, "_load", return_value=data),
            patch.object(connect, "_save"),
            patch.object(connect, "_open_sign_in", side_effect=browser),
            patch.object(connect, "_json_request") as network,
            self.assertRaises(connect.ConnectError),
        ):
            connect._sign_in("account" if previous else None, cancelled)
        network.assert_not_called()
        self.assertEqual(len(captured), 1)
        url = urlsplit(captured[0])
        self.assertEqual(url.scheme + "://" + url.netloc + url.path, connect.AUTHORIZE)
        return parse_qs(url.query)

    def test_new_authorization_has_fresh_state_nonce_pkce_and_stable_host(self):
        first, second = self.authorization(), self.authorization()
        for field in ("state", "nonce", "code_challenge"):
            self.assertNotEqual(first[field], second[field])
        for params in (first, second):
            self.assertEqual(params["ext_agent_host_id"], ["urn:uuid:synthetic-host"])
            self.assertEqual(params["client_id"], ["dynamic_agent_client"])
            self.assertEqual(params["code_challenge_method"], ["S256"])
            self.assertEqual(params["resource"], [connect.RESOURCE])
            self.assertEqual(set(params["scope"][0].split()), set(connect.SCOPES.split()))
            self.assertEqual(params["agent_name_hint"], ["Lumi Connect"])
            self.assertNotIn("client_secret", params)
            redirect = urlsplit(params["redirect_uri"][0])
            self.assertEqual((redirect.scheme, redirect.hostname, redirect.path), ("http", "127.0.0.1", "/auth/callback"))

    def test_reauthorization_uses_same_registration_and_retained_hints(self):
        params = self.authorization({"client_id": "oaiapp_test", "subject": "synthetic-user",
                                     "id_token": "synthetic-id-hint", "email": "test@example.invalid"})
        self.assertEqual(params["client_id"], ["oaiapp_test"])
        self.assertEqual(params["id_token_hint"], ["synthetic-id-hint"])
        self.assertEqual(params["login_hint"], ["test@example.invalid"])
        self.assertNotIn("agent_name_hint", params)

    def test_discovery_never_accepts_credentials_or_off_origin_urls(self):
        for endpoint in (
            "http://auth.openai.com/.well-known/jwks.json",
            "https://auth.openai.com.evil.invalid/jwks",
            "https://auth.openai.com@evil.invalid/jwks",
            "https://user:pass@auth.openai.com/jwks",
            "https://auth.openai.com/jwks?redirect=evil",
            "https://auth.openai.com/jwks#fragment",
        ):
            with self.subTest(endpoint=endpoint), self.assertRaises(connect.ConnectError):
                connect._auth_endpoint(endpoint)


class MacPortSecurityTests(unittest.TestCase):
    def test_plaintext_keyring_backend_is_rejected(self):
        backend = type("PlaintextKeyring", (), {"__module__": "keyrings.alt.file"})()
        with patch.object(connect.platform, "system", return_value="Darwin"), patch("keyring.get_keyring", return_value=backend):
            with self.assertRaises(connect.ConnectError):
                connect._secret_store()

    def test_keychain_write_requires_matching_readback(self):
        store = Mock()
        store.get.return_value = "different-value"
        with patch.object(connect, "_secret_store", return_value=store), self.assertRaises(connect.ConnectError):
            connect.set_secret(connect.STORE_KEY, "synthetic-key")

    def test_separate_data_homes_have_separate_keychain_scopes(self):
        with tempfile.TemporaryDirectory() as temp:
            first, second = Path(temp) / "first", Path(temp) / "second"
            with connect.use_home(first):
                first_key, first_store = connect._key_scope(), connect._meta_path()
                with connect.use_home(second):
                    self.assertNotEqual(first_key, connect._key_scope())
                    self.assertNotEqual(first_store, connect._meta_path())
                self.assertEqual(first_key, connect._key_scope())
                self.assertEqual(first_store, connect._meta_path())

    def test_model_catalog_cannot_use_a_different_selected_account(self):
        data = {"active_account": "account-a", "accounts": {}}
        with patch.object(connect, "_session", side_effect=lambda: nullcontext(data)), patch.object(connect, "_access") as access:
            with self.assertRaises(connect.ConnectError):
                connect.list_models("account-b")
            access.assert_not_called()

    def test_native_helper_masks_unexpected_exception_details(self):
        from toxicai import lumi_connect_cli as helper
        output = io.StringIO()
        with (
            patch.object(helper.sys, "argv", ["lumi_connect_cli", "--home", "/tmp/synthetic-lumi-home"]),
            patch.object(helper.sys, "stdin", io.StringIO('{"action":"status"}\n')),
            patch.object(helper, "dispatch", side_effect=RuntimeError("PRIVATE_TOKEN_AND_PROMPT")),
            redirect_stdout(output),
        ):
            helper.main()
        result = json.loads(output.getvalue())
        self.assertFalse(result["ok"])
        self.assertNotIn("PRIVATE_TOKEN_AND_PROMPT", output.getvalue())

    def test_native_helper_rejects_unknown_actions_before_network(self):
        from toxicai import lumi_connect_cli as helper
        with patch.object(connect, "_json_request") as network:
            with self.assertRaises(connect.ConnectError):
                helper.dispatch({"action": "run_command", "command": "anything"}, threading.Event())
            network.assert_not_called()

    def test_cancelled_stream_does_not_return_partial_output(self):
        from toxicai.jobs import JobCancelled
        lines = ResponseStreamSecurityTests.lines(
            {"type": "response.output_text.delta", "delta": "private partial text"},
            {"type": "response.completed"},
        )
        with self.assertRaises(JobCancelled):
            connect._read_stream(lines, check=Mock(side_effect=JobCancelled()))

    def test_backup_job_keeps_private_content_out_of_logs_and_training(self):
        from toxicai import lumi_connect_chat as route
        from toxicai.context import AppContext
        settings = {
            "connect_mode": "backup", "connect_model": "synthetic-model", "connect_account_id": "account-a",
            "connect_cloud_consent": True, "connect_plan_consent": True,
            "connect_share_history": False, "connect_share_memory": False,
        }
        with tempfile.TemporaryDirectory() as temp:
            ctx = AppContext(Path(temp))
            lumi, rag, vtuber = Mock(), Mock(), Mock()
            lumi.config.return_value = {"persona": "Synthetic persona"}
            with (
                patch.object(ctx, "lumi", return_value=lumi),
                patch.object(ctx, "rag", return_value=rag) as get_rag,
                patch.object(ctx, "vtuber", return_value=vtuber) as get_vtuber,
                patch.object(route.preferences, "load", return_value=settings),
                patch.object(connect, "chat", return_value="PRIVATE_CLOUD_ANSWER") as cloud,
            ):
                job = route.start_chat(ctx, {"prompt": "PRIVATE_USER_PROMPT"})
                ctx.jobs.wait(job.id, timeout=5)
            self.assertEqual(job.status, "done")
            self.assertEqual(cloud.call_args.args[2], [{"role": "user", "content": "PRIVATE_USER_PROMPT"}])
            self.assertNotIn("PRIVATE_USER_PROMPT", repr(job.log))
            self.assertNotIn("PRIVATE_CLOUD_ANSWER", repr(job.log))
            get_rag.assert_not_called()
            get_vtuber.assert_not_called()
            self.assertEqual([call[0] for call in lumi.mock_calls], ["config"])
            history = ctx.db.chat_history()
            self.assertEqual(len(history), 2)
            self.assertTrue(all(item["meta"]["training"] is False for item in history))

    def test_private_runtime_error_details_are_removed_from_job_tracebacks(self):
        from toxicai import lumi_connect_chat as route
        from toxicai.context import AppContext
        with tempfile.TemporaryDirectory() as temp:
            ctx = AppContext(Path(temp))
            with patch.object(route.preferences, "load", return_value={"connect_mode": "local_only"}), patch.object(route, "_local", side_effect=RuntimeError("PRIVATE_TOKEN_AND_PROMPT")):
                job = route.start_chat(ctx, {"prompt": "PRIVATE_USER_PROMPT"})
                ctx.jobs.wait(job.id, timeout=5)
            self.assertEqual(job.status, "error")
            self.assertNotIn("PRIVATE_TOKEN_AND_PROMPT", repr(job.to_dict()))
            self.assertNotIn("PRIVATE_USER_PROMPT", repr(job.to_dict()))
            self.assertEqual(ctx.db.chat_history(), [])

    def test_saved_backup_history_is_excluded_from_real_training_dataset(self):
        from toxicai import lumi_connect_chat as route
        from toxicai.context import AppContext
        from toxicai.lumi.text_data import build_chat_dataset
        settings = {
            "connect_mode": "backup", "connect_model": "synthetic-model", "connect_account_id": "account-a",
            "connect_cloud_consent": True, "connect_plan_consent": True,
            "connect_share_history": False, "connect_share_memory": False,
        }
        with tempfile.TemporaryDirectory() as temp:
            ctx = AppContext(Path(temp))
            with (
                patch.object(route.preferences, "load", return_value=settings),
                patch.object(connect, "chat", return_value="PRIVATE_CLOUD_ANSWER"),
            ):
                job = route.start_chat(ctx, {"prompt": "PRIVATE_USER_PROMPT"})
                ctx.jobs.wait(job.id, timeout=5)
            self.assertEqual(job.status, "done")
            self.assertEqual(len(ctx.db.chat_history()), 2)
            output = Path(temp) / "training.jsonl"
            dataset = build_chat_dataset(ctx.lumi().store, output, "Synthetic persona")
            self.assertEqual(dataset["chat_samples"], 0)
            self.assertEqual(dataset["text_samples"], 0)
            self.assertEqual(output.read_text(), "")


class NativeApiBoundaryTests(unittest.TestCase):
    def setUp(self):
        from toxicai.context import AppContext
        from toxicai.jobs import Job
        from toxicai.server import create_app
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.ctx = AppContext(Path(temporary.name))
        self.capability = "synthetic-native-capability-" + "x" * 32
        # Exercise the real core routes/middleware without starting unrelated
        # VTuber/agent background services during this offline boundary test.
        with (
            patch.dict(os.environ, {"LUMIAI_CONNECT_NATIVE_CAPABILITY": self.capability}),
            patch("toxicai.feature_guard.mount", return_value=True),
            patch("toxicai.lumi.api.file_routes"),
        ):
            self.app = create_app(self.ctx)
        self.plan_job = Job(id="connectjob", kind="lumi-connect", title="Lumi Connect chat", status="done", result={"text": "PRIVATE_PLAN_ANSWER"})
        self.local_job = Job(id="localjob", kind="chat", title="Ordinary chat", status="done", result={"text": "LOCAL_ANSWER"})
        self.ctx.jobs.jobs.update(connectjob=self.plan_job, localjob=self.local_job)
        self.ctx.db.add_chat("assistant", "PRIVATE_PLAN_ANSWER", meta={"lumi_connect": True, "training": False})
        self.ctx.db.add_chat("assistant", "LOCAL_ANSWER")

    def client(self, host="127.0.0.1", **kwargs):
        from fastapi.testclient import TestClient
        return TestClient(self.app, base_url="http://127.0.0.1:7860", client=(host, 5000), **kwargs)

    def test_regular_loopback_browser_cannot_trigger_plan_usage(self):
        from toxicai import lumi_connect_chat as route
        with self.client() as client, patch.object(route, "start_chat") as start:
            for headers in ({}, {"X-Lumi-Connect-Native": "wrong"}, {"X-Lumi-Token": self.ctx.settings.access_token}):
                response = client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers=headers)
                self.assertEqual(response.status_code, 403)
            start.assert_not_called()

    def test_correct_capability_allows_only_loopback_matching_origin(self):
        from toxicai import lumi_connect_chat as route
        headers = {"X-Lumi-Connect-Native": self.capability}
        with self.client() as client, patch.object(route, "start_chat", return_value=self.plan_job) as start:
            self.assertEqual(client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers=headers).status_code, 200)
            self.assertEqual(start.call_count, 1)
            for extra in ({"Origin": "https://evil.invalid"}, {"Host": "evil.invalid:7860"}, {"Sec-Fetch-Site": "cross-site"}):
                response = client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers=headers | extra)
                self.assertEqual(response.status_code, 403)
            self.assertEqual(start.call_count, 1)
        with self.client("192.168.1.50") as client, patch.object(route, "start_chat") as start:
            response = client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers=headers | {"X-Lumi-Token": self.ctx.settings.access_token})
            # A non-local client never reaches Lumi Connect. Cloudflare Access refuses it first.
            self.assertEqual(response.status_code, 401)
            self.assertEqual(response.json()["detail"], "Cloudflare Access required")
            start.assert_not_called()

    def test_plan_jobs_and_history_are_hidden_without_native_capability(self):
        with self.client() as client:
            for extra in ({}, {"Origin": "https://evil.invalid"}):
                self.assertNotIn("PRIVATE_PLAN_ANSWER", client.get("/api/jobs", headers=extra).text)
                self.assertNotIn("PRIVATE_PLAN_ANSWER", client.get("/api/chat/history", headers=extra).text)
                self.assertEqual(client.get("/api/jobs/connectjob", headers=extra).status_code, 403)
                self.assertEqual(client.post("/api/jobs/connectjob/cancel", headers=extra).status_code, 403)
                self.assertEqual(client.get("/api/jobs/localjob", headers=extra).status_code, 200)
            headers = {"X-Lumi-Connect-Native": self.capability}
            self.assertIn("PRIVATE_PLAN_ANSWER", client.get("/api/jobs", headers=headers).text)
            self.assertIn("PRIVATE_PLAN_ANSWER", client.get("/api/chat/history", headers=headers).text)

    def test_missing_server_capability_fails_closed_and_is_never_published(self):
        with self.client() as client:
            for endpoint in ("/api/health", "/api/settings", "/openapi.json"):
                self.assertNotIn(self.capability, client.get(endpoint).text)
            self.app.state.lumi_connect_native = ""
            response = client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers={"X-Lumi-Connect-Native": self.capability})
            self.assertEqual(response.status_code, 403)

    def test_non_ascii_capability_is_denied_without_server_error(self):
        with self.client(raise_server_exceptions=False) as client:
            headers = [(b"x-lumi-connect-native", b"\xff")]
            response = client.post("/api/chat", json={"prompt": "private", "lumi_connect": True}, headers=headers)
            self.assertEqual(response.status_code, 403)
            self.assertNotIn("PRIVATE_PLAN_ANSWER", client.get("/api/jobs", headers=headers).text)


if __name__ == "__main__":
    unittest.main()
