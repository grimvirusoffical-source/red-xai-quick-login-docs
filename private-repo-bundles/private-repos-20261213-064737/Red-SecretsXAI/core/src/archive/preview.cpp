/* Safe extraction preview + privacy-safe diagnostic report (roadmap extras).
 * Preview lists entry metadata WITHOUT writing files and WITHOUT emitting file
 * contents. Diagnostics never include plaintext, keys, or full paths from the
 * host — only counts, codes, and archive-relative path lengths. */
#include "rsx.h"
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <cstdlib>
namespace rsx { int arch_sanitize(const char *raw, std::string *out); }

/* We reuse the archive decrypt stream but stop before creating files by using a
 * dry-run path: open the archive, parse headers, skip payloads. Implemented by
 * calling into a simplified parser duplicated from archive rules. */

namespace {
void be16_rd(const uint8_t *p, uint16_t *v){ *v=((uint16_t)p[0]<<8)|p[1]; }
void be32_rd(const uint8_t *p, uint32_t *v){ *v=((uint32_t)p[0]<<24)|((uint32_t)p[1]<<16)|((uint32_t)p[2]<<8)|p[3]; }
void be64_rd(const uint8_t *p, uint64_t *v){ *v=0; for(int i=0;i<8;i++) *v=(*v<<8)|p[i]; }
}

