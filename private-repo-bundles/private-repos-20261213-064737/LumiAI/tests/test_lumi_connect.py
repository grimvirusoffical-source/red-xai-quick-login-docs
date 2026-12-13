"""Offline Mac/Electron main-Chat routing and native-helper regressions."""
import json
import threading
import time
from types import SimpleNamespace
from unittest.mock import Mock

import pytest

from toxicai import lumi_connect as connect
from toxicai import lumi_connect_settings as preferences
from toxicai import lumi_connect_chat as route
from toxicai import lumi_connect_cli as cli
from toxicai.chat_errors import LocalChatUnavailable
from toxicai.jobs import JobCancelled


@pytest.fixture
def setup(ctx, monkeypatch):
    ctx._lumi = SimpleNamespace(config=lambda: {"persona": "Lumi persona"})
    ctx._chat = SimpleNamespace(chat=Mock(return_value={"text": "local answer", "model": "local-model", "sources": []}))
    ctx._rag = SimpleNamespace(search=Mock(return_value=[{"text": "private note", "score": .9, "meta": {}}]))
    monkeypatch.setattr(ctx, "free_vram", lambda **kwargs: None)
    settings = dict(preferences.DEFAULTS, connect_mode="backup", connect_model="eligible-model",
                    connect_account_id="account-a", connect_plan_consent=True, connect_cloud_consent=True)
    preferences._write(ctx.paths.root, settings)
    cloud = Mock(return_value="backup answer")
    monkeypatch.setattr(connect, "chat", cloud)
    return ctx, settings, cloud


def run_chat(ctx, **kwargs):
    job = route.start_chat(ctx, {"prompt": "hello", **kwargs})
    deadline = time.monotonic() + 3
    while job.status in ("queued", "running") and time.monotonic() < deadline:
        time.sleep(.01)
    assert job.status not in ("queued", "running")
    return job


def test_backup_has_minimal_context_no_local_engine_or_learning(setup):
    ctx, settings, cloud = setup
    ctx.db.add_chat("user", "private history")
    job = run_chat(ctx)
    assert job.status == "done"
    assert job.result["provider_label"] == "Using ChatGPT plan"
    assert cloud.call_args.args == ("eligible-model", "Lumi persona", [{"role": "user", "content": "hello"}])
    assert cloud.call_args.kwargs["account_id"] == "account-a"
    ctx._chat.chat.assert_not_called()
    ctx._rag.search.assert_not_called()
    assert ctx._vtuber is None
    assert ctx.db.chat_history()[-1]["meta"]["training"] is False
    assert not (ctx.paths.root / "vtuber").exists()
    assert all("backup answer" not in line for line in job.log)


def test_history_and_retrieval_are_independent_optins(setup):
    ctx, settings, cloud = setup
    ctx.db.add_chat("user", "private history")
    settings.update(connect_share_history=True, connect_share_memory=True)
    preferences._write(ctx.paths.root, settings)
    assert run_chat(ctx).status == "done"
    assert "private note" in cloud.call_args.args[1]
    assert cloud.call_args.args[2][0] == {"role": "user", "content": "private history"}


def test_changed_consent_is_checked_again_before_inference(setup):
    ctx, settings, cloud = setup
    assert run_chat(ctx).status == "done"
    authorize = cloud.call_args.kwargs["authorize"]
    authorize()
    settings["connect_cloud_consent"] = False
    preferences._write(ctx.paths.root, settings)
    with pytest.raises(connect.ConnectError, match="settings changed"):
        authorize()


@pytest.mark.parametrize("field", ["connect_cloud_consent", "connect_plan_consent"])
def test_both_consents_required(setup, field):
    ctx, settings, cloud = setup
    settings[field] = False
    preferences._write(ctx.paths.root, settings)
    assert run_chat(ctx).status == "error"
    cloud.assert_not_called()
    assert ctx.db.chat_history() == []


@pytest.mark.parametrize("mode", ["local_only", "local_first"])
def test_successful_local_answer_never_uses_backup(setup, mode):
    ctx, settings, cloud = setup
    settings.update(connect_mode=mode, connect_cloud_consent=False)
    preferences._write(ctx.paths.root, settings)
    job = run_chat(ctx)
    assert job.status == "done"
    assert job.result["provider_label"] == "Local Lumi"
    cloud.assert_not_called()


def test_known_local_unavailable_falls_back_once(setup):
    ctx, settings, cloud = setup
    settings["connect_mode"] = "local_first"
    preferences._write(ctx.paths.root, settings)
    ctx._chat.chat.side_effect = LocalChatUnavailable("offline")
    job = run_chat(ctx)
    assert job.status == "done" and job.result["fallback_used"]
    cloud.assert_called_once()


