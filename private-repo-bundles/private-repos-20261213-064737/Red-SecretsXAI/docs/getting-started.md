# Getting started

Seal your first file in under a minute, then grow into folders, drives, key cards and red-X images.

## 1. Key ideas

- **`.Red_SecretXAI`** is the sealed-file extension. The easy `encrypt_file` call writes it as a red-X PNG by default.
- **Password mode** makes a self-contained file: the file plus the password is all anyone needs.
- **Port mode** keeps your master key in a `.red-xai-port` folder, protected by your password. Put it on a USB stick you keep offline.
- **One core everywhere:** Python, C++, C#, Java and JavaScript share `librsx` and one file format.

## 2. Install

```bash
pip install red-xai-encrypt            # Python 3.10+
npm install red-xai-encrypt            # Node 18+
dotnet add package RedXAI.Encrypt      # .NET 8
```

Java (JDK 21): add `com.redxai:red-xai-encrypt:0.3.1` from Maven Central. C++17: `find_package(red-xai-encrypt)` and link `RedXAI::red-xai-encrypt`.

**Requirements and tips**

- Java runs with `--enable-preview --enable-native-access=ALL-UNNAMED`.
- If npm blocks install scripts, run `npm install-scripts approve koffi` once.
- Prebuilt native libraries ship for Linux x86_64, Linux aarch64 and Windows x86_64. Elsewhere, build from source (section 5).

## 3. Your first sealed file

```python
from redxai import encrypt_file, decrypt_file
import os; os.makedirs("restored", exist_ok=True)
out = encrypt_file("notes.txt", "correct horse battery staple", mode="password")
print("sealed:", out)                     # notes.txt.Red_SecretXAI
print("restored:", decrypt_file(out, "correct horse battery staple", out_dir="restored"))
```

Open `notes.txt.Red_SecretXAI` in an image viewer: that red-X artwork is your ciphertext.

The same five lines in every language are in the [README](../README.md#quickstart-five-lines-each).

## 4. Port mode, folders and drives

```python
import os
from redxai import encrypt_folder, decrypt_folder, encrypt_drive, decrypt_drive

encrypt_folder("photos", "pw-2026", "photos.Red_SecretXAI",
               port_path="/media/usb/.red-xai-port", on_setup_prompt=lambda: True)
os.makedirs("photos-restored", exist_ok=True)
decrypt_folder("photos.Red_SecretXAI", "pw-2026", "photos-restored",
               port_path="/media/usb/.red-xai-port")

encrypt_drive("disk.img", "pw-2026", "disk.Red_SecretXAI", port_path="/media/usb/.red-xai-port")
```

The first port-mode call creates the port. Right after that, make your backup:

```python
from redsecretsxai import keycards
keycards.split_port_key(b"pw-2026", "/media/usb/.red-xai-port/session.kxai", 3, 5, "key-cards")
```

**Tip:** print the five cards and keep them in separate places. Any three rebuild your key.

## 5. Build from source

```bash
cmake -B core/build -G Ninja -DCMAKE_CXX_COMPILER=clang++ -DRSX_SANITIZE=OFF -DRSX_SHARED=ON
cmake --build core/build                  # core/build/librsx.so and core/build/rsx-recover
export RSX_LIB=$PWD/core/build/librsx.so  # every SDK picks this up
```

## 6. Run the test vectors

Open vectors in `vectors/` cover SHA-256, HMAC, HKDF, Argon2id, ChaCha20-Poly1305, RSX1, RSX2, RSX3 and RSXC. Run them in each language:

```bash
python3 sdk/python/run_vectors.py
sdk/cpp/build/run_vectors
node sdk/js/run_vectors.js
```

## 7. Pick your next step

| I want to… | Go to |
|---|---|
| See everything it can do | [Feature tour](features.md) |
| Use my language to the fullest | [Python](api-python.md) · [C++](api-cpp.md) · [C#](api-csharp.md) · [Java](api-java.md) · [JavaScript](api-js.md) |
| Script it | [CLI](cli.md) |
| Follow a recipe | [Cookbook](cookbook.md) |
| Understand the internals | [How it works](how-it-works.md) · [Specification](spec/index.md) |
