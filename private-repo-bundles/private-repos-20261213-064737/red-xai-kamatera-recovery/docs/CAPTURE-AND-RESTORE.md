# Encrypted recovery capture and verification

This is a prepared procedure, not evidence that the server has been backed up. Read `manifests/recovery-status.json` before relying on this repository. A completed encrypted capture, independently verified download, successful decryption, and an isolated application restore are separate milestones.

The legacy account authority has no matching recovered source yet. Its exact deployed executable, its configuration, its data, and its service definition are required. A different account service or a freshly rebuilt repository cannot replace those artifacts without proving compatibility.

## Boundaries and prerequisites

- Perform capture only on the owner's authorized Linux Kamatera host. Capture reads source files and does not stop services, freeze filesystems, change database settings, or restart anything. Reading may cause filesystem bookkeeping; GNU tar uses `--atime-preserve=system` to avoid updating access times where supported.
- Capture needs root, Python 3.9+, GNU tar with ACL/xattr/SELinux support, and the official **age v1.3.2** executable for that Linux architecture. Confirm the binary's release provenance and platform checksum separately before installing it; printing `--version` is not a provenance check. Keep a copy of that reviewed release/checksum information with recovery records. These scripts do not download or install software.
- Keep the decryption identity off Kamatera, Git, release assets, terminal history, shell arguments, application logs, and shared folders. Capture uses only the public recipient from `recipients/kamatera.pub`. Preserve the private identity in at least two owner-controlled offline locations and test access independently. Losing the identity makes the archive unrecoverable.
- Verify the public recipient file SHA-256 against the owner's trusted copy. Capture requires that exact digest and pins the validated public recipient in memory for every archive. Only one native classic or post-quantum age recipient is accepted; no recipient plugins are loaded by capture. Do not replace the recipient from an untrusted checkout.
- Choose a local output directory on a filesystem with enough free space for the **maximum encrypted bytes plus a fixed reserved free space**. An uncompressed full tar can be substantially larger than `du`'s allocated-byte output. Account for sparse files, duplicate bind mounts, tar headers, ACLs/xattrs, native dumps, growth, and encryption overhead. Streaming is uncompressed to avoid assuming a compression ratio.
- Native database backups are application-specific work. Inventory every data service and its storage first. Obtain and verify native dumps or coordinated snapshots by the engine's documented procedure. Do not assume a live copy of SQLite, PostgreSQL, MySQL, Redis, container volumes, or another data directory is application consistent. These scripts deliberately do not issue database commands.

## 1. Inventory and review on the source server

Place scripts and the public recipient on the server through the authorized administration path. Create a mode-0700 output directory outside any repository. Save the generated plan in a mode-0700 private working directory, also outside Git:

```sh
umask 077
python3 /owner-tools/capture_linux.py inventory \
  --output-directory /var/backups/red-xai-encrypted \
  --plan-output /root/recovery-preflight.json
```

The output directory must already exist. The template contains the mount inventory and free bytes; it intentionally cannot be used until reviewed. Do not commit the populated plan because it contains server paths and metadata. Its completed contents are encrypted into the capture.

Review the actual mount list, block devices, filesystem types, root volume size, free space and total storage. Review service unit definitions, executable paths, deployment revisions, containers and their bind mounts/volumes, cron/timers, system users/groups, packages, firewall configuration, boot layout and network/tunnel configuration. Record application dependencies and versions without printing credentials. For a running executable that has been deleted or replaced on disk, preserve its exact executable through a separately reviewed read-only procedure; simply archiving the pathname may capture a different binary.

Fill in every template field:

