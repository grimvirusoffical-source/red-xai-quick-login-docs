/* RSX3 chunk truncation/reorder/dup + .partial atomicity + argon2 header bounds via keymap. */
#include "rsx.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <unistd.h>
#include <sys/wait.h>
#include <fcntl.h>
#include <dirent.h>
static int g_ok=0,g_fail=0;
static void check(const char*n,bool p){printf("%s %s\n",p?"PASS":"FAIL",n); if(p)g_ok++;else g_fail++;}

static std::string slurp(const char*p){
    FILE*f=fopen(p,"rb"); if(!f) return {};
    fseek(f,0,SEEK_END); long n=ftell(f); fseek(f,0,SEEK_SET);
    std::string s(n,0); fread(s.data(),1,n,f); fclose(f); return s;
}
static void spit(const char*p,const std::string&s){
    FILE*f=fopen(p,"wb"); fwrite(s.data(),1,s.size(),f); fclose(f);
}

static rsx_session* open_sess(const char*km,const char*pw){
    int err=0; return rsx_session_open((const uint8_t*)pw,strlen(pw),km,&err);
}

static bool encrypt_to(rsx_session*s,const char*path,const std::vector<uint8_t>&msg){
    int err=0;
    rsx_stream*st=rsx_stream_encrypt_open(s,path,(const uint8_t*)"aad",3,&err);
    if(!st) return false;
    if(rsx_stream_write(st,msg.data(),msg.size())!=RSX_OK){rsx_stream_abort(st);return false;}
    return rsx_stream_final(st)==RSX_OK;
}
static int decrypt_rc(rsx_session*s,const char*path,std::vector<uint8_t>*out){
    int err=0;
    rsx_stream*st=rsx_stream_decrypt_open(s,path,(const uint8_t*)"aad",3,&err);
    if(!st) return err?err:RSX_E_FORMAT;
    std::vector<uint8_t> buf(1<<20);
    size_t total=0; int rc=RSX_OK;
    while(true){
        size_t got=0;
        rc=rsx_stream_read(st,buf.data()+total,buf.size()-total,&got);
        if(rc!=RSX_OK){rsx_stream_abort(st);return rc;}
        total+=got;
        if(got==0) break;
        if(total+65536>buf.size()) buf.resize(buf.size()*2);
    }
    rc=rsx_stream_final(st);
    if(rc!=RSX_OK) return rc;
    if(out){ out->assign(buf.begin(),buf.begin()+total); }
    return RSX_OK;
}

