"""Red-SecretsXAI Messenger <-> JF's unmodified red-X QR encoder.

Runs inside the app's embedded Python (Python.xcframework) on iPhone, and under a normal Python for
the box/CI tests. It only ever receives SEALED bytes (ciphertext) and returns PNG bytes; it never sees
a password, key or plaintext. JF's package is imported as-is from app_packages/redsecretsxai.
"""
import sys

_encoder = None


def _load():
    global _encoder
    if _encoder is None:
        from redsecretsxai._image import encode_image  # JF's encoder, unmodified
        _encoder = encode_image
    return _encoder


def encode_qr(sealed: bytes) -> bytes:
    if not isinstance(sealed, (bytes, bytearray)) or len(sealed) == 0:
        raise ValueError("sealed bytes required")
    return bytes(_load()(bytes(sealed)))  # encode_image self-verifies by decoding (verify=True)


def warm_up() -> str:
    _load()
    import numpy, PIL
    return "numpy %s, Pillow %s" % (numpy.__version__, PIL.__version__)


def encode_qr_set(req: dict) -> dict:
    """{"sealed": path, "k": int, "n": int, "out_dir": path} -> {"pngs": [paths]}.
    k == 1: one plain red-X PNG of the whole sealed file. k > 1: JF's fountain_encode.pack
    (scheme 1, systematic LT, any k of n images rebuild it), each chunk drawn with encode_image.
    PNGs are written one at a time so a large set never sits in memory."""
    import os
    with open(req["sealed"], "rb") as f:
        blob = f.read()
    k, n, out_dir = int(req["k"]), int(req["n"]), req["out_dir"]
    os.makedirs(out_dir, exist_ok=True)
    if k == 1:
        chunks = [blob]
    else:
        from redsecretsxai import fountain_encode as fc  # JF's multi-image package, unmodified
        chunks = fc.pack(blob, k, n, fc.SCHEME_FOUNTAIN)
    del blob
    paths = []
    for i, c in enumerate(chunks):
        p = os.path.join(out_dir, "Red-SecretsXAI_%04d_of_%04d.png" % (i + 1, len(chunks)))
        with open(p, "wb") as f:
            f.write(encode_qr(c))
        paths.append(p)
    return {"pngs": paths}


def unpack_chunks(req: dict) -> dict:
    """{"chunks": [paths of RXFC blobs], "out": path} -> {"bytes": n}. Uses fountain_encode.unpack."""
    from redsecretsxai import fountain_encode as fc
    chunks = []
    for p in req["chunks"]:
        with open(p, "rb") as f:
            chunks.append(f.read())
    blob = fc.unpack(chunks)
    with open(req["out"], "wb") as f:
        f.write(blob)
    return {"bytes": len(blob)}


def call(name: str, req_json: str) -> str:
    """Single entry point for the native host: JSON in, JSON out."""
    import json
    fn = {"encode_qr_set": encode_qr_set, "unpack_chunks": unpack_chunks}.get(name)
    if fn is None:
        raise ValueError("unknown call " + name)
    return json.dumps(fn(json.loads(req_json)))


if __name__ == "__main__":  # test harness
    if len(sys.argv) > 2 and sys.argv[1] == "call":   # call <name> ; JSON on stdin -> JSON on stdout
        sys.stdout.write(call(sys.argv[2], sys.stdin.read()))
    else:                                              # sealed bytes on stdin -> PNG on stdout
        data = sys.stdin.buffer.read()
        sys.stdout.buffer.write(encode_qr(data))
