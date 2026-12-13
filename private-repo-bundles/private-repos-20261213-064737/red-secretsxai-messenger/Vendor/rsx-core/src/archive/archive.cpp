/* D1-D4: RSXA v1 — Windows stub until openat/mkdirat port lands. */
#if defined(_WIN32)
#include "rsx.h"
extern "C" {
int rsx_encrypt_folder(rsx_session *, const char *, const char *,
                       const uint8_t *, size_t, uint32_t,
                       rsx_progress_cb, void *, const volatile int *){ return RSX_E_UNSUPPORTED; }
int rsx_decrypt_folder(rsx_session *, const char *, const char *,
                       const uint8_t *, size_t, uint32_t,
                       rsx_progress_cb, void *, const volatile int *){ return RSX_E_UNSUPPORTED; }
int rsx_encrypt_drive(rsx_session *, const char *, const char *,
                      const uint8_t *, size_t, uint32_t,
                      rsx_progress_cb, void *, const volatile int *){ return RSX_E_UNSUPPORTED; }
int rsx_decrypt_drive(rsx_session *, const char *, const char *,
                      const uint8_t *, size_t, uint32_t, const char *,
                      rsx_progress_cb, void *, const volatile int *){ return RSX_E_UNSUPPORTED; }
}
#else
/* D1-D4: RSXA v1 streaming archive inside RSX3 v2, safe extraction, raw drive mode,
 * optional compression with length-hiding padding. Layout: see the format freeze notes.
 *
 * Plaintext stream (everything below is encrypted + authenticated by RSX3):
 *   "RSXA" 01 flags(1) 00 00
 *   entries, each starting with a type byte:
 *     'D' dir      : plen(2) mode(4) mtime(8) path
 *     'F' file     : plen(2) mode(4) mtime(8) path eflags(1) size(8) data
 *     'L' symlink  : plen(2) mode(4) mtime(8) path tlen(2) target
 *     'R' raw image: plen(2) mode(4) mtime(8) path eflags(1) size(8) data
 *     'P' padding  : len(8) zero bytes
 *     'E' end      : entries(8) data_bytes(8)        -- must be last
 *   data when eflags&1 (compressed): blocks of raw_len(3) comp_len(3) bytes;
 *   comp_len==0 means the block is stored (raw_len bytes follow). raw sum == size.
 * The RSX3 AAD is "RSXA1" || user_aad, so archives and plain files cannot be swapped. */
#include "rsx.h"
#include "lz.hpp"
#include "../util/wipe.hpp"
#include "../util/atomic_out.hpp"
#include <algorithm>
#include <cerrno>
#include <cstdio>
#include <cstring>
#include <strings.h>
#include <dirent.h>
#include <fcntl.h>
#include <string>
#include <sys/stat.h>
#include <unistd.h>
#if defined(__linux__)
#include <sys/syscall.h>
#endif
#include <vector>
#include <unordered_set>
#include <ftw.h>

/* No-replace rename between two directory fds. Never overwrites: EEXIST -> RSX_E_EXISTS.
 * Linux: renameat2(RENAME_NOREPLACE). macOS: renameatx_np(RENAME_EXCL).
 * Other POSIX (or a kernel/fs without those): linkat+unlinkat for non-directories;
 * a directory falls back to an existence check + renameat (renameat cannot replace a
 * non-empty directory, and the staging tree is private, so the window is a local race only). */
static int rename_noreplace_at(int sfd, const char *sp, int dfd, const char *dp){
#if defined(RSX_FORCE_POSIX_RENAME)
    /* test build: exercise the generic POSIX fallback */
#elif defined(__linux__) && defined(SYS_renameat2)
    if(syscall(SYS_renameat2, sfd,sp, dfd,dp, 1u /*RENAME_NOREPLACE*/)==0) return RSX_OK;
    if(errno==EEXIST) return RSX_E_EXISTS;
    if(errno!=ENOSYS && errno!=EINVAL && errno!=ENOTSUP) return RSX_E_IO;
#elif defined(__APPLE__) && defined(RENAME_EXCL)
    if(renameatx_np(sfd,sp, dfd,dp, RENAME_EXCL)==0) return RSX_OK;
    if(errno==EEXIST) return RSX_E_EXISTS;
    if(errno!=ENOTSUP && errno!=EINVAL) return RSX_E_IO;
#endif
    struct stat st;
    if(fstatat(sfd,sp,&st,AT_SYMLINK_NOFOLLOW)!=0) return RSX_E_IO;
    if(!S_ISDIR(st.st_mode)){
        if(linkat(sfd,sp, dfd,dp, 0)!=0) return errno==EEXIST?RSX_E_EXISTS:RSX_E_IO;
        unlinkat(sfd,sp,0); return RSX_OK;
    }
    struct stat ds; if(fstatat(dfd,dp,&ds,AT_SYMLINK_NOFOLLOW)==0) return RSX_E_EXISTS;
    if(renameat(sfd,sp, dfd,dp)!=0) return (errno==EEXIST||errno==ENOTEMPTY)?RSX_E_EXISTS:RSX_E_IO;
    return RSX_OK;
}

