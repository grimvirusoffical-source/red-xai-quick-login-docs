//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// lockServiceUser is the account the systemd unit runs serve as (User=racore). Root accepts a lock file it
// owns (QA L-d): that is the file serve made. Tests replace it.
var lockServiceUser = "racore"

// lockHookAfterFlock runs between taking the flock and re-checking the path (tests only: relock on replace).
var lockHookAfterFlock func()

// takeLock holds an exclusive advisory lock on path for the life of the process (QA L3, D2, L-c, L-d). `serve`
// holds it while it runs; the offline commands that change data refuse to run while it is held.
//
// The file is opened read-only (flock works on any descriptor), so a lock file made by the other side (root's
// offline commands or the racore service) is used as it is. It is created only when missing, with O_EXCL and
// mode 0644 whatever the umask, never with O_CREAT on an existing file, so fs.protected_regular never applies.
//
// Only a regular file is used: the path is Lstat-ed first (a FIFO, socket, device, directory or symlink is
// refused, never opened), and it is opened with O_NONBLOCK|O_NOFOLLOW so even a FIFO swapped in between cannot
// make the open hang; the descriptor must then be the same regular file the Lstat saw. It must not be writable
// by group or others, and it must be owned by root or this user (root also accepts the service user's file),
// so no other local user's file is ever trusted. After locking, the path must still name the locked file; a
// lock file replaced in between is re-locked.
func takeLock(path, who string) (*os.File, error) {
	for try := 0; try < 4; try++ {
		f, err := openLockFile(path)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", who, err)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			f.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, fmt.Errorf("%s: %s is locked: ra-core serve (or another offline command) is running on this store; stop it first (systemctl stop ra-core), then start it again afterwards", who, path)
			}
			return nil, fmt.Errorf("%s: lock %s: %w", who, path, err)
		}
		if lockHookAfterFlock != nil {
			lockHookAfterFlock()
		}
		a, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		b, err := os.Lstat(path)
		if err == nil && os.SameFile(a, b) {
			return f, nil
		}
		f.Close()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		// replaced while we locked it: lock the file that is there now
	}
	return nil, fmt.Errorf("%s: lock %s keeps being replaced", who, path)
}

func openLockFile(p string) (*os.File, error) {
	for try := 0; try < 4; try++ {
		before, err := os.Lstat(p)
		if err == nil {
			if !before.Mode().IsRegular() {
				return nil, notRegular(p, before.Mode())
			}
			f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
			if errors.Is(err, os.ErrNotExist) {
				continue // removed in between
			}
			if err != nil {
				return nil, lockOpenErr(p, err)
			}
			return checkLockFile(f, p, before)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, lockOpenErr(p, err)
		}
		f, err := os.OpenFile(p, os.O_RDONLY|os.O_CREATE|os.O_EXCL|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0o644)
		if err == nil {
			if err := f.Chmod(0o644); err != nil { // whatever the umask
				f.Close()
				return nil, err
			}
			return checkLockFile(f, p, nil)
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, lockOpenErr(p, err)
		}
		// made by someone else just now: check and open theirs
	}
	return nil, fmt.Errorf("lock file %s: could not open or create it", p)
}

func notRegular(p string, m os.FileMode) error {
	return fmt.Errorf("lock file %s is not a regular file (%v); remove it while nothing runs", p, m.Type())
}

// checkLockFile: the descriptor is a regular file (the same one the Lstat saw, when given), the path is still
// not a symlink, nobody but the owner can write it, and the owner is trusted.
func checkLockFile(f *os.File, p string, before os.FileInfo) (*os.File, error) {
	fail := func(err error) (*os.File, error) { f.Close(); return nil, err }
	fi, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	if !fi.Mode().IsRegular() {
		return fail(notRegular(p, fi.Mode()))
	}
	if before != nil && !os.SameFile(before, fi) {
		return fail(fmt.Errorf("lock file %s changed while it was opened; try again", p))
	}
	if now, err := os.Lstat(p); err != nil || now.Mode()&os.ModeSymlink != 0 || !os.SameFile(now, fi) {
		return fail(fmt.Errorf("lock file %s changed while it was opened; try again", p))
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fail(fmt.Errorf("lock file %s must not be writable by group or others (mode %v); remove it while nothing runs", p, fi.Mode().Perm()))
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fail(fmt.Errorf("lock file %s: no owner information", p))
	}
	if !trustedLockOwner(int(st.Uid)) {
		return fail(fmt.Errorf("lock file %s is owned by uid %d, not by root or this user (uid %d); remove it while nothing runs", p, st.Uid, os.Geteuid()))
	}
	return f, nil
}

// trustedLockOwner: root, this user, or (for root) the service user named in the unit.
func trustedLockOwner(uid int) bool {
	euid := os.Geteuid()
	if uid == 0 || uid == euid {
		return true
	}
	if euid != 0 || lockServiceUser == "" {
		return false
	}
	u, err := user.Lookup(lockServiceUser)
	if err != nil {
		return false
	}
	su, err := strconv.Atoi(u.Uid)
	return err == nil && su == uid
}

func lockOpenErr(p string, err error) error {
	if errors.Is(err, syscall.EROFS) || errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("lock file %s: %w (the lock directory must be writable for this user: the systemd unit needs ReadWritePaths=/run/lock)", p, err)
	}
	return fmt.Errorf("lock file %s: %w", p, err)
}

// ensureLockDir makes the lock directory (mode 1777, as systemd's tmpfiles makes /run/lock) when it is missing
// and this process may create it.
func ensureLockDir(dir string) error {
	fi, err := os.Stat(dir)
	if err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("lock directory %s is missing and cannot be made: %w", dir, err)
	}
	return os.Chmod(dir, os.ModeSticky|0o777)
}

// rootOwned: p is not a symlink, is owned by root and is not writable by group or others.
func rootOwned(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", p)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 {
		return fmt.Errorf("%s must be owned by root", p)
	}
	if fi.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s must not be writable by group or others", p)
	}
	return nil
}
