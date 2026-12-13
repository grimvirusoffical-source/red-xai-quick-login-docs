# Owner-local committed Git source snapshots

## Latest coverage note

The newest [private encrypted committed-history release](https://github.com/grimvirusoffical-source/red-xai-kamatera-recovery/releases/tag/source-20261104T025232Z-7d60f25af043) is `source-20261104T025232Z-7d60f25af043`. It preserves all selected committed refs and these HEADs:

| Repository label | Selected HEAD |
| --- | --- |
| accounts | `5045f05b0c54f41f99d40ed2366cbcb8c58ec54f` |
| bridge | `9b2cb61c920d89bed845d460bb2d5aaddb6d11c7` |
| cli | `5078e29544487cf423b5f302699c013dba4d4b1e` |
| native | `1a25caa34fa15427fe1acbb1432bb9bc4cb57d65` |
| quicklogin | `601f3b3fcf6463cb71d89f4856efbc297c91c34c` |
| secrets | `69e2b6b2de421083d7a4782a7514756488fb30b8` |
| vortex | `64e48f844fb5a35793c37c62d1ef53297fc335c8` |
| website | `ce4408632446225462a4f9bdce7f365b55822fe2` |

Full age authentication, strict tar validation, exact HEAD/ref comparison, fresh bare restore and Git fsck passed for all eight. The five release assets were freshly downloaded and matched by size, SHA-256 and GitHub digest in a private directory before publication; private ACLs and repository privacy were checked. `sources.age` is 29,682,952 bytes, SHA-256 `b537af66fc0836d256276d0123b291673da4f42db700adf9a24ccb008cbe9696`; the independently recorded transfer hash is `488c33b2d661312a25bcf470de0e4a83d3dcab45d46f5ce999c3c65733b66945`.

The [verification receipt](../manifests/source-verification-20261104T025232Z.json) and [transfer receipt](../manifests/source-release-transfer-20261104T025232Z.json) record the exact scope. Bridge history includes the public CLI preview tag. Dirty counts remain explicitly unknown because working content was not read. Later commits, uncommitted files, original account data and the full VPS are excluded. The paired CMS data release remains a separate data/support recovery point. The previous `source-20261104T020514Z-677be3cddf17` release and its [verification](../manifests/source-verification-20261104T020514Z.json) and [transfer](../manifests/source-release-transfer-20261104T020514Z.json) receipts remain historical recovery points.

This is **source recovery tooling**, separate from the Linux server/application capture in [CAPTURE-AND-RESTORE.md](CAPTURE-AND-RESTORE.md). It does not connect to Kamatera, GitHub or another server, upload anything, change account authorities, or mark an application/server backup complete.

## Exact scope

`scripts/source_snapshots.py capture` accepts an explicit label and local directory for each repository. It creates Git bundles from all declared refs and that selected worktree's committed HEAD, checks those refs for stability, streams a fixed tar of only those bundles and a redacted source manifest into official age, then publishes bounded ciphertext and hashes atomically. Explicit revisions avoid unrelated linked-worktree pseudo-HEADs; select another detached worktree separately if its unreferenced HEAD must also be preserved. No plaintext tar is written. Temporary plaintext bundles exist only under the explicitly supplied checked private scratch root and are removed by the helper.

The encrypted source manifest contains supplied repository labels, HEAD and Git refs, bundle sizes/hashes, and aggregate working-tree metadata. It omits local source directory paths, remote URLs, filenames, local Git configuration, environment values and credential contents. The tar whitelist accepts only `source-manifest.json` and `bundles/<safe-label>.bundle`; `.git/config`, credentials, symlinks, device nodes, identities and arbitrary extra files cannot appear as standalone archive members.

Git history itself can contain sensitive objects previously committed or stashed. Those objects are preserved inside the encrypted bundles; this tool does not read or redact their file contents, rewrite history, or claim that old committed secrets have been removed. The real recovery identity must never be committed or placed inside a selected repository. This archive format never adds that identity or any working credential/key file as a sidecar.

**Excluded:** uncommitted/staged working changes, untracked/ignored files, reflog-only/dangling objects, external submodule histories, LFS objects stored outside Git, services, binaries not committed to Git, running account/session data, databases, volumes, deployment state and provider configuration. Each required submodule repository must be listed independently. A dirty candidate's current working edits are not preserved by its committed-history bundle; coordinate reviewed commits separately if those edits must be recoverable. The helper never commits, fetches from a network, checks out application files or runs repository hooks.

Exact full dirty counts would require Git to inspect working contents. Instead:

- `stagedPathCount` comes from the index versus HEAD.
- `dirtyCount` and `unstagedDirtyCount` remain `null`, explicitly marked `unknown-no-working-content-read`.
- `untrackedIncludingIgnoredCount` is a filename-only count excluding `.git` internals and tracked submodule directories. It deliberately includes ignored files and is not ordinary `git status` semantics. If the metadata traversal bound is reached or a directory cannot be inspected, the count is `null` and `worktreeInventoryComplete` is false; no uninspected path is traversed.

## Owner preparation

1. Use Python 3.9+ and a reviewed local Git installation. Test recovery on the same object-format-compatible Git version or newer. Shallow repositories are rejected; missing promised objects fail rather than triggering a network fetch.
2. Obtain the official **age v1.3.2** binary through its [official release](https://github.com/FiloSottile/age/releases/tag/v1.3.2). Verify release provenance/platform checksums independently before extracting/installing it. Record the resulting trusted executable SHA-256; the helper requires that pin and the version. A version string or hashing an unreviewed download alone does not establish provenance. The scripts do not download tools.
3. Independently verify the public recipient fingerprint for `recipients/kamatera.pub`. Capture pins exactly that native recipient in memory. It accepts no recipient plugin or substitute public-key path from the CLI. No decryption identity is needed for capture.
4. Prepare existing scratch and output directories **outside every Git repository**, preferably on an owner-controlled encrypted local volume. On Linux/macOS they must be owned by the current user with mode 0700. On Windows the ACL may allow only the current user, SYSTEM and Administrators; remove broad inherited grants through the normal Security settings for these newly created recovery directories. The helper checks the ACL and refuses broad access; it does not rewrite arbitrary existing directory ACLs.
5. Keep the actual identity in a separate owner-controlled location outside Git, output and scratch. The verification helper only validates its path metadata and passes the path to official age; it never opens, hashes, copies or prints identity contents. Preserve independent offline copies through the owner's normal process.
6. Choose explicit byte/reserve/time bounds and free space. Capture needs room for the maximum plaintext bundles in scratch plus ciphertext in output, keeping the reserve on both volumes. Verification preflights at least three times the configured maximum plus 16 MiB overhead and the reserve. Fresh bare restore disk growth is checked and monitored. The reserve provides room for bounded in-flight writes; these checks are not an operating-system disk quota.

## Capture after review

Run from the private recovery repository. Replace every placeholder with reviewed values; the example is not an already executed capture:

```powershell
python .\scripts\source_snapshots.py capture `
  --repo website 'C:\ReviewedSource\website-rebuild' `
  --repo redx 'C:\ReviewedSource\redx' `
  --scratch-root 'D:\OwnerRecovery\source-scratch' `
  --output-directory 'D:\OwnerRecovery\encrypted-sources' `
  --age 'C:\OwnerTools\age.exe' `
  --git 'C:\Program Files\Git\cmd\git.exe' `
  --age-sha256 'REPLACE_WITH_REVIEWED_BINARY_SHA256' `
  --recipient-sha256 'REPLACE_WITH_TRUSTED_PUBLIC_RECIPIENT_SHA256' `
  --maximum-bytes 2147483648 `
  --reserve-bytes 1073741824 `
  --maximum-worktree-entries 1000000 `
  --timeout-seconds 3600
```

`--repo` is repeatable; use unique lowercase letters/digits/hyphens for labels. Supply actual repository roots, including a bare repository's root when applicable. Paths are data in argv, never shell fragments. Git is configured without global/system credentials, repository hooks, fsmonitor, replacement-object interpretation, lazy network fetching or network protocols. A changed HEAD/ref causes failure rather than a misleading successful snapshot.

A successful new output directory contains only:

```text
source-<UTC>-<random>/
  sources.age
  source-transfer.json
  SHA256SUMS
```

The helper prints a trusted SHA-256 of `source-transfer.json`. Record it independently with the snapshot identifier; do not rely only on hashes downloaded alongside an untrusted archive. `source-transfer.json` is deliberately redacted and unencrypted: ciphertext size/hash, recipient/tool fingerprints, repository count and source-only status. The detailed source manifest stays encrypted. Failed work remains under an explicitly `.partial` output name and must not be called a completed source snapshot.

No upload or Git operation follows capture. Review artifact names and independently store an encrypted second copy through an explicitly authorized process.

## Offline verification and fresh bare restore

Only on the owner-controlled recovery machine, after reviewing the helper and placing the actual identity outside Git/output/scratch:

```powershell
python .\scripts\source_snapshots.py verify `
  --directory 'D:\OwnerRecovery\encrypted-sources\source-REPLACE_WITH_SNAPSHOT_ID' `
  --expected-transfer-sha256 'REPLACE_WITH_INDEPENDENTLY_RECORDED_TRANSFER_SHA256' `
  --identity 'E:\OwnerOffline\age-identity.txt' `
  --scratch-root 'D:\OwnerRecovery\verify-scratch' `
  --report 'D:\OwnerRecovery\reports\source-verification.json' `
  --age 'C:\OwnerTools\age.exe' `
  --git 'C:\Program Files\Git\cmd\git.exe' `
  --age-sha256 'REPLACE_WITH_REVIEWED_BINARY_SHA256' `
  --maximum-bytes 2147483648 `
  --reserve-bytes 1073741824 `
  --timeout-seconds 3600
```

Only the identity **path** is an argument; never paste its contents into commands, chats or logs. The report directory must already be private and outside Git. An existing report is never overwritten.

The helper verifies the independently anchored transfer hash, whole ciphertext length/hash, full official age authentication through EOF and exit 0, the inner manifest hash, every bundle hash, and the fixed tar structure/end markers. It rejects links, traversal, duplicate/reordered/extra members, extended tar headers and hidden trailing content. It writes known bundle filenames to private quarantine without any general extraction operation. **No Git fetch or bundle parsing starts until all authentication and archive checks finish.**

It then verifies each self-contained bundle in a fresh empty bare repository, fetches only that local validated bundle with empty templates/hooks and network protocols disabled, checks exact HEAD/refs, and runs `git fsck --full --strict`. It never checks out or runs recovered application code. Successful and failed temporary restore directories are removed only after checking that their generated absolute paths remain children of the explicitly supplied scratch root. No arbitrary cleanup target is accepted.

The final report records committed-source verification only. It deliberately leaves `serverCaptureComplete` false, `applicationDataCaptured` false and `applicationRestoreVerification` `not-run`. Source reconstruction, production deployment validation, account preservation and actual application/data restore still require their separate reviewed procedures.

## Validation scope

Run the disposable source/Git/tar fixtures:

```powershell
python -m unittest discover -s scripts -p test_source_snapshots.py -v
```

These tests create only synthetic temporary Git repositories, tracked text and ignored synthetic placeholders outside this repository. They verify stable HEAD/refs, detached HEAD, metadata-only counts, fresh bare restoration/fsck, private-directory checks, tar allowlisting, path/link/duplicate/trailer rejection, hashes/budgets and the fail-closed age-exit gate. A publication/cleanup test mocks encryption and private-root validation while exercising real disposable Git bundles and atomic output publication; its fake ciphertext is never a real recovery artifact. They do not use or generate a real identity, encrypt a real source archive, contact production, or establish server recoverability. The age-exit test uses a deliberately failing mock; it is not a cryptographic integration test.

Root/owner execution of real source capture and real-identity verification is a separate post-review step. Leave the server/application capture status in `manifests/recovery-status.json` uncompleted until real server artifacts and restore checks exist.
