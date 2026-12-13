#include "rsx.hpp"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <fstream>
#include <iostream>
#include <sstream>
#include <filesystem>
#if defined(_WIN32)
#include <process.h>
#include <stdlib.h>
/* Windows shims for the few POSIX calls this runner uses. */
static int setenv(const char *k, const char *v, int overwrite){
    if(!overwrite){ size_t n=0; if(getenv_s(&n,nullptr,0,k)==0 && n>0) return 0; }
    return _putenv_s(k, v)==0 ? 0 : -1;
}
#define RSX_GETPID() _getpid()
#define popen _popen
#define pclose _pclose
#else
#include <unistd.h>
#define RSX_GETPID() getpid()
#endif
namespace fs = std::filesystem;

static int fails = 0;
static void pass(const std::string &n) { std::cout << "PASS " << n << "\n"; }
static void fail(const std::string &n, const std::string &d = "") {
    std::cout << "FAIL " << n << " " << d << "\n"; fails++;
}
static std::vector<uint8_t> unhex(const std::string &h) {
    std::vector<uint8_t> o; o.reserve(h.size()/2);
    for (size_t i = 0; i + 1 < h.size(); i += 2)
        o.push_back((uint8_t)strtoul(h.substr(i, 2).c_str(), nullptr, 16));
    return o;
}
static std::vector<uint8_t> pt_rule(size_t n) {
    std::vector<uint8_t> o(n);
    for (size_t i = 0; i < n; i++) o[i] = (uint8_t)((i * 31 + 7) & 0xff);
    return o;
}
static std::vector<uint8_t> read_file(const std::string &p) {
    std::ifstream in(p, std::ios::binary);
    return std::vector<uint8_t>((std::istreambuf_iterator<char>(in)), {});
}

