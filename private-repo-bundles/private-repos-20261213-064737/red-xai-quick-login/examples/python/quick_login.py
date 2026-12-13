"""Public Red-XAI Quick Login PKCE example, no dependencies.

RXQL_CLIENT_ID=my-app python3 quick_login.py
Confidential backend-only clients may set RXQL_CLIENT_KEY in a server secret store.
Never ship a confidential key in an app, website, CLI distribution or mobile bundle.
"""
import base64
import hashlib
import json
import os
import secrets
import time
import urllib.error
import urllib.parse
import urllib.request
import webbrowser

ORIGIN = "https://red-xai.com"
ROOT = ORIGIN + "/redxai-connect/"
CLIENT_ID = os.environ.get("RXQL_CLIENT_ID", "vortex")
API_KEY = os.environ.get("RXQL_CLIENT_KEY", "")


def post(route, body):
    headers = {"Accept": "application/json", "Content-Type": "application/json"}
    if API_KEY:
        headers["X-RedXAI-Client-Key"] = API_KEY
    req = urllib.request.Request(
        ROOT + route,
        data=json.dumps(body).encode("utf-8"),
        headers=headers,
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            return resp.status, json.load(resp)
    except urllib.error.HTTPError as exc:
        try:
            details = json.loads(exc.read(32768))
        except (json.JSONDecodeError, ValueError):
            details = {}
        if exc.code in (428, 429):
            return exc.code, details
        raise RuntimeError("Quick Login " + route + ": " + str(details.get("error", exc.code))) from exc


def main():
    verifier = secrets.token_urlsafe(32)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip("=")
    code, job = post("start", {
        "client_id": CLIENT_ID,
        "code_challenge": challenge,
        "code_challenge_method": "S256",
    })
    if code != 200:
        raise RuntimeError("Could not start approval")
    url = urllib.parse.urlsplit(job["verification_uri"])
    if url.scheme != "https" or url.netloc != "red-xai.com" or url.path not in (
        "/redxai-connect", "/redxai-connect/", "/redxai-connectx",
    ) or not url.fragment.startswith("request=") or len(url.fragment) != 51:
        raise RuntimeError("Unsafe approval link")
    print("Compare this code in your browser:", job["user_code"])
    if not webbrowser.open(job["verification_uri"]):
        print("Open this link manually:", job["verification_uri"])
    deadline = time.monotonic() + min(300, job["expires_in"])
    delay = max(2, min(10, job.get("interval", 3)))
    while time.monotonic() < deadline:
        time.sleep(delay)
        status, result = post("token", {
            "client_id": CLIENT_ID,
            "device_code": job["device_code"],
            "code_verifier": verifier,
        })
        if status in (428, 429):
            if status == 429:
                delay = min(10, delay + 1)
            continue
        if result.get("client_id") != CLIENT_ID or result.get("issuer") != ORIGIN:
            raise RuntimeError("Invalid account audience")
        if result.get("user", {}).get("email_verified") is not True:
            raise RuntimeError("Unverified account")
        print("Connected Red-XAI account:", result["user"]["sub"])
        print("Application scope:", result["scope"])
        print("Remember device:", result.get("remember_device", True))
        # Do not print or store access/refresh tokens in this example.
        # Production apps should persist rotating refresh only when remember_device=True.
        return
    raise TimeoutError("Approval expired")


if __name__ == "__main__":
    main()
