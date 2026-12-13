//go:build !windows

package main

import (
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestStoreLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ra-core.lock")
	a, err := takeLock(p, "serve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(p, "dev-provision"); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("second lock: %v", err)
	}
	a.Close()
	b, err := takeLock(p, "dev-provision")
	if err != nil {
		t.Fatal(err)
	}
	b.Close()
	if (&common{}).needServerAllowlist("x") == nil {
		t.Fatal("offline owner change as non-root or without the root-owned allowlist")
	}
	if (&common{ownerAllow: "/tmp/mine"}).needServerAllowlist("x") == nil {
		t.Fatal("caller-chosen allowlist accepted")
	}
	if rootOwned(t.TempDir()) == nil && os.Geteuid() != 0 {
		t.Fatal("a non-root directory passed as root-owned")
	}
	if rootOwned("/") != nil {
		t.Fatal("/ should be root-owned")
	}
}

// QA D2: 0644 whatever the umask; a lock file this user cannot write (made by root's offline command, or by
// the racore service) is locked through a read-only descriptor; a read-only directory that lacks the file
// gives an error naming the unit setting.
func TestStoreLockReadOnlyFileAndDir(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "s.lock")
	old := syscall.Umask(0o077)
	f, err := takeLock(p, "serve")
	syscall.Umask(old)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	f.Close()
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatal(err)
	}
	f, err = takeLock(p, "serve")
	if err != nil {
		t.Fatal("read-only lock file:", err)
	}
	if _, err := takeLock(p, "owner-create"); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("second holder: %v", err)
	}
	f.Close()
	if os.Geteuid() == 0 {
		return
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0o755)
	g, err := takeLock(p, "serve")
	if err != nil {
		t.Fatal("existing file in a read-only dir:", err)
	}
	g.Close()
	if _, err := takeLock(filepath.Join(dir, "missing.lock"), "serve"); err == nil || !strings.Contains(err.Error(), "ReadWritePaths=/run/lock") {
		t.Fatalf("missing file in a read-only dir: %v", err)
	}
}

func TestStoreLockRefusesWritableOrOdd(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "gw.lock")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0o666); err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(p, "serve"); err == nil {
		t.Fatal("a group/other-writable lock file was used")
	}
	l := filepath.Join(dir, "link.lock")
	if err := os.Symlink(filepath.Join(dir, "elsewhere"), l); err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(l, "serve"); err == nil {
		t.Fatal("a symlinked lock file was followed")
	}
	if _, err := os.Lstat(filepath.Join(dir, "elsewhere")); err == nil {
		t.Fatal("the symlink target was created")
	}
}

func TestEnsureLockDirMakesSticky(t *testing.T) {
	d := filepath.Join(t.TempDir(), "lock")
	if err := ensureLockDir(d); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(d); err != nil || fi.Mode()&os.ModeSticky == 0 || fi.Mode().Perm() != 0o777 {
		t.Fatalf("%v %v", fi, err)
	}
}

// QA L-c: a FIFO (or socket, directory) at the lock path is refused at once, never opened, so nothing hangs.
func TestStoreLockFIFORefusedWithoutHanging(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "fifo.lock")
	if err := syscall.Mkfifo(p, 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := takeLock(p, "serve"); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("fifo: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("takeLock hangs on a FIFO")
	}
	// Even opened directly (a FIFO swapped in after the Lstat), O_NONBLOCK keeps the open from blocking and the
	// fstat check refuses it.
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkLockFile(f, p, nil); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("fifo fd: %v", err)
	}
	s := filepath.Join(dir, "sock.lock")
	l, err := net.Listen("unix", s)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := takeLock(s, "serve"); err == nil {
		t.Fatal("a socket was used as the lock file")
	}
}

// QA L-d: only a lock file owned by root or this user is trusted (root also trusts the service user's).
func TestStoreLockOwnerMustBeTrusted(t *testing.T) {
	if !trustedLockOwner(os.Geteuid()) || !trustedLockOwner(0) {
		t.Fatal("own and root files must be trusted")
	}
	other := 65534
	if os.Geteuid() == other {
		other = 65533
	}
	old := lockServiceUser
	defer func() { lockServiceUser = old }()
	lockServiceUser = "no-such-user-xyz"
	if trustedLockOwner(other) {
		t.Fatalf("uid %d trusted", other)
	}
	if os.Geteuid() != 0 {
		return
	}
	// As root: a file owned by another uid is refused, unless that uid is the unit's service user.
	p := filepath.Join(t.TempDir(), "foreign.lock")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(p, 65534, 65534); err != nil {
		t.Fatal(err)
	}
	if _, err := takeLock(p, "serve"); err == nil || !strings.Contains(err.Error(), "owned by uid 65534") {
		t.Fatalf("foreign owner: %v", err)
	}
	if u, err := user.LookupId("65534"); err == nil {
		lockServiceUser = u.Username
		f, err := takeLock(p, "serve")
		if err != nil {
			t.Fatal("service user's file refused:", err)
		}
		f.Close()
	}
}

// Relock on replace: a lock file replaced between the flock and the path re-check is dropped and the file
// that is there now is locked; one that keeps being replaced is an error.
func TestStoreLockRelocksWhenReplaced(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "r.lock")
	replace := func() {
		tmp := filepath.Join(dir, "new.tmp")
		if err := os.WriteFile(tmp, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, p); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	lockHookAfterFlock = func() {
		calls++
		if calls == 1 {
			replace()
		}
	}
	defer func() { lockHookAfterFlock = nil }()
	f, err := takeLock(p, "serve")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if calls != 2 {
		t.Fatalf("expected a second lock attempt, got %d", calls)
	}
	a, _ := f.Stat()
	b, _ := os.Lstat(p)
	if !os.SameFile(a, b) {
		t.Fatal("holding the replaced (unlinked) file, not the one at the path")
	}
	lockHookAfterFlock = nil
	if _, err := takeLock(p, "serve"); err == nil || !strings.Contains(err.Error(), "stop it first") {
		t.Fatalf("the new file is not locked: %v", err)
	}
	f.Close()
	q := filepath.Join(dir, "q.lock")
	lockHookAfterFlock = func() {
		tmp := filepath.Join(dir, "q.tmp")
		_ = os.WriteFile(tmp, nil, 0o644)
		_ = os.Rename(tmp, q)
	}
	if _, err := takeLock(q, "serve"); err == nil || !strings.Contains(err.Error(), "keeps being replaced") {
		t.Fatalf("endless replace: %v", err)
	}
}
