# Developer account hub (ra-core) — API for RottenCore, QuickLaunch and the Dev page

Josh (2026-10-19): everything a developer needs lives under their dev account in the store — the signing
devices (Mac or Windows PC), the build API keys, the team or individual account, and the SDKs each app uses.

Code: `racore/devhub.go`, `racore/devhub_api.go` (routes), with the existing `racore/devices.go`,
`racore/keys.go`, `racore/teams.go`, `racore/staff.go` (developer application + Didit ID check) and
`racore/revocation.go`. Shared rules: `rarxai.DeviceTargets` / `Cert.AllowsOS` (platforms),
`services.SDKCatalog` (SDKs). Tests: `racore/devhub_test.go`, `rarxai/platforms_test.go`,
`services/sdks_test.go`, `webui/test/views.test.mjs`.

## 1. Rules

| Rule | Where it is enforced |
|---|---|
| A **Mac** builds and signs **Mac and iOS** apps; a **Windows PC** builds and signs **Windows and Android** apps. Linux and web (browser extension) targets need neither toolchain, so either device may sign them (plan §5.1). | `rarxai.DeviceTargets`; the certificate carries the list; upload refuses `422 wrong_platform` |
| Developer signing certificates are only issued for keys **held on a registered device** (the device signs the request, the new key signs it too) | `POST /v1/devhub/certs` |
| Revoking a device revokes **every certificate issued for it** through the revocation list (`GET /v1/status`) | `RevokeDevice` → `revokeDeviceCertsLocked` |
| A build API key is shown **once**, stored only as an argon2id hash, revocable, and only works **together with a registered device's signature** | `keys.go`, `checkDeviceProof`, `verifyHubProofLocked` |
| Key **scope**: `team` (any team device) or `individual` (only devices its holder registered); optional **app list** | `keyMayUseDevice`, `keyAllowsApp` (`403 device_not_yours`, `403 key_app_not_allowed`) |
| Every key **create, use and revoke** is in the audit log (`key.create`, `key.use`, `key.revoke`) | `GET /v1/dev/hub/audit` |
| Setup: **individual** (1 seat, no invites) or **team** (2–10 seats) | `POST /v1/dev/hub/setup` |
| Team roles **owner / admin / developer / viewer** (stored seat roles `team-admin` / `developer` / `viewer`; the team's creator is the owner) | `hubRole` |
| Invites by **Red-XAI Accounts email**; accepting needs that verified email; **13+** (as every Red-XAI account); admin/developer seats need an **ID-verified developer (Didit)**, viewer seats do not | `InviteToTeam`, `AcceptInvite` |
| SDKs per app; riskier SDKs unlock with the level (docs/SDK_LEVELS.md §2); the selection goes into the **signed manifest** (`"sdks": [...]`) and uploads using SDKs that are not selected or not unlocked are refused | `SetAppSDKs`, `rarxai.Manifest.Validate`, `checkDevHubUpload` |
| **Owners and admins are exempt** from the SDK rules (and, as before, from the device rule, with unlimited free uploads) | `staffExempt`, `CapUploadNoMac` |
| Review (D26): Mega gets **one free expedited (≤6h) review per week**, plus the **$10** paid review (3-day), the **$50** expedited review (≤6h), **15 test hours** on the free path, and listing-only changes reviewed free within 7 business days | `GET /v1/devhub/context` → `review` restates them (`paidCents`, `paidHours`, `expeditedCents`, `expeditedHours`, `megaFreeExpedites`, `megaExpediteWindowDays`, `testHours`) |

## 2. Signing-device pairing (RottenCore)

1. RottenCore generates the **device key on the device** (Secure Enclave P-256 on a Mac when available,
   otherwise software Ed25519 in the keychain/key file) and calls

   `POST /v1/devhub/pairings` (no sign-in)
   ```json
   {"name":"Josh's MacBook","platform":"macos","kind":"software-ed25519","publicKey":"<hex>",
    "signature":"<base64 of the device key's signature over PairMessage>"}
   ```
   `PairMessage = "rottenapple-devhub-v1\npair\n<platform>\n<kind>\n<publicKey hex, lower case>\n<name>"`.
   Answer `201 {"code":"K7QM-3XPA","pollSecret":"…","expiresMs":…,"approveUrl":"https://…/#/dev?tab=devices&pair=K7QM-3XPA"}`.
   RottenCore shows the code (and may open `approveUrl`). Codes last **10 minutes**; starts are rate-limited per IP.
2. The developer opens **Developer → Devices**, enters the code (`GET /v1/dev/devices/pairings/{code}` shows
   name, platform, what it may sign, fingerprint) and approves (`POST /v1/dev/devices/pairings/{code}/approve`
   `{"name":"…"}`), which asks for a **fresh authenticator code** (`403 step_up_required` → `POST /v1/2fa/step-up`;
   the Dev page does this automatically). `…/deny` refuses it. Wrong codes are throttled per account.
3. RottenCore polls `POST /v1/devhub/pairings/status` `{"code","pollSecret"}` →
   `{"state":"pending|approved|denied","device":<id>,"team":<id>,"platform","targets":[…]}`.

The older direct registration (`POST /v1/dev/devices`, `ql device init`) still works; it now takes
`"platform": "macos" | "windows"` (default `macos`, the old Mac-only flow). Devices registered before the hub
count as Macs.

## 3. Device proofs (challenges)

Requests that must come from a registered device take a single-use 5-minute challenge for one purpose:

`POST /v1/devhub/challenge` (build API key) `{"purpose":"cert" | "keycheck"}` → `{"nonce","expiresMs","team","purpose"}`

The device signs `HubDeviceMessage = "rottenapple-devhub-v1\n<purpose>\n<nonce>\n<team id>\n<device fingerprint>[\n<extra>…]"`
and sends `{"device":"<fingerprint>","nonce":"…","signature":"<base64>"}`. A challenge works only for its purpose
(upload challenges from `POST /v1/uploads/challenge` stay separate), and only for the API key that asked for it.
Each use updates the device's *last seen*.

## 4. Device-bound developer certificates

`POST /v1/devhub/certs` (build API key + device proof, purpose `cert`, extra = the new public key)
```json
{"device":"<fp>","nonce":"…","signature":"<device sig>",
 "publicKey":"<hex Ed25519 signing key made on the device>","keySignature":"<the signing key's sig over the same message>"}
```
→ `201 {"certificate":{…},"chain":[leaf, issuing CA…],"fingerprint":"sha256:…","platforms":["ios","linux","macos","web"],"expiresMs":…,"ownerCert":false,"ownerCertReason":"not a store owner"}`

* The certificate (`rarxai.Cert` v1) gains `platforms` and `device` (omitted when empty, so older certificates
  keep their signed bytes).
* **Subject ids come from Red-XAI Accounts** (`racore/rxalink.go`):
  `{"name":"<team name>","teamId":"<TeamID>","devId":"<DevID>"}`
  * `devId` = the requesting developer's Red-XAI Accounts id, the OIDC `sub`: `rxa_` + 26 base32 (`A-Z2-7`),
    e.g. `rxa_LVWECFKVPN6XMPISHYONVY6WUB`. `409 rxa_link_required` when the store account is not linked.
  * `teamId` = the team's `CertTeamID`, set once and immutable: for an **individual** developer account the
    owner's `rxa_` sub; for a **team** `rxt_` + 26 base32, made by ra-core when the team is created (Red-XAI
    Accounts has no team or organisation entity). Manifests must carry the same value in `team`, and an upload
    is accepted only when the certificate's `teamId` equals its team's `CertTeamID` (`422 wrong_team`).
  * Example (Josh, individual "Josh Franklinn"):
    `{"name":"Josh Franklinn","teamId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","devId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB"}`
  * This replaced the store-local `T<team>` / `A<account>` ids before any production certificate was issued:
    a clean switch, nothing to stay compatible with. Test PKI certificates made with `ra-ca` take any ids.
  * One certificate per request, for the key's one developer context (an account is on at most one team).
