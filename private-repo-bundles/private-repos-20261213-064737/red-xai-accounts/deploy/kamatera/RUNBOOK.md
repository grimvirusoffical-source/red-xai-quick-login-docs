# Kamatera VPS runbook — Red-XAI Accounts + Rotten Apple store API

No secret values are in this file. Secrets live only on the server in root-owned 0600 files (listed below).

## Server
- Kamatera VPS **78.138.0.114**, hostname `red-xai-host`, **Ubuntu 26.04.1 LTS** (kernel 7.0), 8 vCPU, 15 GiB RAM, 99 GB disk.
- SSH: `root@78.138.0.114` with key `~/.ssh/kamatera_redxai` (box alias `ssh kam`). **Password login is off**
  (`PasswordAuthentication no`, `PermitRootLogin prohibit-password`; edited in /etc/ssh/sshd_config, backup
  `sshd_config.bak.*`, plus /etc/ssh/sshd_config.d/00-hardening.conf). The Kamatera root password no longer opens SSH;
  Kamatera's web console still works as the break-glass path.
- Firewall: ufw default deny incoming; allow 22/tcp, 80/tcp, 443/tcp only. fail2ban `sshd` jail (5 tries → 1 h ban).
- Updates: fully upgraded on 2026-10-19; unattended-upgrades enabled (security updates daily).
- Public listeners: only sshd :22 and Caddy :80/:443 (HTTP/3 off, so no UDP). Everything else is loopback.

## What runs (systemd)
| Unit | User | Listens | Binary / config |
|---|---|---|---|
| `redxd` | redx | 127.0.0.1:7777 | /opt/redxai/bin/redxd (RedX v0.4.3-12-g7230694, from redx-public), /etc/redx/redx.toml, data /var/lib/redx |
| `redxai-accounts` | redxai | 127.0.0.1:8080 | /opt/redxai/bin/redxai-accounts (red-xai-accounts main f8e4e58, which includes the deploy-kamatera merge 3993d9d; deployed 2026-10-19 17:07 UTC), env /etc/redxai-accounts/accounts.env |
| `ra-core` | racore | 127.0.0.1:8443 | /opt/redxai/bin/ra-core (RottenApple main c5ea65e, paid review $10, deployed 2026-10-19 19:25 UTC; previous binary /root/stage/ra-core.prev-403b397), env /etc/ra-core/ra-core.env, keys /etc/ra-core/{secrets.json,store.key} |
| `caddy` | caddy | :80, :443 | /etc/caddy/Caddyfile (Caddy 2.11.7 from the official repo), Let's Encrypt certs auto-renew |
| `redx-backup.timer` | root | — | nightly 03:30 UTC → /opt/redxai/bin/redx-backup.sh |

Public URLs:
- **https://accounts.rottenapplestore.org** → Red-XAI Accounts (OIDC issuer). Discovery `/.well-known/openid-configuration`, JWKS `/oauth2/jwks`, health `/healthz`.
- **https://api.rottenapplestore.org** → ra-core (`--production --stripe --stripe-live --ui`). Also the store's `--public-url` for now (see Configuration). Health `/healthz`, `/v1/config`, checkout page `/billing/checkout?plan=spore`.

### Storage
- Both services store in **RedX** on this server (one local redxd host, loopback only):
  - DB `redxai_accounts` — the Red-XAI Accounts database (as specified: accounts DB in RedX). Key: write scope, this DB only.
  - DB `ra` — Rotten Apple store. Key: write scope, this DB only (verified: each key gets 403 on the other DB).
  - An **admin** key (all DBs) exists only in /etc/redx/backup.env for backups/ops.
- RedX keys were created offline (`redx key create --offline`) and written straight into the env files; bootstrap is off.

