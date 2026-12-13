# red-xai-encrypt (C++)

Beginner-easy encryption from **Red-XAI LLC**. Contact: support@infected-nation.com

## Quickstart

```cpp
#include <redxai/encrypt.hpp>
// Default: uses .red-xai-port (first call prompts to create it)
auto out = redxai::encrypt_file("notes.txt", "password");
redxai::decrypt_file(out, "password");
auto blob = redxai::encrypt_text("hello", "password");
assert(redxai::decrypt_text(blob, "password") == "hello");

// Self-contained (no keymap port):
redxai::encrypt_file("notes.txt", "password", redxai::Mode::Password);
```

Wrong password → `Wrong password or the file was changed`.

**Image form:** Python writes a red-X PNG `.Red_SecretXAI` by default. This C++ package writes a binary container until v0.4 (A4 image layer). Opening a PNG raises a clear error asking for the Python package or v0.4.

Version 0.3.1 · Apache-2.0 · https://github.com/grimvirusoffical-source/Red-SecretsXAI

CMake: `find_package(red-xai-encrypt)` then link `RedXAI::red-xai-encrypt` (or `rsx`).
vcpkg port: `ports/red-xai-encrypt`.
