# Red-XAI Installers

## REDXAI 0.3.0

The Node.js CLI now supports `REDXAI bridge download`, `REDXAI bridge install` and `REDXAI update`. The platform resolver only selects published matching packages, and every download checks the release checksum, GitHub digest and advertised size before publishing a local file. Downloads never execute automatically. See [the CLI instructions](npm/README.md) for commands and platform requirements.

The source repository remains private. Public desktop downloads distribute only the tested `redxai-cli-0.3.0.tgz` package and `SHA256SUMS-cli` on a public RedXDexAiBridge release. A private GitHub release URL is not a usable anonymous download. The CLI release workflow tests Windows, Linux and macOS and prepares the package; publication and public distribution must both be verified before advertising availability.

**Standalone extensible installer framework** for multiple Red-XAI products.
Identity lives independently in [red-xai-accounts](https://github.com/grimvirusoffical-source/red-xai-accounts), including the red-X Quick Login / Quick Create Account UI.

## Commands (once the GDSSD launcher is installed on PATH)

- macOS Terminal / Linux: `GDSSD Install` and `GDSSD Install-CloudCLI`
- Windows CMD: `GDSSD Install` and `GDSSD Install-CloudCLI`
- Windows PowerShell: `GDSSD Install` and `GDSSD Install-CloudCLI`

Bootstrap source: `bin/gdssd` (POSIX) and `bin/GDSSD.cmd`/`bin/GDSSD.ps1` (Windows). The launcher must first be distributed/installed via a trusted release; invoking the command on a fresh machine is **not yet supported**.

## Adding another Red-XAI app

Add an `apps/<app-id>.json` registry descriptor containing app ID, command, supported platforms, release artifact locations and Red-XAI OAuth client ID. Then implement a corresponding launcher and package/install adapter under `bin/` and `scripts/`. Verify the signed release and its content before installation. Do not allow arbitrary code execution from untrusted registry JSON. PRs must include platform tests.

## Status and security

This repository is a **development scaffold**. It does not yet offer production-ready installer delivery or CloudCLI authentication. Published installers, signed release metadata, macOS notarization, Linux verification, and end-to-end install tests remain prerequisites. The commands deliberately fail rather than claim to activate storage. The account system is in a different repository, and Receiver creation must be authorized by OIDC `sub` and enforced server-side. Never store passwords or private signing keys here.

Existing draft GenDragoon [bootstrap PR #21](https://github.com/grimvirusoffical-source/gendragoon-cloud-ssd/pull/21) is superseded architecturally by this shared installer project; it has not been deleted or merged.


## Package managers

The npm package lives in `npm/` and installs the `REDXAI` and `redxai` executables.
It can be tested today from a trusted local clone:

```sh
npm install -g ./npm
REDXAI help
```

Once the package owner signs in with `npm login` and publishes the package
with `cd npm && npm publish --access public`, users can use:

```sh
npm install -g redxai
```

Publishing requires access to the npm account; installing from a local clone
does not imply that the package is available in the public registry.

**Homebrew is not published yet.** A functioning `brew install` formula
requires an accessible immutable source archive or signed release with a
verified checksum. This repository is currently private, so a public formula
must not reference its inaccessible GitHub source tarball. A Homebrew tap or
core formula can follow after publishing a publicly accessible release.

The actual native app and CloudCLI still depend on signed GenDragoon release
artifacts and the live Red-XAI auth/Receiver backend.
