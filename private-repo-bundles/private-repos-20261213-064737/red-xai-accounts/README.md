# Red-XAI Accounts

One account database and one sign-up/sign-in flow for every Red-XAI LLC app (Rotten Apple, QuickLaunch, RedX,
Gendragoon): an OIDC provider (code + PKCE, rotating refresh tokens, JWKS), hosted sign-up/sign-in pages, a JSON
API for first-party quick sign-up, owner moderation across apps, and Go/JS clients.

- API contract: [docs/API.md](docs/API.md) (v1.1) · storage: [docs/SCHEMA.md](docs/SCHEMA.md) ·
  decisions: [docs/DECISIONS.md](docs/DECISIONS.md) · per-app guide: [docs/INTEGRATION.md](docs/INTEGRATION.md)
- Legal drafts (DRAFT — REQUIRES LAWYER REVIEW): [legal/TOS.md](legal/TOS.md), [legal/PRIVACY.md](legal/PRIVACY.md)

## Run locally

```sh
go run ./cmd/redxai-accounts --dev --store mem --offline-dns   # http://127.0.0.1:8080/signup
```

`--dev` logs emails (with links) instead of sending them, uses fake SMS and a fake Didit, and allows the
in-memory store. Production needs RedX and the env in [deploy/env.example](deploy/env.example):

```sh
REDXAI_ISSUER=https://accounts.example REDXAI_REDX_URL=… REDXAI_REDX_KEY=… REDXAI_DATA_KEY=… \
REDXAI_OWNER_EMAILS=… SUPPORT_EMAIL_PASSWORD=… go run ./cmd/redxai-accounts
```

Other commands: `new-data-key`, `app-secret <client_id>`, `rotate-signing-key`.

## Test

```sh
scripts/ci.sh   # gofmt, vet, all Go tests (rules boundaries, real redxd conformance, OIDC flow, headless Chrome e2e), JS client tests, secret scan
```

Layout: `cmd/redxai-accounts` (binary) · `internal/rules` (field rules) · `internal/accounts` (core) ·
`internal/oidc` (tokens) · `internal/server` (HTTP) · `internal/store` (RedX + mem) · `web/static` (hosted pages) ·
`client/go`, `client/js` · `internal/e2e` (CDP-driven Chrome tests).
