# Red-X visual carrier guide

Copyright Red-XAI LLC.

This guide covers the **red-X PNG** visual carrier: how to encode and decode
ciphertext as an image, convert between PNG and `.Red_SecretXAI`, split a blob
across multiple PNGs (fountain package), and get the most out of damage recovery.

The image layer only ever moves **opaque ciphertext**. It never sees a password
or a plaintext: the RSX seal protects your data, and the picture carries it.

> Packages v0.3.1, core ABI 2.11. Security model: [SECURITY.md](../SECURITY.md).

---

## 1. Encode and decode a PNG

```python
from redsecretsxai import encode_image, decode_image

# Opaque ciphertext bytes (e.g. from seal() / encrypt_file). Never plaintext.
blob = b"RSX3" + bytes(range(64))

png_bytes = encode_image(blob, path="secret.png")   # also returns PNG bytes
back = decode_image("secret.png")                   # or decode_image(png_bytes)
assert back == blob
```

Notes:

- `encode_image` self-verifies (decodes its own output) before returning.
- `decode_image` needs **no password**. It returns the exact ciphertext bytes,
  repairing moderate local damage with Reed–Solomon (32 parity bytes per
  codeword, interleaved).
- **Tip:** move carriers as lossless PNG files (attachments, file transfer,
  storage) so they arrive byte for byte, and keep the `.Red_SecretXAI` binary
  as your archive copy.

Useful optional kwargs on encode (defaults shown):

| Kwarg | Default | Meaning |
|-------|---------|---------|
| `module` | `5` | Pixel size of one data module |
| `bits` | `2` | Bits packed per module |
| `noise` | `30` | Visual noise level |
| `border` | `True` | Red brand border |
| `verify` | `True` | Decode-check before return |

---

## 2. Convert: PNG ↔ `.Red_SecretXAI`

`redsecretsxai.convert` re-wraps an opaque blob without decrypting.

```python
from pathlib import Path
from redsecretsxai.convert import convert, to_image, to_binary

blob_path = Path("payload.Red_SecretXAI")
blob_path.write_bytes(b"RSX3" + bytes(range(100)))

# Binary → PNG
convert(blob_path, "carrier.png", fmt="png")
# or: to_image(blob_path, png_out="carrier.png")

# PNG → binary
convert("carrier.png", "roundtrip.Red_SecretXAI", fmt="bin")
# or: to_binary("carrier.png", out_path="roundtrip.Red_SecretXAI")

assert blob_path.read_bytes() == Path("roundtrip.Red_SecretXAI").read_bytes()
```

`fmt="auto"` (default) picks the target from the destination extension, or
flips the source kind when the extension is ambiguous. `fmt="bin"` means an
opaque RSX / `.Red_SecretXAI` blob.

CLI (exit 0 = success, 1 = library error, 2 = usage error):

```bash
python3 redsecrets.py convert payload.Red_SecretXAI carrier.png
python3 redsecrets.py convert carrier.png out.Red_SecretXAI --fmt bin
```

---

## 3. Split / join: multi-PNG fountain packages

A large sealed blob can be packaged as **N** carrier PNGs with **K** source
symbols. Each piece carries its own checksum, and the seal inside authenticates the whole payload.

| Scheme | Meaning |
|--------|---------|
| `1` (default) | Systematic LT fountain — source symbols plus repair; can recover after dropping some PNGs |
| `0` | Plain split — need all `K` parts (`N` must equal `K`) |

Limits: `1 <= K <= 2048`, and `K * N <= 4,194,304` (2^22), so at `K = 2048`
there is no room for repair pieces; `K <= 1024` leaves plenty. Extra pieces
beyond `min(4K + 64, 16384)` are ignored. Every piece also needs
`(K - 1) * sym_len < total <= K * sym_len`, so very small blobs need a small `K`.

```python
from pathlib import Path
from redsecretsxai.fountain_encode import (
    encode_chunks, decode_and_reassemble, write_package,
)

blob = b"RSX3" + bytes((i * 13) % 256 for i in range(500))
k, n = 3, 5   # 3 source + 2 repair (scheme 1)

pngs = encode_chunks(blob, k, n, scheme=1)
paths = write_package(Path("parts"), pngs)          # parts/part_0000.png …

# Full set
assert decode_and_reassemble([p.read_bytes() for p in paths]) == blob

# Drop one source PNG — still recovers with scheme 1
kept = [p.read_bytes() for p in paths[1:]]
assert decode_and_reassemble(kept) == blob
```