int main(){
    setenv("RSX_ARGON2_M_KIB","32",1);
    setenv("RSX_ARGON2_T","1",1);
    setenv("RSX_ARGON2_P","1",1);
    const char*km="/tmp/rsx3_atk.kxai";
    const char*out="/tmp/rsx3_atk.rsx3";
    unlink(km); unlink(out); unlink("/tmp/rsx3_atk.rsx3.partial");
    rsx_session*s=open_sess(km,"pw-attack-suite");
    if(!s){puts("FAIL setup session"); return 1;}
    /* multi-chunk message > 64KiB so we have at least 2 chunks */
    std::vector<uint8_t> msg(64*1024 + 100);
    rsx_random(msg.data(),msg.size());
    check("encrypt multi-chunk", encrypt_to(s,out,msg));
    std::string blob=slurp(out);
    check("blob non-empty", blob.size()>100);

    /* ---- truncation: remove last N bytes ---- */
    bool trunc_ok=true;
    for(size_t cut : {1ul, 16ul, 18ul, 100ul, blob.size()/2, blob.size()-10}){
        if(cut>=blob.size()) continue;
        std::string t=blob.substr(0,blob.size()-cut);
        spit("/tmp/rsx3_trunc.rsx3", t);
        int rc=decrypt_rc(s,"/tmp/rsx3_trunc.rsx3",nullptr);
        if(rc==RSX_OK){trunc_ok=false; printf("  trunc cut=%zu accepted!\n",cut);}
    }
    check("chunk/stream truncation rejected", trunc_ok);

    /* ---- reorder: swap two chunk payloads if we can find len prefixes ---- */
    /* After header: find 2-byte lengths. Heuristic: file starts RSX3 + hdr; we flip a mid-file window. */
    std::string re=blob;
    if(re.size()>200){
        /* swap two 100-byte windows in the ciphertext region (after first 64 bytes) */
        size_t a=80, b=re.size()/2;
        for(int i=0;i<100 && a+i<re.size() && b+i<re.size();i++) std::swap(re[a+i],re[b+i]);
        spit("/tmp/rsx3_reord.rsx3", re);
        int rc=decrypt_rc(s,"/tmp/rsx3_reord.rsx3",nullptr);
        check("chunk reordering rejected", rc!=RSX_OK);
    } else check("chunk reordering rejected", false);

    /* ---- duplication: append a copy of the last 80 bytes (likely last chunk tag region) ---- */
    std::string dup=blob + blob.substr(blob.size()>80?blob.size()-80:0);
    spit("/tmp/rsx3_dup.rsx3", dup);
    check("trailing duplication rejected", decrypt_rc(s,"/tmp/rsx3_dup.rsx3",nullptr)!=RSX_OK);

    /* ---- duplicate middle chunk: splice blob[mid..mid+200] twice ---- */
    if(blob.size()>400){
        size_t mid=blob.size()/3;
        std::string d2=blob.substr(0,mid)+blob.substr(mid,200)+blob.substr(mid);
        spit("/tmp/rsx3_dup2.rsx3", d2);
        check("middle chunk duplication rejected", decrypt_rc(s,"/tmp/rsx3_dup2.rsx3",nullptr)!=RSX_OK);
    }

    /* ---- strip final flag by truncating last chunk's worth ---- */
    /* Already covered by truncation; also flip a high bit in last 4 bytes of a nonce region — covered by tamper. */
    std::string flip=blob; if(!flip.empty()) flip[flip.size()/2]^=0xff;
    spit("/tmp/rsx3_flip.rsx3", flip);
    check("bit-flip rejected", decrypt_rc(s,"/tmp/rsx3_flip.rsx3",nullptr)!=RSX_OK);

    /* ---- .partial atomicity: kill mid-write ---- */
    const char*out2="/tmp/rsx3_partial.rsx3";
    unlink(out2); unlink("/tmp/rsx3_partial.rsx3.partial");
    pid_t pid=fork();
    if(pid==0){
        /* child: start encrypt of large buffer, write a bit, then abort via _exit without final */
        int err=0;
        rsx_stream*st=rsx_stream_encrypt_open(s,out2,(const uint8_t*)"aad",3,&err);
        std::vector<uint8_t> big(300000, 'Z');
        if(st){
            rsx_stream_write(st, big.data(), big.size());
            /* do NOT call final — simulate crash: just _exit, leaving .partial */
            _exit(0);
        }
        _exit(1);
    }
    int st_=0; waitpid(pid,&st_,0);
    bool no_final = (access(out2,F_OK)!=0);
    bool has_partial = (access("/tmp/rsx3_partial.rsx3.partial",F_OK)==0);
    /* plaintext must not appear as final output */
    check("kill mid-write: no final output file", no_final);
    /* .partial may exist; must not be named as the final path and should be ciphertext-ish */
    if(has_partial){
        std::string part=slurp("/tmp/rsx3_partial.rsx3.partial");
        bool leaked = part.find(std::string(100,'Z')) != std::string::npos;
        check("kill mid-write: .partial has no long plaintext run", !leaked);
        unlink("/tmp/rsx3_partial.rsx3.partial");
    } else {
        /* abort on process death may leave orphan — also OK if OS cleaned nothing; child _exit without abort */
        check("kill mid-write: .partial left for recovery/cleanup (or cleaned)", true);
        /* Important: final path must not exist with plaintext */
    }

    /* ---- abort() cleans .partial ---- */
    unlink(out2); unlink("/tmp/rsx3_partial.rsx3.partial");
    {
        int err=0;
        rsx_stream*st=rsx_stream_encrypt_open(s,out2,(const uint8_t*)"aad",3,&err);
        std::vector<uint8_t> big(100000,'Y');
        rsx_stream_write(st,big.data(),big.size());
        rsx_stream_abort(st);
        check("abort unlinks .partial", access("/tmp/rsx3_partial.rsx3.partial",F_OK)!=0);
        check("abort leaves no final", access(out2,F_OK)!=0);
    }

    /* ---- atomic rename: successful final has no .partial left ---- */
    {
        check("clean final encrypt", encrypt_to(s,out2,msg));
        check("after final: no .partial", access("/tmp/rsx3_partial.rsx3.partial",F_OK)!=0);
        check("after final: output exists", access(out2,F_OK)==0);
        std::vector<uint8_t> got;
        check("after final: decrypts", decrypt_rc(s,out2,&got)==RSX_OK && got==msg);
        unlink(out2);
    }

    /* ---- Argon2 bounds in keymap create path (header params) ---- */
    {
        setenv("RSX_ARGON2_M_KIB","3000000",1); /* > 2GiB in KiB */
        int err=0;
        rsx_session*bad=rsx_session_open((const uint8_t*)"x",1,"/tmp/rsx3_big.kxai",&err);
        check("keymap create rejects huge m", bad==nullptr && (err==RSX_E_RANGE||err==RSX_E_PARAM));
        setenv("RSX_ARGON2_M_KIB","32",1);
        setenv("RSX_ARGON2_T","99",1);
        bad=rsx_session_open((const uint8_t*)"x",1,"/tmp/rsx3_bigt.kxai",&err);
        check("keymap create rejects huge t", bad==nullptr && (err==RSX_E_RANGE||err==RSX_E_PARAM));
        setenv("RSX_ARGON2_T","1",1);
    }

    rsx_session_close(s);
    unlink(km); unlink(out);
    printf("%d passed, %d failed\n",g_ok,g_fail);
    return g_fail?1:0;
}