- `reviewed: true`, the exact `recipientFile` and its reviewed `recipientSha256`.
- Positive integer `minimumFreeReserveBytes` and `maximumEncryptedBytes`, supported by the disk estimate. `chunkBytes` defaults to 1 GiB and cannot exceed 1 GiB.
- One `mountDecisions` entry per inventoried mount ID, with `action` and a concrete `reason`. Use `include` for every persistent mounted filesystem that must be recovered; use `exclude-pseudo` for reviewed kernel/volatile mounts; use `exclude-intentional` only for an explicitly accepted omission. Tmpfs and other volatile storage can hold important app data: document how that data is recovered before excluding it. Pseudo filesystems cannot be included as tar sources. Do not hide data omissions as pseudo filesystems.
- `outputExclusionPaths` lists the output directory and its aliases through same-device bind mounts. Review every entry. The script recomputes this list and excludes all aliases so it cannot read its own growing ciphertext through another mounted path. An included mount whose entire tree is inside an output exclusion is rejected; move the output or explicitly exclude that mount. An output directory at an included mount's root is also rejected.
- `requiredArtifacts`: absolute regular-file paths for the exact original deployed binaries (`role: binary`), service/configuration files (`role: configuration`), and completed native dump files (`role: native-data`). Do not put secret values into the plan. Include the legacy account executable and original account configuration. The script checks these paths are captured and hashes them before/after capture; symlink inputs must be resolved to their real file paths. A matching before/after hash cannot prove a live file never changed in between.
- `nativeBackups`: every discovered database/data service, with `application`, `engine`, `scope` and `status`. A `captured` entry also requires `completedUtc` and a `path` matching a required `native-data` artifact. A `not-captured` entry requires a concrete `reason`. A path to a live database is not a native dump. If no data engine exists, explicitly record that finding with `status: not-captured` and its reason/scope; do not leave the list empty.
- `consistency` must remain `live-filesystem-not-application-consistent`. `consistencyNotes` must describe actual native-dump coverage, timing and remaining risks. Native dumps may have their own consistency guarantees, but they do not make the surrounding live filesystem capture atomic.

For example, a **synthetic** artifact entry has this shape; replace the placeholders only in the private plan:

```json
{
  "requiredArtifacts": [
    {"role": "binary", "path": "/opt/example/account-server"},
    {"role": "configuration", "path": "/etc/systemd/system/example.service"},
    {"role": "native-data", "path": "/root/native-backups/example-dump.sql"}
  ],
  "nativeBackups": [{
    "application": "example", "engine": "example-engine", "scope": "reviewed database scope",
    "status": "captured", "completedUtc": "REPLACE_WITH_ACTUAL_UTC",
    "path": "/root/native-backups/example-dump.sql"
  }]
}
```

Keep completed native dump files immutable for the capture. They must be on an included mount **outside the encrypted output directory**, since that directory is excluded from every archive. Include encrypted configuration, account stores, tunnel credentials, SSH administration material and secrets in the archive as necessary for recovery, never as plaintext Git files. Do not transfer plaintext dump files or a populated private plan.

## 2. Capture without changing services

```sh
umask 077
python3 /owner-tools/capture_linux.py capture \
  --plan /root/recovery-preflight.json \
  --age /owner-tools/age
```

The script verifies the exact reviewed mount inventory immediately before and throughout capture. If mounts changed, regenerate and review the plan; do not edit the fingerprint to bypass the check. Duplicate overmounted targets and non-directory included mounts fail closed and need a separately reviewed method.

Each included mount gets an independent GNU tar stream with numeric ownership, permissions, hard links/symlinks, ACLs, xattrs, SELinux metadata and sparse-file support. Tar preserves symlinks rather than following them; required-artifact paths must resolve to real files without symlink parents. Every nested mount is explicitly excluded from its parent's stream, including same-device bind mounts; included nested mounts receive their own archive. Kernel/volatile mounts and every intentional omission remain recorded in encrypted metadata. No application directory or deployed binary is excluded by a generic application filter.

Coverage is the reviewed visible mounted trees in the capture process's mount namespace, with the listed output/pseudo/intentional exclusions. Files hidden beneath active mounts and mounts visible only in another process/container's private namespace are not automatically covered. Review container volumes and external services separately. Unsupported non-directory mounts and overmounted targets need a separately reviewed capture method. The included mounts are captured sequentially, so their archives do not represent a single instant across filesystems. A successful `captureComplete` flag means the declared capture operation finished; it does not mean every server dependency is present or recoverable.

