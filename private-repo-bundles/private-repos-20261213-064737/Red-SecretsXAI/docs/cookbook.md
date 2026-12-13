# Cookbook

Real recipes you can paste and run. Each one uses the Python SDK (`pip install red-xai-encrypt`); every call has a twin in the [C++](api-cpp.md), [C#](api-csharp.md), [Java](api-java.md) and [JavaScript](api-js.md) guides, and most have a [CLI](cli.md) one-liner.

## Protect a code repo

Seal a whole repository, history included, into one dated archive. Paths, permissions and timestamps are kept inside the ciphertext, and the preview lets you check the contents without extracting.

```python
import os, datetime
from redxai import encrypt_folder, decrypt_folder
from redxai import _librsx as rsx

stamp = datetime.date.today().isoformat()
archive = f"my-repo-{stamp}.Red_SecretXAI"
encrypt_folder("my-repo", "repo-pass-2026", archive,
               port_path=".red-xai-port", on_setup_prompt=lambda: True,
               progress=lambda d, t: print(f"\r{d:,} bytes sealed", end=""))
print()

with rsx.session_open(b"repo-pass-2026", ".red-xai-port/session.kxai") as s:
    entries, summary = rsx.archive_preview(s, archive)
print(summary["files"], "files,", summary["dirs"], "folders sealed")

os.makedirs("checkout", exist_ok=True)
decrypt_folder(archive, "repo-pass-2026", "checkout", port_path=".red-xai-port")
print(sorted(os.listdir("checkout")))
```

**CLI version**

```bash
python -m redsecretsxai encrypt-folder my-repo -o my-repo.Red_SecretXAI
python -m redsecretsxai archive-preview my-repo.Red_SecretXAI
python -m redsecretsxai decrypt-folder my-repo.Red_SecretXAI -d checkout/
```

**Tips**

- Keep `.red-xai-port` on a USB stick, not inside the repo.
- Add `*.Red_SecretXAI` to the repo's `.gitignore` if you store archives next to it.
- Turn the archive into art for a backup wall: `python -m redsecretsxai convert my-repo.Red_SecretXAI my-repo.png`.

## Back up a drive

Seal a USB stick, an SD card or a disk image, cut the backup key into key cards, and run a restore drill.

```python
import hashlib, os, threading
from redxai import encrypt_drive, decrypt_drive, RedXAIError
from redsecretsxai import keycards

def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()

source = "usb.img"                     # or "/dev/sdb" (run as administrator)
stop = threading.Event()               # wire this to a Cancel button or SIGINT
try:
    encrypt_drive(source, "drive-pass-2026", "usb-backup.Red_SecretXAI",
                  port_path="backup-port", on_setup_prompt=lambda: True,
                  progress=lambda d, t: print(f"\r{d / 1e6:.1f} MB", end=""), cancel=stop)
except RedXAIError as e:
    raise SystemExit(f"backup stopped: {e}")
print()

# Three of five key cards rebuild the backup key: hand them to people you trust.
keycards.split_port_key(b"drive-pass-2026", "backup-port/session.kxai", 3, 5, "backup-cards")

# Restore drill: rebuild to an image and compare.
decrypt_drive("usb-backup.Red_SecretXAI", "drive-pass-2026", "usb-restored.img", port_path="backup-port")
print("identical:", sha256(source) == sha256("usb-restored.img"))
```

**CLI version**

```bash
sudo python -m redsecretsxai encrypt-drive /dev/sdb -o usb-backup.Red_SecretXAI --port backup-port
python -m redsecretsxai decrypt-drive usb-backup.Red_SecretXAI -o usb-restored.img --port backup-port
```

**Tips**

- Store the five key cards in five different places. Any three rebuild the key with `keycards.restore_from_cards(...)`.
- Restore to an image file first and mount it to check; restoring straight onto a device needs `--device` and the typed device path.
- Press Ctrl-C or set the cancel event at any time; nothing half-written is left behind.

## Share secrets via red-X images

Turn a credentials file into a single red-X PNG that anyone with the password can open in any Red-SecretsXAI language.

```python
import os
from redxai import encrypt_file, decrypt_file

# Sender: password mode makes one self-contained red-X PNG.
img = encrypt_file("secrets.env", "share-pass-2026", mode="password")     # secrets.env.Red_SecretXAI (PNG)
os.replace(img, "shared-secrets.png")                                # any name works
# Send shared-secrets.png by email or chat as a file; share the password on another channel.

# Recipient:
os.makedirs("received", exist_ok=True)
print(decrypt_file("shared-secrets.png", "share-pass-2026", out_dir="received"))  # received/secrets.env
```

### Spread one secret over several images

Post six images; the recipient needs any five.

```python
from redsecretsxai import fountain_encode as fc
from redxai import encrypt_file, decrypt_file
import os

blob_path = encrypt_file("secrets.env", "share-pass-2026", mode="password", output="binary", overwrite=True)
pngs = fc.encode_chunks(open(blob_path, "rb").read(), 4, 6, fc.SCHEME_FOUNTAIN)
fc.write_package("share", pngs)                         # share/part_0000.png … part_0005.png

# Recipient, with one image missing:
parts = fc.read_package("share")[1:]
open("joined.Red_SecretXAI", "wb").write(fc.decode_and_reassemble(parts))
os.makedirs("received2", exist_ok=True)
print(decrypt_file("joined.Red_SecretXAI", "share-pass-2026", out_dir="received2"))
```

**CLI version**

```bash
python -m redsecretsxai split --k 4 --n 6 --scheme 1 secrets.env.Red_SecretXAI share/
python -m redsecretsxai join joined.Red_SecretXAI share/*.png
```

**Tips**

- Send PNGs as files or attachments so they arrive byte for byte; the carrier is built for lossless PNG.
- Share the password on a different channel from the image.
- Give a shared image a fresh look any time with `redsecretsxai.convert.rerender(...)`; the password and contents stay the same.

## More recipes

### Plausible cover story with a decoy password

```python
from redxai import _librsx as rsx
from redsecretsxai import encode_image

def seal_decoy(passwords, payloads, n_slots=8, band=1):
    for _ in range(32):
        try:
            return rsx.duress_seal(passwords, payloads, n_slots=n_slots, band=band)
        except rsx.ParamError:      # two passwords picked one slot: draw a new salt
            continue

blob = seal_decoy([b"real-pass", b"everyday-pass"], [open("journal.txt", "rb").read()[:1000], b"shopping list"])
encode_image(blob, "postcard.png")
```

### Bind a laptop's keymap to its hardware

```python
from redxai import _librsx as rsx
s, warn = rsx.session_create_hw(b"pw-2026", "laptop-port/session.kxai")
print("bound via", rsx.hw_provider_name())
s.close()
```

### Encrypted frames for a camera or sensor feed

```python
import os
from redxai import _librsx as rsx
master, salt = os.urandom(32), os.urandom(16)      # share once, out of band
with rsx.Ratchet.create(master, salt) as cam:
    frames = [cam.seal(os.urandom(1024)) for _ in range(10)]   # fresh key per frame
```
