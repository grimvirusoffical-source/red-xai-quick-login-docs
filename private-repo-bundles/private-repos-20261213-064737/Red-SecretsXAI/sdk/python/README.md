# red-xai-encrypt

Beginner-easy encryption from **Red-XAI LLC**. Contact: support@infected-nation.com

## Quickstart

```python
from redxai import encrypt_file, decrypt_file, encrypt_text, decrypt_text
# Default: uses .red-xai-port (first call shows a setup dialog / CLI prompt)
out = encrypt_file("notes.txt", "password")   # → notes.txt.Red_SecretXAI (red-X PNG)
decrypt_file(out, "password")                 # restores notes.txt
blob = encrypt_text("hello", "password")
assert decrypt_text(blob, "password") == "hello"

# Self-contained (no keymap port):
out = encrypt_file("notes.txt", "password", mode="password")
# Binary container instead of PNG:
out = encrypt_file("notes.txt", "password", output="binary")
```

Wrong password → `WrongPasswordError: Wrong password or the file was changed`.

Version 0.3.1 · Apache-2.0 · https://github.com/grimvirusoffical-source/Red-SecretsXAI

## Platform binaries

Bundled: Linux x86_64, Linux aarch64, Windows x86_64.
**Missing:** macOS (darwin-x86_64, darwin-arm64), Windows arm64.
