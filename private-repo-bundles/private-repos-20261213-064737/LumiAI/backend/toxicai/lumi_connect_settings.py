"""Non-secret, native-only Lumi Connect preferences, separate from training settings."""
from __future__ import annotations

import json
import os
import uuid
from pathlib import Path

DEFAULTS = {
    "connect_mode": "local_only", "connect_model": "", "connect_account_id": "",
    "connect_plan_consent": False, "connect_cloud_consent": False,
    "connect_share_memory": False, "connect_share_history": False,
}


def _file(home) -> Path:
    return Path(home) / "lumi-connect" / "settings.json"


def load(home) -> dict:
    try:
        data = json.loads(_file(home).read_text("utf-8"))
        return _validate(data)
    except (OSError, ValueError, TypeError):
        return dict(DEFAULTS)  # Corrupt/unknown settings must never enable cloud use.


def _validate(patch) -> dict:
    if not isinstance(patch, dict) or set(patch) - set(DEFAULTS):
        raise ValueError("Unknown Lumi Connect setting.")
    result = dict(DEFAULTS) | patch
    if result["connect_mode"] not in ("local_only", "local_first", "backup"):
        raise ValueError("Choose a valid Lumi Connect route.")
    for key in ("connect_model", "connect_account_id"):
        if not isinstance(result[key], str) or len(result[key]) > 200:
            raise ValueError("Invalid Lumi Connect account or model.")
    for key, default in DEFAULTS.items():
        if isinstance(default, bool) and not isinstance(result[key], bool):
            raise ValueError("Lumi Connect consent choices must be true or false.")
    return result


def _write(home, data):
    path = _file(home)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name("settings." + uuid.uuid4().hex + ".tmp")
    try:
        temporary.write_text(json.dumps(data, indent=2) + "\n", "utf-8")
        os.replace(temporary, path)
    finally:
        temporary.unlink(missing_ok=True)


def reset_route(home):
    data = load(home)
    data.update(connect_mode="local_only", connect_model="", connect_account_id="", connect_plan_consent=False)
    _write(home, data)


def public_status() -> dict:
    from . import lumi_connect as connect
    with connect._locked():
        return connect._status(connect._load()) | {"settings": load(connect.home())}


def configure(patch) -> dict:
    from . import lumi_connect as connect
    with connect._locked():
        data = connect._load()
        try:
            # Validate the patch independently before merging, including unknown fields.
            _validate(patch)
            settings = _validate(load(connect.home()) | patch)
        except (ValueError, TypeError) as exc:
            raise connect.ConnectError(str(exc)) from None
        identity = data.get("active_account", "")
        if settings["connect_plan_consent"]:
            if not identity or settings["connect_account_id"] != identity or not connect._status(data)["connected"]:
                raise connect.ConnectError("Choose a connected account and confirm plan usage again.")
        else:
            settings["connect_account_id"] = ""
        _write(connect.home(), settings)
        return connect._status(data) | {"settings": settings}
