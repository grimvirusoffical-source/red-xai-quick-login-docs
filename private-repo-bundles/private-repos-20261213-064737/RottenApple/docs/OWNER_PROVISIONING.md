# Offline owner provisioning (ra-core)

All commands run **on the store server**, **as root** (owner-create, owner-add and dev-provision refuse
otherwise), with `ra-core serve` **stopped** (`systemctl stop ra-core`). `serve` holds the store lock: a file in
`/run/lock` named after a random id kept **in the store itself**, so every ra-core on the host that opens the
same store takes the same lock whatever its flags, URL spelling or working directory; the offline commands
refuse to run while it is held. (It does not cover a server for the same store on another host.)
The lock file is 0644 and empty; whichever runs first (root's offline command or the racore service) makes it,
and the other side opens it read-only, so it works across users and under `fs.protected_regular`. On Linux the
directory is always `/run/lock` (never the temp dir, which `PrivateTmp=` makes private to the service), and
`ra-core.service` must list `ReadWritePaths=/run/lock`: `ProtectSystem=strict` makes it read-only otherwise,
and on a fresh boot `/run/lock` is empty, so serve has to be able to create the file. Only a regular file that is not
group/other-writable and is owned by root, the running user or (for root) the service user `racore` is used:
a FIFO or other non-regular file is refused without blocking, and a file owned by any other local user is
refused (QA L-c, L-d); remove such a file while nothing runs.

The owner allowlist for these commands is **only** `/etc/ra-core/owner-allowlist`, which must be root-owned
and not writable by group or others (its directory too, no symlinks). Any other `--owner-allowlist` /
`RA_OWNER_ALLOWLIST` is refused, and the built-in default is never used. `serve` reads the same file when it
is given no other allowlist.

**Trust model, stated plainly:** whoever holds the RedX write key and the secrets file controls the store
completely and can write any record directly. These checks stop mistakes and keep every change audited;
they do not stop that holder. The first sign-in code is an **output** of owner-create, not a gate on it.

Every change is written to the hash-chained **owner audit log before it is made** (source `cli-operator`,
reason `cli-operator user=<u> uid=<n> host=<h>`, actor 0 — never the target account). A re-run backfills an
entry for any provisioned state that has none (`backfill (...)` in the detail).

## owner-create
`ra-core owner-create --email E --attested-by WHO --code-file PATH`

- **No account yet:** creates the owner account with **no password** (a random hash nobody keeps), the
  owner-attested `18plus` band and email (both audited, no date of birth stored, not an ID check), and
  writes a **single-use first sign-in code** valid **24 hours** to PATH (new file, 0600, root-owned; never
  printed, mailed or logged). Re-running before the owner chose a password issues a fresh code and revokes
  every older one; using a code revokes the rest.
- **The owner already signed up himself:** no second account and no code. His password (plus a current
  authenticator code if one is enrolled) is read from stdin; the email must be confirmed; age band must not
  be under 18. His password and 2FA are left unchanged and the owner role is added (`owner.adopted`).
- **Already an owner:** nothing changes.

Josh then opens `<public-url>/#/signin` → *Forgot your password?* → *I have a code*, enters the code and his
own password, signs in, and **must enroll an authenticator app and confirm a code from it**.

### Two-factor guarantee for owners without an authenticator
An owner/admin never signs in with a text-message code. Until a real TOTP authenticator is enrolled **and
verified** (`POST /v1/2fa/confirm` with a current code), every sign-in ends in the **enroll-only** step. That
step reaches only the account-setup routes (2FA enrollment, `/v1/me`, terms, age declaration, email
confirmation, notices, sign-out); every owner, admin and developer route answers `403 2fa_required`. The stored `Totp` flag is not taken as proof anywhere in
dev-provision (see below).

## dev-provision
`ra-core dev-provision --email E [--team NAME] [--lifetime-mega]`

Preconditions, all checked **before the first write**: owner role and on the server allowlist; active;
age band `18plus`; email confirmed or owner-attested; `--team` given when the owner has no developer
account yet (and equal to the existing name on a re-run); no other account holds this owner's lifetime
records. Two-factor:

- **authenticator enrolled:** the owner's **password and a current authenticator code** are read from stdin
  (two lines) and verified (with replay protection) before anything is written;
- **no authenticator:** only an `owner-create` account (flag `owner_precreated`) holding no API keys or
  tokens qualifies; it has no usable session until a real code is verified (above). Accounts the owner made
  himself must enroll first.

Changes: Didit exemption record (`idStatus: exempt`, approved; it verifies nothing and issues nothing — the
level report shows "ID verified: exempt" and "certificate issued: not issued", never met), roles `dev` and
`admin`, an individual developer account, and with `--lifetime-mega` this owner's own `dev:license` and
`dev:mega` grants with no end (source `lifetime:owner:<accountId>`; one per owner account).

### Owner certificate and owner keys
`ra-core dev-provision --email E --lifetime-mega [--accounts-key-file PATH] [--build-key-file PATH]`

- `--lifetime-mega` also turns on the **owner certificate policy** (`cert.owner_policy`, flag `owner_cert_lifetime`).
  dev-provision does not sign a certificate itself: the signing key is made on the owner's Mac by
  `rottencore devhub-pair` and never leaves it. When that paired device asks (`POST /v1/devhub/certs`), the store
  issues a certificate with notAfter 9999-12-31T23:59:59Z and every platform of the device, and saves it on the
  account record (see docs/DEV_HUB_API.md §4). That needs the issuing CA (`GET /v1/devhub/ca/chain` →
  `issuing:true`); before issuing.bundle.json is loaded the request answers `501 cert_issuer_not_configured`.
- `--accounts-key-file PATH`: this owner's **Red-XAI Accounts key** (kind accounts, identity only), never expiring,
  linked to the owner account. `--build-key-file PATH`: a never-expiring **build key** (team scope, every app, every
  unlocked service). Each file must not exist; it is created 0600 root-owned **before** anything is made and gets
  only the raw key; nothing is printed. The store keeps only the argon2id hash (key Origin `owner-provision`,
  owner-audited `key.owner_create`). Copy it into the Mac Keychain, then `shred -u PATH`. Keys need a verified
  authenticator (`409 owner_2fa_required` otherwise). An active provisioned key of the same kind is kept (no
  second one); revoke it on the Dev page to get a new one.
- `account-status` shows `ownerCertLifetime`, `ownerCerts` (serial, fingerprint, device, platforms, notAfter,
  revoked) and `ownerKeys` (id, kind, scope, status, `expires: never`) — never a secret or hash.

## Ids for the Mega certificate
`ra-core account-status --email E` (read-only) prints `rxaSub`, `certDevId` (ROTTEN_DEV_ID) = the Red-XAI
Accounts sub `rxa_<26 base32>`, `certTeamId` (ROTTEN_TEAM_ID) = `rxa_…` for an individual developer account (the
owner's sub) or `rxt_<26 base32>` for a team, and `certSubject`, the exact subject JSON, e.g.
`{"name":"Josh Franklinn","teamId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB","devId":"rxa_LVWECFKVPN6XMPISHYONVY6WUB"}`.
`certNote` says why an id is still missing. See docs/DEV_HUB_API.md §4. (These replaced the store-local
`A<account>` / `T<team>` ids before any production certificate was issued.)

**Red-XAI Accounts link.** `owner-create` and `dev-provision` refuse an account that is not linked to its
Red-XAI Accounts id unless given `--rxa-status FILE`: the JSON printed by `redxai-accounts account-status E` on
the Red-XAI Accounts server. Before any write ra-core checks `found`, the `rxa_` format, the same email, status
`active`, `emailVerified: true` and no `pendingUntilMs` (a pending, unverified sign-up is never linked; an
owner-created Red-XAI account verifies at its first sign-in, so sign in there once first), no repeated JSON key,
that the account is not linked to another sub and that no other store account holds this one. The link is
owner-audited (`account.rxa_link`). `ra-core rxa-link --email E --rxa-status FILE` does only the link; a wrong link
is corrected with `--relink --reason R` (typed confirmation of the new id, full verification again, owner-audited
`account.rxa_relink`, refused while the account holds an unrevoked certificate). The owned individual developer
account's TeamID is written before the account, so a relink stopped by a failed write is completed by running the
same command again (a stray old TeamID is repaired, owner-audited as `relink repair`). The status file is parsed
strictly: one JSON object with only the exact member names account-status prints (case-sensitive), each once; any
other spelling (case or Unicode variants such as `ſtatus`) or unknown member is refused. The status file is unsigned: it is
trusted only because root runs account-status on the Red-XAI Accounts server and this command on the store server. Nothing is hardcoded: the ids come from the central server's own output at provisioning time.
