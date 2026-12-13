# macOS signing: what happens where

| Step | Where | Script | Result |
|---|---|---|---|
| Package the desktop app (darwin-arm64, darwin-x64) | Linux (or any OS) | `desktop/scripts/package.js` | `desktop/out/QuickLaunch-darwin-<arch>/QuickLaunch.app` |
| Ad-hoc codesign, hardened runtime on every executable, entitlements | Linux | `scripts/sign-mac-adhoc.sh` (rcodesign) | signed `.app` (not trusted by Gatekeeper) |
| Independent signature check | Linux | `scripts/verify-mac-signature.py --require-runtime` | page hashes, Info.plist / CodeResources / entitlements slots, every sealed file |
| Zip + Rotten Apple package | Linux | `scripts/sign-mac-dist.sh` (called by `make-dist.sh`) | `dist/QuickLaunch-<v>-darwin-<arch>.zip`, `dist/QuickLaunch-<v>-macos-<arch>.rarxai` |
| **Developer ID** codesign, dmg/pkg, notarise, staple, Gatekeeper check | **a Mac** with Josh's certificates (team `NZPU8H843J`) | `scripts/mac-sign-notarize.sh` | `dist-signed/QuickLaunch-<v>-darwin-<arch>.{dmg,pkg,zip}`, stapled `QuickLaunch.app`, optional `.rarxai` |

Why two stages: Gatekeeper only accepts an Apple-issued Developer ID signature plus Apple's
notarisation ticket. Neither can be produced without the private key of the Developer ID certificate
and an Apple notary account, which live on Josh's Mac. Ad-hoc signing from Linux gives a valid,
tamper-evident signature with the hardened runtime (the app runs on Apple silicon after the user
removes the quarantine flag or right-click → Open), and proves the entitlements and layout are right.

## Entitlements

- `desktop/build/entitlements.mac.plist` (ad-hoc): `allow-jit`, `allow-unsigned-executable-memory`
  (V8), `disable-library-validation` (ad-hoc code has no Team ID, so library validation would refuse
  Electron's own frameworks).
- `desktop/build/entitlements.mac.devid.plist` (Developer ID): `allow-jit`,
  `allow-unsigned-executable-memory`. No `disable-library-validation`: everything carries team
  `NZPU8H843J`.
- `desktop/build/entitlements.engine.plist`: empty. The Go engine needs no hardened-runtime exception.

## On the Mac (QA)

Copy these to the Mac, keeping the folder layout (or clone the `quicklaunch-v1` branch):

```
scripts/mac-sign-notarize.sh
scripts/build-number.sh                      (only for --rarxai without --build)
desktop/build/entitlements.mac.devid.plist
desktop/build/entitlements.engine.plist
dist/QuickLaunch-<v>-darwin-arm64.zip
dist/QuickLaunch-<v>-darwin-x64.zip
dist/quicklaunch-cli-<v>-darwin-arm64        (only for --rarxai)
```

One-time notary credentials (stored in the Mac's keychain, never in the repo):

```
xcrun notarytool store-credentials quicklaunch-notary --apple-id <Apple ID> --team-id NZPU8H843J
# prompts for an app-specific password (appleid.apple.com → Sign-In and Security)
# or use an App Store Connect API key: NOTARY_KEY=… NOTARY_KEY_ID=… NOTARY_ISSUER=…
```

Then, for each architecture (scratch space, about 0.7 GB per run, goes under `$TMPDIR`; point it at
a disk with room, e.g. `TMPDIR=/Volumes/infected/tmp`):

```
scripts/mac-sign-notarize.sh --pkg --zip dist/QuickLaunch-<v>-darwin-arm64.zip   # -> dist-signed/darwin-arm64/
scripts/mac-sign-notarize.sh --pkg --zip dist/QuickLaunch-<v>-darwin-x64.zip     # -> dist-signed/darwin-x64/
# optional: re-pack the Developer-ID-signed app for the store (build number: --build N, else the
# app's CFBundleVersion, which make-dist sets to the commit count of the build)
QUICKLAUNCH=dist/quicklaunch-cli-<v>-darwin-arm64 scripts/mac-sign-notarize.sh --rarxai … 
```

Each architecture gets its own folder under `--out` (default `./dist-signed`):
`darwin-<arch>/QuickLaunch.app`, `QuickLaunch-<v>-darwin-<arch>.{zip,dmg,pkg}`, the optional
`.rarxai`, and `SHA256SUMS-QuickLaunch-<v>-darwin-<arch>.txt`. A rerun replaces the `.app` instead of
copying over it (before 2026-10-19 both arches wrote one `dist-signed/QuickLaunch.app`, and `ditto`
merged them into a broken bundle; QA B2).

The script signs inside out (framework dylibs and helpers, frameworks, helper apps, the engine, the
app) with `--options runtime --timestamp`, checks `codesign --verify --deep --strict` and the team,
notarises the app (zip), the dmg and the pkg with `notarytool submit --wait`, staples each, runs
`stapler validate` and `spctl --assess` (execute / open / install), and writes
`dist-signed/darwin-<arch>/SHA256SUMS-<name>.txt`. A failed notarisation prints Apple's log and stops.
The team check reads `codesign -dvv` into a variable first: piping it into `grep -q` under
`pipefail` failed at random with SIGPIPE ("signed with the wrong team", QA B1).

`scripts/test-mac-sign-notarize.sh` runs the whole script on Linux against stub Apple tools (order,
flags, identity, notarisation, stapling, spctl, no credential in output, a `codesign -dvv` larger
than a pipe buffer (B1), per-arch folders and reruns (B2), scratch under `$TMPDIR`, the `--rarxai`
build number). It cannot show that Apple
accepts the result; only the run on the Mac does.

## Store gap found while packing

Rotten Apple's archive format refuses a symlink whose target passes through another symlink, which
is how every macOS framework is laid out (`Foo.framework/Foo -> Versions/Current/Foo`,
`Versions/Current -> A`). QuickLaunch packs a staged copy in which those links point straight at
`Versions/A/…` and warns about it; the developer's bundle and its signature are not changed (these
links are outside every code seal). Fix proposed for rotten-apple: allow in-bundle link chains
(resolve them during validation instead of refusing them).
