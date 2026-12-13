# Python guide

Red-SecretsXAI for Python ships two packages in one install:

- **`redxai`**: the easy API. Text, files, folders, apps and drives with one call each.
- **`redsecretsxai`**: the full toolkit. Red-X images, decoy containers, key cards, ratchet, re-render, split/join, capacity planning and the low-level `librsx` binding (`redxai._librsx`, also available as `redsecretsxai._librsx`).

## Install

```bash
pip install red-xai-encrypt
```

**Requirements:** Python 3.10 or newer. The wheel bundles `librsx` for Linux x86_64, Linux aarch64 and Windows x86_64, and pulls in `numpy` and `Pillow` for the image layer. On other platforms, build `librsx` from source (see [Getting started](getting-started.md)) and set `RSX_LIB=/path/to/librsx.so`.

## Quickstart

```python
from redxai import encrypt_file, decrypt_file
import os; os.makedirs("restored", exist_ok=True)
out = encrypt_file("notes.txt", "correct horse battery staple", mode="password")
print("sealed:", out)
print("restored:", decrypt_file(out, "correct horse battery staple", out_dir="restored"))
```

`encrypt_file` writes `notes.txt.Red_SecretXAI`, a red-X PNG carrying the ciphertext. `decrypt_file` restores the original name inside `out_dir`.

## Password mode and port mode

Every easy call takes `mode=`:

- **`mode="password"`**: fully self-contained. The keymap travels inside the sealed file, wrapped by your password through Argon2id. Perfect for sharing.
- **`mode="port"`** (default): the key lives in a `.red-xai-port` folder (put it on a USB stick you keep offline). Pass `port_path=` to choose its location and `on_setup_prompt=lambda: True` to create it on first use without a prompt. Folders, drives, decoys, key cards and hardware binding all build on the port.

Decryption detects the mode automatically.

## Feature examples

Every example below runs as-is from a working folder that contains `notes.txt`, a `photos/` folder, `disk.img`, `MyApp.app/`, `release.zip` and a `big/` folder.

### Text
```python
from redxai import encrypt_text, decrypt_text

token = encrypt_text("launch code: 0000", "pw-2026", mode="password")
print(token[:12], "...")                      # RXAI2.… one-line, copy-paste safe
print(decrypt_text(token, "pw-2026"))         # launch code: 0000
```

The token is a single line of Base64 starting with `RXAI2.`, safe for chat, email and config files.

### Files
```python
import os
from redxai import encrypt_file, decrypt_file

# Default output is a red-X PNG carrier; output="binary" writes raw bytes.
img = encrypt_file("notes.txt", "pw-2026", mode="password")
raw = encrypt_file("notes.txt", "pw-2026", mode="password", output="binary", overwrite=True)
os.makedirs("restored", exist_ok=True)
print(decrypt_file(img, "pw-2026", out_dir="restored", overwrite=True))
```

### Folders
```python
import os
from redxai import encrypt_folder, decrypt_folder

encrypt_folder("photos", "pw-2026", "photos.Red_SecretXAI",
               on_setup_prompt=lambda: True)          # creates ./.red-xai-port on first run
os.makedirs("photos-restored", exist_ok=True)
decrypt_folder("photos.Red_SecretXAI", "pw-2026", "photos-restored")
print(sorted(os.listdir("photos-restored")))
```

Folders are packed into an RSXA archive: paths, permissions and timestamps are kept, contents are compressed, and the whole stream is sealed in 64 KiB authenticated chunks.

### Drives and disk images
```python
from redxai import encrypt_drive, decrypt_drive

# Works on a disk image (.img/.iso/.dd) or a block device such as /dev/sdb.
encrypt_drive("disk.img", "pw-2026", "disk.Red_SecretXAI", on_setup_prompt=lambda: True)
decrypt_drive("disk.Red_SecretXAI", "pw-2026", "disk-restored.img")
print(open("disk.img", "rb").read() == open("disk-restored.img", "rb").read())
```