Tar streams go straight to age, then to ciphertext chunks. No intermediate plaintext tar is written. The script enforces the total encrypted byte budget and free-space reserve during writes, retains incomplete ciphertext in a `.partial` directory on failure, syncs completed file and directory entries, and publishes a timestamped completed directory by same-filesystem atomic rename only after all tar/age commands succeed. Any nonzero tar exit (including changed files) prevents publication. Do not upload `.partial` output. A final directory still needs integrity verification before transfer, especially if a storage error or interruption occurred around publication. After interruption, review space and remove only the specific incomplete output directory if appropriate.

Sockets and other tar warnings can occur even with exit 0. Only diagnostic byte counts and hashes are retained, inside encrypted metadata; stderr content is not printed or stored in plaintext. `tarDiagnosticsPresent` is an explicit review flag. It is not proof of omitted data or proof of completeness. Inspect the source inventory and capture scope before accepting the result.

The completed set contains `*.age.partNNNNNN`, `transfer-manifest.json` and `SHA256SUMS`. Filesystem-to-mount mapping, full plan, artifact hashes and diagnostics live in the **encrypted metadata archive**. The transfer manifest contains only encrypted artifact hashes/sizes, generic labels and honest consistency/verification status. Capture does not image the partition table, bootloader, provider configuration, RAM, or external managed services; it is not a bootable disk image.

## 3. Verify, transfer and retain privately

Record the SHA-256 of `transfer-manifest.json` independently before transfer, with the capture time and repository/release ID. Then verify the completed directory on the server without any private identity:

```sh
python3 /owner-tools/verify_capture.py \
  --directory /var/backups/red-xai-encrypted/CAPTURE_ID \
  --expected-manifest-sha256 TRUSTED_64_HEX_DIGEST \
  --report /root/capture-local-integrity.json
```

Transfer only the completed ciphertext chunks and non-secret manifests to an owner-controlled machine, verify against the independently recorded digest again, and upload the complete set as **private release assets** of `grimvirusoffical-source/red-xai-kamatera-recovery`. Confirm repository privacy before upload. This procedure does not publish or upload anything automatically. Never put large ciphertext archives in Git blobs; chunking keeps release assets manageable. Do not create a public download link, put tokens in URLs, overwrite previous verified releases, or discard the server copy yet.

Download the assets back into a fresh empty directory, verify all lengths/chunk hashes/whole-stream hashes against the trusted manifest again, and record the release ID, capture ID, verification time and result in a redacted recovery record. SHA-256 detects corruption when anchored to the trusted recorded digest; it is not a signature. An attacker able to replace both data and untrusted hashes can replace both.

Commit only reviewed source, scripts, templates, redacted source/deployment manifests and verification status. Review the staged diff and filenames before commit. `.gitignore` is a guardrail, not a guarantee. Preserve a second independent encrypted copy outside Kamatera and GitHub, plus offline private-key copies. Do not mark `serverArchive` captured or transfer verified until the real artifact exists and those checks have passed.

## 4. Authenticate and inspect on an owner-controlled recovery host

Use the offline identity on an owner-controlled Linux recovery machine, never by uploading it to Kamatera or GitHub. This check decrypts into pipes and discards plaintext; `--check-tar` checks each filesystem archive's structure without extracting it:

```sh
umask 077
python3 /owner-tools/verify_capture.py \
  --directory /recovery/downloaded/CAPTURE_ID \
  --expected-manifest-sha256 TRUSTED_64_HEX_DIGEST \
  --identity /offline-owner-device/kamatera-identity.txt \
  --age /owner-tools/age --check-tar \
  --report /recovery/capture-authentication.json
```

A zero exit confirms only the requested hashes, full age authentication and tar parsing. The report deliberately leaves application restore verification `not-run`. Even a cryptographically intact archive can contain an inconsistent database or miss an external dependency.

To inspect private metadata, first pass the complete checks above, then concatenate only the ordered `metadata` parts from the trusted manifest and decrypt into a protected mode-0600 file in the isolated recovery workspace. Review it locally; do not print it into shared logs, commit it, or paste credential-bearing content into chats. Never concatenate parts using an unvalidated filename glob or rely on lexicographic sorting across different archive labels.