CLI:

```bash
python3 redsecrets.py split payload.Red_SecretXAI parts/ --k 3 --n 5
# scheme defaults to 1
python3 redsecrets.py join recovered.Red_SecretXAI parts/part_*.png
```

---

## 4. Damage recovery

Two layers:

1. **Reed–Solomon inside the image** (always on). Local scratches, small crops,
   and missing modules often self-heal on `decode_image`.
2. **Geometry fallback** (built into `decode_image`): a few pixels of crop or pad on
   any side, 1-px shifts, and 90°/180°/270° rotations. It runs only when the normal
   decode finds no header, and is bounded to about 3 s.
3. **Damage recovery** (`redsecretsxai.damage_recover`), tried automatically by
   `decode_image` last: mild skew (±4°) and blur. You can also call
   `decode_robust` directly, or pass your own `predecode=` hook to `decode_image`.

```python
from redsecretsxai import encode_image, decode_image
from redsecretsxai.damage_recover import decode_robust

blob = b"RSX3" + bytes(range(80))
encode_image(blob, path="ok.png")
assert decode_image("ok.png") == blob
# For lightly damaged carriers, try:
assert decode_robust("ok.png") == blob
```

### What the decoder handles

| Condition | Outcome |
|-----------|-------------|
| Lossless PNG, original pixels | Full recovery |
| Small scratches / local wipe | Healed by Reed–Solomon ECC |
| Crop / pad of a few px, 1-px shift, 90° rotations | Recovered by the geometry fallback |
| Mild skew / blur | Recovered by `decode_robust` / damage recovery |

**Tips:** keep carriers as lossless PNG files from end to end, and keep a
`.Red_SecretXAI` binary (or a fountain package with spare images) as your
durable copy.

---

## 5. Size bands (RSXC v1)

Sealed RSXC containers snap to one of **10** fixed totals so ciphertext length
does not leak the plaintext size. Authoritative totals for `aad=0` (from
`rsx_band_total_size` / the frozen formula):

| Band | Max plaintext (B) | Inner P (B) | Total blob (B) |
|------|-------------------|-------------|----------------|
| 0 | 248 | 256 | **383** |
| 1 | 1,016 | 1,024 | 1,151 |
| 2 | 4,088 | 4,096 | 4,223 |
| 3 | 16,376 | 16,384 | 16,511 |
| 4 | 65,528 | 65,536 | 65,682 |
| 5 | 262,136 | 262,144 | 262,347 |
| 6 | 1,048,568 | 1,048,576 | 1,049,007 |
| 7 | 4,194,296 | 4,194,304 | 4,195,647 |
| 8 | 16,777,208 | 16,777,216 | 16,782,207 |
| 9 | 67,108,856 | 67,108,864 | **67,128,447** |

So a banded container is between **383 bytes** and **67,128,447 bytes**
(~67.13 MB). User AAD of length `n` adds `n` to every total.

The image encoder also carries non-banded opaque blobs. Pass
`require_band=True` to `encode_image` when you want to enforce a band total.

Images go up to **20,000** px per side and **80,000,000** pixels.
At the default `module=5`, bands 0 to 5 fit; bands 6 to 9 are rejected
up front with an error that names the largest band that fits. Split a
larger blob across several PNGs instead.

Equal-geometry carriers always have the same file size: the PNG is
compressed at a fixed level and then padded with empty deflate blocks to a
fixed per-size length, so the file size never depends on the content.

---

## 6. End-to-end checklist

1. Seal with the crypto API → opaque blob / `.Red_SecretXAI`.
2. Optionally `encode_image` / `convert` → red-X PNG, or `encode_chunks` →
   multi-PNG package.
3. Transport as **lossless PNG** files.
4. `decode_image` (or `decode_and_reassemble`) → same opaque bytes.
5. Open with the crypto API and your password / session.

Questions or issues: open a ticket on the Red-SecretsXAI repository.
