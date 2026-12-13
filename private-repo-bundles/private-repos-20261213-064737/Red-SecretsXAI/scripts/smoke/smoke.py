import os, threading
from redxai import encrypt_file, decrypt_file, encrypt_text, decrypt_text, encrypt_folder, decrypt_folder
from redsecretsxai import _librsx as N
os.environ["RSX_PORT_PATH"] = os.path.abspath(".red-xai-port")
open("notes.txt", "w").write("secret notes")
out = encrypt_file("notes.txt", "password", on_setup_prompt=lambda: True, output="binary")
os.remove("notes.txt")
try:
    decrypt_file(out, "wrong"); raise SystemExit("FAIL wrong password accepted")
except SystemExit: raise
except Exception: pass
assert open(decrypt_file(out, "password")).read() == "secret notes", "file round-trip"
assert decrypt_text(encrypt_text("hello", "password"), "password") == "hello"
os.makedirs("dir/sub"); open("dir/sub/a.txt", "w").write("A"); open("dir/b.txt", "w").write("B")
encrypt_folder("dir", "password", "dir.Red_SecretXAI"); decrypt_folder("dir.Red_SecretXAI", "password", "restored")
assert open("restored/sub/a.txt").read() == "A" and open("restored/b.txt").read() == "B", "folder"
blob = N.duress_seal([b"real", b"decoy"], [b"R", b"D"], n_slots=8, band=0)
assert N.duress_open(b"decoy", blob, n_slots=8) == b"D" and N.duress_open(b"real", blob, n_slots=8) == b"R"
tok, fl = N.hw_token_ex(); assert len(tok) == 32 and N.hw_provider_name()
import redsecretsxai._image as I; assert I.__file__
print("PY_SMOKE_OK")
