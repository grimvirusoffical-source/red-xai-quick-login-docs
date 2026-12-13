#pragma once
#include <cstddef>
#include <cstdint>
namespace rsx {
int argon2id(const uint8_t *pw, size_t pw_len, const uint8_t *salt, size_t salt_len,
             uint32_t t_cost, uint32_t m_kib, uint32_t parallelism,
             uint8_t *out, size_t out_len,
             const uint8_t *secret = nullptr, size_t secret_len = 0,
             const uint8_t *ad = nullptr, size_t ad_len = 0);
}
