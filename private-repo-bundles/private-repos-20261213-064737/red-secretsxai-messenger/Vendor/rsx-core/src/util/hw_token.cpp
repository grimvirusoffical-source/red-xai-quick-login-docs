/* B8: hw-token provider chain. KXAI v4 format unchanged — token is HKDF input only. */
#include "rsx.h"
#include "hw_provider.hpp"
#include "wipe.hpp"
#include <cstdio>
#include <cstring>
#include <cstdlib>
#include <string>

#if defined(_WIN32)
#  ifndef WIN32_LEAN_AND_MEAN
#    define WIN32_LEAN_AND_MEAN
#  endif
#  include <windows.h>
#  include <direct.h>
#  include <io.h>
#  include <fcntl.h>
#  include <sys/stat.h>
#else
#  include <sys/stat.h>
#  include <fcntl.h>
#  include <unistd.h>
#endif

namespace rsx {
namespace hw {
namespace {

#if defined(_WIN32)
int read_exact(const char *p, uint8_t *out, size_t n){
    int fd=_open(p,_O_RDONLY|_O_BINARY); if(fd<0) return -1;
    size_t g=0; while(g<n){ int k=_read(fd,out+g,(unsigned)(n-g)); if(k<=0){_close(fd);return -1;} g+=(size_t)k; }
    _close(fd); return 0;
}
int write_excl(const char *p, const uint8_t *in, size_t n){
    int fd=_open(p,_O_WRONLY|_O_CREAT|_O_EXCL|_O_BINARY,_S_IREAD|_S_IWRITE);
    if(fd<0) return -1;
    if(_write(fd,in,(unsigned)n)!=(int)n){ _close(fd); _unlink(p); return -1; }
    _close(fd); return 0;
}
#else
int read_exact(const char *p, uint8_t *out, size_t n){
    int fd=open(p,O_RDONLY|O_CLOEXEC); if(fd<0) return -1;
    size_t g=0; while(g<n){ ssize_t k=read(fd,out+g,n-g); if(k<=0){close(fd);return -1;} g+=(size_t)k; }
    close(fd); return 0;
}
int write_excl(const char *p, const uint8_t *in, size_t n){
    int fd=open(p,O_WRONLY|O_CREAT|O_EXCL|O_CLOEXEC,0600);
    if(fd<0) return -1;
    if(write(fd,in,n)!=(ssize_t)n){ close(fd); unlink(p); return -1; }
    close(fd); return 0;
}
#endif

std::string token_dir(){
#if defined(_WIN32)
    const char *home=getenv("USERPROFILE"); if(!home||!*home) home=getenv("HOME");
#else
    const char *home=getenv("HOME");
#endif
    if(!home||!*home) return {};
    return std::string(home)+"/.red-xai";
}

} // anon

const char *g_last_provider = "none";
uint32_t g_last_flags = 0;


#if !defined(_WIN32) && !defined(__APPLE__)
/* ---- Linux: 0600 file sealed by filesystem permissions (OS facility) ---- */
int linux_file(uint8_t out[32], uint32_t *flags){
    std::string dir=token_dir(); if(dir.empty()) return -1;
    std::string path=dir+"/hw_token";
    if(read_exact(path.c_str(), out, 32)==0){
        /* refuse all-zero / obviously empty */
        uint8_t z=0; for(int i=0;i<32;i++) z|=out[i];
        if(!z) return -1;
        if(flags) *flags |= FLAG_BINDING;
        return 0;
    }
    mkdir(dir.c_str(), 0700);
    if(rsx::random_bytes(out,32)!=0) return RSX_E_RNG;
    if(write_excl(path.c_str(), out, 32)!=0){
        /* raced: try read again */
        if(read_exact(path.c_str(), out, 32)==0){ if(flags) *flags |= FLAG_BINDING; return 0; }
        return -1;
    }
    if(flags) *flags |= FLAG_BINDING;
    return 0;
}

/* ---- Linux: last-resort public machine-id (NON-SECRET binding only) ---- */
int linux_machine_id_weak(uint8_t out[32], uint32_t *flags){
    FILE *f=fopen("/etc/machine-id","rb");
    if(!f) return -1;
    uint8_t buf[64]={}; size_t n=fread(buf,1,33,f); fclose(f);
    if(n<32) return -1;
    rsx_sha256(buf, 32, out);
    rsx::wipe(buf, sizeof buf);
    if(flags) *flags |= FLAG_WEAK;   /* documented: not a secret */
    return 0;
}
#endif

int get_token(uint8_t out[32], uint32_t *flags, const char **used_name){
    if(flags) *flags=0;
#ifdef RSX_TEST_HOOKS
    /* Test-only: force the weak machine-id path without deleting the sealed file. */
    if(const char *force = getenv("RSX_TEST_HW_PROVIDER")){
        if(std::strcmp(force, "weak")==0){
#if !defined(_WIN32) && !defined(__APPLE__)
            int rc = linux_machine_id_weak(out, flags);
            if(rc==0){ g_last_flags=flags?*flags:0; g_last_provider="linux-machine-id-weak"; if(used_name)*used_name=g_last_provider; return 0; }
#endif
            return RSX_E_IO;
        }
        if(std::strcmp(force, "file")==0){
#if !defined(_WIN32) && !defined(__APPLE__)
            int rc = linux_file(out, flags);
            if(rc==0){ g_last_flags=flags?*flags:0; g_last_provider="linux-file"; if(used_name)*used_name=g_last_provider; return 0; }
#endif
            return RSX_E_IO;
        }
    }
#endif
    const Provider *chain = nullptr;
#if defined(__APPLE__)
    Provider macos_chain[] = {
        {"macos-keychain", macos_keychain},
        {nullptr, nullptr}
    };
    chain = macos_chain;
#elif defined(_WIN32)
    Provider win_chain[] = {
        {"windows-dpapi", windows_dpapi},
        {nullptr, nullptr}
    };
    chain = win_chain;
#else
    Provider linux_chain[] = {
        {"linux-tpm",  linux_tpm},
        {"linux-file", linux_file},
        {"linux-machine-id-weak", linux_machine_id_weak},
        {nullptr, nullptr}
    };
    chain = linux_chain;
#endif
    for(const Provider *p=chain; p && p->name; p++){
        uint32_t f=0;
        int rc = p->get(out, &f);
        if(rc == -1) continue;
        if(rc != 0) return rc;
        if(flags) *flags = f;
        g_last_flags = f;
        g_last_provider = p->name;
        if(used_name) *used_name = p->name;
        return 0;
    }
    g_last_provider = "none";
    if(used_name) *used_name = "none";
    return RSX_E_IO;
}

const char *last_provider_name(){ return g_last_provider ? g_last_provider : "none"; }

}
}

