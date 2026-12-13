#include <napi.h>
#include <unistd.h>
#include "rsx.h"
#include <vector>
#include <cstring>

static Napi::Value AbiVersion(const Napi::CallbackInfo &info) {
  return Napi::Number::New(info.Env(), rsx_abi_version());
}
static Napi::Buffer<uint8_t> Buf(Napi::Env e, const uint8_t *p, size_t n) {
  return Napi::Buffer<uint8_t>::Copy(e, p, n);
}
// Optional input (aad): null/undefined = empty. Anything else must be a Buffer/Uint8Array.
static bool FromBuf(const Napi::Value &v, std::vector<uint8_t> &out) {
  if (v.IsNull() || v.IsUndefined()) { out.clear(); return true; }
  if (!v.IsBuffer() && !v.IsTypedArray()) {
    Napi::TypeError::New(v.Env(), "expected a Buffer or Uint8Array").ThrowAsJavaScriptException(); return false;
  }
  auto b = v.As<Napi::Uint8Array>();
  out.assign(b.Data(), b.Data() + b.ByteLength());
  return true;
}
// Required input (plaintext/blob): null/undefined is a TypeError.
static bool FromBufReq(const Napi::Value &v, std::vector<uint8_t> &out, const char *what) {
  if (v.IsNull() || v.IsUndefined()) {
    Napi::TypeError::New(v.Env(), std::string(what) + " must be a Buffer, not null").ThrowAsJavaScriptException(); return false;
  }
  return FromBuf(v, out);
}
static Napi::Value RcError(Napi::Env env, const char *op, int rc) {
  const char *m = rc == RSX_E_AUTH ? "Wrong password or the data was changed"
                : rc == RSX_E_FORMAT ? "Not a Red-SecretXAI blob" : "operation failed";
  auto e = Napi::Error::New(env, std::string(op) + ": " + m + " (" + std::to_string(rc) + ")");
  e.Set("code", Napi::Number::New(env, rc)); e.ThrowAsJavaScriptException(); return env.Undefined();
}

static Napi::Value Sha256(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> m; FromBuf(info[0], m);
  uint8_t o[32]; rsx_sha256(m.data(), m.size(), o);
  return Buf(info.Env(), o, 32);
}
static Napi::Value Hmac(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> k, m; FromBuf(info[0], k); FromBuf(info[1], m);
  uint8_t o[32]; rsx_hmac_sha256(k.data(), k.size(), m.data(), m.size(), o);
  return Buf(info.Env(), o, 32);
}
static Napi::Value Hkdf(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> ikm, salt, infob; FromBuf(info[0], ikm); FromBuf(info[1], salt); FromBuf(info[2], infob);
  size_t L = info[3].As<Napi::Number>().Uint32Value();
  std::vector<uint8_t> o(L);
  int rc = rsx_hkdf_sha256(ikm.data(), ikm.size(), salt.data(), salt.size(), infob.data(), infob.size(), o.data(), L);
  if (rc) Napi::Error::New(info.Env(), "hkdf "+std::to_string(rc)).ThrowAsJavaScriptException();
  return Buf(info.Env(), o.data(), L);
}
static Napi::Value AeadEnc(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> key, nonce, aad, pt;
  FromBuf(info[0], key); FromBuf(info[1], nonce); FromBuf(info[2], aad); FromBuf(info[3], pt);
  std::vector<uint8_t> ct(pt.size()), tag(16);
  int rc = rsx_aead_encrypt(key.data(), nonce.data(), aad.data(), aad.size(), pt.data(), pt.size(), ct.data(), tag.data());
  if (rc) Napi::Error::New(info.Env(), "aead "+std::to_string(rc)).ThrowAsJavaScriptException();
  auto obj = Napi::Object::New(info.Env());
  obj.Set("ct", Buf(info.Env(), ct.data(), ct.size()));
  obj.Set("tag", Buf(info.Env(), tag.data(), 16));
  return obj;
}
static Napi::Value Argon2Ext(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> pw, salt, sec, ad;
  FromBuf(info[0], pw); FromBuf(info[1], salt); FromBuf(info[2], sec); FromBuf(info[3], ad);
  uint32_t t = info[4].As<Napi::Number>().Uint32Value();
  uint32_t m = info[5].As<Napi::Number>().Uint32Value();
  uint32_t p = info[6].As<Napi::Number>().Uint32Value();
  size_t ol = info[7].As<Napi::Number>().Uint32Value();
  std::vector<uint8_t> o(ol);
  int rc = rsx_argon2id_ext(pw.data(), pw.size(), salt.data(), salt.size(), sec.data(), sec.size(), ad.data(), ad.size(), t, m, p, o.data(), ol);
  if (rc) Napi::Error::New(info.Env(), "argon2 "+std::to_string(rc)).ThrowAsJavaScriptException();
  return Buf(info.Env(), o.data(), ol);
}
static Napi::Value Argon2(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> pw, salt; FromBuf(info[0], pw); FromBuf(info[1], salt);
  uint32_t t = info[2].As<Napi::Number>().Uint32Value();
  uint32_t m = info[3].As<Napi::Number>().Uint32Value();
  uint32_t p = info[4].As<Napi::Number>().Uint32Value();
  uint8_t o[32];
  int rc = rsx_argon2id(pw.data(), pw.size(), salt.data(), salt.size(), t, m, p, o, 32);
  auto obj = Napi::Object::New(info.Env());
  obj.Set("rc", Napi::Number::New(info.Env(), rc));
  obj.Set("out", Buf(info.Env(), o, 32));
  return obj;
}