### Secrets on the server (root:root 0600)
- /etc/redxai-accounts/accounts.env — REDXAI_REDX_KEY, REDXAI_DATA_KEY (AES-256; encrypts TOTP secrets, phones, OIDC signing keys), SUPPORT_EMAIL_PASSWORD, TWILIO_AUTH_TOKEN (+ non-secret config). Template: deploy/kamatera/accounts.env.example.
- /etc/ra-core/ra-core.env — RA_REDX_KEY, SUPPORT_EMAIL_PASSWORD, STRIPE_SECRET_KEY (live), STRIPE_PUBLISHABLE_KEY (live), STRIPE_WEBHOOK_SECRET (whsec_ of endpoint we_1USKBoCtNDGcw0e6kTJLie10), STRIPE_PORTAL_CONFIG (not secret). Template: ra-core.env.example. Pre-Stripe copy: /root/stage/ra-core.env.bak-prestripe.
- /etc/ra-core/secrets.json (sealing key + IP salt, `ra-core keygen`), /etc/ra-core/store.key (`ra-core store-keygen`). Copied at each start into /run/ra-core (tmpfs, 0700, racore-owned 0600) because ra-core refuses group-readable key files.
- /etc/redx/backup.env — REDX_KEY (admin).
- Store signing **public** key (for launchers' `--store-key`): in /etc/ra-core/store.pub.txt —
  `b596fafa7a639598f371a897b151c9de6018c38e323024fc759b216d4b6ae9d1`.
- **Live Stripe keys are on the server** (ra-core.env only; Red-XAI LLC acct_1USFf5CtNDGcw0e6). No Didit key.
- `/root/stage/env-set.py FILE` (source: deploy/kamatera/env-set.py) sets KEY=VALUE lines read from stdin in a 0600 env file (atomic, prints key names only). Use it for every secret: `printf 'K=%s\n' "$V" | ssh kam /root/stage/env-set.py /etc/ra-core/ra-core.env`.

### Configuration in force
- Accounts: production (`dev=false`), issuer https://accounts.rottenapplestore.org, behind proxy (REDXAI_TRUST_PROXY=1; Caddy overwrites X-Forwarded-For).
  Owners: grimvirusoffical@gmail.com, support@infected-nation.com (identical access, 2FA required).
  Clients: rotten-apple, rotten-apple-backend (confidential), quicklaunch (deploy/kamatera/apps.json), gendragoon + gendragoon-backend (built in; Gendragoon ToS gendragoon-tos-2026-10-19 at /etc/redxai-accounts/GENDRAGOON_TOS.md). `redx` client is not seeded until REDXAI_REDX_ADVERTISE is set.
  Minimum age 13 on every app (`/v1/rules` minAge 13; under-13 sign-up → 403 under_min_age).
  SMS 2FA: TWILIO_AUTH_TOKEN set, **no sender** → provider `UNAVAILABLE`: choosing phone 2FA returns `503 sms_unavailable` ("choose an authenticator app"); no account is created and no code is logged. Authenticator-app 2FA works.
  Didit: not configured → 18+ verification unavailable.
  Email: Gmail SMTP as support@infected-nation.com (port 587 is reachable from this VPS).
- ra-core: `--production` (test roots/stub payments/demo ID refused), store key set, `--ui`, SMTP smtp.gmail.com:587,
  notify outbox /var/lib/ra-core/outbox (owner-approved recovery), client IP from X-Forwarded-For.
  **Stripe LIVE** since 2026-10-19 17:17 UTC (`--stripe --stripe-live --production`; Josh's go-ahead to push to production, payments not yet tested with a real purchase).
  `/v1/billing/plans` → `enabled:true`, mode live, all nine on sale at the Stripe prices (spore $5/mo, blight $25/mo, music $15/mo, Quick Post Silver $20/mo, Gold $30/mo, bundle $249/yr, regular licence $40/yr, Mega $100/yr, paid review $10 once — Stripe price price_1USMARCtNDGcw0e69oHw2Ut5, lookup key ra_paid_review_once; the old $50 price price_1USGkHCtNDGcw0e6Y3xGYNk5 is archived).
  Customer portal: STRIPE_PORTAL_CONFIG=bpc_1USGb8CtNDGcw0e6qVqc0RYv, returns to /#/account.
  `--public-url https://api.rottenapplestore.org` (was https://rottenapplestore.org): Stripe's return_url, the portal return and 2FA setup links are built from it, and the apex does not answer yet (the main website is another bot's job; its OIDC callback is already registered). Switch back once the website serves /billing/return and /#/account.
  No developer-CA `--root` is configured yet (production refuses test roots), so signed uploads can't be verified until a production root exists.

## Operations
```sh
ssh kam
systemctl status redxd redxai-accounts ra-core caddy
journalctl -u redxai-accounts -f        # services never log secrets
/opt/redxai/bin/smoke-test.sh           # public HTTPS smoke test (creates no accounts)
```
- Confidential client secret (once): `set -a; . /etc/redxai-accounts/accounts.env; set +a; runuser -u redxai --preserve-environment -- /opt/redxai/bin/redxai-accounts app-secret gendragoon-backend` (untested here; prints the secret once — put it straight into the app's secret manager).
- Change env: edit the 0600 file, `systemctl restart <unit>`.
- Upgrade a binary: build on the box (`CGO_ENABLED=0 go build -trimpath`), `scp` to /root/stage, `install -m 755` into /opt/redxai/bin, restart, run the smoke test.

### Backups (nightly local snapshot)
- `redx-backup.timer` 03:30 UTC → `/var/backups/redxai/redx-<ts>.tgz` (online RedX snapshot of every DB + key hashes) and
  `config-<ts>.tgz` (/etc/redx, /etc/redxai-accounts, /etc/ra-core, Caddyfile — contains the secrets above, root 0600). 14 days kept.
- Run now: `systemctl start redx-backup.service`. First run verified 2026-10-19.
- Restore: `systemctl stop redxai-accounts ra-core redxd; runuser -u redx -- /opt/redxai/bin/redx restore FILE --data-dir /var/lib/redx --force; systemctl start redxd redxai-accounts ra-core`.
- These are on the same disk. TODO: copy off-box (e.g. Kamatera snapshot/backup add-on or an S3 bucket).

## DNS (GoDaddy, rottenapplestore.org)
Set via the GoDaddy API (PUT /v1/domains/rottenapplestore.org/records/A/{name}):
- `api` A 78.138.0.114 TTL 600
- `accounts` A 78.138.0.114 TTL 600
Untouched: `@` (GoDaddy parking), `www` CNAME @, NS, `_domainconnect`, `_dmarc` — the main website is another bot's job.

## Stripe — LIVE
Done 2026-10-19 (no charge, customer, subscription or Checkout Session was created while going live):
1. Webhook endpoint **we_1USKBoCtNDGcw0e6kTJLie10** (live, enabled) → https://api.rottenapplestore.org/v1/webhooks/stripe, 13 events:
   checkout.session.completed, checkout.session.async_payment_succeeded, checkout.session.async_payment_failed, checkout.session.expired,
   charge.refunded, customer.subscription.created/updated/deleted/paused/resumed, invoice.paid, invoice.payment_succeeded, invoice.payment_failed.
   Created from the box with the key from env (curl -K - so the key is not in argv); the response's whsec_ went through a pipe straight into
   ra-core.env as STRIPE_WEBHOOK_SECRET, never printed. To rotate: Dashboard → Webhooks → endpoint → Roll secret, then pipe the new one with env-set.py and restart.
   The **Connect** endpoint (account.updated, connect=true) was **not** created: ra-core verifies one signing secret. Owner payouts' account
   updates need either a second secret in ra-core or the same events on this endpoint; decide before using Connect payouts.
2. STRIPE_SECRET_KEY / STRIPE_PUBLISHABLE_KEY (live) and STRIPE_PORTAL_CONFIG piped into ra-core.env with env-set.py.
3. `--stripe --stripe-live` added to ExecStart in /etc/systemd/system/ra-core.service (backup /root/stage/ra-core.service.bak-prestripe); daemon-reload, restart. Log: `Stripe: live mode`.
4. Verified: `/v1/billing/plans` enabled/live with the prices above (5 repeated checks); `/billing/checkout?plan=spore` serves the Stripe-only CSP,
   signed-out POST /v1/billing/checkout → 401 and the page goes to `/#/signin?next=/billing/checkout?plan=spore`; a live Payment Element
   (deferred intent, publishable key only) renders on that origin; webhook with a bad signature → 400 `bad_signature`, without one → 400; smoke test 16/16.
   Stripe shows 0 checkout sessions, customers, subscriptions and charges created since 17:00 UTC.

**Still to do:** one refund-tested live purchase with Josh (sign in, buy Spore, check the webhook grants it, refund in Stripe, check it is revoked).

**Turn Stripe off again:** remove `--stripe --stripe-live` from ExecStart, daemon-reload, restart (keys can stay; without --stripe they are unused); disable the endpoint in the Dashboard.

## Still needed from Josh
- **Twilio sender**: TWILIO_FROM_NUMBER (E.164) or TWILIO_MESSAGING_SERVICE_SID → add to accounts.env, restart; phone 2FA turns on.
- A refund-tested live purchase (see Stripe — LIVE).
- **Didit** workflow id (+ key into accounts.env) for 18+ checks.
- ra-core owner account: `ra-core owner-init` needs the owner password on stdin (Josh types it); not done.
- RedX console URL (REDXAI_REDX_ADVERTISE) to seed the `redx` OIDC client.
- Off-box backup target.
- Rotate: the Kamatera root password was in env during setup (password SSH is now off anyway); GoDaddy key pasted in chat.