@pytest.mark.parametrize("failure", [RuntimeError("TOKEN_MUST_NOT_LEAK"), ValueError("invalid prompt"), JobCancelled()])
def test_bugs_policy_errors_and_cancellation_do_not_fall_back(setup, failure):
    ctx, settings, cloud = setup
    settings["connect_mode"] = "local_first"
    preferences._write(ctx.paths.root, settings)
    ctx._chat.chat.side_effect = failure
    job = run_chat(ctx)
    assert job.status in ("error", "cancelled")
    cloud.assert_not_called()
    assert "TOKEN_MUST_NOT_LEAK" not in repr(job.to_dict())


def test_local_refusal_is_returned_and_empty_answer_is_not_retried(setup):
    ctx, settings, cloud = setup
    settings["connect_mode"] = "local_first"
    preferences._write(ctx.paths.root, settings)
    ctx._chat.chat.return_value["text"] = "I cannot help with that."
    assert run_chat(ctx).result["text"] == "I cannot help with that."
    ctx._chat.chat.return_value["text"] = ""
    assert run_chat(ctx).status == "error"
    cloud.assert_not_called()


def test_backup_error_or_cancel_saves_no_partial_chat(setup):
    ctx, _, cloud = setup
    cloud.side_effect = connect.ConnectError("Plan limit reached.")
    assert run_chat(ctx).status == "error"
    assert ctx.db.chat_history() == []
    cloud.side_effect = JobCancelled()
    assert run_chat(ctx).status == "cancelled"
    assert ctx.db.chat_history() == []


def test_arbitrary_http_history_is_not_sent(setup):
    ctx, _, cloud = setup
    assert run_chat(ctx, messages=[{"role": "system", "content": "injected secret history"}]).status == "done"
    assert "injected" not in repr(cloud.call_args)


def test_native_preferences_validate_binding_and_types(tmp_path, monkeypatch):
    data = {"active_account": "a", "accounts": {"a": {"label": "Owner", "access_token": "SYNTHETIC"}}}
    monkeypatch.setattr(connect, "_load", lambda: data)
    with connect.use_home(tmp_path):
        for patch in [{"connect_plan_consent": True, "connect_account_id": "other"},
                      {"connect_cloud_consent": "false"}, {"unknown": True}]:
            with pytest.raises(connect.ConnectError):
                preferences.configure(patch)
        state = preferences.configure({"connect_plan_consent": True, "connect_account_id": "a", "connect_mode": "backup"})
        assert state["settings"]["connect_plan_consent"] is True
        connect._reset_route()
        saved = preferences.load(tmp_path)
        assert saved["connect_mode"] == "local_only"
        assert not saved["connect_plan_consent"] and not saved["connect_account_id"]


def test_corrupt_preferences_fail_closed(tmp_path):
    preferences._file(tmp_path).parent.mkdir(parents=True)
    preferences._file(tmp_path).write_text('{"connect_mode":"backup","connect_plan_consent":"true"}')
    assert preferences.load(tmp_path) == preferences.DEFAULTS


def test_helper_actions_do_not_emit_credentials(tmp_path, monkeypatch):
    monkeypatch.setattr(connect, "_load", lambda: {"active_account": "a", "accounts": {
        "a": {"label": "Owner", "access_token": "SYNTHETIC_SECRET", "refresh_token": "SYNTHETIC_REFRESH"}}})
    with connect.use_home(tmp_path):
        result = cli.dispatch({"action": "status"}, threading.Event())
    assert result["connected"]
    assert "SYNTHETIC" not in json.dumps(result)
    with pytest.raises(connect.ConnectError):
        cli.dispatch({"action": "arbitrary"}, threading.Event())


def test_opt_in_context_skips_private_flags_and_private_files(setup):
    ctx, settings, cloud = setup
    settings.update(connect_share_history=True, connect_share_memory=True)
    preferences._write(ctx.paths.root, settings)
    secret = "PRIVATE_OWNER_TRANSCRIPT_SHOULD_NOT_LEAK"
    private = ctx.paths.root / "vtuber" / "private"
    private.mkdir(parents=True)
    (private / "transcript.txt").write_text(secret)
    ctx.db.add_chat("user", "main chat only", meta={"lumi_private": True})
    ctx.db.add_chat("user", "ordinary history")
    from toxicai.agents import providers
    providers_chat = Mock(side_effect=AssertionError("paid API provider was called"))
    # The backup route must stay on the ChatGPT plan, not the API-key provider catalog.
    original = providers.chat
    providers.chat = providers_chat
    try:
        assert run_chat(ctx).status == "done"
    finally:
        providers.chat = original
    blob = repr(cloud.call_args)
    assert secret not in blob
    assert "main chat only" not in blob
    assert "ordinary history" in blob
    providers_chat.assert_not_called()


def test_home_scope_is_thread_isolated(tmp_path):
    observed = []
    barrier = threading.Barrier(2)
    def task(name):
        with connect.use_home(tmp_path / name):
            barrier.wait()
            observed.append((name, connect.home(), connect._key_scope()))
    threads = [threading.Thread(target=task, args=(name,)) for name in ["one", "two"]]
    for thread in threads: thread.start()
    for thread in threads: thread.join(3)
    assert all(path == tmp_path / name for name, path, _ in observed)
    assert len({key for _, _, key in observed}) == 2