**Tip:** restoring straight onto a block device needs `confirm_device_name=` set to the exact device path plus the `RSX_ARCH_WRITE_DEVICE` flag. Restoring to an image file needs neither.

### Apps, installers and zips
```python
import os
from redxai import encrypt_folder, decrypt_folder, encrypt_file

# A macOS .app bundle (or any app install folder) is a folder archive:
encrypt_folder("MyApp.app", "pw-2026", "MyApp.Red_SecretXAI", on_setup_prompt=lambda: True)
os.makedirs("apps", exist_ok=True)
decrypt_folder("MyApp.Red_SecretXAI", "pw-2026", "apps")
# A single installer, .exe, .apk or .zip is a file:
print(encrypt_file("release.zip", "pw-2026", mode="password", output="binary"))
```

### Red-X image output
```python
from redsecretsxai import encode_image, decode_image
from redsecretsxai.convert import to_image, to_binary
from redxai import _librsx as rsx

with rsx.session_open(b"pw-2026", ".red-xai-port/session.kxai") as s:
    blob = rsx.seal(s, b"meet at the usual place")
encode_image(blob, "secret.png", chromatic=True, pyramid=True)   # red-X carrier
assert decode_image("secret.png") == blob

to_image("photos.Red_SecretXAI", "photos.png")       # any .Red_SecretXAI -> red-X PNG
to_binary("photos.png", "photos-again.Red_SecretXAI")
```

`encode_image` options: `module` (glyph size in px, default 5), `bits` (bits per module, default 2), `noise`, `chaff` (default on), `skeleton` (default on), `procedural_bg`, `chromatic`, `pyramid`, `operators`, `deterministic`, `require_band`.

### Decoy (duress) passwords and nested containers
```python
from redxai import _librsx as rsx
from redsecretsxai import encode_image, decode_image

def seal_decoy(passwords, payloads, n_slots=8, band=0):
    # Tip: each password picks a slot from a fresh random salt; if two land on
    # the same slot the core raises ParamError, so simply draw again.
    for _ in range(32):
        try:
            return rsx.duress_seal(passwords, payloads, n_slots=n_slots, band=band)
        except rsx.ParamError:
            continue
    raise RuntimeError("use more slots")

blob = seal_decoy([b"real-pass", b"decoy-pass"], [b"the real plans", b"grocery list"])
encode_image(blob, "decoy.png")
print(rsx.duress_open(b"decoy-pass", decode_image("decoy.png"), n_slots=8))  # grocery list
print(rsx.duress_open(b"real-pass",  decode_image("decoy.png"), n_slots=8))  # the real plans

# Nested containers: a slot's payload can be another decoy container.
inner = seal_decoy([b"inner-a", b"inner-b"], [b"deep secret", b"cover story"])
outer = seal_decoy([b"outer-a", b"outer-b"], [inner, b"nothing here"], band=2)
print(rsx.duress_open(b"inner-a", rsx.duress_open(b"outer-a", outer, n_slots=8), n_slots=8))
```

Each container is exactly one size band long and has no visible header, so every slot looks like random data. `duress_size(band, n_slots)` tells you the total size up front.

### Shamir key cards
```python
import os
from redsecretsxai import keycards
from redxai import _librsx as rsx

# Split the port key into 5 printable red-X key cards; any 3 rebuild it.
cards = keycards.split_port_key(b"pw-2026", ".red-xai-port/session.kxai", 3, 5, "cards")
print(cards[0])                                    # cards/red-x-keycard-1-of-5-k3.png

os.makedirs("new-port", exist_ok=True)
keycards.restore_from_cards(cards[:3], b"new-password", "new-port/session.kxai")
with rsx.session_open(b"new-password", "new-port/session.kxai") as s:
    print("keymap rebuilt from 3 cards")
```

Each card is a printable red-X PNG that holds one share. Fewer than *k* cards reveal nothing about the key.