#if defined(__linux__)
#  include <sys/ioctl.h>
#  include <linux/fs.h>
#endif

namespace {
constexpr size_t BLK = 65536;
const uint8_t AAD_PREFIX[5] = {'R','S','X','A','1'};

struct Opts {
    uint32_t flags=0;
    uint64_t max_entries=1000000, max_bytes=(1ull<<44), max_depth=64, max_ratio=100;
    rsx_progress_cb progress=nullptr; void *progress_ud=nullptr;
    const volatile int *cancel=nullptr;
};

void be16(uint8_t *o, uint16_t v){ o[0]=v>>8; o[1]=(uint8_t)v; }
void be32(uint8_t *o, uint32_t v){ o[0]=v>>24; o[1]=v>>16; o[2]=v>>8; o[3]=(uint8_t)v; }
void be64(uint8_t *o, uint64_t v){ for(int i=7;i>=0;i--){ o[i]=(uint8_t)v; v>>=8; } }
void be24(uint8_t *o, uint32_t v){ o[0]=v>>16; o[1]=v>>8; o[2]=(uint8_t)v; }
uint16_t rd16(const uint8_t *p){ return ((uint16_t)p[0]<<8)|p[1]; }
uint32_t rd32(const uint8_t *p){ return ((uint32_t)p[0]<<24)|((uint32_t)p[1]<<16)|((uint32_t)p[2]<<8)|p[3]; }
uint64_t rd64(const uint8_t *p){ uint64_t v=0; for(int i=0;i<8;i++) v=(v<<8)|p[i]; return v; }
uint32_t rd24(const uint8_t *p){ return ((uint32_t)p[0]<<16)|((uint32_t)p[1]<<8)|p[2]; }

bool cancelled(const Opts &o){ return o.cancel && *o.cancel; }
int w_hdr(rsx_stream *st, uint8_t type, const std::string &path, uint32_t mode, uint64_t mtime){
    if(path.size()>65535) return RSX_E_PARAM;
    uint8_t h[1+2+4+8]; h[0]=type; be16(h+1,(uint16_t)path.size()); be32(h+3,mode); be64(h+7,mtime);
    int rc=rsx_stream_write(st,h,sizeof h); if(rc) return rc;
    return path.empty()? RSX_OK : rsx_stream_write(st,(const uint8_t*)path.data(),path.size());
}
int w_pad(rsx_stream *st, uint64_t n){
    uint8_t h[9]; h[0]='P'; be64(h+1,n); int rc=rsx_stream_write(st,h,9); if(rc) return rc;
    std::vector<uint8_t> z(65536,0);
    while(n){ size_t k=n>z.size()?z.size():(size_t)n; rc=rsx_stream_write(st,z.data(),k); if(rc) return rc; n-=k; }
    return RSX_OK;
}

/* ---- path sanitization (D2) ---- */
}
namespace rsx { int arch_sanitize(const char *raw, std::string *out); }
namespace {
int sanitize(const char *raw, std::string *out){ return rsx::arch_sanitize(raw,out); }

int mkdir_parents_at(int rootfd, const std::string &rel){
    std::string cur;
    for(size_t i=0;i<=rel.size();i++){
        if(i==rel.size() || rel[i]=='/'){
            if(cur.empty()) continue;
            if(mkdirat(rootfd, cur.c_str(), 0755)!=0 && errno!=EEXIST) return RSX_E_IO;
            /* refuse if the path is a symlink */
            struct stat st; if(fstatat(rootfd,cur.c_str(),&st,AT_SYMLINK_NOFOLLOW)!=0) return RSX_E_IO;
            if(!S_ISDIR(st.st_mode)) return RSX_E_IO;
            if(i<rel.size()) cur.push_back('/');
        } else cur.push_back(rel[i]);
    }
    return RSX_OK;
}

/* open a new regular file under rootfd; never follows a symlink; never replaces */
int open_new_at(int rootfd, const std::string &rel, mode_t mode){
    size_t slash=rel.find_last_of('/');
    if(slash!=std::string::npos){
        int rc=mkdir_parents_at(rootfd, rel.substr(0,slash)); if(rc) return -rc;
    }
    int fd = openat(rootfd, rel.c_str(), O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC, mode & 0777);
    return fd;
}

struct Writer {
    rsx_stream *st=nullptr;
    Opts o;
    uint64_t entries=0, data_bytes=0, written_pt=0;
    int write_file_body(int fd, uint64_t size, bool compress){
        uint8_t eflags = compress ? 1 : 0;
        uint8_t h[9]; h[0]=eflags; be64(h+1,size);
        int rc=rsx_stream_write(st,h,9); if(rc) return rc;
        std::vector<uint8_t> buf(BLK), cbuf(rsx::lz_bound(BLK));
        uint64_t left=size;
        while(left){
            if(cancelled(o)) return RSX_E_CANCELLED;
            size_t want = left>BLK?BLK:(size_t)left;
            size_t got=0; while(got<want){ ssize_t k=read(fd,buf.data()+got,want-got); if(k<0){ if(errno==EINTR) continue; return RSX_E_IO; } if(k==0) break; got+=(size_t)k; }
            if(got!=want) return RSX_E_IO;
            left-=got; data_bytes+=got;
            if(compress){
                size_t cl = rsx::lz_compress(buf.data(),got,cbuf.data(),cbuf.size());
                uint8_t bh[6]; be24(bh,(uint32_t)got);
                if(cl && cl+6 < got){ be24(bh+3,(uint32_t)cl); rc=rsx_stream_write(st,bh,6); if(rc) return rc;
                    rc=rsx_stream_write(st,cbuf.data(),cl); if(rc) return rc; }
                else { be24(bh+3,0); rc=rsx_stream_write(st,bh,6); if(rc) return rc;
                    rc=rsx_stream_write(st,buf.data(),got); if(rc) return rc; }
            } else {
                rc=rsx_stream_write(st,buf.data(),got); if(rc) return rc;
            }
            written_pt += got;
            if(o.progress) o.progress(written_pt, 0, o.progress_ud);
        }
        rsx::wipe(buf.data(),buf.size()); rsx::wipe(cbuf.data(),cbuf.size());
        return RSX_OK;
    }
    int add_path(const std::string &src_abs, const std::string &arc_path){
        if(cancelled(o)) return RSX_E_CANCELLED;
        if(entries >= o.max_entries) return RSX_E_LIMIT;
        struct stat st;
        if(lstat(src_abs.c_str(),&st)!=0) return RSX_E_IO;
        if(S_ISDIR(st.st_mode)){
            /* The archive root (empty path) is not stored as an entry; only its children are.
             * Nested directories ARE stored so empty dirs round-trip. */
            if(!arc_path.empty()){
                int rc=w_hdr(st_s(),'D',arc_path,(uint32_t)(st.st_mode&07777),(uint64_t)st.st_mtime); if(rc) return rc;
                entries++;
            }
            DIR *d=opendir(src_abs.c_str()); if(!d) return RSX_E_IO;
            struct dirent *e; int rc2=RSX_OK;
            while((e=readdir(d))){
                if(!strcmp(e->d_name,".")||!strcmp(e->d_name,"..")) continue;
                std::string child=src_abs+"/"+e->d_name, ap=arc_path.empty()? e->d_name : arc_path+"/"+e->d_name;
                rc2=add_path(child,ap); if(rc2) break;
            }
            closedir(d); return rc2;
        }
        if(S_ISLNK(st.st_mode)){
            char tgt[4096]; ssize_t n=readlink(src_abs.c_str(),tgt,sizeof tgt);
            if(n<0||n==(ssize_t)sizeof tgt) return RSX_E_IO;
            int rc=w_hdr(st_s(),'L',arc_path,(uint32_t)(st.st_mode&07777),(uint64_t)st.st_mtime); if(rc) return rc;
            uint8_t tl[2]; be16(tl,(uint16_t)n); rc=rsx_stream_write(st_s(),tl,2); if(rc) return rc;
            rc=rsx_stream_write(st_s(),(const uint8_t*)tgt,(size_t)n); if(rc) return rc;
            entries++; return RSX_OK;
        }
        if(!S_ISREG(st.st_mode)) return RSX_E_FORMAT;                  /* refuse devices/sockets/fifos */
        if((uint64_t)st.st_size > o.max_bytes - data_bytes) return RSX_E_LIMIT;
        int rc=w_hdr(st_s(),'F',arc_path,(uint32_t)(st.st_mode&07777),(uint64_t)st.st_mtime); if(rc) return rc;
        int fd=open(src_abs.c_str(),O_RDONLY|O_CLOEXEC|O_NOFOLLOW); if(fd<0) return RSX_E_IO;
        bool compress = (o.flags & RSX_ARCH_COMPRESS)!=0;
        /* skip compression for already-compressed extensions */
        static const char* skip[]={".jpg",".jpeg",".png",".gif",".webp",".mp4",".mkv",".zip",".gz",".xz",".7z",".bz2",".zst",".rsx",".kxai",nullptr};
        for(int i=0;skip[i];i++){ size_t L=strlen(skip[i]); if(arc_path.size()>=L && !strcasecmp(arc_path.c_str()+arc_path.size()-L,skip[i])){ compress=false; break; } }
        rc=write_file_body(fd,(uint64_t)st.st_size,compress);
        close(fd); if(rc) return rc;
        entries++; return RSX_OK;
    }
    rsx_stream *st_s(){ return st; }
};

int seal_begin(rsx_session *s, const char *out, const uint8_t *aad, size_t aad_len, const Opts &o, rsx_stream **out_st){
    std::vector<uint8_t> aa(AAD_PREFIX,AAD_PREFIX+5); if(aad_len) aa.insert(aa.end(),aad,aad+aad_len);
    int err=0; rsx_stream *st=rsx_stream_encrypt_open(s,out,aa.data(),aa.size(),&err);
    if(!st) return err;
    uint8_t hdr[8]={'R','S','X','A',1,(uint8_t)o.flags,0,0};
    int rc=rsx_stream_write(st,hdr,8); if(rc){ rsx_stream_abort(st); return rc; }
    *out_st=st; return RSX_OK;
}
int seal_finish(Writer &w, int band /* -1 = none */){
    uint8_t end[17]; end[0]='E'; be64(end+1,w.entries); be64(end+9,w.data_bytes);
    int rc=rsx_stream_write(w.st,end,17); if(rc) return rc;
    if(band>=0 && band<(int)RSX_BAND_COUNT){
        /* pad so the ciphertext lands on a size band. Approximate by padding the plaintext
         * to the band's inner framed size; we don't know the exact RSX3 overhead here, so
         * we pad the archive plaintext itself to BAND_PT[band] when it's still smaller.
         * For archives larger than the band, leave unpadded (caller should pick a bigger band). */
        (void)band; /* archive size banding is best-effort via w_pad of a caller-supplied amount; see rsx_archive_pad */
    }
    return rsx_stream_final(w.st);
}

} // anon

