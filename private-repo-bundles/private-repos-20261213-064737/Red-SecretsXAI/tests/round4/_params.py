"""Gate vs smoke KDF parameters — JF 'no cheating in tests' rule.

Gate (default): production Argon2 (m=256 MiB, t=3, p=4) and PBKDF2 MIN_ITERS=200_000.
  Do not set RSX_ARGON2_*; even librsx_testhooks.so then uses rsx.h defaults.
  Prefer shipping core/build/librsx.so when both exist (no getenv hooks in binary).

Smoke (opt-in RSX_TEST_SMOKE=1): tiny Argon2 via TEST_HOOKS env for local iteration.
  Smoke does NOT count toward the release gate.

Usage:
    from _params import apply_argon2_env, lib_path, is_smoke, MIN_ITERS, PORT_ITERS
    apply_argon2_env()
    lib = CDLL(str(lib_path(HOOKS, SHIP)))
"""
from __future__ import annotations
import os
from pathlib import Path

is_smoke = os.environ.get("RSX_TEST_SMOKE", "").strip().lower() in ("1", "true", "yes")

ARGON2_M_KIB_SMOKE, ARGON2_T_SMOKE, ARGON2_P_SMOKE = 32, 1, 1
MIN_ITERS = 1 if is_smoke else 200_000
PORT_ITERS = MIN_ITERS
_ENV_KEYS = ("RSX_ARGON2_M_KIB", "RSX_ARGON2_T", "RSX_ARGON2_P")


def apply_argon2_env() -> None:
    if is_smoke:
        os.environ["RSX_ARGON2_M_KIB"] = str(ARGON2_M_KIB_SMOKE)
        os.environ["RSX_ARGON2_T"] = str(ARGON2_T_SMOKE)
        os.environ["RSX_ARGON2_P"] = str(ARGON2_P_SMOKE)
    else:
        for k in _ENV_KEYS:
            os.environ.pop(k, None)


def lib_path(hooks: Path, ship: Path) -> Path:
    if is_smoke and hooks.is_file():
        return hooks
    if ship.is_file():
        return ship
    if hooks.is_file():
        return hooks
    raise FileNotFoundError("no librsx.so (ship=%s hooks=%s)" % (ship, hooks))