### Recovery key
```python
from redsecretsxai import create_port, unlock_port

info = create_port("vault-port", b"pw-2026",
                   on_backup_prompt=lambda hex_key: open("RECOVERY-KEY.txt", "w").write(hex_key))
key = open("RECOVERY-KEY.txt").read().strip()
master = unlock_port("vault-port", recovery_key=key)   # forgot the password? still in.
print(len(master), "byte master key recovered")
```

**Tip:** `on_backup_prompt` receives the 256-bit recovery key exactly once, at creation. Write it down or print it and keep it offline.

For session keymaps, also keep a read-only recovery path handy:

```python
from redxai import _librsx as rsx
with rsx.session_open(b"pw-2026", ".red-xai-port/session.kxai") as s:
    sealed = rsx.seal(s, b"tax records")
ro, warnings = rsx.session_open_readonly(b"pw-2026", ".red-xai-port/session.kxai")
print(rsx.open_(ro, sealed))        # never writes to the keymap
ro.close()
```

### Forward-secure ratchet
```python
import os
from redxai import _librsx as rsx

master, salt = os.urandom(32), os.urandom(16)
with rsx.Ratchet.create(master, salt) as sender, rsx.Ratchet.create(master, salt) as receiver:
    frames = [sender.seal(b"frame %d" % i) for i in range(3)]   # every frame gets a fresh key
    print([receiver.open(f) for f in frames], sender.index())
```

Each step derives the next key with HKDF and wipes the previous message key. Frames open in order, and a replayed or skipped frame is rejected.

### Re-render a red-X image
```python
from redsecretsxai.convert import rerender
from redsecretsxai import decode_image

# New look, same ciphertext: no password, no decryption.
rerender("secret.png", "secret-v2.png", module=6, chromatic=True, pyramid=True, operators=True)
assert decode_image("secret-v2.png") == decode_image("secret.png")
```

### Split and join across images
```python
from redsecretsxai import fountain_encode as fc

blob = open("photos.Red_SecretXAI", "rb").read()
pngs = fc.encode_chunks(blob, 4, 6, fc.SCHEME_FOUNTAIN)   # 6 red-X images, any 5 rebuild it
fc.write_package("package", pngs)                         # package/part_0000.png …
parts = fc.read_package("package")
assert fc.decode_and_reassemble(parts[1:]) == blob        # one image lost: no problem
```

`SCHEME_FOUNTAIN` adds redundancy (*k* of *n*, plus one image of headroom); `SCHEME_SPLIT` cuts a blob into exactly *k* parts.

### Progress and cancel
```python
import threading
from redxai import encrypt_folder, RedXAIError

stop = threading.Event()
def progress(done, total):
    print(f"\r{done:,} bytes", end="")
    if done > 5_000_000:
        stop.set()                    # or call stop.set() from a Cancel button

try:
    encrypt_folder("big", "pw-2026", "big.Red_SecretXAI", progress=progress, cancel=stop)
except RedXAIError as e:
    print("\ncancelled cleanly:", e)  # no partial output is left behind
```

`progress(done, total)` reports bytes processed (`total` is 0 when the size is not known up front). `cancel` is any object with `is_set()`, such as `threading.Event`. A cancelled run removes its temporary output.

### Error handling
```python
from redxai import (decrypt_text, encrypt_text, WrongPasswordError,
                    NotRedSecretError, FileExistsRedXAIError, RedXAIError)

token = encrypt_text("hi", "right", mode="password")
try:
    decrypt_text(token, "wrong")
except WrongPasswordError:
    print("wrong password (or the data was changed)")
try:
    decrypt_text("hello world", "right")
except NotRedSecretError:
    print("not a Red-SecretsXAI payload")
except RedXAIError as e:
    print("other:", type(e).__name__, e)
```

### Hardware-bound keymap
```python
from redxai import _librsx as rsx

s, warn = rsx.session_create_hw(b"pw-2026", "laptop.kxai")
s.close()
s, warn = rsx.session_open_hw(b"pw-2026", "laptop.kxai")
print("bound to this machine via", rsx.hw_provider_name())
s.close()
```

