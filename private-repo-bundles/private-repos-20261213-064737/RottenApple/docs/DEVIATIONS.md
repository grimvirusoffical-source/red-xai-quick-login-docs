# Where this code differs from SPEC

Each item is a choice made to get a working, tested core; none is final.

* **Manifest JSON is "canonical" by our own rules, not RFC 8785.** Strict parser: unknown keys, duplicate keys and non-canonical bytes are rejected. It is stable for signing, but another implementation must follow `rarxai/manifest.go`, not RFC 8785.
* **No compression (no zstd).** The archive ("RAAR1") is stored uncompressed and deterministic.
* **No COSE, no X.509.** Certificates are our own JSON structure signed with Ed25519 (`rarxai/pki.go`). Real Apple/Windows code signing is untouched and out of scope.
* **No Unicode normalization of paths.** Only a case-fold collision check (two paths that differ by case are refused).
* **Service scan (SPEC §9.5 layer 1) is a string search** for quoted launcher method names. It catches honest mistakes. A developer who wants to evade it can. The real enforcement is layer 2 (signed manifest + server check) and, later, runtime enforcement in the launcher (not built).
* **Weekly seat limit** is a rolling 7-day log with a team cap of 2 plus a per-seat timestamp, not the fixed-window fields of SPEC §5.4/§7.4. Filling an empty slot is free; remove or replace counts as one change.
* **Owner sets unlock levels**; the admin fast-track in SPEC §9.2 is not wired. Level stats are passed in by the caller (no stats pipeline yet).
* **Raw IP addresses are never stored**, only salted hashes. So the moderation queue cannot display an IP, and the 90-day raw-IP retention in SPEC §5.5 is not implemented.
* **"Reduce a ban"** is not its own command: unban and re-ban, or use Modify on a pending approval.
* **Kick ends sessions only.** Ban also freezes API keys.
* **Recovery** is owner-approved and delayed, not email-link self-service; it needs a Notifier or it refuses. Owner recovery is offline only.
* **Profile tokens** use our own `ra_pat_` format with scopes, not OAuth/JWT.
* **Content flags** follow rarxai's list; `force18` flags (adult, gambling, hookup, ai-unfiltered, user-generated) force an 18+ rating.
* **Pre-scan** is string/hash/manifest checks, not antivirus; the hash deny-list ships empty.
* **Keychain** access shells out to `/usr/bin/security` with the secret on stdin (hex); not the Security framework. Untested on a real Mac.
* **MCP** is stdio only, newline-delimited JSON-RPC (initialize, ping, tools/list, tools/call); no resources or prompts.
* **New store routes for the launcher and extension:** `GET /v1/catalog/lookup?appId=` (public listing summary by app id) and `GET /v1/catalog/apps/{id}/download` (session-only, requires ownership; claims of free apps count as ownership). Not in SPEC's route list.
* **Payment retries:** a declined order burns its idempotency key (402 again on the same key); outages do not. SPEC does not say.
* **Deep links** are `rottenapple://install?app=&store=` and `rottenapple://open?app=`; the `store` origin must be the one the launcher is configured for, otherwise it is refused.
* **Launcher services socket** is a per-launch token + one connection + peer-PID check (Linux), not an OS-level sandbox. macOS peer check is written but untested.
* **Launcher UI** is the web UI's own vanilla ES modules served from a loopback server into a native webview shell (shells untested), not a separate native UI.
* **Extension** does not buy anything: it detects and opens the launcher. It was tested through a chrome.* shim, not installed.
* **Demo apps** are empty bundles signed with a TEST root; the launcher on Linux runs the bundle's executable directly because there is no macOS `open`.
* **Review receipts and status tickets are Ed25519-signed canonical JSON** (`rarxai/storesig.go`, domain-separated `RARXAI-RECEIPT-v1` / `RARXAI-STATUS-v1`), not COSE. The receipt is sent with the download (`X-RA-Receipt`, base64 JSON) and signed when the live build is served (from the approved version record), not stored at approval time. Seats and Mega-license state are not in the status ticket yet. A ticket older than the 7-day offline grace is reported (`StatusStale`) but does not yet stop paid apps from starting.
* **`--production` ra-core needs `--store-key`, and a `--production` launcher needs `--store-key`.** A development launcher with no pinned store key installs without receipts; a developer's own file (`install FILE`) installs unreviewed on a development launcher only.
* **Stub payments** now refuse a `Charge` with no idempotency key (previously accepted).
* **Own launcher and signing chain instead of Apple distribution.** Every package, including RedX and Gendragoon, is installed and verified by the Rotten Apple launcher against the pinned Rotten Apple root. Apple notarization is optional and only affects the first launch of the launcher binary (D2). RedX and Gendragoon are distributed as signed `.rarxai` packages through the store; their GitHub releases are a fallback link only.
* **RedX has no SQL.** Every reference to RXQL, `SELECT` or `/v1/sql` in earlier plans is replaced by **BoxQL** (`POST /v1/bx`, `POST /v1/db/{db}/bx`). BoxQL has aggregates with `Group` (no `Having`). The RedX version used and tested is **0.4.2** (release binaries); a build from source reports `0.1.0-dev`.
* **The manifest `data` block is optional in format 1.** An absent block means the app declares no database, so existing packages keep their exact signed bytes. New fields (`data`, `links`) are omitted when empty for the same reason. Apps that need RedX must declare it (docs/CONNECT.md).
* **`data.redx` is an L1 service** (joint design 6.2-a; D18).
* **No whole-store 18+ gate** (D4 resolved); SPEC §17 is updated accordingly.
* **The connect matrix covers Gendragoon, RedX and Rotten Apple only** (joint design §2.6/§2.7). Infected Nation is not part of it.
* **Legal texts are served verbatim.** The Terms and Privacy Notices in `legal/` are drafts with visible `DRAFT` and `[TBD by Josh]` markers. They are shown exactly as written in the store, the launcher and sign-up; nothing hides the markers. The acceptance version is `v1-` plus the first 12 hex digits of the SHA-256 of the text, so any edit requires re-acceptance.
* **Quote and listing routes are not Terms-gated.** People can look at prices and listings before accepting the Terms; claim, purchase, download and every signed-in action need the current acceptance.
* **The app data proxy restricts BoxQL.** `data.query` accepts only `{Get[]}` on the app's own file without `@>` follows; writes use `data.put` / `data.delete`. This is stricter than RedX itself, which also enforces the key's database and scope.
* **Email verification gates nothing yet.** Accounts can verify their email (`/v1/email/verify`), but no feature requires it. Testers recording test hours do not need it either (D21).
* **The free tester path (SPEC §13.4) is replaced, for now, by the 15-test-hour gate** (§13.3a, D21). The invite-only tester channel and the analytics gate are not built.
* **The user's "skip splash" setting only shortens the splash** (D22), because Josh's rule is that the Rotten Apple splash always plays unless the developer holds Mega.
