# Red-XAI Accounts: decisions

Decisions taken while building the service, newest last. "Josh" = decided by Josh; the rest are engineering
calls made autonomously and can be revisited.

## Storage
1. **Production store is RedX only** (Josh): a dedicated DB (`REDXAI_REDX_DB`, default `redxai_accounts`) via the
   RedX host REST API with a scoped service key from `REDXAI_REDX_KEY` (never printed; scrubbed from errors;
   `String()` omits it). The in-memory store exists for tests and `--dev` only; the binary refuses `--store mem`
   without `--dev`. No SQL/SQLite anywhere (no extra dependency; production is RedX).
2. The RedX Go SDK is not fetchable as a module (nested `sdk/go`, no tag), so its Box-text decoder is vendored into
   `internal/store/boxtext.go` instead of a `replace` directive; the module builds standalone.
3. One RedX file per kind (`rxa-<kind>.red-xai.db`); record id = first 52 bits of SHA-256(key) with the key stored
   in the record to detect collisions (collision → not found, write refused).
4. One process per DB: uniqueness and counters use an in-process mutex. Run a single instance (or add RedX-side
   locking before scaling out).

## Rules
5. Username max 32 (spec gave only a minimum). No leading/trailing `_ - .` (Gendragoon request 1).
6. Passwords may contain only letters, digits and the documented safe set; anything else is `password_chars`, so
   every client can show the same hint.
7. DOB stored as ISO date only; age is always computed. DOB validation range stays 0–100.
8. **No under-13 accounts on any app** (Josh). Central minimum 13 enforced on sign-up, login, authorize, the session
   grant and import; apps may raise it (`minAge`), never lower it (`min_age_too_low`). Parental consent dropped.
9. Email uniqueness by canonical form (Gmail dot/+tag/googlemail folding, Gendragoon request 2); the address is
   stored and mailed as typed. A temporary DNS failure is `email_unverifiable` with **503** so clients retry
   (request 3). No SMTP probing; only MX / A / AAAA lookups (null MX refused). The disposable list is embedded.
10. Email ownership is proved by a link (`/verify-email#token=`); tokens ride in URL fragments so they never reach
    server logs or Referer headers.

## Sign-in, 2FA, sessions
11. 2FA choices: app TOTP (RFC 6238, ±1 step, replay protection), phone (Twilio Messages API when
    `TWILIO_AUTH_TOKEN` is set, account SID defaults to Red-XAI's `AC95aa…018d`, sender `TWILIO_FROM_NUMBER` (alias `TWILIO_FROM`) or
    `TWILIO_MESSAGING_SERVICE_SID`; otherwise a fake that sends nothing), "Red-XAI Auth — Coming soon" (shown,
    refused), or none with an explicit risk acknowledgement. Developers and owners cannot turn 2FA off.
12. SMS resend limits: one per 30 s and 5 per hour per account, 20 per hour per IP. The 30 s cooldown applies to
    resends only, so a login right after sign-up still gets its code.
13. `amr` pinned to RFC 8176: `pwd`, plus `otp` (TOTP) or `sms` (phone). Sign-up sessions are `pwd` only.
14. Hosted pages use an HttpOnly SameSite=Lax cookie; cookie writes need `Origin` = issuer (CSRF). Apps use bearer
    session tokens. `Referrer-Policy: same-origin` (not `no-referrer`, which makes Chrome send `Origin: null` on
    same-origin POSTs and broke the CSRF check).
15. Lockout: 10 failures in 15 min → 15 min lock; unknown logins take the same time (dummy hash).
16. `X-RedXAI-Client-IP` is trusted only from confidential clients that authenticate with their secret on that
    request; otherwise ignored (RedX request 3).

## OIDC
17. ES256 JWTs; keys in the store with the private part sealed under the data key; JWKS keeps old keys.
18. PKCE S256 required for every client, including confidential ones.
19. Every code exchange returns a rotating refresh token; reuse revokes the family (Gendragoon).
20. Loopback redirect URIs registered without a port match any port (RFC 8252; Gendragoon request 4). Everything
    else matches exactly.
21. Access tokens carry `auth_time`, `amr`, profile/email claims and `app_tos_version` (request 5); ID tokens
    carry `email`, `email_verified`, `preferred_username` when the scopes are requested (RedX request 2).
