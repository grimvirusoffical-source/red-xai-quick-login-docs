# Python quickstart

```bash
pip install red-xai-encrypt
```

```python
import threading
from redxai import encrypt_file, decrypt_file, encrypt_folder, decrypt_folder, encrypt_drive, decrypt_drive
from redsecretsxai import _librsx as N

# Files (default output is a red-X PNG; output="binary" for raw)
out = encrypt_file("notes.txt", "my password", on_setup_prompt=lambda: True)
decrypt_file(out, "my password")

# Folders, with progress and cancel
stop = threading.Event()
encrypt_folder("photos", "my password", "photos.Red_SecretXAI",
               progress=lambda d, t: print(d, t), cancel=stop)
decrypt_folder("photos.Red_SecretXAI", "my password", "restored")

# Drives: use an image file. Writing to a real device needs the CLI's typed confirmation.
encrypt_drive("disk.img", "my password", "disk.Red_SecretXAI")
decrypt_drive("disk.Red_SecretXAI", "my password", "disk-restored.img")

# Preview an archive without extracting it
s = N.session_open(b"my password", ".red-xai-port/session.kxai")
entries, diag = N.archive_preview(s, "photos.Red_SecretXAI")

# Decoy password (RSXD): each password opens a different payload
blob = N.duress_seal([b"real pw", b"decoy pw"], [b"real", b"decoy"], n_slots=8, band=0)
assert N.duress_open(b"decoy pw", blob, n_slots=8) == b"decoy"

# Outer layer (B7) and machine-bound keymap (B8)
wrapped = N.outer_wrap(s, N.seal(s, b"data"))
hs, warn = N.session_create_hw(b"my password", "hw.kxai")
```

CLI: `python -m redsecretsxai encrypt-folder DIR`, `decrypt-folder`, `encrypt-drive`, `decrypt-drive --device`, `archive-preview`, `hw-token`. Ctrl-C cancels cleanly.

## Hardware token provider

```python
tok, flags = N.hw_token_ex()
print(N.hw_provider_name(), N.hw_strength_note())
```

**Tip:** for the strongest hardware binding, use a TPM or OS-sealed provider (Keychain, DPAPI). The protected-file and machine-id providers tie the keymap to this machine; `RSX_WARN_HW_WEAK` and the provider strength call tell you which one is active. Keep your recovery key or key cards either way.