extern "C" {

int rsx_hw_token(uint8_t out[32]){
    if(!out) return RSX_E_PARAM;
    uint32_t flags=0;
    return rsx::hw::get_token(out, &flags, nullptr);
}

int rsx_hw_token_ex(uint8_t out[32], uint32_t *flags){
    if(!out) return RSX_E_PARAM;
    uint32_t f=0; const char *name=nullptr;
    int rc = rsx::hw::get_token(out, &f, &name);
    if(flags) *flags = f;
    return rc;
}

int rsx_hw_provider_strength(void){
    uint32_t f = rsx::hw::g_last_flags;
    if(!std::strcmp(rsx::hw::last_provider_name(),"none")) return RSX_HW_STRENGTH_NONE;
    if(f & RSX_HW_FLAG_TPM)     return RSX_HW_STRENGTH_HARDWARE;
    if(f & RSX_HW_FLAG_WEAK)    return RSX_HW_STRENGTH_WEAK;
    if(f & RSX_HW_FLAG_BINDING) return RSX_HW_STRENGTH_BINDING;
    if(f & RSX_HW_FLAG_SEALED)  return RSX_HW_STRENGTH_OS_SEALED;
    return RSX_HW_STRENGTH_WEAK;
}

const char *rsx_hw_provider_name(void){
    return rsx::hw::last_provider_name();
}

}
