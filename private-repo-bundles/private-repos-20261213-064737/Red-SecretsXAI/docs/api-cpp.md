# C++ guide

Red-SecretsXAI for C++ is a header-only easy API, `<redxai/encrypt.hpp>`, on top of `librsx`, the from-scratch C++ core with a stable C ABI (`rsx.h`, ABI 2.11). Because you are on the native side, every core feature is one call away.

## Install

```cmake
find_package(red-xai-encrypt REQUIRED)
target_link_libraries(app PRIVATE RedXAI::red-xai-encrypt)
```

A vcpkg port lives in `ports/red-xai-encrypt`. Or build the core yourself:

```bash
cmake -B core/build -G Ninja -DCMAKE_CXX_COMPILER=clang++ -DRSX_SANITIZE=OFF -DRSX_SHARED=ON
cmake --build core/build                       # core/build/librsx.so
g++ -std=c++17 app.cpp -Ipackages/cpp/include -Lcore/build -lrsx -Wl,-rpath,core/build
```

**Requirements:** a C++17 compiler (GCC, Clang or MSVC) and CMake 3.20 or newer.

## Quickstart

```cpp
#include <redxai/encrypt.hpp>
#include <filesystem>
#include <iostream>
int main() { std::filesystem::create_directories("restored");
  auto out = redxai::encrypt_file("notes.txt", "correct horse battery staple", redxai::Mode::Password);
  std::cout << redxai::decrypt_file(out, "correct horse battery staple", "restored") << "\n"; }
```

## Password mode and port mode

- `redxai::Mode::Password`: self-contained; the keymap travels inside the sealed file.
- `redxai::Mode::Port` (default): the key lives in a `.red-xai-port` folder. Pass `port_path` (empty for the default) and a setup callback such as `[]{ return true; }` to create it on first use.

## Feature examples: easy API

### Text

```cpp
auto token = redxai::encrypt_text("launch code: 0000", "pw-2026", redxai::Mode::Password);
std::cout << redxai::decrypt_text(token, "pw-2026") << "\n";      // launch code: 0000
```

### Files

```cpp
auto sealed = redxai::encrypt_file("notes.txt", "pw-2026", redxai::Mode::Password, "", nullptr, /*overwrite=*/true);
std::filesystem::create_directories("restored");
std::cout << redxai::decrypt_file(sealed, "pw-2026", "restored") << "\n";
```

### Folders

```cpp
redxai::encrypt_folder("photos", "pw-2026", "photos.Red_SecretXAI", redxai::Mode::Port, "", [] { return true; });
std::filesystem::create_directories("photos-restored");
redxai::decrypt_folder("photos.Red_SecretXAI", "pw-2026", "photos-restored");
```

### Drives and disk images

```cpp
redxai::encrypt_drive("disk.img", "pw-2026", "disk.Red_SecretXAI");          // or "/dev/sdb"
redxai::decrypt_drive("disk.Red_SecretXAI", "pw-2026", "disk-restored.img");
// Onto a device: flags = RSX_ARCH_WRITE_DEVICE, confirm_device_name = "/dev/sdb"
```

### Apps, installers and zips

```cpp
redxai::encrypt_folder("MyApp.app", "pw-2026", "MyApp.Red_SecretXAI");                 // app bundle = folder
redxai::encrypt_file("release.zip", "pw-2026", redxai::Mode::Password);                 // zip/exe/deb = file
```

### Progress and cancel

```cpp
volatile int stop = 0;                       // set to 1 from any thread to cancel
try {
    redxai::encrypt_folder("big", "pw-2026", "big.Red_SecretXAI", redxai::Mode::Port, "", nullptr,
        RSX_ARCH_COMPRESS,
        [&](uint64_t done, uint64_t /*total_or_0*/) { if (done > 3'000'000) stop = 1; },
        &stop);
} catch (const redxai::Error &e) {
    std::cout << "cancelled: " << e.what() << "\n";        // nothing left behind
}
```

### Forward-secure ratchet

