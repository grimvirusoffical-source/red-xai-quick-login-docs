"""Interop helper: JF's Python SDK folder archive (redxai.encrypt_folder / decrypt_folder), port mode."""
import os, sys
from redxai import encrypt_folder, decrypt_folder

cmd, port, pw, a, b = sys.argv[1:6]
if cmd == "decrypt":
    os.makedirs(b, exist_ok=True)
    decrypt_folder(a, pw, b, port_path=port)
else:
    encrypt_folder(a, pw, b, port_path=port, on_setup_prompt=lambda: False)