The provider chain is TPM 2.0 (Linux), Keychain (macOS), DPAPI or the TPM platform provider (Windows), then a protected `~/.red-xai/hw_token` file. `hw_token_ex()` returns the token plus flags; `RSX_WARN_HW_WEAK` marks the machine-id fallback.

### Archive preview
```python
from redxai import _librsx as rsx

with rsx.session_open(b"pw-2026", ".red-xai-port/session.kxai") as s:
    entries, summary = rsx.archive_preview(s, "photos.Red_SecretXAI")
for e in entries:
    print(e["path"], e["size"])
print(summary["files"], "files,", summary["total_bytes"], "bytes")
```

### Outer layer
```python
from redxai import _librsx as rsx

with rsx.session_open(b"pw-2026", ".red-xai-port/session.kxai") as s:
    sealed = rsx.seal(s, b"payload")
    wrapped = rsx.outer_wrap(s, sealed)          # extra ARX-Feistel diffusion layer
    assert rsx.outer_unwrap(s, wrapped) == sealed
```

### Capacity planning
```python
from redsecretsxai import capacity
p = capacity.plan(20_000)
print(p.width, "x", p.height, "px carries", p.max_payload_same_size, "bytes")
```

### Damage recovery and confidence map

`decode_image` already runs the full recovery ladder (geometry search, confidence-guided erasures, payload CRC). For heavily damaged scans, add the extra repair stage:

```python
from redsecretsxai.damage_recover import decode_robust
blob = decode_robust("scratched.png")       # deskew, deblur and fill, then decode
```

## API reference

### `redxai` (easy API)

| Function | Returns | Description |
|---|---|---|
| `encrypt_text(text, password, *, mode="port", port_path=None, on_setup_prompt=None)` | `str` | Seal text into a one-line `RXAI2.` token |
| `decrypt_text(blob_or_str, password, *, mode=None, port_path=None, on_setup_prompt=None)` | `str` | Open a token |
| `encrypt_file(path, password, *, mode="port", output="image", port_path=None, on_setup_prompt=None, overwrite=False)` | `str` path | Seal a file to `path.Red_SecretXAI` (`output="image"` red-X PNG or `"binary"`) |
| `decrypt_file(path, password, *, out_dir=None, mode=None, port_path=None, on_setup_prompt=None, overwrite=False)` | `str` path | Restore the original file into `out_dir` |
| `encrypt_folder(src_dir, password, out_path, *, mode="port", port_path=None, on_setup_prompt=None, flags=1, progress=None, cancel=None, output="binary")` | `str` | Seal a folder tree (RSXA archive) |
| `decrypt_folder(archive_path, password, dest_dir, *, port_path=None, on_setup_prompt=None, flags=0, progress=None, cancel=None)` | `str` | Safely extract an archive into an existing folder |
| `encrypt_drive(device_or_image, password, out_path, *, port_path=None, on_setup_prompt=None, flags=1, progress=None, cancel=None, output="binary")` | `str` | Seal a disk image or block device |
| `decrypt_drive(archive_path, password, dest_path, *, port_path=None, on_setup_prompt=None, flags=0, confirm_device_name=None, progress=None, cancel=None)` | `str` | Restore to an image file or a confirmed device |

Exceptions (all subclass `RedXAIError`): `WrongPasswordError`, `NotRedSecretError`, `FileExistsRedXAIError`, `UnsafeFilenameError`, `SetupDeclinedError`, `NoKeymapError`, `NativeLibraryError`. Archive calls report core error codes in the message (for example code -9 for a cancelled run).

### `redsecretsxai` toolkit