```cpp
uint8_t master[32] = {/* 32 random bytes shared by both sides */};
redxai::Ratchet tx(master), rx(master);          // optional second argument: 16-byte salt
const uint8_t frame[] = "frame 0";
auto sealed = tx.seal(frame, sizeof frame);       // fresh key per frame, old key wiped
auto plain  = rx.open(sealed.data(), sealed.size());
```

### Error handling

```cpp
auto token = redxai::encrypt_text("hi", "right", redxai::Mode::Password);
try { redxai::decrypt_text(token, "wrong"); }
catch (const redxai::WrongPasswordError &) { std::cout << "wrong password\n"; }
catch (const redxai::NotRedSecretError &) { std::cout << "not a Red-SecretsXAI payload\n"; }
catch (const redxai::FileExistsError &e)  { std::cout << "exists: " << e.what() << "\n"; }
catch (const redxai::Error &e)            { std::cout << "other: " << e.what() << "\n"; }
```

### Hardware token

```cpp
auto h = redxai::hw_token_ex();
std::cout << redxai::hw_provider_name() << (h.weak() ? " (machine-id fallback)" : " (sealed provider)") << "\n";
```

## Feature examples: core C ABI

These snippets share this setup:

```cpp
#include <redxai/encrypt.hpp>   // brings in the full C ABI too
#include <cstring>
#include <iostream>
static void ok(int rc) { if (rc != RSX_OK) throw std::runtime_error("librsx error " + std::to_string(rc)); }
// inside main():
const std::string pw = "pw-2026";
int err = 0;
rsx_session *s = rsx_session_open((const uint8_t *)pw.data(), pw.size(), ".red-xai-port/session.kxai", &err);
if (!s) ok(err);
```

### Size bands and capability header
```cpp
    const std::string msg = "quarterly numbers";
    uint8_t *c = nullptr; size_t cl = 0;
    ok(rsx_sealc(s, nullptr, 0, (const uint8_t *)msg.data(), msg.size(), RSX_BAND_AUTO, &c, &cl));
    uint8_t *p = nullptr; size_t pl = 0; uint32_t caps = 0;
    ok(rsx_openc(s, nullptr, 0, c, cl, RSX_CAP_PADDED, &p, &pl, &caps));
    std::cout << "band blob " << cl << " B -> " << std::string((char *)p, pl) << "\n";
    rsx_free(p);
```

### Outer layer
```cpp
    uint8_t *w = nullptr; size_t wl = 0;
    ok(rsx_outer_wrap(s, c, cl, &w, &wl));
    uint8_t *u = nullptr; size_t ul = 0;
    ok(rsx_outer_unwrap(s, w, wl, &u, &ul));
    std::cout << "outer round trip " << (ul == cl && memcmp(u, c, cl) == 0) << "\n";
    rsx_free(w); rsx_free(u); rsx_free(c);
```

### Decoy (duress) container
```cpp
    const char *pws[] = {"real-pass", "decoy-pass"};
    const char *pts[] = {"the real plans", "grocery list"};
    const uint8_t *pwp[] = {(const uint8_t *)pws[0], (const uint8_t *)pws[1]};
    size_t pwl[] = {strlen(pws[0]), strlen(pws[1])};
    const uint8_t *ptp[] = {(const uint8_t *)pts[0], (const uint8_t *)pts[1]};
    size_t ptl[] = {strlen(pts[0]), strlen(pts[1])};
    uint8_t *d = nullptr; size_t dl = 0;
    int rc;
    while ((rc = rsx_duress_seal(pwp, pwl, ptp, ptl, 2, 4, 0, &d, &dl)) == RSX_E_PARAM) {}  // slot clash: redraw
    ok(rc);
    auto decoy = redxai::duress_open("decoy-pass", d, dl, 8);
    std::cout << "decoy opens: " << std::string(decoy.begin(), decoy.end()) << "\n";
    rsx_free(d);
```

**Tip:** each password picks its slot from a fresh random salt. If two land on the same slot, `rsx_duress_seal` returns `RSX_E_PARAM`, and calling it again draws a new salt.

