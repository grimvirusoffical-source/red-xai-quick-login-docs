# Gate vs smoke (stress-owned round4)

- **Gate (default):** unset `RSX_TEST_SMOKE`. Production Argon2 + MIN_ITERS=200000. Uses `tests/round4/_params.py`.
- **Smoke:** `RSX_TEST_SMOKE=1` enables tiny Argon2 via TEST_HOOKS. Does **not** count toward the release gate.
