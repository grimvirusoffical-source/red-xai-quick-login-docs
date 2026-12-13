/* Official-vector suite for librsx primitives. Exit 0 iff all pass. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <cstdlib>

static int g_fail = 0, g_ok = 0;
static void check(const char *name, bool pass) {
    printf("%s %s\n", pass ? "PASS" : "FAIL", name);
    if (pass) g_ok++; else g_fail++;
}
static std::vector<uint8_t> unhex(const char *h) {
    std::vector<uint8_t> o;
    std::string s;
    for (const char *p=h; *p; p++) if (*p!=' ' && *p!='\n') s.push_back(*p);
    if (s.size()%2) { fprintf(stderr,"unhex odd length\n"); abort(); }
    for (size_t i=0;i<s.size();i+=2) {
        unsigned v; if (sscanf(s.c_str()+i, "%2x", &v)!=1) abort();
        o.push_back((uint8_t)v);
    }
    return o;
}
static bool eq(const uint8_t *a, const std::vector<uint8_t>& b){ return b.size()&&rsx_ct_eq(a,b.data(),b.size()); }
static bool eqn(const uint8_t *a, size_t n, const std::vector<uint8_t>& b){
    return n==b.size() && rsx_ct_eq(a,b.data(),n);
}

int main() {
    /* ---- SHA-256 FIPS ---- */
    uint8_t d[32];
    rsx_sha256((const uint8_t*)"", 0, d);
    check("sha256 empty", eq(d, unhex("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")));
    rsx_sha256((const uint8_t*)"abc", 3, d);
    check("sha256 abc", eq(d, unhex("ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad")));
    const char *s448 = "abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq";
    rsx_sha256((const uint8_t*)s448, strlen(s448), d);
    check("sha256 448-bit", eq(d, unhex("248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1")));

    /* ---- HMAC RFC 4231 ---- */
    uint8_t mac[32];
    std::vector<uint8_t> k1(20, 0x0b);
    rsx_hmac_sha256(k1.data(),20,(const uint8_t*)"Hi There",8,mac);
    check("hmac rfc4231 tc1", eq(mac, unhex("b0344c61d8db38535ca8afceaf0bf12b881dc200c9833da726e9376c2e32cff7")));
    rsx_hmac_sha256((const uint8_t*)"Jefe",4,(const uint8_t*)"what do ya want for nothing?",28,mac);
    check("hmac rfc4231 tc2", eq(mac, unhex("5bdcc146bf60754e6a042426089575c75a003f089d2739839dec58b964ec3843")));

    /* ---- HKDF RFC 5869 A.1 / A.3 (values taken from RFC text) ---- */
    auto ikm = unhex("0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b0b");
    auto salt = unhex("000102030405060708090a0b0c");
    auto info = unhex("f0f1f2f3f4f5f6f7f8f9");
    uint8_t okm[42];
    check("hkdf A.1 rc", rsx_hkdf_sha256(ikm.data(),ikm.size(),salt.data(),salt.size(),info.data(),info.size(),okm,42)==RSX_OK);
    check("hkdf rfc5869 A.1", eqn(okm,42, unhex("3cb25f25faacd57a90434f64d0362f2a2d2d0a90cf1a5a4c5db02d56ecc4c5bf34007208d5b887185865")));
    check("hkdf A.3 rc", rsx_hkdf_sha256(ikm.data(),ikm.size(),nullptr,0,nullptr,0,okm,42)==RSX_OK);
    check("hkdf rfc5869 A.3", eqn(okm,42, unhex("8da4e775a563c18f715f802a063c5a31b8a11f5c5ee1879ec3454e5f3c738d2d9d201395faa4b61a96c8")));

    /* ---- PBKDF2 RFC 7914 / common ---- */
    uint8_t dk[32];
    check("pbkdf2 c=1", rsx_pbkdf2_sha256((const uint8_t*)"password",8,(const uint8_t*)"salt",4,1,dk,32)==RSX_OK
          && eqn(dk,32, unhex("120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b")));
    check("pbkdf2 c=2", rsx_pbkdf2_sha256((const uint8_t*)"password",8,(const uint8_t*)"salt",4,2,dk,32)==RSX_OK
          && eqn(dk,32, unhex("ae4d0c95af6b46d32d0adff928f06dd02a303f8ef3c251dfd6e2d85a95474c43")));
    check("pbkdf2 c=4096", rsx_pbkdf2_sha256((const uint8_t*)"password",8,(const uint8_t*)"salt",4,4096,dk,32)==RSX_OK
          && eqn(dk,32, unhex("c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a")));

    /* ---- ChaCha20 RFC 8439 ---- */
    uint8_t key[32]; for(int i=0;i<32;i++) key[i]=(uint8_t)i;
    auto nonce = unhex("000000000000004a00000000");
    const char *pt = "Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.";
    size_t pt_len = strlen(pt);
    std::vector<uint8_t> ct(pt_len), rt(pt_len);
    rsx_chacha20(key, nonce.data(), 1, (const uint8_t*)pt, ct.data(), pt_len);
    auto exp_ct = unhex(
        "6e2e359a2568f98041ba0728dd0d6981e97e7aec1d4360c20a27afccfd9fae0b"
        "f91b65c5524733ab8f593dabcd62b3571639d624e65152ab8f530c359f0861d8"
        "07ca0dbf500d6a6156a38e088a22b65e52bc514d16ccf806818ce91ab7793736"
        "5af90bbf74a35be6b40b8eedf2785e42874d");
    check("chacha20 rfc8439 2.4.2", eqn(ct.data(), pt_len, exp_ct));
    rsx_chacha20(key, nonce.data(), 1, ct.data(), rt.data(), pt_len);
    check("chacha20 decrypt", eqn(rt.data(), pt_len, std::vector<uint8_t>((uint8_t*)pt,(uint8_t*)pt+pt_len)));

    /* ---- AEAD RFC 8439 §2.8.2 ---- */
    auto aead_key = unhex("808182838485868788898a8b8c8d8e8f909192939495969798999a9b9c9d9e9f");
    auto aead_nonce = unhex("070000004041424344454647");
    auto aead_aad = unhex("50515253c0c1c2c3c4c5c6c7");
    const char *aead_pt =
        "Ladies and Gentlemen of the class of '99: If I could offer you only one tip for the future, sunscreen would be it.";
    size_t al = strlen(aead_pt);
    std::vector<uint8_t> act(al); uint8_t tag[16];
    check("aead enc rc", rsx_aead_encrypt(aead_key.data(), aead_nonce.data(),
          aead_aad.data(), aead_aad.size(), (const uint8_t*)aead_pt, al, act.data(), tag)==RSX_OK);
    auto exp_ct_aead = unhex("d31a8d34648e60db7b86afbc53ef7ec2a4aded51296e08fea9e2b5a736ee62d63dbea45e8ca9671282fafb69da92728b1a71de0a9e060b2905d6a5b67ecd3b3692ddbd7f2d778b8c9803aee328091b58fab324e4fad675945585808b4831d7bc3ff4def08e4b7a9de576d26586cec64b6116");
    auto exp_tag_aead = unhex("1ae10b594f09e26a7e902ecbd0600691");
    check("aead ct len", al == exp_ct_aead.size());
    check("aead ct", eqn(act.data(), al, exp_ct_aead));
    check("aead tag", eqn(tag, 16, exp_tag_aead));
    std::vector<uint8_t> apt(al);
    check("aead dec", rsx_aead_decrypt(aead_key.data(), aead_nonce.data(),
          aead_aad.data(), aead_aad.size(), act.data(), al, tag, apt.data())==RSX_OK
          && eqn(apt.data(), al, std::vector<uint8_t>((uint8_t*)aead_pt,(uint8_t*)aead_pt+al)));
    tag[0]^=1;
    check("aead bad tag", rsx_aead_decrypt(aead_key.data(), aead_nonce.data(),
          aead_aad.data(), aead_aad.size(), act.data(), al, tag, apt.data())==RSX_E_AUTH);

    /* ---- BLAKE2b RFC 7693 appendix ---- */
    uint8_t b2[64];
    check("blake2b abc 64", rsx_blake2b((const uint8_t*)"abc",3,nullptr,0,b2,64)==RSX_OK
          && eqn(b2,64, unhex(
            "ba80a53f981c4d0d6a2797b69f12f6e94c212f14685ac4b74b12bb6fdbffa2d1"
            "7d87c5392aab792dc252d5de4533cc9518d38aa8dbf1925ab92386edd4009923")));

    /* ---- Argon2id RFC 9106 §5.3 (values copied from RFC text) ---- */
    uint8_t a2[32];
    uint8_t pw32[32]; memset(pw32,0x01,32);
    uint8_t salt16[16]; memset(salt16,0x02,16);
    uint8_t sec8[8]; memset(sec8,0x03,8);
    uint8_t ad12[12]; memset(ad12,0x04,12);
    int arc = rsx_argon2id_ext(pw32,32,salt16,16,sec8,8,ad12,12, 3, 32, 4, a2, 32);
    check("argon2id rfc9106 runs", arc==RSX_OK);
    auto a2exp = unhex("0d640df58d78766c08c037a34a8b53c9d01ef0452d75b65eb52520e96b01e659");
    bool a2match = eqn(a2,32,a2exp);
    check("argon2id rfc9106 §5.3", a2match);
    if (!a2match) { printf("  got "); for(int i=0;i<32;i++) printf("%02x",a2[i]); printf("\n"); }
    /* Parameter rejection before alloc */
    check("argon2id reject m too big", rsx_argon2id((const uint8_t*)"p",1,(const uint8_t*)"somesalt",8,
          1, RSX_ARGON2_M_MAX+1, 1, a2, 32)==RSX_E_RANGE);
    check("argon2id reject t too big", rsx_argon2id((const uint8_t*)"p",1,(const uint8_t*)"somesalt",8,
          RSX_ARGON2_T_MAX+1, 32, 1, a2, 32)==RSX_E_RANGE);
    check("argon2id reject p too big", rsx_argon2id((const uint8_t*)"p",1,(const uint8_t*)"somesalt",8,
          1, 32, RSX_ARGON2_P_MAX+1, a2, 32)==RSX_E_RANGE);

    /* ---- util ---- */
    uint8_t rnd[16]; check("rng", rsx_random(rnd,16)==RSX_OK);
    uint8_t a[4]={1,2,3,4}, b[4]={1,2,3,5};
    check("ct_eq yes", rsx_ct_eq(a,a,4)==1);
    check("ct_eq no", rsx_ct_eq(a,b,4)==0);
    rsx_wipe(a,4); check("wipe", a[0]==0&&a[1]==0&&a[2]==0&&a[3]==0);

    printf("%d passed, %d failed\n", g_ok, g_fail);
    return g_fail ? 1 : 0;
}
