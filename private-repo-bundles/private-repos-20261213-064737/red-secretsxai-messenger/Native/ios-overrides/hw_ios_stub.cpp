/* Red-SecretsXAI Messenger: iOS build override (our file, not part of JF's rsx source).
 *
 * rsx's core/src/util/hw_macos.cpp uses IOKit (IORegistryEntryFromPath), which the iOS SDK
 * does not provide, so the iOS build EXCLUDES that one file and links this stub instead.
 * It defines the same symbol with the "skip this provider" result (-1) documented in
 * rsx's hw_provider.hpp. Effect on iOS: hardware-bound keymaps (KXAI v4) are unavailable;
 * the messenger never uses them (a pair shares one portable keymap). No algorithm changes.
 *
 * Recommended upstream fix for JF / the core owner: guard the IOKit lookup in hw_macos.cpp
 * with TARGET_OS_IPHONE so this stub can be deleted.
 */
#include <cstdint>
#if defined(__APPLE__)
#include <TargetConditionals.h>
#endif
#if !defined(__APPLE__) || TARGET_OS_IPHONE || defined(RSX_MESSENGER_HOST_TEST)
namespace rsx {
namespace hw {
int macos_keychain(uint8_t *, uint32_t *) { return -1; }
}  // namespace hw
}  // namespace rsx
#endif
