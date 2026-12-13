#pragma once
#include <string>
namespace rsx {
/* Round 4c: crash-safe, no-replace output files.
 * Preferred: O_TMPFILE in the target directory (anonymous; vanishes on crash/SIGKILL),
 * linkat()'d to the final name only on commit. Fallback (no O_TMPFILE): "<final>.partial"
 * opened O_CREAT|O_EXCL|O_NOFOLLOW|O_CLOEXEC 0600; a stale regular .partial from a
 * crashed run is overwritten with zeros, fsync'd and unlinked first; a symlink or
 * non-regular .partial is refused. Commit never replaces an existing target
 * (linkat EEXIST / renameat2 RENAME_NOREPLACE / link()+unlink()). */
struct AtomicOut {
    int fd = -1;
    bool anon = false;          /* true: O_TMPFILE */
    std::string final_path, partial_path;
};
int  atomic_out_open(AtomicOut *o, const std::string &final_path);   /* RSX_* */
int  atomic_out_commit(AtomicOut *o);                                /* fsync + publish */
void atomic_out_abort(AtomicOut *o);                                 /* wipe+remove */
int  secure_remove(const std::string &path);                         /* regular files only */
}