class Session : public Napi::ObjectWrap<Session> {
public:
  static Napi::FunctionReference ctor;
  static Napi::Object Init(Napi::Env env, Napi::Object exports) {
    auto func = DefineClass(env, "Session", {
      InstanceMethod("seal3", &Session::Seal3),
      InstanceMethod("open3", &Session::Open3),
      InstanceMethod("close", &Session::Close),
    });
    ctor = Napi::Persistent(func); ctor.SuppressDestruct();
    exports.Set("Session", func);
    return exports;
  }
  Session(const Napi::CallbackInfo &info) : Napi::ObjectWrap<Session>(info) {
    auto pw = info[0].As<Napi::Buffer<uint8_t>>();
    std::string path = info[1].As<Napi::String>();
    int err = 0;
    s_ = rsx_session_open(pw.Data(), pw.Length(), path.c_str(), &err);
    if (!s_) Napi::Error::New(info.Env(), "session_open "+std::to_string(err)).ThrowAsJavaScriptException();
  }
  ~Session() { Close_(); }
  void Close_() { if (s_) { rsx_session_close(s_); s_ = nullptr; } }
  Napi::Value Close(const Napi::CallbackInfo &info) { Close_(); return info.Env().Undefined(); }
  Napi::Value Seal3(const Napi::CallbackInfo &info) {
    std::vector<uint8_t> aad, pt;
    if (!FromBuf(info[0], aad) || !FromBufReq(info[1], pt, "plaintext")) return info.Env().Undefined();
    uint8_t *out = nullptr; size_t ol = 0;
    int rc = rsx_seal3(s_, aad.empty()?nullptr:aad.data(), aad.size(), pt.empty()?nullptr:pt.data(), pt.size(), &out, &ol);
    if (rc) return RcError(info.Env(), "seal3", rc);
    auto b = Buf(info.Env(), out, ol); rsx_free(out); return b;
  }
  Napi::Value Open3(const Napi::CallbackInfo &info) {
    std::vector<uint8_t> aad, blob;
    if (!FromBuf(info[0], aad) || !FromBufReq(info[1], blob, "blob")) return info.Env().Undefined();
    uint8_t *out = nullptr; size_t ol = 0;
    int rc = rsx_open3(s_, aad.empty()?nullptr:aad.data(), aad.size(), blob.data(), blob.size(), &out, &ol);
    if (rc) return RcError(info.Env(), "open3", rc);
    auto b = Buf(info.Env(), out, ol); rsx_free(out); return b;
  }
private:
  rsx_session *s_ = nullptr;
};
Napi::FunctionReference Session::ctor;