## 5. Isolated restore drill and application checks

Restore only onto an empty disposable Linux filesystem/VM under the owner's control. Disable outbound network and public inbound traffic initially. Use an empty mount point for each included captured filesystem and review the encrypted mapping first. Do not extract a trusted-but-sensitive full server archive on a normal workstation, into the running root filesystem, or over existing files. Restored units, cron jobs and credentials must not run automatically during inspection.

For each filesystem archive, after successful full authentication, stage a decrypted tar in a protected recovery volume with sufficient space, confirm age returned 0, then extract with GNU tar as root into the corresponding empty target filesystem using `--numeric-owner --same-owner --same-permissions --acls --xattrs --xattrs-include='*' --selinux --sparse`. Use a temporary plaintext tar name and rename only after the complete decrypt succeeds. Review archive paths/links before extraction. Keep the volume isolated and encrypted at rest; remove only the specifically created staging files after review. These scripts intentionally do not perform extraction, destructive partitioning, bootloader installation or service startup.

Verify numeric users/groups, executable modes, service files, required binary SHA-256 values, ACLs/xattrs/capabilities, symlink/hard-link targets and storage mount layout. Filesystem capabilities depend on xattrs; a matching file hash alone does not preserve them. Before extracting non-user xattr namespaces, confirm their binary compatibility with the target OS/filesystem and SELinux policy. Recreate provider networking, partitions and bootloader separately where a bootable replacement is needed; use the original OS/architecture and recorded package/runtime versions.

Restore each database with its engine's native procedure and run engine integrity checks. Record exact dump time, restore commands/results and any replay/migration required. Test the original account authority and deployed application binaries against recovered data/configuration. Then test registration, login, session/token compatibility, existing identities, normal A/B tenant isolation, owner authorization, API contracts, Quick Login, CLI, Secrets, Host and DB client compatibility with controlled synthetic accounts. Do not exercise one user's data with another user's credentials.

Keep the replacement isolated until the owner approves a cutover. Reconnect the owner-controlled Cloudflare tunnel using its authenticated normal administration flow only after isolated tests pass; avoid running the original and replacement writers simultaneously. Do not rotate credentials, migrate accounts, change DNS/tunnels, delete archives or decommission the original host as an automatic part of this drill.

Only then record `restoreVerification: verified` with actual date, isolated host/OS, artifact/release IDs, checks performed and limitations. Describe the scope precisely: restoring application services is different from demonstrating a bootable whole-server replacement. Do not claim full recovery when source, native data, a required filesystem, identity compatibility, external dependencies, or boot/provider steps remain unverified.

## Validation and references

`scripts/test_synthetic.py` generates temporary test-only identities and synthetic tar data outside the repository. It tests encryption/decryption, ordered chunk and whole-stream hashes, corrupted/truncated/missing/reordered parts, wrong identity rejection, age final-tag authentication, byte budgets/free reserve and mount/bind-alias/output exclusion construction. A mocked capture test supplies a synthetic tar producer: root/mount/plan checks and Linux directory sync are mocked, while age, ciphertext files, tar-failure publication rejection and successful directory publication/authentication are exercised locally. It does not connect to a server or use the real identity. Run it with explicit paths to official age/age-keygen binaries. No Linux capture or real application restore is implied by these tests. `manifests/tooling-validation.json` records the exact synthetic scope and unrun integration/restore checks.

The age CLI flags and requirement for a successful full-length exit follow the [official v1.3.2 age manual](https://github.com/FiloSottile/age/blob/v1.3.2/doc/age.1). Obtain binaries through the [official v1.3.2 release](https://github.com/FiloSottile/age/releases/tag/v1.3.2). Archive metadata behavior is described by the [GNU tar manual](https://www.gnu.org/software/tar/manual/html_node/Extended-File-Attributes.html) and [filesystem boundaries documentation](https://www.gnu.org/software/tar/manual/html_node/one.html).
