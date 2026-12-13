# FAQ

## Basics

**What is Red-SecretsXAI?**
An encryption library and toolkit by Red-XAI LLC. A from-scratch C++ core, `librsx`, seals your data with Argon2id and ChaCha20-Poly1305, and a visual carrier can deliver the result as a red-X PNG. SDKs cover Python, C++, C#, Java and JavaScript.

**What can I encrypt?**
Text, any single file, folders, app bundles, projects and repositories, zips and installers, disk images and whole drives.

**What does a sealed file look like?**
A `.Red_SecretXAI` file. By default the easy `encrypt_file` call writes it as a red-X PNG that opens in any image viewer. Text becomes a one-line token that starts with `RXAI2.`.

**Can I open a file in a different language from the one that sealed it?**
Yes. Every SDK calls the same core and writes the same format.

## Passwords and keys

**What is the difference between password mode and port mode?**
Password mode is self-contained: the file plus the password is all you need. Port mode keeps your master key in a `.red-xai-port` folder (ideally on an offline USB stick) and unlocks the advanced features: folders, drives, decoys, key cards, hardware binding and keymap backups.

**I forgot my password. What now?**
Rebuild the keymap from any *k* of your red-X key cards and choose a new password, restore a verified keymap backup, or unlock a classic port with its 256-bit recovery key.

**How do key cards work?**
Your master key is split into *n* Shamir shares and each share is printed as a red-X image. Any *k* cards rebuild the key; fewer reveal nothing. Combining checks an authenticated tag, so a wrong or forged card is caught.

**What does hardware binding do?**
It mixes a token sealed by your machine's TPM, Keychain or DPAPI into the keymap key, tying that keymap to the machine. `hw_provider_name()` tells you which provider was used.

**Can I change my password?**
Yes. `change_password` rewraps the master key under the new password with a fresh salt and nonce. Your sealed files stay as they are.

**What is the tripwire?**
An optional port setting that erases every password-unlockable copy of the keymap after repeated failed unlock attempts. Your recovery key still opens the port afterwards.

## Features

**How do decoy passwords work?**
One container holds several payloads in fixed slots. Each password opens its own payload, and unused slots are random, so the container looks the same no matter how many passwords it holds.

**What are size bands?**
Ten fixed sizes from 383 B to 67,128,447 B. Data is padded to the smallest band that fits, so the size of a sealed blob reveals only its band.

**What is the ratchet for?**
Series of messages, frames or images. Each step derives a fresh key and wipes the previous one, so a key captured later cannot open earlier messages.

**What is the outer layer?**
An optional ARX-Feistel wrap over a whole sealed blob that diffuses every byte, including the inner header.

**Can I see what is inside an archive without extracting it?**
Yes: `archive_preview` (or `redsecrets archive-preview`) lists paths, types, sizes and times and writes nothing.

**Can I cancel a long job?**
Yes. Every SDK takes a progress callback and a cancel signal (`threading.Event`, `AbortSignal`, `CancellationToken`, `AtomicBoolean` or `volatile int*`). A cancelled job cleans up after itself.

## The red-X image

**How much data fits in one image?**
Use the capacity planner: `capacity.plan(len(blob))` returns the image size. The verified range runs from 383 B to 67,128,447 B.

**What if the image is scratched or partly erased?**
Reed–Solomon error correction with interleaving heals damaged patches automatically, guided by a per-module confidence map. `damage_recover.decode_robust` adds deskew, deblur and fill stages for tough scans.

**Which image formats work?**
PNG, end to end. Send carriers as files or attachments so they arrive byte for byte.

**Can I change how an image looks?**
Yes. `rerender` re-encodes the carrier with new settings (glyph size, chromatic parity, pyramid, operators) without the password and without decrypting.

**Can I spread one secret across several images?**
Yes. Fountain split writes *n* images and rebuilds the payload with one to spare: with 4-of-6, any five images work.

**Does the image contain my password?**
No. The image only ever carries ciphertext; the password stays with you.

## Platforms

**Which platforms are supported?**
Prebuilt native libraries ship for Linux x86_64, Linux aarch64 and Windows x86_64. Everywhere else, build `librsx` with CMake in one step.

**Which language versions do I need?**
Python 3.10+, Node 18+, .NET 8, JDK 21 with `--enable-preview`, and C++17.

**Is there a command line?**
Yes: `python -m redsecretsxai --help`. See the [CLI guide](cli.md).

## Project

**Who makes Red-SecretsXAI?**
Red-XAI LLC. Contact support@infected-nation.com.

**How do I report a security issue?**
Privately, to support@infected-nation.com. See [SECURITY.md](../SECURITY.md).

**What is the license?**
Apache-2.0. The Red-SecretsXAI and Red-XAI names and the red-X logo are trademarks of Red-XAI LLC.