static Napi::Value Open1(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> pw, blob; FromBuf(info[0], pw); FromBuf(info[1], blob);
  uint8_t *out = nullptr; size_t ol = 0;
  int rc = rsx_open1(pw.data(), pw.size(), blob.data(), blob.size(), &out, &ol);
  auto obj = Napi::Object::New(info.Env());
  obj.Set("rc", Napi::Number::New(info.Env(), rc));
  if (rc == 0) { obj.Set("out", Buf(info.Env(), out, ol)); rsx_free(out); }
  return obj;
}

static Napi::Value Open2(const Napi::CallbackInfo &info) {
  std::vector<uint8_t> pw, sk, blob; FromBuf(info[0], pw); FromBuf(info[1], sk); FromBuf(info[2], blob);
  uint8_t *out = nullptr; size_t ol = 0;
  int rc = rsx_open2(pw.data(), pw.size(), sk.data(), blob.data(), blob.size(), &out, &ol);
  auto obj = Napi::Object::New(info.Env());
  obj.Set("rc", Napi::Number::New(info.Env(), rc));
  if (rc == 0) { obj.Set("out", Buf(info.Env(), out, ol)); rsx_free(out); }
  return obj;
}

/** GetMap setup: onSetup() => boolean accept. Decline creates nothing.
 *  Args: (path: string, password: Buffer, onSetup?: () => boolean).
 *  Session is opened exactly once by the Session constructor (password, path). */
static Napi::Value GetMapSession(const Napi::CallbackInfo &info) {
  if (info.Length() < 2 || !info[0].IsString() || !info[1].IsBuffer()) {
    Napi::TypeError::New(info.Env(), "getMapSession(path, passwordBuf, onSetup?)").ThrowAsJavaScriptException();
    return info.Env().Null();
  }
  std::string path = info[0].As<Napi::String>();
  if (info.Length() > 2 && info[2].IsFunction()) {
    FILE *fp = fopen(path.c_str(), "rb");
    if (!fp) {
      bool accept = info[2].As<Napi::Function>().Call({}).As<Napi::Boolean>().Value();
      if (!accept) return info.Env().Null();
    } else {
      fclose(fp);
    }
  }
  /* Session ctor: (passwordBuf, path) — open once, no prior rsx_session_open. */
  return Session::ctor.New({ info[1], info[0] });
}

static Napi::Value GetMapDeclineProbe(const Napi::CallbackInfo &info) {
  /* Returns whether decline left no file */
  std::string path = info[0].As<Napi::String>();
  unlink(path.c_str());
  FILE *fp = fopen(path.c_str(), "rb");
  if (fp) { fclose(fp); return Napi::Boolean::New(info.Env(), false); }
  /* declined: do not call session_open */
  return Napi::Boolean::New(info.Env(), true);
}

static Napi::Object Init(Napi::Env env, Napi::Object exports) {
  exports.Set("abiVersion", Napi::Function::New(env, AbiVersion));
  exports.Set("sha256", Napi::Function::New(env, Sha256));
  exports.Set("hmac", Napi::Function::New(env, Hmac));
  exports.Set("hkdf", Napi::Function::New(env, Hkdf));
  exports.Set("aeadEncrypt", Napi::Function::New(env, AeadEnc));
  exports.Set("argon2Ext", Napi::Function::New(env, Argon2Ext));
  exports.Set("argon2", Napi::Function::New(env, Argon2));
  exports.Set("open1", Napi::Function::New(env, Open1));
  exports.Set("open2", Napi::Function::New(env, Open2));
  exports.Set("getMapDeclineProbe", Napi::Function::New(env, GetMapDeclineProbe));
  exports.Set("getMapSessionNative", Napi::Function::New(env, GetMapSession));
  Session::Init(env, exports);
  return exports;
}
NODE_API_MODULE(rsx, Init)