22. `urn:red-xai:grant-type:session` (request 7): first-party clients only, session from the same app, ≤10 min
    old, nothing pending, once.
23. `owner` scope (RedX request 6): only for owner emails with verified email, active 2FA and `amr` otp/sms;
    silently dropped otherwise; re-checked on refresh and on every use; every use audit-logged before serving.

## Owners and moderation
24. Owners come only from `REDXAI_OWNER_EMAILS` (Josh). Both configured owners (Josh's address and
    support@infected-nation.com) have identical full access (Josh). Owner = listed email + verified + 2FA used in
    the session. Owners cannot be kicked/banned/terminated through the API.
25. Every owner read is audit-logged before data is returned, tagged `<id> <email>`; if the log write fails the
    read fails. The audit log is hash-chained and verifiable (`/v1/owner/audit/verify`).
26. Cross-app enforcement: an event feed (`/v1/apps/events`, cursor + `hasMore`) plus immediate refresh-token
    revocation; access tokens expire within 10 min and userinfo fails at once.
27. Self-deletion frees the email; termination blocks its canonical form.
28. Owner import (Gendragoon request 8): 2FA-gated owner endpoint, same rules incl. 13+, each row audited,
    imported accounts have no password until a reset (which verifies the email).

## Apps
29. Per-app terms (`tosVersion/tosText` on the app, request 6) are shown after the central terms in the same
    scroll box and recorded per app; a version change re-asks at the next sign-in in that app.
30. Seeded clients: `redx` (confidential, `<REDXAI_REDX_ADVERTISE>/v1/auth/callback`), `gendragoon` (public, per
    the Gendragoon doc; extension/web URIs from env because their ids are not known yet), `gendragoon-backend`
    (confidential). RedX is treated as confidential because its callback is server-side and it needs IP
    forwarding; tell RedX Dev if it is a public client instead.
31. `/v1/rules` exposes `minAge` (RedX request 4); `appMinAge` kept as a deprecated alias.

## Gendragoon contract requests (all accepted)
1 username_edges · 2 Gmail folding · 3 email_unverifiable · 4 loopback any port · 5 auth_time/amr/app_tos_version
in access tokens · 6 per-app ToS · 7 session grant · 8 owner import. None conflicted with the spec. Their
"pending: password_reset" for imports is implemented as "no password until reset" (login says
`bad_credentials` until then).

## RedX contract requests (all accepted)
1 amr RFC 8176 · 2 email/email_verified/preferred_username in ID token + userinfo · 3 `X-RedXAI-Client-IP` from
authenticated confidential clients · 4 `/v1/rules` `minAge` · 5 signup SMS resend + Twilio · 6 `owner` scope ·
7 events shape · 8 seeded `redx` client.

## Legal and email
32. ToS and Privacy drafts in `legal/` are marked "DRAFT — REQUIRES LAWYER REVIEW", owned by Red-XAI LLC, list
    support@infected-nation.com and https://discord.gg/8ESRPHcu2; versions come from the file header.
33. Mail is sent from support@infected-nation.com with `SUPPORT_EMAIL_PASSWORD` from env only. No email was sent
    while building (the one allowed test email to support@ was not sent without Josh's explicit go-ahead).
34. Didit: adult status needs both Didit's decision and the DOB to say 18+; webhook accepts `X-Signature` (HMAC of
    the raw body, `X-Timestamp` within 5 min).

## v1.1.1 fixes (Gendragoon live test)
35. Served terms have HTML comments stripped (sources may carry `<!-- Draft … -->` notes); the stored text and
    the version are unchanged.
36. `/v1/tos/read` requires `appVersion` when the app has its own terms (400 `tos_app_version_required`), so a
    client cannot record an agreement without having shown the app's terms.
37. The RFC 2606 example domains moved off the embedded disposable list into a production-only rule
    (`Config.Production`, on unless `--dev`), so dev and test sign-ups can use them.
38. `TWILIO_FROM_NUMBER` is the canonical sender variable; `TWILIO_FROM` stays as an alias.
39. `--dev` always uses the fake SMS provider, even when Twilio env is present, so local runs and CI never send
    real texts. The only real-SMS test is `go test ./internal/sms -run Live` with `TWILIO_TEST_TO` set. Outside
    `--dev`, a set `TWILIO_AUTH_TOKEN` without `TWILIO_FROM_NUMBER`/`TWILIO_MESSAGING_SERVICE_SID` stops startup.