int main(int argc, char **argv) {
    setenv("RSX_ARGON2_M_KIB", "32", 0);
    setenv("RSX_ARGON2_T", "1", 0);
    setenv("RSX_ARGON2_P", "1", 0);
    std::string R = getenv("RSX_ROOT") ? getenv("RSX_ROOT") : ".";
    if (R == ".") R = fs::absolute(fs::path(argv[0]).parent_path() / "../..").string();
    uint32_t ver = rsx_abi_version();
    std::cout << "abi " << ver << "\n";
    if (ver != 2) { fail("abi", "want 2"); return 1; }

    std::string tmp = (fs::temp_directory_path() / ("rsx_cpp_vec_" + std::to_string(RSX_GETPID()))).string();
    fs::create_directories(tmp);
    setenv("RSX_VEC_TMP", tmp.c_str(), 1);

    std::string cmd = "python3 \"" + R + "/sdk/cpp/_emit_cases.py\" \"" + R + "/vectors\"";
    FILE *pipe = popen(cmd.c_str(), "r");
    if (!pipe) { std::cerr << "emit failed\n"; return 1; }

    rsx_session *sess = nullptr;
    std::vector<uint8_t> aad;
    char line[65536];
    while (fgets(line, sizeof line, pipe)) {
        std::string s(line);
        while (!s.empty() && (s.back()=='\n'||s.back()=='\r')) s.pop_back();
        if (s.empty()) continue;
        std::vector<std::string> parts;
        { std::string cur; for (char c : s) { if (c=='\t'){parts.push_back(cur);cur.clear();} else cur.push_back(c);} parts.push_back(cur); }
        auto get = [&](const char *k)->std::string {
            std::string pfx = std::string(k) + "=";
            for (auto &p : parts) if (p.rfind(pfx,0)==0) return p.substr(pfx.size());
            return {};
        };
        std::string type = parts[0], name = parts.size()>1 ? parts[1] : "?";
        try {
            if (type == "sha256") {
                auto msg = unhex(get("msg")), exp = unhex(get("hash"));
                auto got = rsx::sha256(msg.data(), msg.size());
                (got == exp) ? pass(name) : fail(name);
            } else if (type == "hmac") {
                auto key = unhex(get("key")), msg = unhex(get("msg")), exp = unhex(get("mac"));
                auto got = rsx::hmac_sha256(key.data(), key.size(), msg.data(), msg.size());
                (got == exp) ? pass(name) : fail(name);
            } else if (type == "hkdf") {
                auto ikm = unhex(get("ikm")), salt = unhex(get("salt")), info = unhex(get("info")), exp = unhex(get("okm"));
                size_t L = (size_t)std::stoul(get("L"));
                std::vector<uint8_t> out(L);
                rsx::check(rsx_hkdf_sha256(ikm.data(), ikm.size(), salt.data(), salt.size(), info.data(), info.size(), out.data(), L), "hkdf");
                (out == exp) ? pass(name) : fail(name);
            } else if (type == "aead") {
                auto key = unhex(get("key")), nonce = unhex(get("nonce")), aa = unhex(get("aad"));
                auto pt = unhex(get("pt")), exp_ct = unhex(get("ct")), exp_tag = unhex(get("tag"));
                std::vector<uint8_t> ct(pt.size()), tag(16);
                rsx::check(rsx_aead_encrypt(key.data(), nonce.data(), aa.data(), aa.size(), pt.data(), pt.size(), ct.data(), tag.data()), "aead");
                (ct == exp_ct && tag == exp_tag) ? pass(name) : fail(name);
            } else if (type == "argon2") {
                auto pwv = unhex(get("pw")), salt = unhex(get("salt")), sec = unhex(get("secret"));
                auto ad = unhex(get("ad")), exp = unhex(get("tag"));
                uint32_t t = (uint32_t)std::stoul(get("t")), m = (uint32_t)std::stoul(get("m")), p = (uint32_t)std::stoul(get("p"));
                std::vector<uint8_t> out(exp.size());
                rsx::check(rsx_argon2id_ext(pwv.data(), pwv.size(), salt.data(), salt.size(), sec.data(), sec.size(), ad.data(), ad.size(), t, m, p, out.data(), out.size()), "argon2");
                (out == exp) ? pass(name) : fail(name);
            } else if (type == "rsx1") {
                auto blob = unhex(get("blob")); auto pwv = get("password"); auto exp = get("expect");
                uint8_t *o = nullptr; size_t ol = 0;
                int rc = rsx_open1((const uint8_t*)pwv.data(), pwv.size(), blob.data(), blob.size(), &o, &ol);
                if (exp == "OK") {
                    auto pt = unhex(get("pt"));
                    bool ok = rc==0 && ol==pt.size() && memcmp(o, pt.data(), ol)==0;
                    if (o) rsx_free(o);
                    ok ? pass(name) : fail(name, std::to_string(rc));
                } else {
                    if (o) rsx_free(o);
                    (rc != RSX_OK) ? pass(name) : fail(name, "accepted");
                }
            } else if (type == "rsx2") {
                auto blob = unhex(get("blob")); auto sk = unhex(get("sk")); auto pwv = get("password"); auto exp = get("expect");
                uint8_t *o = nullptr; size_t ol = 0;
                int rc = rsx_open2((const uint8_t*)pwv.data(), pwv.size(), sk.data(), blob.data(), blob.size(), &o, &ol);
                if (exp == "OK") {
                    auto pt = unhex(get("pt"));
                    bool ok = rc==0 && ol==pt.size() && memcmp(o, pt.data(), ol)==0;
                    if (o) rsx_free(o);
                    ok ? pass(name) : fail(name, std::to_string(rc));
                } else {
                    if (o) rsx_free(o);
                    (rc != RSX_OK) ? pass(name) : fail(name, "accepted");
                }
            } else if (type == "rsx3_session") {
                auto kxai = unhex(get("kxai"));
                if (kxai.size()!=87 || kxai[4]!=2) { fail(name, "bad kxai"); continue; }
                std::string km = tmp + "/k.kxai";
                { std::ofstream out(km, std::ios::binary); out.write((char*)kxai.data(), kxai.size()); }
                aad = unhex(get("aad"));
                auto pwv = get("password");
                int err=0;
                sess = rsx_session_open((const uint8_t*)pwv.data(), pwv.size(), km.c_str(), &err);
                sess ? pass(name) : fail(name, std::to_string(err));
            } else if (type == "rsx3") {
                if (!sess) { fail(name, "no session"); continue; }
                auto blob = read_file(get("blob_path"));
                auto exp = get("expect");
                uint8_t *o = nullptr; size_t ol = 0;
                int rc = rsx_open3(sess, aad.data(), aad.size(), blob.data(), blob.size(), &o, &ol);
                if (exp == "OK") {
                    size_t n = (size_t)std::stoul(get("pt_len"));
                    auto pt = pt_rule(n);
                    bool ok = rc==0 && ol==pt.size() && memcmp(o, pt.data(), ol)==0;
                    if (o) rsx_free(o);
                    ok ? pass(name) : fail(name, std::to_string(rc));
                } else {
                    if (o) rsx_free(o);
                    (rc != RSX_OK) ? pass(name) : fail(name, "accepted");
                }
            } else if (type == "getmap_hook") {
                std::string p = tmp + "/declined.kxai";
                unlink(p.c_str());
                auto *s = rsx::get_map_session(p.c_str(), (const uint8_t*)"pw", 2, [](){ return false; });
                (s==nullptr && !fs::exists(p)) ? pass(name) : fail(name);
            } else fail(name, "unknown "+type);
        } catch (const std::exception &e) { fail(name, e.what()); }
    }
    pclose(pipe);
    if (sess) rsx_session_close(sess);
    std::cout << fails << " failures\n";
    return fails ? 1 : 0;
}