extern "C" {

int rsx_archive_preview(rsx_session *s, const char *archive_path,
                        const uint8_t *aad, size_t aad_len,
                        rsx_preview_entry *entries, size_t cap, size_t *count,
                        rsx_diag_report *diag){
    if(!s||!archive_path||!count) return RSX_E_PARAM;
    if(aad_len && !aad) return RSX_E_PARAM;
    if(aad_len > RSX_MAX_AAD_LEN-5) return RSX_E_RANGE;              /* F01: cap caller lens */
    if(cap > RSX_PREVIEW_MAX_CAP) return RSX_E_RANGE;
    if(cap && !entries) return RSX_E_PARAM;
    if(diag) memset(diag,0,sizeof *diag);
    /* Decrypt fully to memory via stream into a temp vector, then parse — for preview
     * of large archives this is bounded by RSX_MAX_BLOB. */
    std::vector<uint8_t> aa; aa.insert(aa.end(), {'R','S','X','A','1'});
    if(aad_len) aa.insert(aa.end(), aad, aad+aad_len);
    int err=0;
    rsx_stream *st = rsx_stream_decrypt_open(s, archive_path, aa.data(), aa.size(), &err);
    if(!st){ if(diag){ diag->code=err; snprintf(diag->message,sizeof diag->message,"open failed"); } return err; }
    std::vector<uint8_t> plain; std::vector<uint8_t> bufv(65536); uint8_t *buf=bufv.data();   /* F01: heap, not stack */
    for(;;){ size_t got=0; int rc=rsx_stream_read(st,buf,bufv.size(),&got);
        if(rc){ rsx_stream_abort(st); if(diag){ diag->code=rc; snprintf(diag->message,sizeof diag->message,"auth/read failed"); } return rc; }
        if(got) plain.insert(plain.end(),buf,buf+got);
        if(!got) break;
        if(plain.size() > RSX_MAX_BLOB){ rsx_stream_abort(st); return RSX_E_LIMIT; }
    }
    int frc=rsx_stream_final(st);
    if(frc){ if(diag){ diag->code=frc; snprintf(diag->message,sizeof diag->message,"trailer/EOF failed"); } return frc; }
    if(plain.size()<8 || memcmp(plain.data(),"RSXA",4)!=0 || plain[4]!=1){
        if(diag){ diag->code=RSX_E_FORMAT; snprintf(diag->message,sizeof diag->message,"not RSXA"); }
        return RSX_E_FORMAT;
    }
    /* A14: every length is checked against the REMAINING plaintext before use
     * (no off+L wraparound); A18b: nothing after E; A14d: paths sanitized. */
    const size_t total=plain.size();
    size_t off=8, n=0; uint64_t files=0, bytes=0, dirs=0, links=0, rejected=0;
    auto left=[&]()->size_t{ return total-off; };
    auto fail=[&](int c,const char*m){ if(diag){ diag->code=c; snprintf(diag->message,sizeof diag->message,"%s",m);} rsx_wipe(plain.data(),plain.size()); return c; };
    bool ended=false;
    while(off < total){
        uint8_t type=plain[off++];
        if(type=='E'){
            if(left()<16) return fail(RSX_E_FORMAT,"truncated trailer");
            uint64_t ec, db; be64_rd(plain.data()+off,&ec); be64_rd(plain.data()+off+8,&db);
            if(ec!=n || db!=bytes) return fail(RSX_E_FORMAT,"trailer mismatch");
            off+=16; ended=true; break;
        }
        if(type=='P'){
            if(left()<8) return fail(RSX_E_FORMAT,"truncated pad");
            uint64_t L; be64_rd(plain.data()+off,&L); off+=8;
            if(L>left()) return fail(RSX_E_FORMAT,"pad exceeds archive");
            off+=(size_t)L; continue;
        }
        if(type!='D' && type!='F' && type!='L' && type!='R') return fail(RSX_E_FORMAT,"bad entry type");
        if(left()<14) return fail(RSX_E_FORMAT,"truncated header");
        uint16_t plen; be16_rd(plain.data()+off,&plen); uint32_t mode; be32_rd(plain.data()+off+2,&mode); uint64_t mtime; be64_rd(plain.data()+off+6,&mtime);
        off+=14;
        if(plen>4096 || plen>left()) return fail(RSX_E_FORMAT,"bad path length");
        std::string path((char*)plain.data()+off, plen); off+=plen;
        uint64_t size=0; uint8_t etype = type=='D'?1: type=='L'?2: type=='R'?3:0;
        if(type=='L'){
            if(left()<2) return fail(RSX_E_FORMAT,"truncated link");
            uint16_t tl; be16_rd(plain.data()+off,&tl); off+=2;
            if(tl>left()) return fail(RSX_E_FORMAT,"bad link length");
            off+=tl; links++;
        } else if(type=='F'||type=='R'){
            if(left()<9) return fail(RSX_E_FORMAT,"truncated file header");
            uint8_t eflags=plain[off]; be64_rd(plain.data()+off+1,&size); off+=9;
            if(eflags&1){
                uint64_t raw=0; while(raw<size){
                    if(left()<6) return fail(RSX_E_FORMAT,"truncated block");
                    uint32_t rl=((uint32_t)plain[off]<<16)|((uint32_t)plain[off+1]<<8)|plain[off+2];
                    uint32_t cl=((uint32_t)plain[off+3]<<16)|((uint32_t)plain[off+4]<<8)|plain[off+5];
                    off+=6;
                    if(rl==0 || rl>size-raw) return fail(RSX_E_FORMAT,"bad block");
                    size_t body = cl?cl:rl;
                    if(body>left()) return fail(RSX_E_FORMAT,"block exceeds archive");
                    off+=body; raw+=rl;
                }
            } else {
                if(size>left()) return fail(RSX_E_FORMAT,"file exceeds archive");
                off+=(size_t)size;
            }
            files++; bytes+=size;
        } else { dirs++; }
        std::string safe; bool ok = type=='R' ? true : rsx::arch_sanitize(path.c_str(), &safe)==0;
        if(type=='R') safe="image";
        if(!ok){ rejected++; etype=RSX_PREVIEW_REJECTED; }
        if(entries && n<cap){
            entries[n].type=etype; entries[n].mode=mode; entries[n].size=size; entries[n].mtime=mtime;
            snprintf(entries[n].path, sizeof entries[n].path, "%s", ok?safe.c_str():"");
        }
        n++;
    }
    if(!ended) return fail(RSX_E_FORMAT,"missing trailer");
    if(off != total) return fail(RSX_E_FORMAT,"data after trailer");
    *count=n;
    if(diag){ diag->code=RSX_OK; diag->entries=n; diag->files=files; diag->dirs=dirs; diag->symlinks=links; diag->total_bytes=bytes;
        if(rejected){ diag->code=RSX_E_FORMAT; snprintf(diag->message,sizeof diag->message,"%llu unsafe path(s) would be refused",(unsigned long long)rejected); }
        else snprintf(diag->message,sizeof diag->message,"ok"); }
    if(plain.size()) rsx_wipe(plain.data(), plain.size());
    return RSX_OK;
}

}
