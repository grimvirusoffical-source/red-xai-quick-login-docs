package launcher

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"rottenapple"
	"strconv"
	"strings"
	"testing"

	"rottenapple/racore"
)

func TestDeviceIDIsStableRandomAndPrivate(t *testing.T) {
	dir := t.TempDir()
	a := DeviceID(dir)
	if len(a) != 32 || a == DeviceID(t.TempDir()) {
		t.Fatalf("bad id %q", a)
	}
	deviceIDs.Delete(dir) // a new process reads the file
	if b := DeviceID(dir); b != a {
		t.Fatalf("not stable: %q %q", a, b)
	}
	if fi, err := os.Stat(filepath.Join(dir, "device-id")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	// a damaged file is replaced, never trusted
	os.WriteFile(filepath.Join(dir, "device-id"), []byte("../../etc/passwd"), 0o600)
	deviceIDs.Delete(dir)
	if c := DeviceID(dir); !validDeviceID(c) {
		t.Fatalf("%q", c)
	}
}

// A banned device or account cannot start an install: the launcher stops at the quote, before any sheet or payment,
// and tells the person why, with the reference and the appeal address.
func TestLauncherRefusesInstallsForBannedDevicesAndAccounts(t *testing.T) {
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	ctx := context.Background()
	owner, _ := w.Svc.AccountByEmail(ctx, w.Emails.Owner)
	link := "rottenapple://install?app=com.acme.stardrift&store=" + strings.ReplaceAll(strings.ReplaceAll(srv.URL, ":", "%3A"), "/", "%2F")

	newLauncher := func() *Launcher {
		return &Launcher{Dir: t.TempDir(), Roots: w.Roots, StoreKeys: []ed25519.PublicKey{w.StorePub}, OS: "macos", Arch: "arm64", OSVersion: "14.0", Version: rottenapple.Version()}
	}
	flowFor := func(l *Launcher, token string) *Flow {
		f := &Flow{L: l, KnownStores: []string{srv.URL}, Stores: func(o string) (*StoreClient, error) {
			return &StoreClient{Base: o, CacheDir: t.TempDir(), DeviceID: l.DeviceID(), Token: token}, nil
		}}
		f.Confirm = func(ConfirmRequest) bool { t.Error("a sheet was shown to a banned device"); return false }
		return f
	}
	banned, other := newLauncher(), newLauncher()

	// the banned person signs in once from this launcher, so the store learns the device id
	sc := &StoreClient{Base: srv.URL, DeviceID: banned.DeviceID()}
	res, err := sc.Login(ctx, w.Emails.User, w.Password)
	if err != nil {
		t.Fatal(err)
	}
	user, _ := w.Svc.AccountByEmail(ctx, w.Emails.User)

	// before the ban, a normal quote works
	okFlow := flowFor(banned, res.Token)
	okFlow.Confirm = func(ConfirmRequest) bool { return false }
	if _, _, err := okFlow.Prepare(ctx, link); err != nil {
		t.Fatalf("before the ban: %v", err)
	}

	sn, err := w.Svc.ApplySanction(ctx, racore.SanctionInput{Kind: racore.SDevice, Account: user.ID, Reason: "refund abuse", Source: racore.SourceOwner, Actor: owner.ID})
	if err != nil {
		t.Fatal(err)
	}
	// the banned device: refused even without signing in, and the message carries the reason, the reference and the appeal page
	for _, tok := range []string{"", res.Token} {
		_, _, err = flowFor(banned, tok).Prepare(ctx, link)
		var se *StoreError
		if !IsRefused(err) || !errors.As(err, &se) {
			t.Fatalf("token %q: want a refusal, got %v", tok, err)
		}
		msg := err.Error()
		for _, want := range []string{"refund abuse", "S-" + racoreItoa(sn.ID), srv.URL + "/#/appeal"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("message %q lacks %q", msg, want)
			}
		}
	}
	if _, err := flowFor(banned, res.Token).InstallFromLink(ctx, link); !IsRefused(err) {
		t.Fatalf("InstallFromLink: %v", err)
	}
	if list, _ := banned.List(); len(list) != 0 {
		t.Fatal("something was installed")
	}
	// another computer is not affected by a device ban
	if _, _, err := flowFor(other, "").Prepare(ctx, link); err != nil {
		t.Fatalf("another device: %v", err)
	}
	// the banned device cannot even sign in again
	if _, err := (&StoreClient{Base: srv.URL, DeviceID: banned.DeviceID()}).Login(ctx, w.Emails.Dev, w.Password); !IsRefused(err) {
		t.Fatalf("sign-in from a banned device: %v", err)
	}
	// lifting the ban lets the install through again
	if _, err := w.Svc.LiftSanction(ctx, owner.ID, "", sn.ID, "resolved"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := flowFor(banned, "").Prepare(ctx, link); err != nil {
		t.Fatalf("after lifting: %v", err)
	}
	// an ordinary failure (not a ban) is not mistaken for one
	if IsRefused(&StoreError{Status: 403, Code: "forbidden"}) || IsRefused(&StoreError{Status: 500, Code: "banned"}) || IsRefused(errors.New("x")) {
		t.Fatal("IsRefused is too eager")
	}
}

func racoreItoa(n int64) string { return strconv.FormatInt(n, 10) }
