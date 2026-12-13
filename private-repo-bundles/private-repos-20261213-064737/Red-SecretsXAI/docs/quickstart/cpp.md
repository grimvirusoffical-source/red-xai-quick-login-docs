# C++ quickstart

```cpp
#include <redxai/encrypt.hpp>
auto out = redxai::encrypt_file("notes.txt", "my password", redxai::Mode::Port, "", []{ return true; });
redxai::decrypt_file(out, "my password");
redxai::encrypt_folder("photos", "my password", "photos.Red_SecretXAI", redxai::Mode::Port, "", []{ return true; });
redxai::decrypt_folder("photos.Red_SecretXAI", "my password", "restored");
redxai::encrypt_drive("disk.img", "my password", "disk.Red_SecretXAI");
redxai::decrypt_drive("disk.Red_SecretXAI", "my password", "disk-restored.img");
auto blob = /* RSXD blob */ std::vector<uint8_t>{};
// redxai::duress_open("decoy pw", blob.data(), blob.size(), 8);
redxai::Ratchet r(master32);   // RAII, closes on scope exit
```

## Hardware lock

**Tip:** for the strongest hardware binding, use a TPM or OS-sealed provider (Keychain, DPAPI). The protected-file and machine-id providers tie the keymap to this machine; `RSX_WARN_HW_WEAK` and the provider strength call tell you which one is active. Keep your recovery key or key cards either way.
