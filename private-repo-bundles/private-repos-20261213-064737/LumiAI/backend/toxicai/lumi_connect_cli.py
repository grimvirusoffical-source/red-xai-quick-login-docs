"""Native Electron helper. One JSON request/result; never expose tokens or OAuth URLs.

Authentication is deliberately absent from the HTTP API. The Electron main process
owns this pipe and only accepts IPC from its trusted local main frame.
"""
from __future__ import annotations

import argparse
import json
import sys
import threading

from . import lumi_connect as connect
from . import lumi_connect_settings as preferences


def dispatch(request: dict, cancelled: threading.Event) -> object:
    if not isinstance(request, dict):
        raise connect.ConnectError("Invalid native Lumi Connect request.")
    action = request.get("action")
    if action == "status":
        return preferences.public_status()
    if action == "configure":
        return preferences.configure(request.get("settings", {}))
    if action == "list_models":
        return connect.list_models(request.get("account_id"))
    if action == "sign_in":
        connect.sign_in(request.get("account_id") or None, cancel_event=cancelled)
    elif action == "select_account":
        connect.select_account(request.get("account_id", ""))
    elif action == "disconnect":
        result = connect.disconnect(request.get("account_id"))
        return preferences.public_status() | {k: v for k, v in result.items() if k == "warning"}
    else:
        raise connect.ConnectError("Unknown native Lumi Connect action.")
    return preferences.public_status()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--home", required=True)
    args = parser.parse_args()
    cancelled = threading.Event()
    try:
        line = sys.stdin.readline(32_769)
        if len(line) > 32_768:
            raise connect.ConnectError("Native Lumi Connect request is too large.")
        request = json.loads(line)

        def watch_cancel():
            # Closing the native pipe cancels sign-in as well as an explicit request.
            while True:
                line = sys.stdin.readline(1025)
                if not line:
                    cancelled.set()
                    return
                try:
                    if json.loads(line).get("cancel") is True:
                        cancelled.set()
                        return
                except (ValueError, AttributeError):
                    cancelled.set()
                    return

        if isinstance(request, dict) and request.get("action") == "sign_in":
            threading.Thread(target=watch_cancel, daemon=True).start()
        with connect.use_home(args.home):
            result = dispatch(request, cancelled)
        response = {"ok": True, "result": result}
    except connect.ConnectError as exc:
        response = {"ok": False, "error": str(exc)}
    except Exception:
        response = {"ok": False, "error": "Lumi Connect could not complete this native action. Try again."}
    print(json.dumps(response), flush=True)


if __name__ == "__main__":
    main()
