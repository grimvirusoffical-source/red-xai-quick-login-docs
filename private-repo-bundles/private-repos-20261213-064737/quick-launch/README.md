# QuickLaunch (branch `quicklaunch-v1`)

QuickLaunch is the developer tool for **Rotten Apple** (Josh's own app store, not Apple's App Store).
It checks and packs a macOS `.app` into a signed `.rarxai`, uploads it from a registered device,
pushes the listing and submits for review on one of three paths. It also records tester sessions,
shows progress toward 15 test hours, and connects RedX and Gendragoon. Secrets live in an encrypted
local store.

| Part | Where | What it is |
|---|---|---|
| Engine + CLI | `cmd/quicklaunch`, `internal/*` (Go) | `quicklaunch` command. Reuses ra-core (`replace rottenapple => ../rotten-apple`) |
| Local service + web UI | `internal/service` | `quicklaunch serve`: 127.0.0.1:47821 only, token-gated, strict CSP, embedded UI |
| Desktop app | `desktop/` (Electron) | macOS (arm64, x64), Windows x64, Linux x64. Starts the engine and shows the UI |
| Browser extensions | `extensions/` | One MV3 package for Chrome, Edge and Opera, plus a Firefox MV3 package with gecko settings |
| Branding | `branding/` | Robot icon (blue, purple, black). PNG 16–1024, `.ico`, `.icns`, SVG |

**Review paths** (the store decides; QuickLaunch shows and follows them):
1. **Mega licence**: straight to review, decision within 3 days. Custom or skipped launcher splash.
2. **Paid review, $10**: 3-day review, skips the test hours. Needs a session sign-in and a fresh 2FA code.
   The dev store's payment is **FAKE MONEY** and is labelled as such everywhere.
3. **Free**: wait until **15 test hours** are recorded by invited testers. Limits: 4 h per session,
   5 h per Red-XAI Account and per device, so at least 3 testers. Your own team does not count.
   Admins and owners (staff) are exempt.

## Quick start

```sh
# needs Go 1.22+, ../rotten-apple and ../redx (RedX 0.4.3+, tested at 1844c23) next to this repo
go build -o bin/quicklaunch ./cmd/quicklaunch
bin/quicklaunch dev-store &            # FAKE local store: real ra-core in memory, fake money
bin/quicklaunch serve --open           # web UI (or run the desktop app)
bin/quicklaunch help
```

Pipe a secret into another program's environment:

```sh
DIDIT_API_KEY="$(quicklaunch secrets get Didit_Primary_API)" some-command   # raw value on stdout
quicklaunch secrets run --env DIDIT_API_KEY=Didit_Primary_API -- some-command  # never touches a shell variable
quicklaunch secrets get Didit_Primary_API --info                           # length + hash prefix only
```

On a terminal, `secrets get` prints a warning on stderr before the value.

Accounts, Secrets & Variables for your tools and for AI clients (token-gated MCP and REST on localhost):

```sh
printf %s "$VALUE" | quicklaunch env set OPENAI_API_KEY -     # value on stdin, never an argument
quicklaunch env list                                          # masked
quicklaunch env copy OPENAI_API_KEY --clear 30                # clipboard, cleared after 30 s
quicklaunch tokens create cursor --scope read --expires 30d   # shown once; give it to the AI client
quicklaunch mcp                                               # stdio MCP server (QUICKLAUNCH_API_TOKEN)
```

Setup for Cursor, Claude Desktop and other MCP clients: [docs/AI_CONNECT.md](docs/AI_CONNECT.md).

