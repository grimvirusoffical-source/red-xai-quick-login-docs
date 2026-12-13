/* rsx-recover: minimal read-only recovery decoder (B6).
 * Decodes RSX1, RSX2, RSX3 and RSXC files. Never modifies the keymap, never
 * writes a generation record, never overwrites an existing output, and never
 * publishes plaintext before it is fully authenticated.
 *
 *   rsx-recover [--keymap PATH] [--server-key HEX] [--aad TEXT] [--require-padded] IN OUT|-
 *   The password is read from the first line of stdin.
 * Exit: 0 ok, 1 usage, 2 authentication failed, 3 bad format, 4 I/O or target exists, 5 other. */
#include "rsx.h"
#include "util/atomic_out.hpp"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>

static int exit_for(int rc){
    switch(rc){ case RSX_OK: return 0; case RSX_E_AUTH: return 2;
        case RSX_E_FORMAT: case RSX_E_DOWNGRADE: case RSX_E_RANGE: case RSX_E_LIMIT: return 3;
        case RSX_E_IO: case RSX_E_EXISTS: return 4; default: return 5; }
}
static const char *why(int rc){
    switch(rc){ case RSX_E_AUTH: return "authentication failed (wrong password/key or tampered data)";
        case RSX_E_FORMAT: return "not a valid or supported file"; case RSX_E_DOWNGRADE: return "file lacks required protection";
        case RSX_E_EXISTS: return "output already exists (never overwritten)"; case RSX_E_IO: return "I/O error";
        case RSX_E_RANGE: return "parameters out of range"; case RSX_E_LIMIT: return "file exceeds limits"; default: return "error"; }
}
static bool read_all(const char *p, std::vector<uint8_t> &v){
    FILE *f=fopen(p,"rb"); if(!f) return false; uint8_t b[65536]; size_t n;
    while((n=fread(b,1,sizeof b,f))>0){ if(v.size()+n > RSX_MAX_BLOB){ fclose(f); return false; } v.insert(v.end(),b,b+n); }
    fclose(f); return true;
}
static int emit(const char *out, const uint8_t *d, size_t n){
    if(!strcmp(out,"-")){ return fwrite(d,1,n,stdout)==n && fflush(stdout)==0 ? RSX_OK : RSX_E_IO; }
    rsx::AtomicOut o; int rc=rsx::atomic_out_open(&o,out); if(rc) return rc;
    size_t w=0; while(w<n){ ssize_t k=write(o.fd,d+w,n-w); if(k<0){ rsx::atomic_out_abort(&o); return RSX_E_IO; } w+=(size_t)k; }
    return rsx::atomic_out_commit(&o);
}
static int hexval(char c){ return c>='0'&&c<='9'?c-'0':c>='a'&&c<='f'?c-'a'+10:c>='A'&&c<='F'?c-'A'+10:-1; }

int main(int argc, char **argv){
    const char *keymap=nullptr, *skhex=nullptr, *aad=""; bool req_pad=false;
    int i=1;
    for(; i<argc && argv[i][0]=='-' && argv[i][1]=='-'; i++){
        std::string a=argv[i];
        if(a=="--keymap" && i+1<argc) keymap=argv[++i];
        else if(a=="--server-key" && i+1<argc) skhex=argv[++i];
        else if(a=="--aad" && i+1<argc) aad=argv[++i];
        else if(a=="--require-padded") req_pad=true;
        else { fprintf(stderr,"unknown option %s\n",a.c_str()); return 1; }
    }
    if(argc-i!=2){ fprintf(stderr,"usage: rsx-recover [--keymap PATH] [--server-key HEX] [--aad TEXT] [--require-padded] IN OUT|-\n"); return 1; }
    const char *in=argv[i], *out=argv[i+1];
    std::string pw; { char buf[4096]; if(!fgets(buf,sizeof buf,stdin)){ fprintf(stderr,"password required on stdin\n"); return 1; }
        pw=buf; while(!pw.empty()&&(pw.back()=='\n'||pw.back()=='\r')) pw.pop_back(); rsx_wipe(buf,sizeof buf); }
    FILE *f=fopen(in,"rb"); if(!f){ fprintf(stderr,"cannot open input\n"); return 4; }
    char magic[4]={0}; size_t mn=fread(magic,1,4,f); fclose(f);
    if(mn!=4){ fprintf(stderr,"%s\n",why(RSX_E_FORMAT)); return 3; }
    int rc=RSX_E_FORMAT; const uint8_t *P=(const uint8_t*)pw.data(); size_t PL=pw.size();
    const uint8_t *A=(const uint8_t*)aad; size_t AL=strlen(aad);
    if(!memcmp(magic,"RSX1",4) || !memcmp(magic,"RSX2",4)){
        std::vector<uint8_t> b; if(!read_all(in,b)){ fprintf(stderr,"cannot read input\n"); return 4; }
        uint8_t *o=nullptr; size_t ol=0;
        if(magic[3]=='1') rc=rsx_open1(P,PL,b.data(),b.size(),&o,&ol);
        else {
            uint8_t sk[32]; if(!skhex||strlen(skhex)!=64){ fprintf(stderr,"RSX2 needs --server-key (64 hex)\n"); return 1; }
            for(int j=0;j<32;j++){ int h=hexval(skhex[2*j]), l=hexval(skhex[2*j+1]); if(h<0||l<0){ fprintf(stderr,"bad --server-key\n"); return 1; } sk[j]=(uint8_t)(h<<4|l); }
            rc=rsx_open2(P,PL,sk,b.data(),b.size(),&o,&ol); rsx_wipe(sk,32);
        }
        if(rc==RSX_OK){ rc=emit(out,o,ol); rsx_wipe(o,ol); rsx_free(o); }
    } else if(!memcmp(magic,"RSX3",4) || !memcmp(magic,"RSXC",4)){
        if(!keymap){ fprintf(stderr,"RSX3/RSXC needs --keymap\n"); return 1; }
        int err=0; uint32_t w=0;
        rsx_session *s=rsx_session_open_readonly(P,PL,keymap,&w,&err);
        if(!s){ rsx_wipe(&pw[0],pw.size()); fprintf(stderr,"keymap: %s\n",why(err)); return exit_for(err); }
        if(w & RSX_WARN_ROLLBACK) fprintf(stderr,"warning: keymap generation is older than its record (possible rollback)\n");
        if(magic[3]=='3' && strcmp(out,"-")) rc=rsx_decrypt_file(s,in,out,A,AL,nullptr);   /* streaming */
        else {
            std::vector<uint8_t> b; if(!read_all(in,b)){ rsx_session_close(s); fprintf(stderr,"cannot read input\n"); return 4; }
            uint8_t *o=nullptr; size_t ol=0;
            rc = magic[3]=='3' ? rsx_open3(s,A,AL,b.data(),b.size(),&o,&ol)
                               : rsx_openc(s,A,AL,b.data(),b.size(),req_pad?RSX_CAP_PADDED:0,&o,&ol,nullptr);
            if(rc==RSX_OK){ rc=emit(out,o,ol); rsx_wipe(o,ol); rsx_free(o); }
        }
        rsx_session_close(s);
    }
    rsx_wipe(&pw[0],pw.size());
    if(rc){ fprintf(stderr,"rsx-recover: %s\n",why(rc)); return exit_for(rc); }
    return 0;
}
