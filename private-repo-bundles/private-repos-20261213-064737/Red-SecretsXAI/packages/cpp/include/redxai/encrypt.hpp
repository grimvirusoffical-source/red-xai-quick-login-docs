#pragma once
/* red-xai-encrypt C++ beginner API — Red-XAI LLC (Apache-2.0)
 *
 * Default mode is the offline .red-xai-port keymap (session.kxai). First encrypt
 * calls on_setup_prompt (defaults to a console yes/no). Pass mode_password for
 * a self-contained file. Binary .Red_SecretXAI until v0.4 image layer; PNG
 * inputs raise a clear error pointing at the Python package.
 */
#include "rsx.h"
#include <cstdint>
#include <array>
#include <cstring>
#include <fstream>
#include <iostream>
#include <stdexcept>
#include <string>
#include <vector>
#include <filesystem>
#include <functional>
#include <cstdlib>

namespace redxai {

inline constexpr const char *FILE_EXT = ".Red_SecretXAI";
inline constexpr const char *TEXT_PREFIX = "RXAI2.";
inline constexpr const char *IMAGE_ERR =
    "This .Red_SecretXAI is a red-X image (PNG). Image encrypt/decrypt needs the "
    "Python package red-xai-encrypt, or wait for v0.4 when the C++ image layer lands.";

enum class Mode { Port, Password };

class Error : public std::runtime_error { public: using std::runtime_error::runtime_error; };
using RedXAIError = Error;   // base error name shared with the other SDKs and docs
class WrongPasswordError : public Error {
public: WrongPasswordError() : Error("Wrong password or the file was changed") {}
};
class NotRedSecretError : public Error {
public: NotRedSecretError() : Error("Not a Red-SecretXAI file") {}
         explicit NotRedSecretError(const std::string &m) : Error(m) {}
};
class NativeLibraryError : public Error {
public: NativeLibraryError() : Error("Red-XAI native library (librsx) is missing or failed to load") {}
};
class SetupDeclinedError : public Error {
public: SetupDeclinedError() : Error("Keymap setup was declined, so nothing was encrypted. "
    "Run again and accept, or use Mode::Password.") {}
};
class UnsafeFilenameError : public Error {
public: explicit UnsafeFilenameError(const std::string &m) : Error(m) {}
};
class FileExistsError : public Error {
public: explicit FileExistsError(const std::string &p)
    : Error(p + " already exists — not overwriting. Move it away or pass overwrite=true.") {}
};

using SetupPromptFn = std::function<bool()>;

namespace detail {

inline constexpr uint8_t VER = 2, F_PASSWORD = 1, F_TEXT = 2;
inline const char *PORT_DIR = ".red-xai-port";
inline const char *PORT_KXAI = "session.kxai";
inline const uint8_t PNG[8] = {0x89,'P','N','G',0x0D,0x0A,0x1A,0x0A};

inline void check(int rc) {
    if (rc == RSX_OK) return;
    if (rc == RSX_E_AUTH) throw WrongPasswordError();
    if (rc == RSX_E_FORMAT) throw NotRedSecretError();
    if (rc == RSX_E_EXISTS) throw FileExistsError("Output already exists and is never replaced");
    if (rc == RSX_E_RANGE) throw Error("A size or parameter is out of the allowed range (code -6)");
    if (rc == RSX_E_CANCELLED) throw Error("Cancelled");
    throw Error("Encryption error (code " + std::to_string(rc) + ")");
}

inline bool is_reserved(const std::string &stem) {
    static const char *R[] = {
        "CON","PRN","AUX","NUL","CONIN$","CONOUT$",
        "COM1","COM2","COM3","COM4","COM5","COM6","COM7","COM8","COM9",
        "LPT1","LPT2","LPT3","LPT4","LPT5","LPT6","LPT7","LPT8","LPT9", nullptr
    };
    std::string u; u.reserve(stem.size());
    for (char c : stem) u.push_back(c >= 'a' && c <= 'z' ? c - 32 : c);
    for (const char **p = R; *p; ++p) if (u == *p) return true;
    return false;
}

inline std::string safe_output_name(const std::string &name) {
    if (name.empty()) throw UnsafeFilenameError("Refusing unsafe filename (empty)");
    for (unsigned char c : name)
        if (c < 32 || c == 127)
            throw UnsafeFilenameError("Refusing unsafe filename (NUL/control character): " + name);
    if (name.find('/') != std::string::npos || name.find('\\') != std::string::npos)
        throw UnsafeFilenameError("Refusing unsafe filename (path separator): " + name);
    if (name == "." || name == ".." || name.find("..") != std::string::npos)
        throw UnsafeFilenameError("Refusing unsafe filename ('..' / '.'): " + name);
    if (name.find(':') != std::string::npos)
        throw UnsafeFilenameError("Refusing unsafe filename (drive letter / stream ':'): " + name);
    if (name.find_first_not_of('.') == std::string::npos)
        throw UnsafeFilenameError("Refusing unsafe filename (dot-only name): " + name);
    if (!name.empty() && (name.back() == '.' || name.back() == ' '))
        throw UnsafeFilenameError("Refusing unsafe filename (trailing dot/space): " + name);
    auto dot = name.find('.');
    std::string stem = dot == std::string::npos ? name : name.substr(0, dot);
    while (!stem.empty() && stem.back() == ' ') stem.pop_back();
    if (is_reserved(stem))
        throw UnsafeFilenameError("Refusing unsafe filename (Windows reserved name): " + name);
    if (name.size() > 255) throw UnsafeFilenameError("Refusing unsafe filename (too long): " + name);
    return name;
}

inline std::string resolve_output(const std::filesystem::path &out_dir, const std::string &name, bool overwrite) {
    auto safe = safe_output_name(name);
    auto dir = std::filesystem::absolute(out_dir.empty() ? "." : out_dir);
    auto path = dir / safe;
    if (path.parent_path() != dir)
        throw UnsafeFilenameError("Refusing unsafe filename (escapes output directory): " + name);
    if (std::filesystem::exists(path) && !overwrite) throw FileExistsError(path.string());
    return path.string();
}

inline std::vector<uint8_t> read_file(const std::filesystem::path &p) {
    std::ifstream f(p, std::ios::binary);
    if (!f) throw Error("File not found: " + p.string());
    return std::vector<uint8_t>((std::istreambuf_iterator<char>(f)), {});
}

inline void write_file(const std::filesystem::path &p, const uint8_t *data, size_t n, bool overwrite) {
    if (std::filesystem::exists(p) && !overwrite) throw FileExistsError(p.string());
    std::ofstream f(p, std::ios::binary | std::ios::trunc);
    if (!f) throw Error("Cannot write: " + p.string());
    f.write(reinterpret_cast<const char *>(data), static_cast<std::streamsize>(n));
}

inline std::vector<uint8_t> pack(uint8_t flags, const std::vector<uint8_t> &kxai, const std::string &name) {
    if (name.size() > 255) throw Error("Filename is too long");
    std::vector<uint8_t> o;
    o.reserve(10 + kxai.size() + name.size());
    o.push_back('R'); o.push_back('X'); o.push_back('A'); o.push_back('I');
    o.push_back(VER); o.push_back(flags);
    o.push_back(static_cast<uint8_t>((kxai.size() >> 8) & 0xff));
    o.push_back(static_cast<uint8_t>(kxai.size() & 0xff));
    o.push_back(static_cast<uint8_t>((name.size() >> 8) & 0xff));
    o.push_back(static_cast<uint8_t>(name.size() & 0xff));
    o.insert(o.end(), kxai.begin(), kxai.end());
    o.insert(o.end(), name.begin(), name.end());
    return o;
}

inline void unpack(const std::vector<uint8_t> &data, uint8_t &flags, std::vector<uint8_t> &kxai,
                   std::string &name, std::vector<uint8_t> &aad, std::vector<uint8_t> &rsx3) {
    if (data.size() >= 8 && std::memcmp(data.data(), PNG, 8) == 0)
        throw NotRedSecretError(IMAGE_ERR);
    if (data.size() < 10 || data[0] != 'R' || data[1] != 'X' || data[2] != 'A' || data[3] != 'I')
        throw NotRedSecretError();
    if (data[4] != VER) throw NotRedSecretError("Unsupported Red-SecretXAI container version");
    flags = data[5];
    size_t klen = (size_t(data[6]) << 8) | data[7];
    size_t nlen = (size_t(data[8]) << 8) | data[9];
    size_t off = 10;
    if (data.size() < off + klen + nlen + 4) throw NotRedSecretError();
    kxai.assign(data.begin() + off, data.begin() + off + klen); off += klen;
    name.assign(reinterpret_cast<const char *>(data.data() + off), nlen); off += nlen;
    aad.assign(data.begin(), data.begin() + off);
    rsx3.assign(data.begin() + off, data.end());
    if (rsx3.size() < 4 || rsx3[0] != 'R' || rsx3[1] != 'S' || rsx3[2] != 'X' || rsx3[3] != '3')
        throw NotRedSecretError();
}

inline std::string b64_encode(const uint8_t *data, size_t n) {
    static const char *T = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    std::string o; o.reserve(((n + 2) / 3) * 4);
    for (size_t i = 0; i < n; i += 3) {
        uint32_t v = data[i] << 16;
        if (i + 1 < n) v |= data[i + 1] << 8;
        if (i + 2 < n) v |= data[i + 2];
        o.push_back(T[(v >> 18) & 63]); o.push_back(T[(v >> 12) & 63]);
        o.push_back(i + 1 < n ? T[(v >> 6) & 63] : '=');
        o.push_back(i + 2 < n ? T[v & 63] : '=');
    }
    return o;
}
inline std::vector<uint8_t> b64_decode(const std::string &s) {
    auto val = [](char c) -> int {
        if (c >= 'A' && c <= 'Z') return c - 'A';
        if (c >= 'a' && c <= 'z') return c - 'a' + 26;
        if (c >= '0' && c <= '9') return c - '0' + 52;
        if (c == '+') return 62; if (c == '/') return 63; return -1;
    };
    std::vector<uint8_t> o; uint32_t buf = 0; int bits = 0;
    for (char c : s) {
        if (c == '=' || c == '\n' || c == '\r' || c == ' ') continue;
        int v = val(c); if (v < 0) throw NotRedSecretError();
        buf = (buf << 6) | v; bits += 6;
        if (bits >= 8) { bits -= 8; o.push_back(static_cast<uint8_t>((buf >> bits) & 0xff)); }
    }
    return o;
}

inline std::filesystem::path default_port_path(const std::string &base = "") {
    const char *env = std::getenv("RSX_PORT_PATH");
    std::string b = !base.empty() ? base : (env ? env : "");
    if (b.empty()) return std::filesystem::absolute(PORT_DIR);
    auto p = std::filesystem::absolute(b);
    if (p.filename() == PORT_DIR) return p;
    return p / PORT_DIR;
}

inline bool default_setup_prompt() {
    std::cerr << "\nRed-SecretsXAI — first-time keymap setup\n";
    std::cerr << "Create .red-xai-port? [yes/no]: ";
    std::string line; if (!std::getline(std::cin, line)) return false;
    for (char &c : line) if (c >= 'A' && c <= 'Z') c = c - 'A' + 'a';
    return line == "yes" || line == "y";
}

struct Sess {
    rsx_session *s = nullptr;
    std::filesystem::path td;
    std::vector<uint8_t> kxai;
    Sess() = default;
    Sess(const Sess &) = delete;
    Sess &operator=(const Sess &) = delete;
    Sess(Sess &&o) noexcept : s(o.s), td(std::move(o.td)), kxai(std::move(o.kxai)) {
        o.s = nullptr; o.td.clear();
    }
    Sess &operator=(Sess &&o) noexcept {
        if (this != &o) {
            if (s) rsx_session_close(s);
            if (!td.empty()) { std::error_code ec; std::filesystem::remove_all(td, ec); }
            s = o.s; td = std::move(o.td); kxai = std::move(o.kxai);
            o.s = nullptr; o.td.clear();
        }
        return *this;
    }
    ~Sess() {
        if (s) rsx_session_close(s);
        if (!td.empty()) { std::error_code ec; std::filesystem::remove_all(td, ec); }
    }
};

inline Sess open_port(const std::string &password, const std::string &port_path,
                      SetupPromptFn on_setup, bool create) {
    Sess out;
    auto port = default_port_path(port_path);
    auto km = port / PORT_KXAI;
    int err = 0;
    if (std::filesystem::is_regular_file(km)) {
        out.s = rsx_session_open(reinterpret_cast<const uint8_t *>(password.data()),
                                 password.size(), km.string().c_str(), &err);
        if (!out.s) check(err ? err : RSX_E_AUTH);
        return out;
    }
    if (!create) throw Error("No .red-xai-port keymap here yet. Encrypt once to create it, or use Mode::Password.");
    auto prompt = on_setup ? on_setup : SetupPromptFn(default_setup_prompt);
    if (!prompt()) throw SetupDeclinedError();
    std::filesystem::create_directories(port);
    out.s = rsx_session_open(reinterpret_cast<const uint8_t *>(password.data()),
                             password.size(), km.string().c_str(), &err);
    if (!out.s) check(err ? err : RSX_E_INTERNAL);
    return out;
}

inline Sess open_password(const std::string &password) {
    Sess out;
    out.td = std::filesystem::temp_directory_path() /
             ("redxai-" + std::to_string(reinterpret_cast<uintptr_t>(&out)));
    std::filesystem::create_directories(out.td);
    auto km = out.td / "session.kxai";
    int err = 0;
    out.s = rsx_session_open(reinterpret_cast<const uint8_t *>(password.data()),
                             password.size(), km.string().c_str(), &err);
    if (!out.s) { std::error_code ec; std::filesystem::remove_all(out.td, ec); check(err ? err : RSX_E_INTERNAL); }
    out.kxai = read_file(km);
    return out;
}

inline std::vector<uint8_t> seal(rsx_session *s, const uint8_t *pt, size_t n,
                                 const uint8_t *aad, size_t aadl) {
    uint8_t *out = nullptr; size_t out_len = 0;
    check(rsx_seal3(s, aad, aadl, pt, n, &out, &out_len));
    std::vector<uint8_t> v(out, out + out_len); rsx_free(out); return v;
}
inline std::vector<uint8_t> open3(rsx_session *s, const uint8_t *blob, size_t n,
                                  const uint8_t *aad, size_t aadl) {
    uint8_t *out = nullptr; size_t out_len = 0;
    check(rsx_open3(s, aad, aadl, blob, n, &out, &out_len));
    std::vector<uint8_t> v(out, out + out_len); rsx_free(out); return v;
}

} // namespace detail

inline std::string encrypt_file(const std::string &path, const std::string &password,
                                Mode mode = Mode::Port,
                                const std::string &port_path = "",
                                SetupPromptFn on_setup = nullptr,
                                bool overwrite = false) {
    namespace fs = std::filesystem;
    if (!fs::is_regular_file(path)) throw Error("File not found: " + path);
    std::string out = path + FILE_EXT;
    if (fs::exists(out) && !overwrite) throw FileExistsError(out);
    std::string name = fs::path(path).filename().string();
    auto data = detail::read_file(path);
    detail::Sess sess = (mode == Mode::Password)
        ? detail::open_password(password)
        : detail::open_port(password, port_path, on_setup, true);
    uint8_t flags = (mode == Mode::Password) ? detail::F_PASSWORD : 0;
    auto hdr = detail::pack(flags, sess.kxai, name);
    auto blob = detail::seal(sess.s, data.data(), data.size(), hdr.data(), hdr.size());
    std::vector<uint8_t> container = hdr;
    container.insert(container.end(), blob.begin(), blob.end());
    detail::write_file(out, container.data(), container.size(), overwrite);
    return out;
}

inline std::string decrypt_file(const std::string &path, const std::string &password,
                                const std::string &out_dir = "",
                                const std::string &port_path = "",
                                SetupPromptFn on_setup = nullptr,
                                bool overwrite = false) {
    namespace fs = std::filesystem;
    auto packed = detail::read_file(path);
    uint8_t flags; std::vector<uint8_t> kxai, aad, rsx3; std::string name;
    detail::unpack(packed, flags, kxai, name, aad, rsx3);
    fs::path dest = out_dir.empty() ? fs::path(path).parent_path() : fs::path(out_dir);
    if (dest.empty()) dest = ".";
    auto out_path = detail::resolve_output(dest, name, overwrite);
    detail::Sess sess;
    if (flags & detail::F_PASSWORD) {
        sess.td = fs::temp_directory_path() / ("redxai-d-" + std::to_string(kxai.size()));
        fs::create_directories(sess.td);
        auto km = sess.td / "session.kxai";
        detail::write_file(km, kxai.data(), kxai.size(), true);
        int err = 0;
        sess.s = rsx_session_open(reinterpret_cast<const uint8_t *>(password.data()),
                                  password.size(), km.string().c_str(), &err);
        if (!sess.s) detail::check(err ? err : RSX_E_AUTH);
    } else {
        sess = detail::open_port(password, port_path, on_setup, false);
    }
    auto plain = detail::open3(sess.s, rsx3.data(), rsx3.size(), aad.data(), aad.size());
    detail::write_file(out_path, plain.data(), plain.size(), overwrite);
    return out_path;
}

inline std::string encrypt_text(const std::string &text, const std::string &password,
                                Mode mode = Mode::Port,
                                const std::string &port_path = "",
                                SetupPromptFn on_setup = nullptr) {
    detail::Sess sess = (mode == Mode::Password)
        ? detail::open_password(password)
        : detail::open_port(password, port_path, on_setup, true);
    uint8_t flags = detail::F_TEXT | ((mode == Mode::Password) ? detail::F_PASSWORD : 0);
    auto hdr = detail::pack(flags, sess.kxai, "text");
    auto blob = detail::seal(sess.s, reinterpret_cast<const uint8_t *>(text.data()), text.size(),
                             hdr.data(), hdr.size());
    std::vector<uint8_t> container = hdr;
    container.insert(container.end(), blob.begin(), blob.end());
    return std::string(TEXT_PREFIX) + detail::b64_encode(container.data(), container.size());
}

inline std::string decrypt_text(const std::string &blob_or_str, const std::string &password,
                                const std::string &port_path = "",
                                SetupPromptFn on_setup = nullptr) {
    std::string s = blob_or_str;
    while (!s.empty() && (s.back() == '\n' || s.back() == '\r' || s.back() == ' ')) s.pop_back();
    std::vector<uint8_t> raw;
    if (s.rfind(TEXT_PREFIX, 0) == 0)
        raw = detail::b64_decode(s.substr(std::strlen(TEXT_PREFIX)));
    else
        raw = detail::b64_decode(s);
    uint8_t flags; std::vector<uint8_t> kxai, aad, rsx3; std::string name;
    detail::unpack(raw, flags, kxai, name, aad, rsx3);
    detail::Sess sess;
    if (flags & detail::F_PASSWORD) {
        sess.td = std::filesystem::temp_directory_path() / ("redxai-t-" + std::to_string(kxai.size()));
        std::filesystem::create_directories(sess.td);
        auto km = sess.td / "session.kxai";
        detail::write_file(km, kxai.data(), kxai.size(), true);
        int err = 0;
        sess.s = rsx_session_open(reinterpret_cast<const uint8_t *>(password.data()),
                                  password.size(), km.string().c_str(), &err);
        if (!sess.s) detail::check(err ? err : RSX_E_AUTH);
    } else {
        sess = detail::open_port(password, port_path, on_setup, false);
    }
    auto plain = detail::open3(sess.s, rsx3.data(), rsx3.size(), aad.data(), aad.size());
    return std::string(plain.begin(), plain.end());
}

// expose for tests
using detail::safe_output_name;


// ---------------------------------------------------------------------------
// Folder / drive (ABI 2.7) + outer (ABI 2.8)
// ---------------------------------------------------------------------------
using ProgressFn = std::function<void(uint64_t done, uint64_t total_or_0)>;

namespace detail {
struct ProgressBridge {
    ProgressFn fn;
    volatile int cancel_flag = 0;
    static void cb(uint64_t d, uint64_t t, void *ud) {
        auto *self = static_cast<ProgressBridge *>(ud);
        if (self->fn) self->fn(d, t);
    }
};
inline void require_binary_output(const std::string & /*output*/) {
    /* Non-Python SDKs: PNG carrier returns a clear error until v0.4 */
}
} // namespace detail

inline void encrypt_folder(const std::string &src_dir, const std::string &password,
                           const std::string &out_path,
                           Mode mode = Mode::Port,
                           const std::string &port_path = "",
                           SetupPromptFn on_setup = nullptr,
                           uint32_t flags = RSX_ARCH_COMPRESS,
                           ProgressFn progress = nullptr,
                           volatile int *cancel = nullptr) {
    if (mode != Mode::Port) throw RedXAIError("folder archives require mode=port");
    detail::Sess sess = detail::open_port(password, port_path, on_setup, true);
    detail::ProgressBridge br{progress, 0};
    const volatile int *cflag = cancel ? cancel : &br.cancel_flag;
    int rc = rsx_encrypt_folder(sess.s, src_dir.c_str(), out_path.c_str(),
                                nullptr, 0, flags,
                                progress ? &detail::ProgressBridge::cb : nullptr,
                                progress ? &br : nullptr, cflag);
    detail::check(rc);
}

inline void decrypt_folder(const std::string &archive_path, const std::string &password,
                           const std::string &dest_dir,
                           const std::string &port_path = "",
                           SetupPromptFn on_setup = nullptr,
                           uint32_t flags = 0,
                           ProgressFn progress = nullptr,
                           volatile int *cancel = nullptr) {
    std::filesystem::create_directories(dest_dir);   // the core extracts into an existing directory
    detail::Sess sess = detail::open_port(password, port_path, on_setup, false);
    detail::ProgressBridge br{progress, 0};
    const volatile int *cflag = cancel ? cancel : &br.cancel_flag;
    int rc = rsx_decrypt_folder(sess.s, archive_path.c_str(), dest_dir.c_str(),
                                nullptr, 0, flags,
                                progress ? &detail::ProgressBridge::cb : nullptr,
                                progress ? &br : nullptr, cflag);
    detail::check(rc);
}

inline void encrypt_drive(const std::string &device_or_image, const std::string &password,
                          const std::string &out_path,
                          const std::string &port_path = "",
                          SetupPromptFn on_setup = nullptr,
                          uint32_t flags = RSX_ARCH_COMPRESS,
                          ProgressFn progress = nullptr,
                          volatile int *cancel = nullptr) {
    detail::Sess sess = detail::open_port(password, port_path, on_setup, true);
    detail::ProgressBridge br{progress, 0};
    const volatile int *cflag = cancel ? cancel : &br.cancel_flag;
    int rc = rsx_encrypt_drive(sess.s, device_or_image.c_str(), out_path.c_str(),
                               nullptr, 0, flags,
                               progress ? &detail::ProgressBridge::cb : nullptr,
                               progress ? &br : nullptr, cflag);
    detail::check(rc);
}

inline void decrypt_drive(const std::string &archive_path, const std::string &password,
                          const std::string &dest_path,
                          const std::string &port_path = "",
                          SetupPromptFn on_setup = nullptr,
                          uint32_t flags = 0,
                          const char *confirm_device_name = nullptr,
                          ProgressFn progress = nullptr,
                          volatile int *cancel = nullptr) {
    detail::Sess sess = detail::open_port(password, port_path, on_setup, false);
    detail::ProgressBridge br{progress, 0};
    const volatile int *cflag = cancel ? cancel : &br.cancel_flag;
    int rc = rsx_decrypt_drive(sess.s, archive_path.c_str(), dest_path.c_str(),
                               nullptr, 0, flags, confirm_device_name,
                               progress ? &detail::ProgressBridge::cb : nullptr,
                               progress ? &br : nullptr, cflag);
    detail::check(rc);
}


inline std::array<uint8_t,32> hw_token() {
    std::array<uint8_t,32> o{};
    detail::check(rsx_hw_token(o.data()));
    return o;
}
struct HwToken { std::array<uint8_t,32> token; uint32_t flags; bool weak() const { return flags & RSX_HW_FLAG_WEAK; } };
inline constexpr uint32_t DURESS_SLOTS = 8;   // RSXD is fixed at 8 slots
inline constexpr const char *DUMP_GUARD_NOTE = "Memory dump protection could not be enabled on this system; secrets may appear in a crash dump.";
/** User-facing text for RSX_WARN_* flags. */
inline std::vector<std::string> warning_messages(uint32_t warn) {
    std::vector<std::string> v;
    if (warn & (RSX_WARN_HW_WEAK | RSX_WARN_HW_BINDING_ONLY)) v.push_back("This hardware lock binds the file to this machine but adds no secrecy or copy protection.");
    if (warn & RSX_WARN_NO_DUMP_GUARD) v.push_back(DUMP_GUARD_NOTE);
    return v;
}
inline constexpr const char *HW_WEAK_NOTE = "This hardware lock binds the file to this machine but adds no secrecy or copy protection.";
inline int hw_provider_strength() { return rsx_hw_provider_strength(); }
inline HwToken hw_token_ex() {
    HwToken h{}; detail::check(rsx_hw_token_ex(h.token.data(), &h.flags)); return h;
}
inline std::string hw_provider_name() { const char *n = rsx_hw_provider_name(); return n ? n : ""; }
struct Ratchet {
    rsx_ratchet *r = nullptr;
    explicit Ratchet(const uint8_t master[32], const uint8_t *salt = nullptr) {
        int err=0; r = rsx_ratchet_create(master, salt, &err);
        if (!r) detail::check(err ? err : RSX_E_INTERNAL);
    }
    ~Ratchet() { close(); }
    void close() { if (r) rsx_ratchet_close(r); r=nullptr; }   // idempotent
    Ratchet(const Ratchet&) = delete;
    Ratchet& operator=(const Ratchet&) = delete;
    Ratchet(Ratchet&& o) noexcept : r(o.r) { o.r=nullptr; }
    std::vector<uint8_t> seal(const uint8_t *pt, size_t n, const uint8_t *aad=nullptr, size_t aadl=0) {
        uint8_t *out=nullptr; size_t ol=0;
        detail::check(rsx_ratchet_seal(r, aad, aadl, pt, n, &out, &ol));
        std::vector<uint8_t> v(out, out+ol); rsx_free(out); return v;
    }
    std::vector<uint8_t> seal(const std::vector<uint8_t> &pt) { return seal(pt.data(), pt.size()); }
    std::vector<uint8_t> open(const std::vector<uint8_t> &blob) { return open(blob.data(), blob.size()); }
    std::vector<uint8_t> open(const uint8_t *blob, size_t n, const uint8_t *aad=nullptr, size_t aadl=0) {
        uint8_t *out=nullptr; size_t ol=0;
        detail::check(rsx_ratchet_open(r, aad, aadl, blob, n, &out, &ol));
        std::vector<uint8_t> v(out, out+ol); rsx_free(out); return v;
    }
};
inline uint64_t duress_size(uint32_t band, uint32_t n_slots) { return rsx_duress_size(band, n_slots); }
inline std::vector<uint8_t> duress_open(const std::string &password, const uint8_t *blob, size_t n, uint32_t n_slots) {
    uint8_t *out=nullptr; size_t ol=0;
    detail::check(rsx_duress_open(reinterpret_cast<const uint8_t*>(password.data()), password.size(),
                                  blob, n, n_slots, &out, &ol));
    std::vector<uint8_t> v(out, out+ol); rsx_free(out); return v;
}
inline std::vector<uint8_t> duress_seal(const std::vector<std::string> &passwords,
                                        const std::vector<std::vector<uint8_t>> &payloads,
                                        uint32_t n_slots = 4, uint32_t band = 0) {
    if (passwords.empty() || passwords.size() != payloads.size())
        throw Error("duress_seal: passwords and payloads must be non-empty and the same length");
    std::vector<const uint8_t*> pw, pt; std::vector<size_t> pwl, ptl;
    for (auto &p : passwords) { pw.push_back(reinterpret_cast<const uint8_t*>(p.data())); pwl.push_back(p.size()); }
    for (auto &p : payloads)  { pt.push_back(p.data()); ptl.push_back(p.size()); }
    uint8_t *out=nullptr; size_t ol=0;
    detail::check(rsx_duress_seal(pw.data(), pwl.data(), pt.data(), ptl.data(), (uint32_t)pw.size(), n_slots, band, &out, &ol));
    std::vector<uint8_t> v(out, out+ol); rsx_free(out); return v;
}

struct PreviewEntry { std::string path; uint8_t type; uint32_t mode; uint64_t size, mtime; bool rejected() const { return type == RSX_PREVIEW_REJECTED; } };
struct Preview { std::vector<PreviewEntry> entries; rsx_diag_report summary; };
inline Preview archive_preview(const std::string &archive_path, const std::string &password,
                               const std::string &port_path = "", size_t cap = 4096) {
    if (cap == 0 || cap > RSX_PREVIEW_MAX_CAP) throw Error("archive_preview: cap out of range");
    detail::Sess sess = detail::open_port(password, port_path, nullptr, false);
    std::vector<rsx_preview_entry> buf(cap); size_t count = 0; Preview pv{};
    detail::check(rsx_archive_preview(sess.s, archive_path.c_str(), nullptr, 0, buf.data(), cap, &count, &pv.summary));
    for (size_t i = 0; i < count; i++)
        pv.entries.push_back({std::string(buf[i].path, strnlen(buf[i].path, sizeof buf[i].path)), buf[i].type, buf[i].mode, buf[i].size, buf[i].mtime});
    return pv;
}

// ---- Python-only features (red-X images, key cards, recovery-key port) -------
namespace detail { [[noreturn]] inline void py_only(const char *what) {
    throw Error(std::string(what) + " is available in the Python SDK only (red-xai-encrypt on PyPI) until v0.4"); } }
struct RenderOpts { int module = 0; bool chromatic = false; bool pyramid = false; };
enum class Scheme { ReedSolomon, Fountain };
[[noreturn]] inline void to_image(const std::string &, const std::string &) { detail::py_only("to_image (red-X image output)"); }
[[noreturn]] inline void to_binary(const std::string &, const std::string &) { detail::py_only("to_binary (red-X image input)"); }
[[noreturn]] inline void rerender(const std::string &, const std::string &, RenderOpts = {}) { detail::py_only("rerender (red-X image re-render)"); }
[[noreturn]] inline void split_images(const std::string &, const std::string &, int, int, Scheme = Scheme::Fountain) { detail::py_only("split_images (multi-image packages)"); }
[[noreturn]] inline void join_images(const std::string &, const std::string &) { detail::py_only("join_images (multi-image packages)"); }
[[noreturn]] inline void split_port_key(const std::string &, int, int, const std::string &) { detail::py_only("split_port_key (red-X key cards)"); }
[[noreturn]] inline void restore_from_cards(const std::vector<std::string> &, const std::string &, const std::string & = "") { detail::py_only("restore_from_cards (red-X key cards)"); }
} // namespace redxai
