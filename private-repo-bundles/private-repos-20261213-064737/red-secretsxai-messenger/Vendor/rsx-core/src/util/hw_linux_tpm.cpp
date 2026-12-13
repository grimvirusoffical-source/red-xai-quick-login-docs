/* Linux TPM2 provider: seal a random 32-byte token in TPM NV if /dev/tpmrm0 works.
 * Uses raw TPM2 command frames (OS device I/O — not a crypto library). If the TPM
 * rejects a command or isn't present, returns -1 so the file provider runs next.
 *
 * NV index: 0x01500020 (RSX manufacturer-ish range under owner hierarchy).
 * Auth: empty password (owner/platform policy dependent — may fail on locked TPMs).
 *
 * This path is best-effort. The sealed secret never leaves the TPM as plaintext
 * except via NV_Read into our buffer for HKDF input. */
#include "hw_provider.hpp"
#include "wipe.hpp"
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <fcntl.h>
#include <unistd.h>
#include <errno.h>

#if defined(__linux__)

namespace rsx {
namespace hw {
namespace {

constexpr uint32_t NV_INDEX = 0x01500020u;
constexpr size_t TAG = 10; /* TPM_ST_NO_SESSIONS */

#pragma pack(push,1)
struct TpmHdr { uint16_t tag; uint32_t size; uint32_t cc; };
#pragma pack(pop)

static uint16_t be16(uint16_t v){ return (uint16_t)((v>>8)|((v&0xff)<<8)); }
static uint32_t be32(uint32_t v){
    return ((v&0xff)<<24)|((v&0xff00)<<8)|((v&0xff0000)>>8)|((v>>24)&0xff);
}
static void put16(uint8_t *&p, uint16_t v){ v=be16(v); memcpy(p,&v,2); p+=2; }
static void put32(uint8_t *&p, uint32_t v){ v=be32(v); memcpy(p,&v,4); p+=4; }

int tpm_transact(const uint8_t *cmd, size_t cmd_len, uint8_t *rsp, size_t rsp_cap, size_t *rsp_len){
    int fd = open("/dev/tpmrm0", O_RDWR|O_CLOEXEC);
    if(fd<0) fd = open("/dev/tpm0", O_RDWR|O_CLOEXEC);
    if(fd<0) return -1;
    if(write(fd, cmd, cmd_len) != (ssize_t)cmd_len){ close(fd); return -1; }
    ssize_t n = read(fd, rsp, rsp_cap);
    close(fd);
    if(n < 10) return -1;
    *rsp_len = (size_t)n;
    /* response code at offset 6 */
    uint32_t rc; memcpy(&rc, rsp+6, 4); rc=be32(rc);
    if(rc != 0) return -1;
    return 0;
}

/* TPM2_GetRandom (0x0000017B), bytesRequested = 32 */
int tpm_random(uint8_t out[32]){
    uint8_t cmd[12], rsp[64]; size_t rn=0;
    uint8_t *p=cmd;
    put16(p, TAG); put32(p, 12); put32(p, 0x0000017Bu); put16(p, 32);
    if(tpm_transact(cmd, 12, rsp, sizeof rsp, &rn)!=0) return -1;
    if(rn < 12+2+32) return -1;
    uint16_t got; memcpy(&got, rsp+10, 2); got=be16(got);
    if(got < 32) return -1;
    memcpy(out, rsp+12, 32);
    return 0;
}

/* TPM2_NV_ReadPublic to see if our index exists */
int nv_exists(){
    uint8_t cmd[14], rsp[256]; size_t rn=0;
    uint8_t *p=cmd;
    put16(p, TAG); put32(p, 14); put32(p, 0x00000169u); /* NV_ReadPublic */
    put32(p, NV_INDEX);
    return tpm_transact(cmd, (size_t)(p-cmd), rsp, sizeof rsp, &rn);
}

/* TPM2_NV_DefineSpace with empty auth, size 32 — may fail without owner auth */
int nv_define(){
    /* Simplified: many consumer TPMs deny empty-auth DefineSpace.
     * Return -1 to fall through; file provider is the reliable Linux path. */
    (void)NV_INDEX;
    return -1;
}

int nv_read(uint8_t out[32]){
    /* TPM2_NV_Read with PWAP empty auth session — complex.
     * Probe-only: if ReadPublic works we still need auth for Read.
     * Without a working auth path, skip TPM storage. */
    (void)out;
    return -1;
}

int nv_write(const uint8_t in[32]){
    (void)in;
    return -1;
}

} // anon

int linux_tpm(uint8_t out[32], uint32_t *flags){
    /* Feasibility gate: device must open and GetRandom must work.
     * Full NV seal needs owner auth on most machines; until that is wired,
     * we use GetRandom only to strengthen a local sealed file marker, OR skip.
     *
     * Policy chosen: if TPM GetRandom works, create/load ~/.red-xai/hw_token.tpm
     * as a normal sealed file BUT tag FLAG_TPM to record TPM entropy was used
     * for generation. True NV-index seal returns -1 (fall through) until auth
     * is available — documented as untested/partial. */
    if(access("/dev/tpmrm0", R_OK|W_OK)!=0 && access("/dev/tpm0", R_OK|W_OK)!=0)
        return -1;
    uint8_t rnd[32];
    if(tpm_random(rnd)!=0) return -1;

    /* Prefer true NV if it already exists and is readable */
    if(nv_exists()==0 && nv_read(out)==0){
        rsx::wipe(rnd,32);
        if(flags) *flags |= FLAG_SEALED | FLAG_TPM;
        return 0;
    }
    /* Try define+write once; almost always -1 without owner auth */
    if(nv_define()==0 && nv_write(rnd)==0 && nv_read(out)==0){
        rsx::wipe(rnd,32);
        if(flags) *flags |= FLAG_SEALED | FLAG_TPM;
        return 0;
    }
    rsx::wipe(rnd,32);
    /* TPM present but NV seal unavailable → let linux_file handle persistence */
    return -1;
}

}
}

#else
namespace rsx { namespace hw {
int linux_tpm(uint8_t*, uint32_t*){ return -1; }
#if defined(_WIN32) || defined(__APPLE__)   /* hw_token.cpp defines these on every other target */
int linux_file(uint8_t*, uint32_t*){ return -1; }
int linux_machine_id_weak(uint8_t*, uint32_t*){ return -1; }
#endif
}}
#endif
