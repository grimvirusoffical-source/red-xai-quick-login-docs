# Paired website-DB and CMS recovery — 23:39 UTC capture

This is metadata about an actual recovery point, not a full server backup. The private [release](https://github.com/grimvirusoffical-source/red-xai-kamatera-recovery/releases/tag/cms-pair-20261103T233919Z) is published; the repository's private status and exact three asset identities were rechecked. No ciphertext, plaintext, identity or service-key file was opened during this documentation task. The existing redacted verification JSON and release metadata supplied the checks below.

## Captured and restored scope

At **2026-11-03T23:39:19Z**, coordinated native-daemon IPC backup plus quiescent support capture paired all five website databases with complete CMS media/support/audit. Existing `fl_studio_db` and `website_cms` were retained. Pair-manifest SHA-256: `41002e46e56ac9176650dcc056950216f7942b812fa1719979092ca4424ed571`.

An actual new on-server fixture used an isolated root, private network/PID namespace, original copied native binary and same scoped service key. It matched CMS state, unpublished draft, two synthetic preferences, a real decoded/reencoded WebP, all five databases, complete support files and full audit. The restored child shut down gracefully, the unique fixture stopped, and seven monitored live service baselines stayed unchanged. No second engine opened the live data directory. This depended on original binary/key/runtime artifacts outside the data pair; those prerequisites are not silently treated as files contained in this release.

The earlier masked-proc fixture had refused before credential access or native-child startup. Its later successful replacement used PID-namespace isolation. Failed artifacts were retained privately; neither that failure nor its correction is evidence of a complete whole-server restore.

## Off-server artifact and verification

| Published asset | Bytes | SHA-256 |
| --- | ---: | --- |
| `pair.age` | 10440 | `b185969aae2b325b6ede942adafed864ed2203b09aedee6ed8e80b35bf6171d0` |
| `cms-pair-verification-20261103T233919Z.json` | 1197 | `3b90c8719992b3b704b6a8485dca96f00034a465c51ba9a415beecd44fc11d3f` |
| `SHA256SUMS` | 185 | `4cb83d30cbac725ed47fb254c4f1470e1d571e6c59c32b03b8681a4606a269fe` |

Full local age authentication completed through EOF. The decrypted three-member pair archive matched its plaintext-tar hash and exact pinned pair-manifest hash. Both contained native/support archives were fully read with matching hashes/CRC checks, and every support/audit payload hash matched. Native artifact hash: `258a2da2eb43f216a47240af9e42a552f202b437444386d5b2adf537b3adac5b`; support artifact hash: `09b3ddcbd00f6b69c2567528b62b3a4dd914c4c56ccad10cdd130a8a2d9066d6`. All three draft release assets were freshly downloaded into a protected local directory and size/hash/ACL checked before publication. Only ciphertext and verification/checksum metadata were uploaded.

## Transport result and current CMS state

The one-off transport coordinator reported failure **after the actual ciphertext write**. It must not be described as completing all post-write checks. The private CMS was resumed and independently healthy (last reported PID 1105139). The write was never repeated. The retained encrypted record was read through the normal existing owner-authenticated native API; no extra developer key or authentication bypass was used. Its complete ciphertext size/hash matched, after which full local decryption/authentication was performed.

Independent owner readback matched unchanged CMS revision **4**, state SHA-256 `18480c410f5f9c3314f2ce3e811d539ae4104822678288fdda288117b322d4e6`. A source change addresses a possible startup/health timing race, but that explanation is inferred and the actual coordinator failure cause is unproven. No successful coordinator completion or live deployment of that potential fix is claimed. The transport row was created after capture; this point-in-time backup does not include later changes.

## Limits and restore dependencies

This now protects the captured website DBs and CMS media/support/audit, replacing the specific gap in the earlier 21:59 native-only backup. It does not include the original account-authority data, a full VPS image, all binaries/configuration/credentials, or any records added after capture. Off-server replacement-host application startup, power-loss recovery, owner CMS API publishing, live normal-user A/B isolation, real email delivery and optional production MFA are unverified. Existing identities, CLI, Quick Login, Secrets and the custom engine/formats have not been migrated by this recovery work.

Keep age identity and the approved CMS key outside Git/release assets; owner copies are separate recovery prerequisites. Do not infer independently tested offline access merely from a reported copy. Check exact binary/source/configuration/ownership and credential availability before an isolated replacement-host restore; do not overwrite a running deployment or start a second writer against live data.

See [verification metadata](../manifests/cms-pair-verification-20261103T233919Z.json), [release transfer metadata](../manifests/cms-pair-release-transfer-20261103T233919Z.json), [current recovery status](../manifests/recovery-status.json) and the [capture/restore runbook](CAPTURE-AND-RESTORE.md). Latest source-history encryption remains a separate pending capture.