| Function | Description |
|---|---|
| `encode_image(blob, path=None, module=5, noise=30, verify=True, bits=2, border=True, seed=None, chaff=True, skeleton=True, procedural_bg=False, chromatic=False, pyramid=False, operators=False, deterministic=False, require_band=False)` | Ciphertext to red-X PNG (returns PNG bytes) |
| `decode_image(path_or_bytes, predecode=None)` | Red-X PNG to ciphertext |
| `convert.to_image(src, png_out=None, **params)` / `convert.to_binary(png, out_path=None)` / `convert.convert(src, dst, fmt="auto")` | Switch between `.Red_SecretXAI` and PNG |
| `convert.rerender(png_in, png_out=None, **params)` | Fresh look, same ciphertext, no password |
| `fountain_encode.encode_chunks(blob, k, n, scheme=0)` / `decode_and_reassemble(pngs)` | Split one blob across images and join it back |
| `fountain_encode.write_package(dir, pngs, stem="part")` / `read_package(dir_or_glob)` | Write and read `part_0000.png` packages |
| `keycards.split_port_key(password, keymap_path, k, n, out_dir)` | Write *n* red-X key cards, any *k* rebuild |
| `keycards.restore_from_cards(cards, new_password, keymap_path)` / `keycards.read_card(path)` | Rebuild a keymap from cards |
| `create_port(port_path=None, password=None, *, iters=None, on_backup_prompt=None, tripwire_enabled=False)` | Create a classic port with a 256-bit recovery key |
| `unlock_port(port_path=None, password=None, *, recovery_key=None)` / `port_exists(port_path=None)` | Unlock by password or recovery key |
| `capacity.plan(payload_len, profile="original")` / `max_payload(side_px, module, bits)` / `image_size(payload_len, module, bits)` / `capacity_table()` | Size planning |
| `damage_recover.decode_robust(path_or_bytes)` | Extra repair stage for damaged scans |
| `confidence_map.confidence_map(...)` / `summarize(conf)` / `to_image(conf_2d)` | Per-module decode confidence |

### `redxai._librsx` (core binding)

| Function | Description |
|---|---|
| `session_open(password, keymap_path)` → `Session` | Open or create a session keymap (context manager) |
| `session_open_readonly(password, keymap_path)` → `(Session, warnings)` | Recovery-safe open, never writes |
| `session_create_hw(password, path, token=None)` / `session_open_hw(password, path, token=None, min_gen=0)` | Hardware-bound keymaps |
| `seal(s, plaintext, aad=b"")` / `open_(s, blob, aad=b"")` | RSX3 seal and open in memory |
| `encrypt_file(s, in_path, out_path=None, aad=b"")` / `decrypt_file(s, in_path, out_dir=None, out_path=None, aad=b"")` | Streaming RSX3 files |
| `encrypt_folder` / `decrypt_folder` / `encrypt_drive` / `decrypt_drive` `(s, src, dst, *, aad=b"", flags, progress, cancel)` | Archive mode on a session |
| `archive_preview(s, archive_path, *, aad=b"", cap=4096)` → `(entries, summary)` | List entries without extracting |
| `duress_seal(passwords, plains, *, n_slots, band)` / `duress_open(password, blob, *, n_slots)` / `duress_size(band, n_slots)` | Decoy containers |
| `Ratchet.create(master32, salt16)` → `.seal(pt)` `.open(blob)` `.index()` `.next()` `.close()` | Forward-secure ratchet |
| `outer_wrap(s, inner)` / `outer_unwrap(s, blob)` | RSXO outer layer |
| `hw_token()` / `hw_token_ex()` / `hw_provider_name()` | Hardware token |
| `argon2id`, `hkdf_sha256`, `hmac_sha256`, `sha256`, `blake2b`, `aead_encrypt`, `aead_decrypt`, `random_bytes`, `ct_eq`, `wipe` | Primitives |

Flags: `RSX_ARCH_COMPRESS=1`, `RSX_ARCH_ALLOW_SYMLINKS=2`, `RSX_ARCH_ALLOW_SETUID=4`, `RSX_ARCH_WRITE_DEVICE=8`.

Exceptions: `AuthError`, `FormatError`, `ParamError`, `IoError`, `ExistsError`, `CancelledError`, `MismatchError`, `DowngradeError`, `HwError`, `LimitError`, `RangeError`, `NomemError`, `RngError`, `InternalError`, all subclasses of `LibrsxError` with a `.code`. See the [error codes](spec/errors.md).
