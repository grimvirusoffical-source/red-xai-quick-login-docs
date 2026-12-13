# Connecting Rotten Apple, RedX and Gendragoon

This document describes Rotten Apple's side of the joint connect design
(`integration/GENDRAGOON-REDX.md` §2, §5, §6, §10 and §12). RedX is the required database for apps that
declare one; Gendragoon is optional storage. Infected Nation is not part of this matrix.

Code: `connect/` (requests, consent, PKCE, keys), `datalink/` (needs, launch gate, data proxy),
`launcher/datalinkhost.go`, `launcher/connectapi.go`, `launcher/ui/connect.*`, `racore/requirements.go`,
`rarxai/manifest.go` (`data` and `links`).

## 0. Addresses

The store's API origin is `https://api.rottenapplestore.org` in production (`RA_STORE_API_URL` /
`ra-launcher --store` override; website `https://rottenapplestore.org`). Connect callbacks and deep links
carry that origin; the launcher only accepts stores it knows (`KnownStores`). RedX and Gendragoon hosts are
the person's own and never default to a Rotten Apple address. Tests run on localhost.

## 1. The three links

| Link | Between | What it is for | State |
|---|---|---|---|
| **L1** operator link | `ra-core` and one RedX host | the store's own database | `racore.RedXStore` is tested against a real `redxd` 0.4.2. The connect handshake that delivers the key is tested against a real `redxd` 0.4.3 (RedX main 1844c23): start and approve as the owner, exchange, revoke on Disconnect (`connect/realredx_test.go`, needs `RA_REDX_BIN`); protocol edge cases also against a fake |
| **L2** app data link | an installed app, through the launcher, and the person's RedX | the app's own workspace (`ra-<app>-<hash>`) | Launcher side built and tested: request, consent, key kept by the launcher, launch gate, `data.*` proxy. Data calls, the key exchange and the revoke on uninstall are tested end to end against a real `redxd` 0.4.3 (`launcher/datalink_e2e_test.go`, needs `RA_REDX_BIN`) |
| **L3** optional storage | the app's workspace and Gendragoon (or the developer's own storage) | files, cloud saves, media | Declared and shown in the install sheet; `data.storageBind` answers "not available". **Not built** |

## 2. Requests: any direction, any order

A connect request (`connect.Manager`) moves forward only:
`created → (awaiting_dependency | awaiting_install) → opened → connected`, or ends as
`failed`, `cancelled`, `expired` or `superseded`.

* **Consent first.** Nothing is opened and no key exists before the person says yes.
* **State and PKCE.** A one-time state and a PKCE verifier are kept in the launcher's key store;
  nothing secret travels in a link. A callback with the wrong state or from the wrong host is refused.
* **Pending lifetime.** 10 minutes, sliding on activity, with a hard cap of 15 minutes.
* **Dedupe and supersede.** The same request is reused for the same host; a newer request for the same
  service supersedes the older one.
* **Missing service.** If RedX or Gendragoon is not installed, the request waits in `awaiting_install`
  and the launcher offers **Install** from the store (a signed `.rarxai`, installed and verified by the
  launcher). After the install the same request resumes (`connect.html?resume=<id>`). GitHub is only a
  fallback link when the store has no listing.
* **Chains.** Gendragoon for an app waits in `awaiting_dependency` until RedX is connected.
* **Invites (RedX → Rotten Apple).** `rottenapple://connect?service=redx&host=…&invite=…` is claimed and
  then waits for approval in RedX, with a confirmation number on both screens.
* **Version too old.** `client_too_old` from the service fails the request with an "update" message.

Directed pairs from §2.7 / §5.6 and where they stand on this side:

