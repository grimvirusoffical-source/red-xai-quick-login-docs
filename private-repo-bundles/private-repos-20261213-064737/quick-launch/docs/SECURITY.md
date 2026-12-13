# QuickLaunch security notes

- **Secrets**: OS keychain where available (macOS Keychain, Windows Credential Manager, Secret
  Service). Otherwise an AES-256-GCM file vault (0600) whose key comes from a passphrase via argon2id
  (`QUICKLAUNCH_PASSPHRASE`, `secrets rekey`), or from a random device key file. Values are never
  logged, never written to config, never returned by the local service.
  `quicklaunch secrets get NAME` writes the raw value to stdout for piping, and warns on stderr when
  stdout is a terminal. `secrets run --env VAR=NAME -- CMD` hands a value to a child process only.
- **Local service**: binds 127.0.0.1 only and checks the Host header (DNS-rebinding defence). The UI
  token (`qlui_`) is in a 0600 `service.json` and reaches the page in the URL fragment. The desktop
  app gets it over a private stdout pipe. Extension tokens (`qlext_`) come from a one-time 6-digit
  code, are stored hashed, can be revoked, and have a narrower scope (no secrets, no submit).
  Extension origins are an allowlist: `chrome-extension://<id>` / `extension://<id>` only for
  QuickLaunch's pinned unpacked ID `jpfelfjjoioeellhnimbngnojeglaafl` (public key in
  `extensions/scripts/chromium-key.pub.b64`; no private key exists) and the IDs added with
  `quicklaunch config extension-ids add` or `QUICKLAUNCH_EXTENSION_IDS`. Firefox gives each install
  a random `moz-extension://` origin, so such an origin may only call `/api/pair` (which needs the
  one-time code shown in the UI) and is pinned after pairing; `quicklaunch config firefox deny`
  disables it. Any other origin gets 403 and no CORS headers.
  The UI has a strict CSP.
- **Desktop**: context isolation, sandbox, no Node in the page. One preload bridge (theme only).
  Navigation is locked to the local engine; links open in the real browser. Chromium's profile is
  kept apart from QuickLaunch's data folder.
- **Extensions**: no remote code. CSP `script-src 'self'`. No `innerHTML` with network data. The
  store token lives only in `storage.session`. Host access to a store is requested at runtime for
  that origin only.
- **Uploads** are signed with a team-registered device key (Ed25519), as ra-core requires.
- **Test records** are signed per device. ra-core's server-clock sessions are what counts.
- **Repo hygiene**: `scripts/secret-scan.sh` (patterns, plus a hash comparison against the local store)
  runs before every push. Binaries, `go.work`, `service.json` and dev-store credentials are gitignored.