extern "C" {

int rsx_encrypt_folder(rsx_session *s, const char *src_dir, const char *out_path,
                       const uint8_t *aad, size_t aad_len, uint32_t flags,
                       rsx_progress_cb progress, void *progress_ud, const volatile int *cancel){
    if(!s||!src_dir||!out_path) return RSX_E_PARAM;
    struct stat st; if(lstat(src_dir,&st)!=0 || !S_ISDIR(st.st_mode)) return RSX_E_IO;
    Opts o; o.flags=(uint8_t)flags; o.progress=progress; o.progress_ud=progress_ud; o.cancel=cancel;
    Writer w; w.o=o;
    int rc=seal_begin(s,out_path,aad,aad_len,o,&w.st); if(rc) return rc;
    rc=w.add_path(src_dir,"");
    if(rc){ rsx_stream_abort(w.st); return rc; }
    return seal_finish(w, -1);
}

int rsx_encrypt_drive(rsx_session *s, const char *device_or_image, const char *out_path,
                      const uint8_t *aad, size_t aad_len, uint32_t flags,
                      rsx_progress_cb progress, void *progress_ud, const volatile int *cancel){
    if(!s||!device_or_image||!out_path) return RSX_E_PARAM;
    int fd=open(device_or_image,O_RDONLY|O_CLOEXEC); if(fd<0) return RSX_E_IO;
    struct stat st; if(fstat(fd,&st)!=0){ close(fd); return RSX_E_IO; }
    uint64_t size=0;
    if(S_ISREG(st.st_mode)) size=(uint64_t)st.st_size;
#if defined(__linux__)
    else if(S_ISBLK(st.st_mode)){ unsigned long long bytes=0; if(ioctl(fd,BLKGETSIZE64,&bytes)!=0){ close(fd); return RSX_E_IO; } size=bytes; }
#endif
    else { close(fd); return RSX_E_PARAM; }                               /* refuse char devices etc. */
    Opts o; o.flags=(uint8_t)flags; o.progress=progress; o.progress_ud=progress_ud; o.cancel=cancel;
    Writer w; w.o=o;
    int rc=seal_begin(s,out_path,aad,aad_len,o,&w.st); if(rc){ close(fd); return rc; }
    /* single 'R' entry named "image" */
    rc=w_hdr(w.st,'R',"image",0644,0); if(rc){ close(fd); rsx_stream_abort(w.st); return rc; }
    rc=w.write_file_body(fd,size,(flags&RSX_ARCH_COMPRESS)!=0);
    close(fd);
    if(rc){ rsx_stream_abort(w.st); return rc; }
    w.entries=1;
    return seal_finish(w,-1);
}


/* ---- D2: safe extract -------------------------------------------------- */
struct Reader {
    rsx_stream *st=nullptr;
    Opts o;
    int rootfd=-1; int destfd=-1;   /* A12: final dest, for early conflict detection */
    bool allow_links=false, allow_setuid=false, allow_devices=false, write_device=false;
    const char *confirm_device=nullptr;
    std::unordered_set<std::string> seen;   /* duplicate path detection (A16: O(1)) */
    bool drive_mode=false, linked_image=false; uint64_t r_count=0;   /* A13: drive accepts exactly one R then E */
    uint64_t entries=0, data_bytes=0, compressed_in=0;
    int read_exact(uint8_t *p, size_t n){
        size_t got=0;
        while(got<n){
            if(cancelled(o)) return RSX_E_CANCELLED;
            size_t g=0; int rc=rsx_stream_read(st,p+got,n-got,&g); if(rc) return rc;
            if(g==0) return RSX_E_FORMAT;
            got+=g;
        }
        return RSX_OK;
    }
    int discard(uint64_t n){
        std::vector<uint8_t> buf(65536);
        while(n){ size_t k=n>buf.size()?buf.size():(size_t)n; int rc=read_exact(buf.data(),k); if(rc) return rc; n-=k; }
        return RSX_OK;
    }
    int copy_file_body(int outfd, uint64_t size, bool compressed){
        if(!compressed){
            std::vector<uint8_t> buf(BLK);
            uint64_t left=size;
            while(left){
                if(cancelled(o)) return RSX_E_CANCELLED;
                size_t want=left>BLK?BLK:(size_t)left;
                int rc=read_exact(buf.data(),want); if(rc) return rc;
                size_t w=0; while(w<want){ ssize_t k=write(outfd,buf.data()+w,want-w); if(k<0){ if(errno==EINTR) continue; return RSX_E_IO; } w+=(size_t)k; }
                left-=want; data_bytes+=want;
                if(o.progress) o.progress(data_bytes,0,o.progress_ud);
            }
            rsx::wipe(buf.data(),buf.size());
            return RSX_OK;
        }
        /* compressed: blocks until raw sum == size; enforce decompression ratio */
        uint64_t raw_sum=0; compressed_in=0;
        std::vector<uint8_t> cbuf(rsx::lz_bound(BLK)+6), rbuf(BLK);
        while(raw_sum < size){
            if(cancelled(o)) return RSX_E_CANCELLED;
            uint8_t bh[6]; int rc=read_exact(bh,6); if(rc) return rc;
            uint32_t rl=rd24(bh), cl=rd24(bh+3);
            if(rl==0 || rl>BLK || raw_sum+rl>size) return RSX_E_FORMAT;
            if(cl==0){ /* stored */
                int r=read_exact(rbuf.data(),rl); if(r) return r;
                compressed_in += rl;
            } else {
                if(cl>cbuf.size()) return RSX_E_FORMAT;
                int r=read_exact(cbuf.data(),cl); if(r) return r;
                compressed_in += cl;
                /* Bomb check: only when output is already large AND the ratio is extreme.
             * Tiny inputs that compress 1000:1 (e.g. a block of zeros) are fine. */
                if(raw_sum+rl > 1024ull*1024 && compressed_in &&
                   raw_sum+rl > compressed_in * o.max_ratio) return RSX_E_LIMIT;
                if(rsx::lz_decompress(cbuf.data(),cl,rbuf.data(),rl)!=0) return RSX_E_FORMAT;
            }
            size_t w=0; while(w<rl){ ssize_t k=write(outfd,rbuf.data()+w,rl-w); if(k<0){ if(errno==EINTR) continue; return RSX_E_IO; } w+=(size_t)k; }
            raw_sum+=rl; data_bytes+=rl;
            if(o.progress) o.progress(data_bytes,0,o.progress_ud);
        }
        if(raw_sum!=size) return RSX_E_FORMAT;
        rsx::wipe(cbuf.data(),cbuf.size()); rsx::wipe(rbuf.data(),rbuf.size());
        return RSX_OK;
    }
    int extract_one(){
        uint8_t type; int rc=read_exact(&type,1); if(rc) return rc;
        if(type=='E'){
            uint8_t t[16]; rc=read_exact(t,16); if(rc) return rc;
            if(rd64(t)!=entries || rd64(t+8)!=data_bytes) return RSX_E_FORMAT;
            if(drive_mode && r_count!=1) return RSX_E_FORMAT;
            /* A18b: nothing may follow E */
            uint8_t extra; size_t g=0; int r2=rsx_stream_read(st,&extra,1,&g); if(r2) return r2;
            if(g) return RSX_E_FORMAT;
            return 1; /* done */
        }
        if(type=='P'){
            uint8_t t[8]; rc=read_exact(t,8); if(rc) return rc;
            uint64_t L=rd64(t);
            if(L > o.max_bytes) return RSX_E_LIMIT;      /* A14: bound pad length */
            return discard(L);
        }
        if(type!='D' && type!='F' && type!='L' && type!='R') return RSX_E_FORMAT;
        if(drive_mode && type!='R') return RSX_E_FORMAT;   /* A13: reject F/D/L before creating anything */
        if(type=='R' && ++r_count>1) return RSX_E_FORMAT;
        uint8_t h[2+4+8]; rc=read_exact(h,sizeof h); if(rc) return rc;
        uint16_t plen=rd16(h); uint32_t mode=rd32(h+2); uint64_t mtime=rd64(h+6); (void)mtime;
        if(plen>4096) return RSX_E_FORMAT;
        std::string raw(plen,'\0'); if(plen){ rc=read_exact((uint8_t*)&raw[0],plen); if(rc) return rc; }
        std::string path;
        if(type!='R'){ rc=sanitize(raw.c_str(),&path); if(rc) return rc; }
        else { path = "image"; }   /* raw drive image always lands as a single file named "image" unless writing to a device */
        if(destfd>=0 && type!='D'){ struct stat xs; if(fstatat(destfd,path.c_str(),&xs,AT_SYMLINK_NOFOLLOW)==0) return RSX_E_EXISTS; }
        /* depth */
        size_t depth=1; for(char c: path) if(c=='/') depth++;
        if(depth > o.max_depth) return RSX_E_LIMIT;
        if(entries >= o.max_entries) return RSX_E_LIMIT;
        if(!seen.insert(path).second) return RSX_E_FORMAT;             /* duplicate */
        if(!allow_setuid) mode &= ~(uint32_t)(S_ISUID|S_ISGID|S_ISVTX);
        mode &= 07777;
        if(type=='D'){
            rc=mkdir_parents_at(rootfd, path); if(rc) return rc;
            entries++; return RSX_OK;
        }
        if(type=='L'){
            uint8_t tl[2]; rc=read_exact(tl,2); if(rc) return rc;
            uint16_t tlen=rd16(tl); if(tlen>4096) return RSX_E_FORMAT;
            std::string tgt(tlen,'\0'); if(tlen){ rc=read_exact((uint8_t*)&tgt[0],tlen); if(rc) return rc; }
            if(!allow_links) return RSX_E_FORMAT;                       /* default: refuse symlinks */
            if(tgt.empty()||tgt[0]=='/'||tgt.find("..")!=std::string::npos) return RSX_E_FORMAT;
            size_t slash=path.find_last_of('/');
            if(slash!=std::string::npos){ rc=mkdir_parents_at(rootfd,path.substr(0,slash)); if(rc) return rc; }
            if(symlinkat(tgt.c_str(), rootfd, path.c_str())!=0) return RSX_E_IO;
            entries++; return RSX_OK;
        }
        /* F or R */
        uint8_t meta[9]; rc=read_exact(meta,9); if(rc) return rc;
        bool compressed = meta[0]&1; uint64_t size=rd64(meta+1);
        if(size > o.max_bytes - data_bytes) return RSX_E_LIMIT;
        if(type=='R' && write_device){
            if(!confirm_device || !*confirm_device) return RSX_E_PARAM;
            /* writing to a block device: open the named device O_WRONLY, confirm name matches */
            int dfd=open(confirm_device, O_WRONLY|O_CLOEXEC);
            if(dfd<0) return RSX_E_IO;
            struct stat st; if(fstat(dfd,&st)!=0 || !S_ISBLK(st.st_mode)){ close(dfd); return RSX_E_PARAM; }
            rc=copy_file_body(dfd,size,compressed); close(dfd); if(rc) return rc;
            entries++; return RSX_OK;
        }
        /* file (or raw image as a file) via O_TMPFILE then linkat, so a crash leaves nothing */
        size_t slash=path.find_last_of('/');
        if(slash!=std::string::npos){ rc=mkdir_parents_at(rootfd,path.substr(0,slash)); if(rc) return rc; }
#if defined(__linux__) && defined(O_TMPFILE)
        int tfd=openat(rootfd, (slash==std::string::npos?".":path.substr(0,slash).c_str()),
                       O_TMPFILE|O_WRONLY|O_CLOEXEC, mode?mode:0600);
#else
        int tfd=-1;
#endif
        std::string partial = path + ".partial";
        if(tfd<0){
            /* fallback: .partial under root with O_EXCL|O_NOFOLLOW */
            tfd=openat(rootfd, partial.c_str(), O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC, mode?mode:0600);
            if(tfd<0) return RSX_E_IO;
            rc=copy_file_body(tfd,size,compressed);
            if(!rc && fchmod(tfd, mode?mode:0600)!=0) rc=RSX_E_IO;   /* A05b: keep setuid bits when allowed */
            if(rc){ ftruncate(tfd,0); close(tfd); unlinkat(rootfd,partial.c_str(),0); return rc; }
            if(fsync(tfd)!=0){ close(tfd); unlinkat(rootfd,partial.c_str(),0); return RSX_E_IO; }
            close(tfd);
            { int r2=rename_noreplace_at(rootfd,partial.c_str(),rootfd,path.c_str()); if(r2){ unlinkat(rootfd,partial.c_str(),0); return r2; } }
        } else {
            rc=copy_file_body(tfd,size,compressed);
            if(!rc && fchmod(tfd, mode?mode:0600)!=0) rc=RSX_E_IO;   /* A05b */
            if(rc){ close(tfd); return rc; }
            if(fsync(tfd)!=0){ close(tfd); return RSX_E_IO; }
            char proc[64]; snprintf(proc,sizeof proc,"/proc/self/fd/%d",tfd);
            if(linkat(AT_FDCWD,proc,rootfd,path.c_str(),AT_SYMLINK_FOLLOW)!=0){ close(tfd); return errno==EEXIST?RSX_E_EXISTS:RSX_E_IO; }
            close(tfd);
        }
        if(type=='R') linked_image=true;
        entries++; return RSX_OK;
    }
};

int open_archive(rsx_session *s, const char *in_path, const uint8_t *aad, size_t aad_len, rsx_stream **out){
    if((aad_len&&!aad) || aad_len>RSX_MAX_AAD_LEN-5) return RSX_E_PARAM;   /* F01 */
    std::vector<uint8_t> aa(AAD_PREFIX,AAD_PREFIX+5); if(aad_len) aa.insert(aa.end(),aad,aad+aad_len);
    int err=0; rsx_stream *st=rsx_stream_decrypt_open(s,in_path,aa.data(),aa.size(),&err);
    if(!st) return err;
    uint8_t hdr[8]; size_t got=0;
    /* read the 8-byte archive header through the decrypt stream */
    while(got<8){ size_t g=0; int rc=rsx_stream_read(st,hdr+got,8-got,&g); if(rc){ rsx_stream_abort(st); return rc; } if(!g){ rsx_stream_abort(st); return RSX_E_FORMAT; } got+=g; }
    if(memcmp(hdr,"RSXA",4)!=0 || hdr[4]!=1){ rsx_stream_abort(st); return RSX_E_FORMAT; }
    *out=st; return RSX_OK;
}

static int publish(int sfd, int dfd, const std::string &rel,
                   std::vector<std::pair<std::string,std::string>> &moved){
    int s2 = rel.empty()? dup(sfd) : openat(sfd, rel.c_str(), O_RDONLY|O_DIRECTORY|O_NOFOLLOW|O_CLOEXEC);
    if(s2<0) return RSX_E_IO;
    DIR *dd=fdopendir(s2); if(!dd){ close(s2); return RSX_E_IO; }
    std::vector<std::string> names;
    while(struct dirent *e=readdir(dd)) if(strcmp(e->d_name,".")&&strcmp(e->d_name,"..")) names.push_back(e->d_name);
    closedir(dd);
    for(auto &n: names){
        std::string p = rel.empty()? n : rel+"/"+n;
        struct stat ss, ds;
        if(fstatat(sfd,p.c_str(),&ss,AT_SYMLINK_NOFOLLOW)!=0) return RSX_E_IO;
        if(fstatat(dfd,p.c_str(),&ds,AT_SYMLINK_NOFOLLOW)==0){
            if(S_ISDIR(ss.st_mode) && S_ISDIR(ds.st_mode)){ int rc=publish(sfd,dfd,p,moved); if(rc) return rc; continue; }
            return RSX_E_EXISTS;
        }
        { int r2=rename_noreplace_at(sfd,p.c_str(), dfd,p.c_str()); if(r2) return r2; }
        moved.emplace_back(rel,n);
    }
    return RSX_OK;
}

static int rm_cb(const char *p, const struct stat *, int, struct FTW *){ return remove(p); }
static void rm_tree(const std::string &p){ nftw(p.c_str(), rm_cb, 16, FTW_DEPTH|FTW_PHYS); }

int rsx_decrypt_folder(rsx_session *s, const char *archive_path, const char *dest_dir,
                       const uint8_t *aad, size_t aad_len, uint32_t flags,
                       rsx_progress_cb progress, void *progress_ud, const volatile int *cancel){
    if(!s||!archive_path||!dest_dir) return RSX_E_PARAM;
    /* destination must exist as a real directory (not a symlink) */
    int destfd=open(dest_dir, O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW);
    if(destfd<0) return RSX_E_IO;
    /* A12: extract into a private temp dir beside dest; publish only on full success. */
    std::string d=dest_dir; while(d.size()>1 && d.back()=='/') d.pop_back();
    size_t sl=d.find_last_of('/');
    std::string parent = sl==std::string::npos ? "." : (sl==0 ? "/" : d.substr(0,sl));
    std::string base = sl==std::string::npos ? d : d.substr(sl+1);
    std::string tmpl = parent + "/." + base + ".rsx-extract-XXXXXX";
    std::vector<char> tb(tmpl.begin(), tmpl.end()); tb.push_back(0);
    if(!mkdtemp(tb.data())){ close(destfd); return RSX_E_IO; }
    std::string tmp=tb.data();
    int rootfd=open(tmp.c_str(), O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW);
    if(rootfd<0){ rm_tree(tmp); close(destfd); return RSX_E_IO; }
    Reader r; r.o.flags=flags; r.o.progress=progress; r.o.progress_ud=progress_ud; r.o.cancel=cancel;
    r.rootfd=rootfd; r.destfd=destfd;
    r.allow_links   = (flags & RSX_ARCH_ALLOW_SYMLINKS)!=0;
    r.allow_setuid  = (flags & RSX_ARCH_ALLOW_SETUID)!=0;
    int rc=open_archive(s,archive_path,aad,aad_len,&r.st);
    if(!rc){
        for(;;){ rc=r.extract_one(); if(rc==1){ rc=RSX_OK; break; } if(rc) break; }
        if(rc) rsx_stream_abort(r.st);
        else rc=rsx_stream_final(r.st);   /* clean EOF after the authenticated stream */
    }
    /* publish: merge staged tree into dest. New names are renamed in with
     * RENAME_NOREPLACE; existing directories are descended. Roll back on error. */
    std::vector<std::pair<std::string,std::string>> moved;   /* (dir rel, name) */
    if(!rc) rc=publish(rootfd,destfd,"",moved);
    if(rc){ for(auto it=moved.rbegin(); it!=moved.rend(); ++it){
            std::string rel=it->first.empty()?it->second:it->first+"/"+it->second;
            rename_noreplace_at(destfd,rel.c_str(), rootfd,rel.c_str()); } }
    else fsync(destfd);
    close(rootfd); rm_tree(tmp); close(destfd);
    return rc;
}

int rsx_decrypt_drive(rsx_session *s, const char *archive_path, const char *dest_path,
                      const uint8_t *aad, size_t aad_len, uint32_t flags,
                      const char *confirm_device_name,
                      rsx_progress_cb progress, void *progress_ud, const volatile int *cancel){
    if(!s||!archive_path||!dest_path) return RSX_E_PARAM;
    bool to_device = (flags & RSX_ARCH_WRITE_DEVICE)!=0;
    if(to_device){
        if(!confirm_device_name || strcmp(confirm_device_name, dest_path)!=0) return RSX_E_PARAM;
    }
    if(!to_device){
        /* write the single image as a regular file via decrypt_folder into a temp dir layout:
         * we open the parent directory and extract the 'R' entry as "image", then rename. */
        std::string dest=dest_path;
        size_t slash=dest.find_last_of('/');
        std::string dir = slash==std::string::npos ? "." : dest.substr(0,slash);
        std::string name = slash==std::string::npos ? dest : dest.substr(slash+1);
        int rootfd=open(dir.c_str(), O_RDONLY|O_DIRECTORY|O_CLOEXEC|O_NOFOLLOW);
        if(rootfd<0) return RSX_E_IO;
        Reader r; r.o.progress=progress; r.o.progress_ud=progress_ud; r.o.cancel=cancel;
        r.rootfd=rootfd; r.write_device=false; r.drive_mode=true;
        int rc=open_archive(s,archive_path,aad,aad_len,&r.st);
        if(rc){ close(rootfd); return rc; }
        /* expect exactly one 'R' entry then 'E' */
        for(;;){ rc=r.extract_one(); if(rc==1){ rc=RSX_OK; break; } if(rc) break; }
        if(rc){ rsx_stream_abort(r.st); if(r.linked_image) unlinkat(rootfd,"image",0); close(rootfd); return rc; }
        int frc=rsx_stream_final(r.st);
        if(frc){ if(r.linked_image) unlinkat(rootfd,"image",0); close(rootfd); return frc; }
        /* rename image -> dest name (no-replace) */
        if(name!="image"){
            { int r2=rename_noreplace_at(rootfd,"image", rootfd,name.c_str()); if(r2){ unlinkat(rootfd,"image",0); close(rootfd); return r2; } }
        }
        close(rootfd); return RSX_OK;
    }
    /* write to a block device (explicit confirm required) */
    int rootfd=open(".", O_RDONLY|O_DIRECTORY|O_CLOEXEC);  /* unused; Reader writes via confirm_device */
    Reader r; r.o.progress=progress; r.o.progress_ud=progress_ud; r.o.cancel=cancel;
    r.rootfd=rootfd; r.write_device=true; r.confirm_device=dest_path; r.drive_mode=true;
    int rc=open_archive(s,archive_path,aad,aad_len,&r.st);
    if(rc){ close(rootfd); return rc; }
    for(;;){ rc=r.extract_one(); if(rc==1){ rc=RSX_OK; break; } if(rc) break; }
    if(rc){ rsx_stream_abort(r.st); close(rootfd); return rc; }
    int frc=rsx_stream_final(r.st); close(rootfd); return frc;
}

} // extern C

#endif /* !_WIN32 */