Tests: `scripts/ci.sh` runs everything: Go race tests (including the ra-core e2e and the RedX host),
the CLI, ASV, Android and RedX (a real `redxd`) end-to-end scripts, the real-Chrome extension tests,
the Firefox lint, the desktop smoke test and a secret scan.
Status, limitations and what is mocked are in [docs/STATUS.md](docs/STATUS.md). See also
[docs/STORE_CONTRACT.md](docs/STORE_CONTRACT.md) and [docs/SECURITY.md](docs/SECURITY.md).
Names (Red-XAI Accounts vs saved logins, publisher): [docs/NAMING.md](docs/NAMING.md). Paid install price and
Core Purchases products (planned, not built): [docs/STORE_PRICING.md](docs/STORE_PRICING.md).
QuickLaunch is developed and maintained by Red-XAI LLC. © Red-XAI LLC. All rights reserved. (`quicklaunch about`)
macOS signing (ad-hoc here, Developer ID + notarisation on a Mac): [docs/MAC_SIGNING.md](docs/MAC_SIGNING.md).
Platforms: `quicklaunch pack` builds for this computer's OS by default; `--target windows-x64|windows-arm64|macos-arm64|macos-x64`
packs for another one explicitly. Android (`quicklaunch android doctor|setup|key`, `pack --target android-arm64`) and
iOS (Mac only): [docs/PLATFORMS.md](docs/PLATFORMS.md).

---

# Base44 Project

Use this repository to run and edit the app locally, then publish changes back through Base44.

Any change pushed to the repo will also be reflected in the Base44 Builder.

## Prerequisites

1. Clone the repository using the project's Git URL.
2. Navigate to the project directory.
3. Install dependencies: `npm install`.
4. Install the Base44 CLI: `npm install -g base44@latest`.
5. Install [Deno](https://docs.deno.com/runtime/getting_started/installation/) — the local Base44 backend runs on it.

Run `base44 --help` (or see the [CLI reference](https://docs.base44.com/developers/references/cli/commands/introduction)) for the full command surface.

## Run Locally

Three commands, from the project root:

```bash
base44 login   # one-time per machine
base44 link    # one-time per clone
base44 dev     # local backend + frontend together
```

Open the frontend URL that `base44 dev` prints (typically `http://localhost:5173`).

Notes:

- **Every fresh clone needs `base44 link`.** It writes `base44/.app.jsonc` (the app-id pointer), which is deliberately gitignored. Your app id is in the Builder URL (`app.base44.com/apps/<id>/...`); `base44 link --help` shows the non-interactive flags.
- **`base44 dev` runs the frontend for you** (via `site.serveCommand` in this repo's `base44/config.jsonc`) — never run `npm run dev` yourself: alone it serves a UI with no backend behind it (`[base44] Proxy not enabled`, every `/api` call fails), and alongside `base44 dev` the second Vite silently takes the next port and you end up looking at the wrong one.
- **The app must be published at least once for the UI to load under `base44 dev`.** The frontend boots by fetching app settings from the hosted app; before the first publish that fails and every page redirects to login. The local API works regardless.
- Entities, functions, and auth run locally — entity data is **in-memory only**, wiped when `base44 dev` restarts. Everything else (Core integrations, OAuth login) is forwarded to your deployed app. Full breakdown: [Local development overview](https://docs.base44.com/developers/backend/overview/local-dev/local-development-overview).

## Frontend Only, Hosted Backend

To work on just the frontend against your app's live hosted backend:

```bash
base44 dev --remote
```

⚠️ In this mode writes go to your app's **production data** — plain `base44 dev` keeps everything local.

## Publish Your Changes

After pushing your changes to git, open the Base44 dashboard and publish the app:

```bash
base44 dashboard open
```

This repo syncs to Base44 through git, so publish from the dashboard rather than `base44 deploy` — a CLI deploy ships your local tree directly, bypassing the sync, and the deployed state silently diverges from the repo.

## Docs & Support

GitHub integration: [https://docs.base44.com/developers/app-code/local-development/github](https://docs.base44.com/developers/app-code/local-development/github)

Local development: [https://docs.base44.com/developers/backend/overview/local-dev/local-development-overview](https://docs.base44.com/developers/backend/overview/local-dev/local-development-overview)

Support: [https://app.base44.com/support](https://app.base44.com/support)
