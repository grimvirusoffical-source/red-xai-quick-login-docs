# Security model

Red-SecretsXAI is built on standard, well-studied primitives: Argon2id, ChaCha20-Poly1305, HKDF-SHA256 and BLAKE2b, implemented from scratch in `librsx` and checked against official test vectors in every SDK. Community testing, fuzzing and review are always welcome; see [Responsible disclosure](#responsible-disclosure).

## What is protected

| Asset | Protection |
|---|---|
| Contents of messages, files, folders and drives | ChaCha20-Poly1305 under per-file keys derived with HKDF |
| Integrity: no tampering, truncation, reordering, appending or downgrade | Per-chunk tags, authenticated header, counter and final-chunk flag, strict end-of-file check, authenticated capability bits |
| Payload size | Size-band padding: a sealed blob reveals only its band |
| Archive metadata (paths, modes, sizes, times) | Stored inside the ciphertext |
| The master key in the keymap | Argon2id (256 MiB, t=3, 4 lanes) plus ChaCha20-Poly1305, optional hardware binding |
| Keymap freshness | Authenticated generation counter detects rollback to an old copy |
| Keys in use | Native memory behind opaque handles, wiped on close and on every error path |
| How many secrets a container holds | Decoy containers with header-less, random-looking, fixed-size slots |
| Past messages in a series | Forward-secure ratchet wipes each key after use |

## Threats handled

- **Someone holding your sealed files or red-X PNGs** gets only ciphertext without your key material and password.
- **Someone holding a keymap or a password-mode file** has to pay the full memory-hard Argon2id cost for every single password guess.
- **Active tampering:** any modified, truncated, reordered, duplicated or appended data fails authentication, and nothing partial is ever marked complete.
- **Downgrade attempts:** readers authenticate the format version and capabilities and can require padding.
- **Malicious archives:** extraction refuses absolute paths, `..` escapes, unsafe links and setuid bits by default, and never overwrites existing files.
- **Hostile inputs:** parsers check bounds before allocating (Argon2 parameters, associated data length, blob size, chunk count, image dimensions).
- **Coercion:** a decoy password opens a believable payload, and nothing in the container shows that another one exists.
- **Losing a machine or a USB stick:** key cards, verified keymap backups and the classic 256-bit recovery key bring your data back.

## Password mode and port mode

- **Password mode** embeds an Argon2id-protected keymap in each file, so the file and the password are all you need.
- **Port mode** keeps the keymap apart from your files, so an attacker needs both your files *and* your port, plus your password. Hardware binding, key cards, backups and the tripwire all build on the port.

## The red-X carrier

The cryptography protects your data; the red-X image is how it travels. The carrier only ever handles ciphertext, never a password or a plaintext byte, and its own checks (Reed–Solomon, CRC) sit in front of the AEAD, which authenticates every byte before anything is released.

## Tips for the strongest setup

- **Use a long, unique passphrase.** Argon2id makes every guess expensive; a strong passphrase makes guessing hopeless.
- **Back up your key material the moment you create it:** print key cards, write down the recovery key, or make a verified keymap backup, and keep the copies offline in separate places. Red-SecretsXAI has no backdoor, reset or escrow, so these backups are your way back in.
- **Keep the port offline** when you are not using it, and close sessions when you are done.
- **Prefer hardware binding** on laptops. `hw_provider_strength()` tells you whether the token is held by a TPM, sealed by the OS or kept in a protected file.
- **Pass passwords as byte buffers** (`bytearray`, `byte[]`, `Buffer`) so they can be wiped after use.
- **Send carriers as PNG files** so they arrive byte for byte.
- **Keep your OS and dependencies current**, including Pillow, which reads PNGs.

## Engineering practices

- Official vectors for every primitive (FIPS 180-4; RFC 4231, 5869, 7693, 8439, 9106) plus Red-SecretsXAI format vectors with positive and negative cases, run in all five SDKs.
- Differential tests between the fast SIMD paths and the reference code.
- ASan/UBSan builds and fuzz harnesses for the parsers.
- A failure-injection lab: bit flips, truncation, trailing bytes, downgrades, bad magic and empty input are all rejected.
- A shipping library with no test hooks and no environment-variable overrides.
- Versioned ABI and formats: every change bumps the ABI version and keeps older files readable.

## Responsible disclosure

Please report vulnerabilities **privately** to **[support@infected-nation.com](mailto:support@infected-nation.com)** with the subject line `SECURITY: Red-SecretsXAI`.

Include:

- the affected component (librsx, SDK, image layer, CLI) and the version or commit;
- a description, its impact, and reproduction steps or a proof of concept;
- whether the issue is already public.

Our commitments:

- acknowledge your report within **[N] business days**;
- keep you updated while we work on a fix;
- credit you in the release notes if you want;
- coordinate a disclosure date with you (we suggest up to 90 days).

Please don't open public issues for undisclosed vulnerabilities, access other people's data, or degrade services while testing. We won't pursue legal action against good-faith research that follows this policy.