* Linking: an operator links a store account with `ra-core rxa-link --email E --rxa-status FILE` (or
  `owner-create` / `dev-provision --rxa-status FILE`), where FILE is the JSON of `redxai-accounts account-status E`
  run on the Red-XAI Accounts server. ra-core checks found, `rxa_` format, the same email, status active,
  **`emailVerified: true` and no `pendingUntilMs`** (an unverified pending sign-up, which anyone can make for any
  address, is refused: `409 rxa_email_unverified` / `409 rxa_pending_signup`), no repeated JSON key, and that no
  other store account holds the sub; the link is owner-audited. The file is unsigned and is trusted only because
  root runs both commands on the servers. A wrong link is corrected only with
  `ra-core rxa-link --relink --reason R` (root, typed confirmation, the same full verification, owner-audited;
  `409 rxa_relink_certs` while the account holds an unrevoked certificate; an individual account's TeamID follows).
* Every certificate TeamID (an `rxt_` at team creation, an `rxa_` when assigned later, a move by a store-owner seat
  override) is written to the owner audit log (`team.cert_id`) before the team record. A store-owner override that
  moves an individual account's owner seat moves its TeamID to the new owner's `rxa_` (`409 rxa_link_required`
  if that owner is not linked).
* Only ID-verified developers (`dev` role, from the Didit application) or store owners/admins.
* **Store-owner certificates** (`racore/ownercert.go`): after `ra-core dev-provision --lifetime-mega` (account flag
  `owner_cert_lifetime`), a certificate requested by an allowlisted owner, for his own individual developer account,
  from a device he registered, has `notAfter` **253402300799 (9999-12-31T23:59:59Z)** and `expiresMs`
  253402300799000 — the latest value the format allows; `notAfter` is a required integer in every verifier, so
  there is no `null`. It carries every target of the device platform (Mac: ios, linux, macos, web; Windows PC:
  android, linux, web, windows) and is saved on the owner's account record (`Account.OwnerCerts`: exact certificate
  JSON, serial, fingerprint, device, platforms, public key; never a private key). It is revocable like any other
  (owner panel revoke by fingerprint, or removing the device; `GET /v1/status` lists it). It is good only while the
  issuing CA and root above it are (their own `notAfter`). Asking again with the same key returns the saved
  certificate (`ownerCertStatus: saved`); another key for that device → `409 owner_cert_exists` until the old one
  is revoked. Each saved certificate records its issuing CA key (`issuer`): after the issuing CA is rotated, the
  next request with the same key gets a new owner certificate from the current CA (`ownerCertStatus:
  reissued_ca_rotation`, saved next to the old one, owner-audited), so the returned chain always verifies.
