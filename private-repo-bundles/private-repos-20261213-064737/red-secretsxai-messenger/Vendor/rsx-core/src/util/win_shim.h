#ifdef _WIN32
#ifndef RSX_WIN_SHIM_H
#define RSX_WIN_SHIM_H
#include <io.h>
#include <fcntl.h>
#include <sys/stat.h>
#ifndef O_CLOEXEC
#define O_CLOEXEC 0
#endif
#ifndef O_NOFOLLOW
#define O_NOFOLLOW 0
#endif
#ifndef O_DIRECTORY
#define O_DIRECTORY 0
#endif
#ifndef O_RDONLY
#define O_RDONLY _O_RDONLY
#endif
#ifndef O_WRONLY
#define O_WRONLY _O_WRONLY
#endif
#ifndef O_CREAT
#define O_CREAT _O_CREAT
#endif
#ifndef O_EXCL
#define O_EXCL _O_EXCL
#endif
#ifndef O_BINARY
#define O_BINARY _O_BINARY
#endif
/* POSIX names (mingw already provides many; keep unlink/open aliases light) */
#ifndef unlink
#define unlink _unlink
#endif
#ifdef _MSC_VER
#define fsync _commit
#else
/* mingw */
static inline int rsx_fsync(int fd) { return _commit(fd); }
#ifndef fsync
#define fsync rsx_fsync
#endif
#endif
#ifndef S_ISREG
#  define S_ISREG(m) (((m) & _S_IFMT) == _S_IFREG)
#endif
#endif /* RSX_WIN_SHIM_H */
#endif /* _WIN32 */
