/* B5: RSXC v1 capability container with optional size-band padding.
 *
 * Wire layout (all integers big-endian):
 *   off len
 *    0   4  "RSXC"
 *    4   1  ver  = 0x01
 *    5   1  band = 0xFF (unpadded) or band index 0..9
 *    6   2  caps (bit field, see RSX_CAP_*); unknown bits -> rejected
 *    8   .. inner RSX3 v2 blob (ver byte 4). Its stored AAD is
 *           header[0..8) || user_aad, so ver/band/caps are authenticated by the
 *           RSX3 header tag; stripping, editing or re-labelling the header fails.
 * Inner plaintext framing:
 *   len(8) || data(len) || zero pad
 *   padded: inner plaintext length is exactly RSX_BAND_PT[band]; pad must be all zero.
 *   unpadded: no pad bytes.
 * Total size of a padded container is therefore a fixed function of the band
 * (rsx_band_total_size), independent of the data length. */
#include "rsx.h"
#include "../util/wipe.hpp"
#include <cstdlib>
#include <cstring>
#include <vector>

namespace {
const uint64_t BAND_PT[RSX_BAND_COUNT] = {
    256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864 };
const uint16_t KNOWN_CAPS = RSX_CAP_PADDED | RSX_CAP_RSX3V2;
uint64_t rsx3_size(uint64_t pt_len, uint64_t stored_aad_len){
    /* header: magic4 ver1 flags1 wrap_nonce12 wct32 wtag16 aadlen2 aad prefix8 hdr_tag16 */
    uint64_t H = 4+1+1+12+32+16+2+stored_aad_len+8+16;
    uint64_t chunks = pt_len/65536 + 1;      /* full chunks + final (possibly empty) */
    return H + pt_len + chunks*(3+16);
}
}

