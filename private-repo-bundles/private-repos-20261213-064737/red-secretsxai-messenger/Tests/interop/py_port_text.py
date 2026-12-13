"""Interop helper: JF's Python SDK (redxai easy API) in port mode, using a given port folder."""
import sys
from redxai import encrypt_text, decrypt_text

cmd, port, pw = sys.argv[1], sys.argv[2], sys.argv[3]
data = sys.stdin.read()
if cmd == "decrypt":
    sys.stdout.write(decrypt_text(data, pw, port_path=port))
else:
    sys.stdout.write(encrypt_text(data, pw, mode="port", port_path=port, on_setup_prompt=lambda: False))
