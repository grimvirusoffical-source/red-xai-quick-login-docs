#pragma once
/* Header-only C++17 RAII wrapper over frozen librsx C ABI v2. */
#include "../../core/include/rsx.h"
#include <cstdint>
#include <cstring>
#include <stdexcept>
#include <string>
#include <vector>
#include <functional>
#include <cstdio>

namespace rsx {

class Error : public std::runtime_error {
public:
    int code;
    explicit Error(int c, const char *what = "librsx")
        : std::runtime_error(std::string(what) + " code=" + std::to_string(c)), code(c) {}
};
class AuthError : public Error { public: using Error::Error; };
inline void check(int rc, const char *w = "librsx") {
    if (rc == RSX_OK) return;
    if (rc == RSX_E_AUTH) throw AuthError(rc, w);
    throw Error(rc, w);
}

using SetupPromptFn = std::function<bool()>;

inline rsx_session *get_map_session(const char *keymap_path,
                                   const uint8_t *password, size_t pw_len,
                                   SetupPromptFn on_setup = nullptr) {
    int err = 0;
    FILE *fp = fopen(keymap_path, "rb");
    if (fp) {
        fclose(fp);
        rsx_session *s = rsx_session_open(password, pw_len, keymap_path, &err);
        if (!s) check(err ? err : RSX_E_INTERNAL, "session_open");
        return s;
    }
    bool accept = on_setup ? on_setup() : false;
    if (!accept) return nullptr;
    rsx_session *s = rsx_session_open(password, pw_len, keymap_path, &err);
    if (!s) check(err ? err : RSX_E_INTERNAL, "session_create");
    return s;
}

class Session {
    rsx_session *s_ = nullptr;
    std::string path_;
public:
    Session() = default;
    Session(const uint8_t *pw, size_t n, const char *path) {
        int err = 0;
        s_ = rsx_session_open(pw, n, path, &err);
        if (!s_) check(err ? err : RSX_E_INTERNAL, "session_open");
        path_ = path;
    }
    Session(const std::string &pw, const char *path)
        : Session(reinterpret_cast<const uint8_t *>(pw.data()), pw.size(), path) {}
    Session(const Session &) = delete;
    Session &operator=(const Session &) = delete;
    Session(Session &&o) noexcept : s_(o.s_), path_(std::move(o.path_)) { o.s_ = nullptr; }
    ~Session() { close(); }
    void close() { if (s_) { rsx_session_close(s_); s_ = nullptr; } }
    rsx_session *get() const { return s_; }
    explicit operator bool() const { return s_ != nullptr; }

    void change_password(const uint8_t *new_pw, size_t n, const char *path = nullptr) {
        check(rsx_session_change_password(s_, new_pw, n, path ? path : path_.c_str()), "change_password");
    }

    std::vector<uint8_t> seal(const uint8_t *pt, size_t n,
                              const uint8_t *aad = nullptr, size_t aad_len = 0) const {
        uint8_t *out = nullptr; size_t out_len = 0;
        check(rsx_seal3(s_, aad, aad_len, pt, n, &out, &out_len), "seal3");
        std::vector<uint8_t> v(out, out + out_len);
        rsx_free(out);
        return v;
    }
    std::vector<uint8_t> open3(const uint8_t *blob, size_t n,
                               const uint8_t *aad = nullptr, size_t aad_len = 0) const {
        uint8_t *out = nullptr; size_t out_len = 0;
        check(rsx_open3(s_, aad, aad_len, blob, n, &out, &out_len), "open3");
        std::vector<uint8_t> v(out, out + out_len);
        rsx_free(out);
        return v;
    }
};

inline std::vector<uint8_t> sha256(const uint8_t *m, size_t n) {
    std::vector<uint8_t> o(32); rsx_sha256(m, n, o.data()); return o;
}
inline std::vector<uint8_t> hmac_sha256(const uint8_t *k, size_t kn, const uint8_t *m, size_t mn) {
    std::vector<uint8_t> o(32); rsx_hmac_sha256(k, kn, m, mn, o.data()); return o;
}

} // namespace rsx
