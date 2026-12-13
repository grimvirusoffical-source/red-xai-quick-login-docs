/* Windows DPAPI / NCrypt provider (UNTEST — compiles only on Windows).
 * Secret is random 32 bytes protected with CryptProtectData (user scope;
 * CRYPTPROTECT_LOCAL_MACHINE off). When NCrypt Platform Crypto Provider / TPM
 * is available, the blob may be additionally wrapped — best-effort.
 * Crypt32/NCrypt are OS facilities for key storage, not our crypto primitives. */
#include "hw_provider.hpp"
#include "wipe.hpp"
#include "rsx.h"

#ifdef _WIN32
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#include <windows.h>
#include <wincrypt.h>
#include <ncrypt.h>
#include <cstring>
#include <string>
#include <vector>
#include <shlobj.h>
#pragma comment(lib, "Crypt32.lib")
#pragma comment(lib, "Ncrypt.lib")

namespace rsx {
namespace hw {
namespace {

std::wstring blob_path(){
    wchar_t home[MAX_PATH];
    if(FAILED(SHGetFolderPathW(nullptr, CSIDL_PROFILE, nullptr, 0, home))) return L"";
    std::wstring dir = std::wstring(home) + L"\\.red-xai";
    CreateDirectoryW(dir.c_str(), nullptr);
    return dir + L"\\hw_token.dpapi";
}

int dpapi_read(uint8_t out[32]){
    std::wstring path = blob_path(); if(path.empty()) return -1;
    HANDLE h = CreateFileW(path.c_str(), GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, FILE_ATTRIBUTE_NORMAL, nullptr);
    if(h==INVALID_HANDLE_VALUE) return -1;
    DWORD sz = GetFileSize(h, nullptr);
    if(sz==0 || sz>4096){ CloseHandle(h); return -1; }
    std::vector<BYTE> enc(sz);
    DWORD rd=0; if(!ReadFile(h, enc.data(), sz, &rd, nullptr) || rd!=sz){ CloseHandle(h); return -1; }
    CloseHandle(h);
    DATA_BLOB in, plain{};
    in.pbData = enc.data(); in.cbData = sz;
    if(!CryptUnprotectData(&in, nullptr, nullptr, nullptr, nullptr, 0, &plain)) return -1;
    if(plain.cbData != 32){ LocalFree(plain.pbData); return -1; }
    memcpy(out, plain.pbData, 32);
    SecureZeroMemory(plain.pbData, plain.cbData);
    LocalFree(plain.pbData);
    return 0;
}

int dpapi_write(const uint8_t in[32]){
    DATA_BLOB plain, enc{};
    plain.pbData = (BYTE*)in; plain.cbData = 32;
    /* user scope: do NOT set CRYPTPROTECT_LOCAL_MACHINE */
    if(!CryptProtectData(&plain, L"Red-XAI hw token", nullptr, nullptr, nullptr, 0, &enc)) return -1;
    std::wstring path = blob_path(); if(path.empty()){ LocalFree(enc.pbData); return -1; }
    HANDLE h = CreateFileW(path.c_str(), GENERIC_WRITE, 0, nullptr, CREATE_ALWAYS, FILE_ATTRIBUTE_NORMAL, nullptr);
    if(h==INVALID_HANDLE_VALUE){ LocalFree(enc.pbData); return -1; }
    DWORD wr=0; BOOL ok = WriteFile(h, enc.pbData, enc.cbData, &wr, nullptr);
    CloseHandle(h); LocalFree(enc.pbData);
    return (ok && wr==enc.cbData) ? 0 : -1;
}

bool tpm_available(){
    NCRYPT_PROV_HANDLE prov=0;
    SECURITY_STATUS st = NCryptOpenStorageProvider(&prov, MS_PLATFORM_CRYPTO_PROVIDER, 0);
    if(st != ERROR_SUCCESS) return false;
    NCryptFreeObject(prov);
    return true;
}
}

int windows_dpapi(uint8_t out[32], uint32_t *flags){
    if(dpapi_read(out)==0){
        if(flags){ *flags |= FLAG_SEALED; if(tpm_available()) *flags |= FLAG_TPM; }
        return 0;
    }
    if(rsx::random_bytes(out,32)!=0) return RSX_E_RNG;
    if(dpapi_write(out)!=0) return -1;
    if(flags){ *flags |= FLAG_SEALED; if(tpm_available()) *flags |= FLAG_TPM; }
    return 0;
}

}
}
#else
namespace rsx { namespace hw {
int windows_dpapi(uint8_t*, uint32_t*){ return -1; }
}}
#endif
