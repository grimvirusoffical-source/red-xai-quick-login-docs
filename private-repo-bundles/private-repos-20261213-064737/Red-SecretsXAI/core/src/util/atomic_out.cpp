#include "atomic_out.hpp"
#include "rsx.h"
#include <cerrno>
#include <cstdlib>
#include <cstring>
#include <vector>
#include <cstdio>

#if defined(_WIN32)
#  ifndef WIN32_LEAN_AND_MEAN
#    define WIN32_LEAN_AND_MEAN
#  endif
#  include <windows.h>
#  include <io.h>
#  include <fcntl.h>
#  include <sys/stat.h>
#  include <direct.h>
#else
#  include <fcntl.h>
#  include <sys/stat.h>
#  include <sys/syscall.h>
#  include <unistd.h>
#endif

namespace rsx {
namespace {

#if defined(_WIN32)

std::string dir_of(const std::string &p){
    size_t k = p.find_last_of("/\\");
    return k == std::string::npos ? "." : (k == 0 ? p.substr(0, 1) : p.substr(0, k));
}

bool path_exists(const std::string &p){
    DWORD a = GetFileAttributesA(p.c_str());
    return a != INVALID_FILE_ATTRIBUTES;
}

bool is_regular_file(const std::string &p){
    DWORD a = GetFileAttributesA(p.c_str());
    if(a == INVALID_FILE_ATTRIBUTES) return false;
    if(a & (FILE_ATTRIBUTE_DIRECTORY | FILE_ATTRIBUTE_REPARSE_POINT)) return false;
    return true;
}

int rename_noreplace(const char *from, const char *to){
    /* MoveFileEx without REPLACE_EXISTING fails if target exists. */
    if(MoveFileExA(from, to, MOVEFILE_WRITE_THROUGH)) return 0;
    DWORD e = GetLastError();
    if(e == ERROR_ALREADY_EXISTS || e == ERROR_FILE_EXISTS) return RSX_E_EXISTS;
    return RSX_E_IO;
}

#else /* POSIX */

std::string dir_of(const std::string &p){
    size_t k=p.find_last_of('/'); return k==std::string::npos ? "." : (k==0 ? "/" : p.substr(0,k));
}
void fsync_dir(const std::string &p){
    int d=open(dir_of(p).c_str(), O_RDONLY|O_DIRECTORY|O_CLOEXEC); if(d>=0){ fsync(d); close(d); }
}
bool tmpfile_disabled(){
#ifdef RSX_TEST_HOOKS
    return getenv("RSX_TEST_NO_TMPFILE")!=nullptr;
#else
    return false;
#endif
}
int rename_noreplace(const char *from, const char *to){
#if defined(__linux__) && defined(SYS_renameat2)
    long r = syscall(SYS_renameat2, AT_FDCWD, from, AT_FDCWD, to, 1u /* RENAME_NOREPLACE */);
    if(r==0) return 0;
    if(errno==EEXIST) return RSX_E_EXISTS;
    if(errno!=ENOSYS && errno!=EINVAL && errno!=ENOTSUP) return RSX_E_IO;
#endif
    if(link(from,to)!=0) return errno==EEXIST ? RSX_E_EXISTS : RSX_E_IO;
    unlink(from);
    return 0;
}

#endif
} /* namespace */

#if defined(_WIN32)

int secure_remove(const std::string &path){
    if(!path_exists(path)) return RSX_OK;
    if(!is_regular_file(path)) return RSX_E_IO;
    int fd = _open(path.c_str(), _O_WRONLY | _O_BINARY);
    if(fd < 0) return RSX_E_IO;
    struct _stat64 fs;
    if(_fstat64(fd, &fs) != 0 || !S_ISREG(fs.st_mode)){ _close(fd); return RSX_E_IO; }
    std::vector<uint8_t> z(65536, 0);
    __int64 left = fs.st_size;
    while(left > 0){
        unsigned n = left > (__int64)z.size() ? (unsigned)z.size() : (unsigned)left;
        int w = _write(fd, z.data(), n);
        if(w <= 0) break;
        left -= w;
    }
    _commit(fd);
    _close(fd);
    if(!DeleteFileA(path.c_str())) return RSX_E_IO;
    return RSX_OK;
}

int atomic_out_open(AtomicOut *o, const std::string &final_path){
    o->fd = -1; o->anon = false; o->final_path = final_path; o->partial_path = final_path + ".partial";
    if(path_exists(final_path)) return RSX_E_EXISTS;
    if(path_exists(o->partial_path)){
        if(!is_regular_file(o->partial_path)) return RSX_E_IO;
        if(secure_remove(o->partial_path) != RSX_OK) return RSX_E_IO;
    }
    int fd = _open(o->partial_path.c_str(),
                   _O_WRONLY | _O_CREAT | _O_EXCL | _O_BINARY,
                   _S_IREAD | _S_IWRITE);
    if(fd < 0) return RSX_E_IO;
    o->fd = fd;
    return RSX_OK;
}

int atomic_out_commit(AtomicOut *o){
    if(o->fd < 0) return RSX_E_INTERNAL;
    if(_commit(o->fd) != 0){ atomic_out_abort(o); return RSX_E_IO; }
    _close(o->fd); o->fd = -1;
    int rc = rename_noreplace(o->partial_path.c_str(), o->final_path.c_str());
    if(rc) secure_remove(o->partial_path);
    return rc;
}

void atomic_out_abort(AtomicOut *o){
    if(o->fd >= 0){
        struct _stat64 fs;
        if(_fstat64(o->fd, &fs) == 0){
            std::vector<uint8_t> z(65536, 0);
            __int64 left = fs.st_size;
            _lseeki64(o->fd, 0, SEEK_SET);
            while(left > 0){
                unsigned n = left > (__int64)z.size() ? (unsigned)z.size() : (unsigned)left;
                int w = _write(o->fd, z.data(), n);
                if(w <= 0) break;
                left -= w;
            }
            _commit(o->fd);
        }
        _close(o->fd); o->fd = -1;
        DeleteFileA(o->partial_path.c_str());
    }
}

#else /* POSIX */

int secure_remove(const std::string &path){
    struct stat sb;
    if(lstat(path.c_str(), &sb)!=0) return errno==ENOENT ? RSX_OK : RSX_E_IO;
    if(!S_ISREG(sb.st_mode)) return RSX_E_IO;           /* symlink/dir/fifo: refuse */
    int fd = open(path.c_str(), O_WRONLY|O_NOFOLLOW|O_CLOEXEC);
    if(fd<0) return RSX_E_IO;
    struct stat fs; if(fstat(fd,&fs)!=0 || fs.st_ino!=sb.st_ino || !S_ISREG(fs.st_mode)){ close(fd); return RSX_E_IO; }
    std::vector<uint8_t> z(65536,0); off_t left=fs.st_size;
    while(left>0){ size_t n = left>(off_t)z.size()? z.size() : (size_t)left;
        ssize_t w=write(fd,z.data(),n); if(w<=0){ if(errno==EINTR) continue; break; } left-=w; }
    fsync(fd); close(fd);
    if(unlink(path.c_str())!=0) return RSX_E_IO;
    fsync_dir(path);
    return RSX_OK;
}

int atomic_out_open(AtomicOut *o, const std::string &final_path){
    o->fd=-1; o->anon=false; o->final_path=final_path; o->partial_path=final_path+".partial";
    struct stat sb;
    if(lstat(final_path.c_str(), &sb)==0) return RSX_E_EXISTS;   /* never replace */
#if defined(__linux__) && defined(O_TMPFILE)
    if(!tmpfile_disabled()){
        int fd = open(dir_of(final_path).c_str(), O_TMPFILE|O_WRONLY|O_CLOEXEC, 0600);
        if(fd>=0){ o->fd=fd; o->anon=true; return RSX_OK; }
        if(errno!=EOPNOTSUPP && errno!=EISDIR && errno!=EINVAL && errno!=ENOENT) return RSX_E_IO;
    }
#endif
    /* fallback: clean up a stale .partial left by a crash, refuse anything odd */
    if(lstat(o->partial_path.c_str(), &sb)==0){
        if(!S_ISREG(sb.st_mode)) return RSX_E_IO;               /* symlink etc. refused */
        if(secure_remove(o->partial_path)!=RSX_OK) return RSX_E_IO;
    }
    int fd = open(o->partial_path.c_str(), O_WRONLY|O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC, 0600);
    if(fd<0) return RSX_E_IO;
    o->fd=fd;
    return RSX_OK;
}

int atomic_out_commit(AtomicOut *o){
    if(o->fd<0) return RSX_E_INTERNAL;
    if(fsync(o->fd)!=0){ atomic_out_abort(o); return RSX_E_IO; }
    int rc=RSX_OK;
    if(o->anon){
        char proc[64]; snprintf(proc,sizeof proc,"/proc/self/fd/%d",o->fd);
        if(linkat(AT_FDCWD, proc, AT_FDCWD, o->final_path.c_str(), AT_SYMLINK_FOLLOW)!=0)
            rc = errno==EEXIST ? RSX_E_EXISTS : RSX_E_IO;
        close(o->fd); o->fd=-1;
    } else {
        close(o->fd); o->fd=-1;
        rc = rename_noreplace(o->partial_path.c_str(), o->final_path.c_str());
        if(rc) secure_remove(o->partial_path);
    }
    if(rc==RSX_OK) fsync_dir(o->final_path);
    return rc;
}

void atomic_out_abort(AtomicOut *o){
    if(o->fd>=0){
        if(!o->anon){ /* zero what we wrote before unlinking */
            struct stat fs; if(fstat(o->fd,&fs)==0){ std::vector<uint8_t> z(65536,0); off_t left=fs.st_size;
                lseek(o->fd,0,SEEK_SET);
                while(left>0){ size_t n= left>(off_t)z.size()? z.size():(size_t)left; ssize_t w=write(o->fd,z.data(),n); if(w<=0) break; left-=w; }
                fsync(o->fd); }
        }
        close(o->fd); o->fd=-1;
        if(!o->anon) unlink(o->partial_path.c_str());
    }
}

#endif /* _WIN32 */
} /* namespace rsx */