| # | Pair | Rotten Apple side |
|---|---|---|
| 1 | Gendragoon → RedX | Not Rotten Apple's code (Gendragoon and RedX) |
| 2 | RedX → Gendragoon | Not Rotten Apple's code |
| 3 | Rotten Apple → RedX | Built (L1 and L2); tested against a real RedX 0.4.3 and a fake (edge cases) |
| 4 | RedX → Rotten Apple (invite) | Built; tested against a fake |
| 5 | Gendragoon → Rotten Apple | Open in the joint design; the launcher accepts store install links from any app |
| 6a | Rotten Apple → Gendragoon (per-user storage) | Request and chaining built; the storage binding itself is not built |
| 6b | Rotten Apple → Gendragoon (pack storage through RedX) | Not built (needs RedX's storage-provider API, §2.5) |

## 3. Apps that need RedX (manifest, store, install sheet)

A package may declare (format 1, optional block; absent means "declares no database"):

```json
"data": {
  "database": { "kind": "redx", "required": true, "minRedx": "0.4.0", "mode": "user",
                "scope": "write", "prefix": "saves", "reason": "Save games" },
  "storage":  { "kind": "gendragoon", "purposes": ["cloudsave"] }
},
"links": [ { "appId": "com.redxai.redx", "cap": "db", "role": "uses", "required": true } ]
```

Rules (enforced when packing, when the store verifies a build, and by the launcher):

* `kind` is `redx` or `none`. A RedX database is always `required: true` and needs the `data.redx`
  service. `mode` is `user` (the person's RedX) or `app` (the developer's host; then the host must be in
  `network.declaredHosts`). `scope` is `read` or `write`.
* `storage.kind` is `none`, `gendragoon` or `custom`; storage is never required; it needs `data.storage`.
* Storage sits behind the app's RedX workspace, so an ordinary app needs `database.kind: redx` to declare
  storage. **Exception: storage provider packages.** A package that declares a link with `cap: storage` and
  `role: provides` (Gendragoon) is the storage itself: it may declare `data.storage` with
  `database.kind: none` and no `data.redx` service. Its install sheet says "Provides storage that other apps
  can use" and asks for no RedX. `ql pack --storage gendragoon --storage-purpose media --service data.storage
  --link com.redxai.redx:storage:provides` packs one without `--data redx`; without the `provides` link,
  `--storage` still needs `--data redx`.
* At most 4 `links`.
* Quick Launch: `ql pack --data redx --data-scope write --min-redx 0.4.0 --data-reason "…" --storage gendragoon --storage-purpose cloudsave --link com.redxai.redx:db:uses:required`.

The store publishes the verified requirements at `GET /v1/catalog/apps/{id}/requirements`. The
launcher's install sheet shows them ("Needs: RedX 0.4.0 or later, read and write, …") and whether RedX
is running on this computer. If the downloaded package asks for RedX but the sheet did not say so, the
launcher removes it again and says why.

## 4. Launching and using the data link

* **Launch gate.** An app that requires RedX starts only when (a) it has an L2 link, (b) RedX answers on
  the linked host, and (c) RedX is at least `minRedx`. Otherwise the launcher answers `409 redx_needed`
  with `no_link`, `redx_down` or `redx_too_old`, and the Library offers **Connect RedX for <app>**
  (`connect.html?app=<id>`), which starts the per-app request.
* **Workspace.** `ra-<app id, dashes, ≤40 chars>-<8 hex of sha256(app id)>`. The provider is
  `rottenapple-launcher` and the key label is `app:<app id>`.
* **Socket methods** (service `data.redx`): `data.info`, `data.get`, `data.put`, `data.delete`,
  `data.query`. The launcher adds the key; the app never sees it. Keys are at most 256 bytes, values at
  most 48 KB, queries at most 4 KB. `data.query` accepts only a BoxQL `{Get[]}` on the app's own file
  (`"<prefix>.red-xai.db"`), without link follows; writes go through `data.put` / `data.delete`.
  RedX itself enforces the key's database and scope.
* **Uninstall** revokes the key at RedX with `POST /v1/connect/revoke` (the key itself as bearer; the
  path comes from the exchange's `endpoints.revoke`) and forgets it on this computer; the workspace is
  kept. With an older or unreachable RedX the key is only forgotten and the person is told to revoke it
  in RedX's Connected apps list. Disconnect (the store's own link) does the same.

## 5. Packages of RedX and Gendragoon

`scripts/package-services.sh` packs the RedX 0.4.2 macOS release (arm64 and amd64) into TEST-signed
`.rarxai` files in `dist/services/`. A launcher test installs the arm64 package and checks that the
connect flow then sees RedX as installed. These packages are signed by a throwaway TEST root: a
production launcher refuses them.

Gendragoon is not packed: no macOS build of the Gendragoon desktop app is available to package, and its
packaging notes assumed `ROTTEN_APPLE_LAUNCHER=1`, which the launcher now sets for every app it starts.
The demo store lists a stand-in Gendragoon entry so the install-and-resume path can be exercised.

## 6. What is real and what is simulated

| Part | How it is tested |
|---|---|
| Data proxy (`data.*`) against RedX | **Real** `redxd` 0.4.2 release binary: put, get, overwrite, query, injection attempts, delete, key scope and wrong-database refusal |
| Launch gate version check | **Real** `redxd` 0.4.2 `/healthz` |
| L1 store database | **Real** `redxd` (conformance suite, restart) |
| Connect handshake (start, approve, exchange, revoke) | **Real** `redxd` 0.4.3 built from RedX main 1844c23 with `-X redx/host.Version=0.4.3`, run with `RA_REDX_BIN=<dir>`; invites (`/claim`, which RedX answers `501 not_built`) and error codes still against a **fake** |
| Install-and-resume | Real launcher install of a signed package from the demo store; the RedX package is the real 0.4.2 macOS release (installed, not run) |
| Gendragoon consent and storage | **Fake**; Gendragoon's provider API (§1.4) is proposed, not built |
| macOS / Windows URL scheme hand-off | Not run (shells compile only; see `launcher/shells/README.md`) |

## Proposed RedX provider registry entry: `quicklaunch` (for the RedX team)

QuickLaunch (QuickLaunch request 4) connects to RedX as provider `quicklaunch`. RedX's registry is
RedX's code (`redx/host/connect.go`, `connectProviders`), owned by the RedX team, so Rotten Apple does not
edit it. The proposed entry:

```go
"quicklaunch": {ID: "quicklaunch", Display: "QuickLaunch (developer tool)", Workspace: "quicklaunch",
	// QuickLaunch receives the callback on its own loopback service, on a port chosen at start
	// (RFC 8252 §7.3): allow http://127.0.0.1:<any port>/redx-callback and http://[::1]:<port>/redx-callback,
	// nothing else. This needs a loopback-any-port rule next to the exact-match Callbacks list.
	LoopbackCallbackPath: "/redx-callback",
	Wording: "Let QuickLaunch, the developer tool on this computer, keep its project data in its own workspace on this RedX host. It cannot see other databases or manage keys."},
```

Until then RedX 0.4.2 needs a console key (`connect redx --key -`) and the admin types `quicklaunch` to
confirm, as QuickLaunch's docs/STATUS.md says.
