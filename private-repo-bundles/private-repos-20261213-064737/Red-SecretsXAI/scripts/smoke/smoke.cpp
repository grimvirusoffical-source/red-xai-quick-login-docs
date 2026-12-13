// Clean-install smoke: every check throws on failure; exit code is the verdict.
#include <redxai/encrypt.hpp>
#include <filesystem>
#include <fstream>
#include <iostream>
#include <sstream>
namespace fs = std::filesystem;
static void need(bool c, const char *m) { if (!c) throw std::runtime_error(std::string("FAIL ") + m); }
static std::string slurp(const fs::path &p) { std::ifstream i(p, std::ios::binary); std::stringstream s; s << i.rdbuf(); return s.str(); }
int main() try {
  std::string port = fs::absolute(".red-xai-port").string();
  setenv("RSX_PORT_PATH", port.c_str(), 1);
  { std::ofstream f("notes.txt"); f << "secret notes"; }
  auto out = redxai::encrypt_file("notes.txt", "password", redxai::Mode::Port, port, []{ return true; }, false);
  fs::remove("notes.txt");
  bool wrong = false; try { redxai::decrypt_file(out, "wrong"); } catch (const redxai::WrongPasswordError &) { wrong = true; }
  need(wrong, "wrong password accepted");
  need(slurp(redxai::decrypt_file(out, "password", "", port)) == "secret notes", "file round-trip");
  need(redxai::decrypt_text(redxai::encrypt_text("hello", "password", redxai::Mode::Password), "password") == "hello", "text");
  bool bad = false; try { redxai::safe_output_name("../x"); } catch (const redxai::UnsafeFilenameError &) { bad = true; }
  need(bad, "unsafe name accepted");
  fs::create_directories("dir/sub"); { std::ofstream f("dir/sub/a.txt"); f << "A"; } { std::ofstream f("dir/b.txt"); f << "B"; }
  redxai::encrypt_folder("dir", "password", "dir.Red_SecretXAI", redxai::Mode::Port, port, []{ return true; });
  redxai::decrypt_folder("dir.Red_SecretXAI", "password", "restored");
  need(slurp("restored/sub/a.txt") == "A" && slurp("restored/b.txt") == "B", "folder round-trip");
  auto h = redxai::hw_token_ex(); (void)h;
  need(!redxai::hw_provider_name().empty(), "hw provider name");
  // release regressions
  { bool base = false; try { redxai::decrypt_text("hello", "password"); } catch (const redxai::RedXAIError &) { base = true; }
    need(base, "RedXAIError is the base error"); }
  auto dz = redxai::duress_seal({"real", "decoy"}, {{'R'}, {'D'}}, 8, 0);
  need(redxai::duress_open("decoy", dz.data(), dz.size(), 8) == std::vector<uint8_t>{'D'}, "duress");
  { uint8_t m[32] = {0}; redxai::Ratchet tx(m), rx(m);
    need(rx.open(tx.seal(std::vector<uint8_t>{'m','1'})) == std::vector<uint8_t>{'m','1'}, "ratchet"); tx.close(); tx.close(); }
  auto pv = redxai::archive_preview("dir.Red_SecretXAI", "password", port);
  need(pv.summary.files >= 2, "preview");
  { bool po = false; try { redxai::to_image("a", "b"); } catch (const redxai::Error &e) { po = std::string(e.what()).find("Python SDK only") != std::string::npos; }
    need(po, "python-only error"); }
  std::cout << "CPP_SMOKE_OK\n"; return 0;
} catch (const std::exception &e) { std::cerr << e.what() << "\n"; return 1; }
