// Rotten Apple in-app SDK for C++17 (header only, POSIX; Unreal: wrap in a module and use FString
// conversions). Newline-delimited JSON-RPC 2.0 over the Unix socket in RA_LAUNCHER_SOCK; ra.hello with
// RA_LAUNCH_TOKEN first. Params and results are raw JSON text: bring your own JSON library to build and
// read them. Not thread-safe: one Launcher per thread, or guard calls with a mutex.
#pragma once
#include <cstdlib>
#include <cstring>
#include <map>
#include <stdexcept>
#include <string>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

namespace rottenapple {

enum ErrorCode { NotDeclared = -32001, BadToken = -32002, Forbidden = -32003, NotImplemented = -32004,
                 Rate = -32005, NotAvailable = -32006, Refused = -32007 };

struct LauncherError : std::runtime_error {
    int code;
    LauncherError(int c, const std::string& m) : std::runtime_error("launcher error " + std::to_string(c) + ": " + m), code(c) {}
};

// json_top splits a JSON object into its top-level keys and raw values (strings keep their quotes).
inline std::map<std::string, std::string> json_top(const std::string& s) {
    std::map<std::string, std::string> out;
    size_t i = s.find('{');
    if (i == std::string::npos) return out;
    ++i;
    auto skip_ws = [&] { while (i < s.size() && strchr(" \t\r\n", s[i])) ++i; };
    auto read_string = [&]() -> std::string {  // at '"'
        size_t st = i++;
        while (i < s.size() && s[i] != '"') i += (s[i] == '\\') ? 2 : 1;
        ++i;
        return s.substr(st, i - st);
    };
    while (i < s.size()) {
        skip_ws();
        if (s[i] == '}') break;
        std::string key = read_string();
        key = key.substr(1, key.size() - 2);
        skip_ws(); ++i; skip_ws();  // ':'
        size_t st = i;
        int depth = 0;
        while (i < s.size()) {
            char c = s[i];
            if (c == '"') { read_string(); continue; }
            if (c == '{' || c == '[') depth++;
            else if (c == '}' || c == ']') { if (depth == 0) break; depth--; }
            else if (c == ',' && depth == 0) break;
            ++i;
        }
        size_t en = i;
        while (en > st && strchr(" \t\r\n", s[en - 1])) --en;
        out[key] = s.substr(st, en - st);
        if (i < s.size() && s[i] == ',') ++i;
    }
    return out;
}

inline std::string json_quote(const std::string& v) {
    std::string o = "\"";
    for (unsigned char c : v) {
        if (c == '"' || c == '\\') { o += '\\'; o += (char)c; }
        else if (c < 0x20) { char b[8]; snprintf(b, sizeof b, "\\u%04x", c); o += b; }
        else o += (char)c;
    }
    return o + "\"";
}

class Launcher {
public:
    Launcher(const std::string& path, const std::string& token) {
        fd_ = ::socket(AF_UNIX, SOCK_STREAM, 0);
        if (fd_ < 0) throw std::runtime_error("socket");
        sockaddr_un a{};
        a.sun_family = AF_UNIX;
        if (path.size() >= sizeof a.sun_path) { ::close(fd_); throw std::runtime_error("socket path too long"); }
        memcpy(a.sun_path, path.c_str(), path.size() + 1);
        if (::connect(fd_, (sockaddr*)&a, sizeof a) != 0) { ::close(fd_); throw std::runtime_error("connect"); }
        try { hello = call("ra.hello", "{\"token\":" + json_quote(token) + "}"); }
        catch (...) { ::close(fd_); fd_ = -1; throw; }
    }
    static Launcher connect() {
        const char* p = std::getenv("RA_LAUNCHER_SOCK");
        const char* t = std::getenv("RA_LAUNCH_TOKEN");
        if (!p || !t || !*p || !*t) throw std::runtime_error("not started by the Rotten Apple launcher");
        return Launcher(p, t);
    }
    Launcher(Launcher&& o) noexcept : hello(std::move(o.hello)), fd_(o.fd_), next_(o.next_), buf_(std::move(o.buf_)) { o.fd_ = -1; }
    Launcher(const Launcher&) = delete;
    ~Launcher() { if (fd_ >= 0) ::close(fd_); }

    // call sends method with params (raw JSON, "" for none) and returns the raw JSON result.
    std::string call(const std::string& method, const std::string& params = "") {
        std::string id = std::to_string(++next_);
        std::string msg = "{\"jsonrpc\":\"2.0\",\"id\":\"" + id + "\",\"method\":" + json_quote(method);
        if (!params.empty()) msg += ",\"params\":" + params;
        msg += "}\n";
        for (size_t off = 0; off < msg.size();) {
            ssize_t w = ::write(fd_, msg.data() + off, msg.size() - off);
            if (w <= 0) throw std::runtime_error("launcher connection closed");
            off += (size_t)w;
        }
        for (;;) {
            std::string line = read_line();
            auto top = json_top(line);
            auto it = top.find("id");
            if (it == top.end() || it->second == "null") continue;  // an event
            if (it->second != "\"" + id + "\"") continue;
            auto er = top.find("error");
            if (er != top.end() && er->second != "null") {
                auto e = json_top(er->second);
                std::string m = e["message"];
                if (m.size() >= 2) m = m.substr(1, m.size() - 2);
                throw LauncherError(std::atoi(e["code"].c_str()), m);
            }
            return top.count("result") ? top["result"] : "null";
        }
    }

    std::string hello;  // raw JSON of ra.hello's answer

private:
    std::string read_line() {
        for (;;) {
            size_t nl = buf_.find('\n');
            if (nl != std::string::npos) { std::string l = buf_.substr(0, nl); buf_.erase(0, nl + 1); return l; }
            if (buf_.size() > (4u << 20)) throw std::runtime_error("reply too large");
            char tmp[8192];
            ssize_t n = ::read(fd_, tmp, sizeof tmp);
            if (n <= 0) throw std::runtime_error("launcher connection closed");
            buf_.append(tmp, (size_t)n);
        }
    }
    int fd_ = -1;
    long next_ = 0;
    std::string buf_;
};

}  // namespace rottenapple