* Every response has `ownerCert` (true for a store-owner certificate). When the owner policy does not apply the
  request still gets an ordinary certificate, with `ownerCert:false` and `ownerCertReason`: `not a store owner`,
  `not on the owner allowlist`, `owner certificate policy not enabled (ra-core dev-provision --lifetime-mega)`,
  `not the owner's own individual developer account`, `the device was registered by another account`, or
  `no lifetime Mega grant for this owner`.
* **A compromised signing key** (QA I2): revoke its certificate in the owner panel *and* remove the device. A
  revoked fingerprint is refused everywhere, but the device can still ask for a new certificate for another key;
  removing the device revokes every certificate it holds and stops new ones (re-pair it afterwards).
* Validity otherwise: 1 year; 2 years for Mega teams, owners and admins (plan §1.4 "magnitude"). The key algorithm stays
  Ed25519 until the cert v2 / P-384 verifiers ship (plan §1.4).
* At most 5 valid certificates per device (revoked ones, on the record or on the revocation list, and expired ones
  do not count). `501 cert_issuer_not_configured` until the issuing CA key is set
  (`Config.CertIssuer` + `CertIssuerChain`; the root ceremony is still Josh's decision, plan Q1).
* `GET /v1/devhub/ca/chain` (public) returns the issuing chain.
* Upload: a build whose manifest names a platform the certificate's device may not sign → `422 wrong_platform`
  ("sign it on a Windows PC registered to your dev account"). With `Config.RequireDeviceCerts`, a certificate that
  is not device-bound → `422 device_cert_required` (off until every developer has re-issued).
* Dev page: `GET /v1/dev/hub/certs`.

## 4a. Red-XAI Accounts key (`X-RedX-Accounts-Key`) and account-status

* **What it is.** Red-XAI Accounts (the central server) has no API keys and no team/org entity, so the
  "Red-XAI Accounts key" is issued by ra-core for an account **linked** to Red-XAI Accounts (`Account.RxaSub`):
  Dev page → API keys → *Red-XAI Accounts key*, or `POST /v1/keys` `{"name","expiresDays","accounts":true}`
  (session + fresh 2FA; `409 rxa_link_required` when not linked). Format `ra_sk_live_<43 base62>`, shown once,
  argon2id-hashed, `kind:"accounts"`. It grants **no** API access: it is refused as `Authorization: Bearer`, and a
  build key is refused in the header. No token exchange: the raw key is sent in the header on every request.
* **Header:** `X-RedX-Accounts-Key: <key>` on `POST /v1/devhub/pairings`, `POST /v1/devhub/pairings/status`,
  `POST /v1/devhub/challenge`, `POST /v1/devhub/certs` and `/v1/devhub/account-status`.
  * pairings/status: accepted and ignored (the poll secret protects it);
  * pairings: optional; when sent it must be valid, the pairing is bound to that account (only that account can
    approve it: `403 pairing_account_mismatch`), and the device's poll returns `account` once approved;
  * challenge / certs: still need `Authorization: Bearer ra_sk_…` (the build key); when the Accounts key is sent
    too it must be the same account's (`403 accounts_key_mismatch`);
  * account-status: the Accounts key alone (`401 accounts_key_required` without it).
* `GET` (or `POST`) `/v1/devhub/account-status` →
  ```json
  {"account":{"id":1,"sub":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","name":"GrimVirus","email":"grimvirusoffical@gmail.com","rxaLinked":true,
              "subject":{"name":"Josh Franklinn","teamId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","devId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB"}},
   "cert":{"devId":"rxa_…","teamId":"rxa_…","subject":"<the same subject as a JSON string>","ready":true},
   "contexts":[{"team":1,"kind":"individual","name":"Josh Franklinn","certTeamId":"rxa_…","role":"owner","mega":true}]}
  ```
  `account.subject` is the **exact bytes** of the `subject` member of the certificate `POST /v1/devhub/certs`
  returns (both encoded by Go `encoding/json`: keys `name`, `teamId`, `devId`, in that order, no spaces;
  `null` while an id is missing). `name` is the Red-XAI Accounts username recorded at link time.
* `POST /v1/devhub/pairings/status` → the pairing view plus, once approved and started with the header,
  `"account":{…same object as above…}`.
* One certificate per request, for the key's one developer context (an account is on one team at most), so
  `contexts` has exactly one entry.

## 5. Build API keys

Created on **Developer → API keys** (session + fresh 2FA): `POST /v1/keys`
`{"name","env","expiresDays","build":true,"scope":"team"|"individual","apps":["com.acme.game"],"services":[…]}` →
`{"key":"ra_sk_live_…","info":{…}}` — the secret is in this answer **only**. `DELETE /v1/keys/{id}` revokes.
Apps must be catalog apps of the team (`400 unknown_app`).

* `POST /v1/devhub/keys/check` (key + device proof, purpose `keycheck`) →
  `{"ok":true,"key":{…},"device":{…},"targets":[…],"context":{…}}` — RottenCore and QuickLaunch call this before
  building. Without a key, every `/v1/devhub/*` key route answers
  `401 {"error":"build_key_required","message":"… create one in the Rotten Apple store (Developer > API keys) …"}`;
  `ql`/QuickLaunch say the same when `RA_API_KEY` is unset.
* Uploads (`POST /v1/uploads`) keep requiring the device signature (`device_required`), now also honouring the
  key's scope and app list.
* Audit: `key.create`, `key.revoke`, and `key.use` for upload start, upload commit, certificate request and key check.

## 6. Team context

`GET /v1/devhub/context` (build API key) →
```json
{"team":1,"teamName":"Red-XAI","teamKind":"team","role":"owner","level":1,"mega":true,"staff":false,
 "services":[…],"sdks":[{"id":"redx","name":"RedX","kind":"inapp","level":1,"unlocked":true,…}],
 "devices":[…],"apps":["com.redxai.redx"],"key":{…},
 "review":{"megaDays":3,"paidCents":1000,"testHours":15,"unlimitedFree":false,"listingDays":7,"minAge":13,"devIdVerified":"didit"},
 "account":{"id":1,"sub":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","name":"GrimVirus","email":"grimvirusoffical@gmail.com","rxaLinked":true},
 "cert":{"devId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","teamId":"rxt_…","subject":"{\"name\":\"Red-XAI\",\"teamId\":\"rxt_…\",\"devId\":\"rxa_…\"}","ready":true},
 "contexts":[{"team":1,"kind":"team","name":"Red-XAI","certTeamId":"rxt_…","role":"owner","mega":true}]}
```
`account` is who the key belongs to (`sub` = Red-XAI Accounts id, `name` = the central username at link time);
`cert` is what `POST /v1/devhub/certs` will put in the subject (`ready:false` while an id is missing); `contexts`
always has exactly one entry, the key's team.
(`GET /v1/context`, the older key context, is unchanged.)

Dev page: `GET /v1/dev/hub` (team, role, devices, certificates, keys — owners/admins see every team key —,
invites, my invites, review rules, device targets); `POST /v1/dev/hub/setup` `{"kind":"individual"|"team","name","seats"}`;
`GET|POST /v1/dev/hub/invites` `{"email","role":"admin|developer|viewer"}` (owner/admin, fresh 2FA to send);
`DELETE /v1/dev/hub/invites/{id}`; `GET /v1/dev/hub/my-invites`; `POST /v1/dev/hub/my-invites/{id}/accept`;
`GET /v1/dev/hub/audit` (owner/admin).

## 7. SDKs per app

The SDK list is docs/SDK_LEVELS.md §1 (`services.SDKCatalog`): developer SDKs **Red-XAI Accounts** (`accounts`),
**Store Listing**, **QuickLaunch**; in-app SDKs **Settings/Window/Listing read**, **Crash**, **Data link**,
**Storage binding**, **Notifications**, **Analytics**, **Updates**, **Licensing**, **Core Players**, **Remote config**,
**Core Pay**, **Profile read**, **Background**, **Music**, **AI gateway**, **Ads**, **Real money**, **Unfiltered AI**,
**Matching/location**, **RedX**, **Gendragoon**. An SDK's level is the highest level of its services (developer
SDKs: 1); level-4 SDKs need the owner's manual unlock.