extern "C" {
uint64_t rsx_band_plaintext(uint32_t band){ return band<RSX_BAND_COUNT ? BAND_PT[band] : 0; }
uint64_t rsx_band_capacity(uint32_t band){ return band<RSX_BAND_COUNT ? BAND_PT[band]-8 : 0; }
uint64_t rsx_band_total_size(uint32_t band, size_t user_aad_len){
    if(band>=RSX_BAND_COUNT || user_aad_len>RSX_MAX_AAD_LEN-8) return 0;
    return 8 + rsx3_size(BAND_PT[band], 8+user_aad_len);
}
int rsx_band_for_len(size_t data_len){
    for(uint32_t b=0;b<RSX_BAND_COUNT;b++) if((uint64_t)data_len <= BAND_PT[b]-8) return (int)b;
    return RSX_E_RANGE;
}

int rsx_sealc(rsx_session *s, const uint8_t *aad, size_t aad_len,
              const uint8_t *data, size_t len, int band, /* -1 = smallest fitting, -2 = unpadded */
              uint8_t **out, size_t *out_len){
    if(!s||!out||!out_len||(len&&!data)||(aad_len&&!aad)||aad_len>RSX_MAX_AAD_LEN-8) return RSX_E_PARAM;
    uint8_t hdr[8]={'R','S','X','C',1,0xFF,0,0};
    uint16_t caps = RSX_CAP_RSX3V2;
    uint64_t ptlen;
    if(band==-2){ ptlen = 8+(uint64_t)len; }
    else {
        if(band==-1){ band = rsx_band_for_len(len); if(band<0) return RSX_E_RANGE; }
        if(band<0 || band>=(int)RSX_BAND_COUNT) return RSX_E_PARAM;
        if((uint64_t)len > BAND_PT[band]-8) return RSX_E_RANGE;
        hdr[5]=(uint8_t)band; caps |= RSX_CAP_PADDED; ptlen=BAND_PT[band];
    }
    if(ptlen > RSX_MAX_BLOB) return RSX_E_LIMIT;
    hdr[6]=(uint8_t)(caps>>8); hdr[7]=(uint8_t)caps;
    std::vector<uint8_t> pt((size_t)ptlen, 0);
    for(int i=0;i<8;i++) pt[i]=(uint8_t)((uint64_t)len>>(56-8*i));
    if(len) memcpy(pt.data()+8, data, len);
    std::vector<uint8_t> a(hdr,hdr+8); if(aad_len) a.insert(a.end(), aad, aad+aad_len);
    uint8_t *inner=nullptr; size_t il=0;
    int rc = rsx_seal3(s, a.data(), a.size(), pt.data(), pt.size(), &inner, &il);
    rsx::wipe(pt.data(), pt.size());
    if(rc) return rc;
    uint8_t *o = (uint8_t*)malloc(8+il);
    if(!o){ rsx_free(inner); return RSX_E_NOMEM; }
    memcpy(o,hdr,8); memcpy(o+8,inner,il); rsx_free(inner);
    *out=o; *out_len=8+il;
    return RSX_OK;
}

int rsx_peekc(const uint8_t *blob, size_t blob_len, uint32_t *ver, uint32_t *band, uint32_t *caps){
    if(!blob||blob_len<8) return RSX_E_FORMAT;
    if(memcmp(blob,"RSXC",4)!=0) return RSX_E_FORMAT;
    if(ver) *ver=blob[4]; if(band) *band=blob[5]; if(caps) *caps=((uint32_t)blob[6]<<8)|blob[7];
    return RSX_OK;   /* UNAUTHENTICATED hint only (for UI); rsx_openc is the authority */
}

int rsx_openc(rsx_session *s, const uint8_t *aad, size_t aad_len,
              const uint8_t *blob, size_t blob_len, uint32_t required_caps,
              uint8_t **out, size_t *out_len, uint32_t *caps_out){
    if(!s||!blob||!out||!out_len||(aad_len&&!aad)||aad_len>RSX_MAX_AAD_LEN-8) return RSX_E_PARAM;
    if(blob_len<8 || memcmp(blob,"RSXC",4)!=0) return RSX_E_FORMAT;   /* bare RSX3 is never accepted here */
    if(blob[4]!=1) return RSX_E_FORMAT;                                /* unknown version: fail closed */
    uint16_t caps = (uint16_t)((blob[6]<<8)|blob[7]);
    if(caps & ~KNOWN_CAPS) return RSX_E_FORMAT;                        /* unknown capability: fail closed */
    if(!(caps & RSX_CAP_RSX3V2)) return RSX_E_FORMAT;
    if((required_caps & ~(uint32_t)caps) != 0) return RSX_E_DOWNGRADE; /* caller policy not met */
    bool padded = caps & RSX_CAP_PADDED;
    uint8_t band = blob[5];
    if(padded){
        if(band>=RSX_BAND_COUNT) return RSX_E_FORMAT;
        if(blob_len != rsx_band_total_size(band, aad_len)) return RSX_E_FORMAT;
    } else if(band!=0xFF) return RSX_E_FORMAT;
    std::vector<uint8_t> a(blob,blob+8); if(aad_len) a.insert(a.end(), aad, aad+aad_len);
    uint8_t *pt=nullptr; size_t pl=0;
    int rc = rsx_open3(s, a.data(), a.size(), blob+8, blob_len-8, &pt, &pl);
    if(rc) return rc;
    auto fail=[&](int e){ rsx::wipe(pt,pl); rsx_free(pt); return e; };
    if(pl<8) return fail(RSX_E_AUTH);
    uint64_t len=0; for(int i=0;i<8;i++) len=(len<<8)|pt[i];
    if(len > pl-8) return fail(RSX_E_AUTH);
    if(padded){
        if(pl != BAND_PT[band]) return fail(RSX_E_AUTH);
        uint8_t acc=0; for(size_t i=8+len;i<pl;i++) acc|=pt[i];
        if(acc) return fail(RSX_E_AUTH);
    } else if(len != pl-8) return fail(RSX_E_AUTH);
    uint8_t *o=(uint8_t*)malloc(len?len:1);
    if(!o) return fail(RSX_E_NOMEM);
    if(len) memcpy(o,pt+8,len);
    rsx::wipe(pt,pl); rsx_free(pt);
    *out=o; *out_len=(size_t)len; if(caps_out) *caps_out=caps;
    return RSX_OK;
}
}