### Shamir key cards
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.

```cpp
    int share_len = rsx_shamir_share_len(32);
    std::vector<uint8_t> shares(share_len * 5);
    ok(rsx_session_split(s, 3, 5, shares.data()));
    const uint8_t *pick[] = {&shares[0], &shares[2 * share_len], &shares[4 * share_len]};
    std::filesystem::create_directories("new-port");
    const std::string npw = "new-password";
    ok(rsx_keymap_restore_shares(pick, 3, (const uint8_t *)npw.data(), npw.size(), "new-port/session.kxai"));
    std::cout << "keymap rebuilt from 3 of 5 shares\n";
```

`rsx_shamir_share_len` gives the share size; the Python toolkit (`redsecretsxai.keycards`) prints them as red-X key cards.

### Keymap backup and recovery
```cpp
    const std::string bpw = "backup-password";
    std::filesystem::remove("session.backup.kxai");
    ok(rsx_keymap_backup(s, (const uint8_t *)bpw.data(), bpw.size(), "session.backup.kxai"));
    uint64_t bgen = 0;
    ok(rsx_keymap_verify_backup(s, (const uint8_t *)bpw.data(), bpw.size(), "session.backup.kxai", &bgen));
    std::cout << "backup verified at generation " << bgen << "\n";
```

Restore with `rsx_keymap_restore(backup_pw, ..., backup_path, new_pw, ..., keymap_path)`; the restored keymap gets a fresh generation, so it is never mistaken for a rollback. For read-only recovery, `rsx_session_open_readonly` never writes to the port, and the bundled `rsx-recover` tool decrypts any core-sealed RSX1, RSX2, RSX3 or RSXC file (such as the output of `rsx_encrypt_file`):

```bash
echo "pw-2026" | rsx-recover --keymap .red-xai-port/session.kxai report.rsx3 report.out
```

### Archive preview
```cpp
    redxai::encrypt_folder("photos", pw, "photos.Red_SecretXAI");
    std::vector<rsx_preview_entry> ents(64);
    size_t count = 0; rsx_diag_report diag{};
    ok(rsx_archive_preview(s, "photos.Red_SecretXAI", nullptr, 0, ents.data(), ents.size(), &count, &diag));
    for (size_t i = 0; i < count; ++i) std::cout << "  " << ents[i].path << " " << ents[i].size << "\n";
```

### Hardware-bound keymap
```cpp
    uint32_t warn = 0;
    rsx_session *hw = rsx_session_create_hw((const uint8_t *)pw.data(), pw.size(), "laptop.kxai", nullptr, &warn, &err);
    if (!hw) ok(err);
    std::cout << "hardware-bound via " << redxai::hw_provider_name() << "\n";
    rsx_session_close(hw);
```

### Red-X image output, re-render, split and join
> **Python only in 0.3.1.** In this SDK these calls exist with the names below, but they throw a clear "available in the Python SDK only" error until v0.4.


```cpp
redxai::to_image("photos.Red_SecretXAI", "photos.png");                // sealed file -> red-X PNG
redxai::to_binary("photos.png", "photos-again.Red_SecretXAI");
redxai::rerender("photos.png", "photos-v2.png", {.module = 6, .chromatic = true, .pyramid = true});
redxai::split_images("photos.Red_SecretXAI", "package", /*k=*/4, /*n=*/6, redxai::Scheme::Fountain);
redxai::join_images("photos-joined.Red_SecretXAI", "package");
```

## API reference: `<redxai/encrypt.hpp>`

