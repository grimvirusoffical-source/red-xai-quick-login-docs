/* macOS Keychain provider (UNTEST — compiles only on Apple).
 * Stores a random 32-byte secret with kSecAttrAccessibleWhenUnlockedThisDeviceOnly
 * (non-syncing). IOPlatformUUID may be used as a Keychain account/label binding
 * only; it is never the secret. Security.framework is an OS facility. */
#include "hw_provider.hpp"
#include "wipe.hpp"
#include "rsx.h"

#ifdef __APPLE__
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>
#include <cstring>
#include <string>

namespace rsx {
namespace hw {
namespace {
static const char *SERVICE = "com.red-xai.hw-token";

std::string platform_uuid_label(){
    /* Public binding label only */
    io_registry_entry_t reg = IORegistryEntryFromPath(kIOMainPortDefault, "IODeviceTree:/");
    if(!reg) return "red-xai-default";
    CFTypeRef cf = IORegistryEntryCreateCFProperty(reg, CFSTR("IOPlatformUUID"), kCFAllocatorDefault, 0);
    IOObjectRelease(reg);
    if(!cf) return "red-xai-default";
    char buf[64]={};
    if(CFGetTypeID(cf)==CFStringGetTypeID())
        CFStringGetCString((CFStringRef)cf, buf, sizeof buf, kCFStringEncodingUTF8);
    CFRelease(cf);
    return buf[0] ? std::string(buf) : "red-xai-default";
}

int keychain_read(uint8_t out[32]){
    std::string acct = platform_uuid_label();
    CFStringRef service = CFStringCreateWithCString(nullptr, SERVICE, kCFStringEncodingUTF8);
    CFStringRef account = CFStringCreateWithCString(nullptr, acct.c_str(), kCFStringEncodingUTF8);
    const void *keys[] = { kSecClass, kSecAttrService, kSecAttrAccount, kSecReturnData, kSecMatchLimit };
    const void *vals[] = { kSecClassGenericPassword, service, account, kCFBooleanTrue, kSecMatchLimitOne };
    CFDictionaryRef q = CFDictionaryCreate(nullptr, keys, vals, 5, nullptr, nullptr);
    CFTypeRef result=nullptr;
    OSStatus st = SecItemCopyMatching(q, &result);
    CFRelease(q); CFRelease(service); CFRelease(account);
    if(st != errSecSuccess || !result) return -1;
    CFDataRef data = (CFDataRef)result;
    if(CFDataGetLength(data)!=32){ CFRelease(result); return -1; }
    memcpy(out, CFDataGetBytePtr(data), 32);
    CFRelease(result);
    return 0;
}

int keychain_write(const uint8_t in[32]){
    std::string acct = platform_uuid_label();
    CFStringRef service = CFStringCreateWithCString(nullptr, SERVICE, kCFStringEncodingUTF8);
    CFStringRef account = CFStringCreateWithCString(nullptr, acct.c_str(), kCFStringEncodingUTF8);
    CFDataRef data = CFDataCreate(nullptr, in, 32);
    const void *keys[] = { kSecClass, kSecAttrService, kSecAttrAccount, kSecValueData, kSecAttrAccessible };
    const void *vals[] = { kSecClassGenericPassword, service, account, data,
                           kSecAttrAccessibleWhenUnlockedThisDeviceOnly };
    CFDictionaryRef attrs = CFDictionaryCreate(nullptr, keys, vals, 5, nullptr, nullptr);
    /* delete stale */
    const void *qk[] = { kSecClass, kSecAttrService, kSecAttrAccount };
    const void *qv[] = { kSecClassGenericPassword, service, account };
    CFDictionaryRef dq = CFDictionaryCreate(nullptr, qk, qv, 3, nullptr, nullptr);
    SecItemDelete(dq); CFRelease(dq);
    OSStatus st = SecItemAdd(attrs, nullptr);
    CFRelease(attrs); CFRelease(service); CFRelease(account); CFRelease(data);
    return st == errSecSuccess ? 0 : -1;
}
}

int macos_keychain(uint8_t out[32], uint32_t *flags){
    if(keychain_read(out)==0){ if(flags) *flags |= FLAG_SEALED; return 0; }
    if(rsx::random_bytes(out,32)!=0) return RSX_E_RNG;
    if(keychain_write(out)!=0) return -1;
    if(flags) *flags |= FLAG_SEALED;
    return 0;
}

}
}
#else
namespace rsx { namespace hw {
int macos_keychain(uint8_t*, uint32_t*){ return -1; }
}}
#endif
