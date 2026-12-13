# Rotten Apple

Rotten Apple is an app store for macOS apps: a store backend (`ra-core`) on the RedX database, a web
store, a desktop launcher that installs and verifies signed `.rarxai` packages, a developer uploader
(Quick Launch) and a browser extension. Version 0.2.0, pre-release; payments and identity checks are
fakes until real providers are chosen (docs/NEEDS_JOSH.md).

Support: support@infected-nation.com · Discord: https://discord.gg/8ESRPHcu2 · Terms: `legal/` (drafts)

Separate Go module `rottenapple` (Go ≥ 1.22). It sits next to `../redx` and uses it through
`replace redx => ../redx`; nothing in `../redx` is modified. Linux is the development target;
everything cross-compiles for macOS and Windows (built, not yet run there).

Read **docs/STATUS.md** first: what works, what is a stub, and the Known limitations.
What needs Josh: **docs/NEEDS_JOSH.md**. Connect: **docs/CONNECT.md**. Moderation: **docs/MODERATION.md**. Payments: **docs/COREPAY.md**. Decisions: **docs/DECISIONS.md**. Differences from SPEC: **docs/DEVIATIONS.md**.

## Layout

| Path | What |
|---|---|
| `rarxai/` | `.rarxai` container: manifest, Merkle tree, deterministic archive, Ed25519 signature, test PKI, pack / verify |
| `services/` | service catalog (SPEC §9.1), level rules, declared-vs-allowed check, static scanner |
| `quicklaunch/` | inspect (Mach-O, Info.plist, bundle rules), hardware guess, pack, API client with resumable upload |
| `racore/` | store backend core: accounts, TOTP 2FA, API keys, teams and seats, moderation + approvals, unlock levels, builds, HTTP API; MemStore and RedX store |
| `cmd/ql` | Quick Launch CLI |
| `cmd/ra-core` | server: `keygen`, `owner-init`, `serve` |
| `cmd/ra-ca` | **test-only** CA: `init`, `issue` (certificates are always flagged Test) |
| `cmd/ra-demo` | throwaway demo: ra-core in memory + web UI + **FAKE money**, fake ID vendor, made-up apps and music |
| `cmd/ra-launcher` | launcher CLI and `ui` command (see below) |
| `webui/` | vanilla ES-module web UI (dark by default) served by ra-core / ra-demo |
| `launcher/` | launcher logic, splash, window chrome (`ui/`), Swift and C# shells (`shells/`, **untested**) |
| `extension/` | MV3 store extension |
| `payments/` | Core Pay provider seam, fake Stub, conformance suite (`paymentstest/`) |
| `mediacheck/` | structural validation of uploaded images, video and audio |
| `connect/` | connect requests with RedX and Gendragoon (consent, PKCE, install and resume, per-app links) |
| `datalink/` | app data link: requirements, launch gate, BoxQL data proxy to the app's RedX workspace |
| `legal/` | Terms of Service and Privacy Notices (drafts), embedded and versioned |
| `e2e/` | builds the three binaries and drives them against ra-core |
| `scripts/ci.sh` | gofmt, vet, cross builds, race tests (incl. headless-Chrome tests), node tests, C# shell compile, optional fuzzing |
| `scripts/build-dist.sh` | release archives for every platform, the extension zip and `dist/SHA256SUMS` |
| `scripts/package-services.sh` | packs the RedX macOS release into TEST-signed `.rarxai` files |
| `scripts/release.sh` | one-command GitHub release (dry run by default; `--publish` only after QA and Josh's go-ahead) |
| `.github/workflows/platforms.yml` | manual build and test on `windows-latest` and `macos-latest`, including both launcher shells |

## Try it (all local, nothing leaves the machine)

```sh
go build -o /tmp/ra/ ./cmd/...
cd /tmp/ra
./ra-ca init --out ca                       # TEST root
./ra-ca issue --root-key ca/root.key --team T1 --name dev --out dev
./ql inspect /path/to/Some.app
./ql pack /path/to/Some.app --key dev.key --cert dev.cert.json --team T1 --out some.rarxai
./ql verify some.rarxai --root "test=$(cat ca/root.pub),test"
```

`ra-core serve --memory` is for development only (everything is lost on exit). The real store is a
RedX host (`--redx-url`, key in `RA_REDX_KEY`). `e2e/e2e_test.go` shows a full session: sign up,
enrol 2FA, create a team and key, upload with `ql`.

## Run the demo, launcher and extension

```sh
go build -o /tmp/ra/ ./cmd/...
/tmp/ra/ra-demo --listen 127.0.0.1:8080   # open http://127.0.0.1:8080 ; prints demo logins and the TEST root key
/tmp/ra/ra-launcher -h                    # install / open / list / ui ... ; `ra-launcher ui` needs Chrome
```

Extension: open `chrome://extensions`, enable Developer mode, "Load unpacked", pick `extension/`
(not yet tested as an installed extension; see docs/STATUS.md). The demo uses **fake money**
and a **fake ID vendor** and says so on every page that takes a payment.

## Production addresses

Josh owns **rottenapplestore.org** (not live yet). Defaults, in `urls.go`:

| What | Default | Override |
|---|---|---|
| Website (store pages, account, owner panel) | `https://rottenapplestore.org` | `RA_STORE_URL`, `ra-core --public-url` |
| API origin (launcher, extension, SDKs, deep links, `store=` in `rottenapple://` links) | `https://api.rottenapplestore.org` | `RA_STORE_API_URL`, `ra-core --api-url`, `ra-launcher --store` |

One `ra-core` answers both hosts; `/v1/config` reports `storeURL` and `apiURL`. `ra-launcher --store none`
is a development launcher with no store. Tests always use local servers. Public APIs: `docs/PUBLIC_API.md`.

## Checks

```sh
scripts/ci.sh            # RA_FUZZ=10s adds fuzzing, RA_SKIP_REDXD=1 skips the real-redxd tests
```

## Release

```sh
scripts/package-services.sh   # optional: TEST-signed RedX packages into dist/services
scripts/build-dist.sh         # dist/rotten-apple-<version>-<os>-<arch>.{tar.gz,zip}, extension zip, SHA256SUMS
scripts/release.sh            # dry run; scripts/release.sh --publish after QA sign-off and Josh's go-ahead
```

## Safety notes

* API keys are only read from `RA_API_KEY`; the RedX key only from `RA_REDX_KEY`. Neither is accepted as a flag.
* Test certificates and test roots are refused in `--production` mode.
* `ra-ca` is a test tool. There is no production CA, no payment, no ID verification here.