| Function | Returns | Description |
|---|---|---|
| `encrypt_text(text, password, mode = Mode::Port, port_path = "", on_setup = nullptr)` | `std::string` | Seal text to an `RXAI2.` token |
| `decrypt_text(blob_or_str, password, port_path = "", on_setup = nullptr)` | `std::string` | Open a token |
| `encrypt_file(path, password, mode = Mode::Port, port_path = "", on_setup = nullptr, overwrite = false)` | `std::string` | Seal a file to `path.Red_SecretXAI` |
| `decrypt_file(path, password, out_dir = "", port_path = "", on_setup = nullptr, ...)` | `std::string` | Restore into `out_dir` |
| `encrypt_folder(src_dir, password, out_path, mode, port_path, on_setup, flags = RSX_ARCH_COMPRESS, progress, cancel)` | `void` | Seal a folder tree |
| `decrypt_folder(archive_path, password, dest_dir, port_path, on_setup, flags = 0, progress, cancel)` | `void` | Safe extraction |
| `encrypt_drive(device_or_image, password, out_path, port_path, on_setup, flags = RSX_ARCH_COMPRESS, progress, cancel)` | `void` | Seal an image or device |
| `decrypt_drive(archive_path, password, dest_path, port_path, on_setup, flags = 0, confirm_device_name, progress, cancel)` | `void` | Restore to an image or confirmed device |
| `Ratchet(master[32], salt = nullptr)` → `seal(pt, n, aad, aadl)` / `open(blob, n, aad, aadl)` | `std::vector<uint8_t>` | Forward-secure ratchet (RAII) |
| `duress_open(password, blob, n, n_slots)` / `duress_size(band, n_slots)` | | Decoy containers |
| `hw_token()` / `hw_token_ex()` / `hw_provider_name()` | | Hardware token |
| `safe_output_name(name)` / `default_port_path(base = "")` | | Helpers |
| `to_image` / `to_binary` / `rerender` / `split_images` / `join_images` | | Red-X carrier tools |

`ProgressFn` is `std::function<void(uint64_t done, uint64_t total_or_0)>`; `cancel` is a `volatile int *`.
Exceptions derive from `redxai::Error`: `WrongPasswordError`, `NotRedSecretError`, `FileExistsError`, `UnsafeFilenameError`, `SetupDeclinedError`, `NativeLibraryError`.

## API reference: core C ABI (`rsx.h`)

| Area | Functions |
|---|---|
| Version | `rsx_abi_version` |
| Sessions | `rsx_session_open`, `rsx_session_open_ex` (min generation), `rsx_session_open_readonly`, `rsx_session_create_hw`, `rsx_session_open_hw`, `rsx_session_generation`, `rsx_session_change_password`, `rsx_session_close` |
| Keymap care | `rsx_keymap_backup`, `rsx_keymap_verify_backup`, `rsx_keymap_restore`, `rsx_session_split`, `rsx_keymap_restore_shares` |
| Seal and open | `rsx_seal3`, `rsx_open3`, `rsx_encrypt_file`, `rsx_decrypt_file`, streaming `rsx_stream_*` |
| Size bands | `rsx_band_for_len`, `rsx_band_capacity`, `rsx_band_plaintext`, `rsx_band_total_size`, `rsx_sealc`, `rsx_openc`, `rsx_peekc` |
| Outer layer | `rsx_outer_wrap`, `rsx_outer_unwrap` |
| Decoy | `rsx_duress_size`, `rsx_duress_seal`, `rsx_duress_open` |
| Ratchet | `rsx_ratchet_create`, `rsx_ratchet_next`, `rsx_ratchet_seal`, `rsx_ratchet_open`, `rsx_ratchet_index`, `rsx_ratchet_close` |
| Archive | `rsx_encrypt_folder`, `rsx_decrypt_folder`, `rsx_encrypt_drive`, `rsx_decrypt_drive`, `rsx_archive_preview` |
| Shamir | `rsx_shamir_share_len`, `rsx_shamir_split`, `rsx_shamir_combine` |
| Hardware | `rsx_hw_token`, `rsx_hw_token_ex`, `rsx_hw_provider_name`, `rsx_hw_provider_strength` |
| Primitives | `rsx_sha256`, `rsx_hmac_sha256`, `rsx_hkdf_sha256`, `rsx_argon2id`, `rsx_aead_*`, `rsx_free` |

Return codes are listed in the [error table](spec/errors.md).
