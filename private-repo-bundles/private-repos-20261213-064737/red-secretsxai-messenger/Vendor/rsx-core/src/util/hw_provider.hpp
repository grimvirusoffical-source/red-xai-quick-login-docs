#pragma once
#include <cstddef>
#include <cstdint>
/* B8: platform hw-token providers. The token is a secret 32-byte value generated
 * once and sealed by the OS store. Public IDs (machine-id, IOPlatformUUID, etc.)
 * are binding labels only — never the secret — except the documented weak fallback. */
namespace rsx {
namespace hw {

constexpr uint32_t FLAG_WEAK     = 0x1u;  /* public-ID fallback; RSX_WARN_HW_WEAK */
constexpr uint32_t FLAG_SEALED   = 0x2u;  /* sealed by platform store */
constexpr uint32_t FLAG_TPM      = 0x4u;
constexpr uint32_t FLAG_BINDING  = 0x8u;  /* user-readable file */

struct Provider {
    const char *name;
    /* 0 = filled out[]; positive RSX_E_* = hard failure; -1 = try next provider */
    int (*get)(uint8_t out[32], uint32_t *flags);
};

int get_token(uint8_t out[32], uint32_t *flags, const char **used_name);
const char *last_provider_name();
extern const char *g_last_provider;
extern uint32_t g_last_flags;

/* Platform providers (compiled per-OS). Return -1 to skip. */
int linux_tpm(uint8_t out[32], uint32_t *flags);
int linux_file(uint8_t out[32], uint32_t *flags);
int linux_machine_id_weak(uint8_t out[32], uint32_t *flags);
int macos_keychain(uint8_t out[32], uint32_t *flags);
int windows_dpapi(uint8_t out[32], uint32_t *flags);

}
}