* `GET /v1/dev/apps/{id}/sdks` / `PUT …` `{"sdks":[…]}` (team editor; locked SDKs → `403 sdk_locked`, owners and
  admins exempt) → `{"selected","services","manifest":{"sdks":[…]},"sdks":[status…],"level"}`.
* `GET /v1/devhub/apps/{appId}/sdks` (build API key) — the same, by bundle id, for RottenCore to write into the manifest.
* Manifest: `"sdks": [...]` (rarxai). Validation: known ids, no duplicates, every declared service belongs to a listed SDK.
* Upload (`checkDevHubUpload`), unless the uploader is an owner or admin: a listed SDK that is not unlocked →
  `422 sdk_locked`; for an app with a selection: no `sdks` in a manifest that declares services →
  `422 sdk_manifest_missing`, an SDK or a service outside the selection → `422 sdk_not_selected`. Apps without a
  selection upload as before unless `Config.RequireSDKSelection` (then `422 sdk_selection_required`).

## 8. QA hold of 91016c0: fixes

| QA | Fix | Test |
|---|---|---|
| B1 (High), B7 | `PUT /v1/teams/{id}/seats/{slot}` no longer seats anyone: filling or replacing answers `409 invite_required` (also for store owners with override). People join only by accepting an invite. Raising a member's role to developer/admin needs a fresh 2FA step-up and the same gate as AcceptInvite (`seatEligibleLocked`: verified email, 13+, active, Didit for admin/developer). The Dev page's "Fill a seat" form is gone; members get a "Change role" form. | `TestQAB1SeatRouteCannotBypassInvites`, views test |
| B2 (High) | The owner's seat can only be changed by the owner (`403 team_owner_protected` for anyone else) or by a store owner with `?override=1`. The owner always keeps a team-admin seat (`409 owner_seat`); an override that demotes or removes them hands `Team.OwnerAccount` to the next team admin (audited). `hubRole` says owner only for a team-admin seat. | `TestQAB2OwnerSeatIsProtected` |
| B3 | A device-bound certificate uploads only with an upload proof from that same device (`422 cert_device_mismatch`, also when no device proof is sent). | `TestQAB3CertMustMatchUploadingDevice` |
| B4 | An app-scoped key sees and touches only its apps: `GET /v1/builds` is filtered, `PUT /v1/builds/{id}/analytics` and `GET /v1/builds/{id}/review-eligibility` answer `403 key_app_not_allowed`, an upload belongs to the key that started it (status/chunks/commit/abort by another key: 404). Upload commit and `/v1/devhub/apps/{appId}/sdks` already checked. | `TestQAB4KeyAppScopeOnBuildRoutes` |
| B5 | Every `/v1/devhub/*` key route needs a key made as a build key (`403 build_key_kind_required`). General keys keep working on `/v1/context`, `/v1/uploads` and `/v1/builds`. | `TestQAB5BuildKeyKindEnforced` |
| B6 | `RequireDeviceCerts` / `RequireSDKSelection` stay off; `New` refuses to turn them on unless `Config.FleetMinLauncher` >= `Config.HubMinLauncher` (default: this release). A package with a device-bound certificate or `sdks` must declare `update.minLauncher` >= `HubMinLauncher` (`422 min_launcher_too_low`) and is marked `Build.HubFormat`. Launchers now send `X-RA-Launcher: <version>`; the live and tester downloads refuse a dev-hub package to a launcher that sends no version or an older one (`426 launcher_update_required`). Browsers are not launchers and get the file as before. | `TestQAB6LauncherGate`, `TestStoreRequestsSendLauncherVersion` |
| B8 | Dev-hub and upload challenges are bound to the key that asked for them as well as the team. | `TestQAB8ChallengeBoundToKey` |
| B11 | Saving an empty SDK selection deletes it, so the app is back to "no selection". | `TestQAB11EmptySDKSelection` |
| B9 | Info only (poll secret ~190 bits); unchanged. | |
| N1 (re-test of 6c29f6e) | `VERSION` is 0.2.0 (launcher, store, extension, Windows shell). `HubMinLauncher` defaults to the pinned `HubLauncherVersion` 0.2.0, not "this build". Versions must be plain dotted numbers (`0.2.0-beta`, `v0.2.0`, junk count as too old). Launchers before 0.2.0 get `426` "needs Poison Apple 0.2.0 or newer"; `FleetMinLauncher` 0.1.0 keeps the Require flags refused. | `TestQAN1LauncherVersionBump` |
| N2 | The last-team-admin rule holds even for a store-owner override: removing or demoting the only admin (the owner) is refused until another member is an admin; then ownership moves to them. | `TestQAN2OverrideKeepsAnAdmin` |
| N3 | Seating a different account answers `409 invite_required` before the account is looked up (no `no_such_account` / `already_on_team` probe). | `TestQAN3NoAccountProbe`, `TestSeatRules` |

## 9. Open

* The production issuing CA (root ceremony, where the root key lives) is Josh's decision; until then
  `CertIssuer` is unset in production and certificates come from the test CA in tests only.
* `RequireDeviceCerts` and `RequireSDKSelection` are off by default and cannot be turned on until
  `FleetMinLauncher` says every launcher in use reads dev-hub packages (a forced launcher update first).
* Launchers before this branch decode strictly and refuse packages with `sdks` or a device-bound certificate.
  The store does not serve those packages to them, but a file downloaded in a browser and side-loaded into
  an old launcher would still be refused by that launcher.
* Linux and web targets may be signed from either device (plan §5.1); Josh only named Mac/iOS and Windows/Android.
