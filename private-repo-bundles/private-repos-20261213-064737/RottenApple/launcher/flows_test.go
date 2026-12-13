package launcher

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"rottenapple"
	"strings"
	"testing"

	"rottenapple/racore"
)

func demoSession(t *testing.T, base, email, password string) string {
	t.Helper()
	resp, err := http.Post(base+"/v1/login", "application/json", strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Token, Step string }
	json.NewDecoder(resp.Body).Decode(&out)
	if out.Step != "ok" {
		t.Fatalf("login step %q", out.Step)
	}
	return out.Token
}

// The whole path against the real demo server: deep link -> sheet -> buy with the fake-money stub ->
// download -> verify against the demo's (test) root -> install.
func TestInstallFromDeepLinkAgainstDemoStore(t *testing.T) {
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	tok := demoSession(t, srv.URL, w.Emails.User, w.Password)

	l := &Launcher{Dir: t.TempDir(), Roots: w.Roots, StoreKeys: []ed25519.PublicKey{w.StorePub}, OS: "macos", Arch: "arm64", OSVersion: "14.0", Version: rottenapple.Version()}
	signedIn := true
	f := &Flow{L: l, KnownStores: []string{srv.URL}, Stores: func(o string) (*StoreClient, error) {
		sc := &StoreClient{Base: o, CacheDir: t.TempDir()}
		if signedIn {
			sc.Token = tok
		}
		return sc, nil
	}}
	link := "rottenapple://install?app=com.acme.stardrift&store=" + strings.ReplaceAll(strings.ReplaceAll(srv.URL, ":", "%3A"), "/", "%2F")

	// nothing happens until the person confirms
	var seen ConfirmRequest
	f.Confirm = func(c ConfirmRequest) bool { seen = c; return false }
	if _, err := f.InstallFromLink(context.Background(), link); !errors.Is(err, ErrDeclined) {
		t.Fatalf("declined: %v", err)
	}
	if seen.Listing.Name != "Star Drift" || seen.PayCents != 999 || !seen.NeedsPayment || !seen.KnownStore || seen.Listing.Build != 1 {
		t.Fatalf("sheet: %+v", seen)
	}
	if list, _ := l.List(); len(list) != 0 {
		t.Fatal("installed without confirmation")
	}

	// a computer the listing is not built for is told before any sheet or payment
	wrong := &Launcher{Dir: l.Dir, Roots: l.Roots, OS: "macos", Arch: "x86_64", Version: rottenapple.Version()}
	fWrong := *f
	fWrong.L = wrong
	fWrong.Confirm = func(ConfirmRequest) bool { t.Error("a sheet was shown for an app that cannot run here"); return true }
	if _, err := fWrong.InstallFromLink(context.Background(), link); !errors.Is(err, ErrIncompatible) {
		t.Fatalf("wrong arch: %v", err)
	}

	// confirmed but not signed in
	f.Confirm = func(ConfirmRequest) bool { return true }
	signedIn = false
	if _, err := f.InstallFromLink(context.Background(), link); !errors.Is(err, ErrNeedsSignIn) {
		t.Fatalf("signed out: %v", err)
	}
	signedIn = true

	// a declined card installs nothing; a good one does
	f.Pay = func(ConfirmRequest) string { return "tok_declined" }
	_, err = f.InstallFromLink(context.Background(), link)
	var se *StoreError
	if !errors.As(err, &se) || se.Status != 402 {
		t.Fatalf("declined card: %v", err)
	}
	if list, _ := l.List(); len(list) != 0 {
		t.Fatal("installed after a declined card")
	}
	f.Pay = func(ConfirmRequest) string { return "tok_ok" }
	in, err := f.InstallFromLink(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if in.AppID != "com.acme.stardrift" || in.Build != 1 {
		t.Fatalf("%+v", in)
	}
	// the store's review receipt was checked against the pinned store key, and the status ticket fetched
	if !in.Reviewed {
		t.Fatal("store install not marked reviewed")
	}
	if _, st, err := l.Status(); err != nil || st != StatusFresh {
		t.Fatalf("status ticket: %s %v", st, err)
	}
	if _, err := os.Stat(l.EntryPath(in)); err != nil {
		t.Fatal(err)
	}

	// owned now: a second install asks for no money
	f.Pay = func(ConfirmRequest) string { t.Error("asked to pay twice"); return "" }
	if _, err := f.InstallFromLink(context.Background(), link); err != nil {
		t.Fatal(err)
	}
	ui, err := f.CheckUpdate(context.Background(), srv.URL, "com.acme.stardrift")
	if err != nil || ui.Newer {
		t.Fatalf("%+v %v", ui, err)
	}

	// free app: claim then install; a made-up app is a clean error
	free := strings.Replace(link, "stardrift", "quietnotes", 1)
	if _, err := f.InstallFromLink(context.Background(), free); err != nil {
		t.Fatal(err)
	}
	ghost := strings.Replace(link, "stardrift", "nothere", 1)
	if _, err := f.InstallFromLink(context.Background(), ghost); err == nil {
		t.Fatal("installed an app the store does not list")
	}
	// the unreleased app is not visible at all
	rot := strings.Replace(link, "stardrift", "rotpit", 1)
	if _, err := f.InstallFromLink(context.Background(), rot); err == nil {
		t.Fatal("installed an app that is still in review")
	}
	if _, err := f.InstallFromLink(context.Background(), "rottenapple://install?app=com.acme.stardrift&store=http%3A%2F%2Fevil.example"); err == nil {
		t.Fatal("plain http to a non-local host accepted")
	}
}

// A fake store lets a newer build exist, which the demo never publishes.
func TestUpdateFlowWithNewerBuild(t *testing.T) {
	p := newPKI(t)
	const id = "com.acme.updating"
	live := 1
	var served string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/catalog/lookup", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Listing{ID: 7, AppID: id, Name: "Updating", Version: "1.0.0", Build: live})
	})
	mux.HandleFunc("/v1/catalog/apps/7/quote", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(Quote{App: 7, Free: true, Owned: true})
	})
	mux.HandleFunc("/v1/catalog/apps/7/download", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, served)
	})
	mux.HandleFunc("/v1/me", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"maxRating":"18+"}`)) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	l := newLauncher(t, p)
	f := &Flow{L: l, Stores: func(o string) (*StoreClient, error) { return &StoreClient{Base: o, Token: "ra_sess_x"}, nil }}
	if _, err := l.InstallFile(p.pack(t, id, 1, nil), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	ui, _ := f.CheckUpdate(context.Background(), srv.URL, id)
	if ui.Newer {
		t.Fatalf("%+v", ui)
	}
	live, served = 2, p.pack(t, id, 2, nil)
	ui, err := f.CheckUpdate(context.Background(), srv.URL, id)
	if err != nil || !ui.Newer || ui.AvailBuild != 2 {
		t.Fatalf("%+v %v", ui, err)
	}
	in, err := f.Update(context.Background(), srv.URL, id)
	if err != nil || in.Build != 2 || in.Previous == nil {
		t.Fatalf("%+v %v", in, err)
	}
	// the store serves a bad package: the installed build is untouched
	live, served = 3, p.pack(t, "com.acme.other", 3, nil)
	if _, err := f.Update(context.Background(), srv.URL, id); err == nil || !strings.Contains(err.Error(), "different app") {
		t.Fatalf("wrong-app package: %v", err)
	}
	if cur, _ := l.Get(id); cur.Build != 2 {
		t.Fatalf("%+v", cur)
	}
	if _, err := l.Get("com.acme.other"); err == nil {
		t.Fatal("the wrong app stayed installed")
	}
}

func TestDownloadCapAndCache(t *testing.T) {
	big := strings.Repeat("x", 5000)
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if strings.HasPrefix(r.URL.Path, "/v1/catalog/lookup") {
			json.NewEncoder(w).Encode(Listing{ID: 1, AppID: "com.acme.cache", Name: "C"})
			return
		}
		w.Write([]byte(big))
	}))
	sc := &StoreClient{Base: srv.URL, CacheDir: t.TempDir()}
	if err := sc.Download(context.Background(), "x.y", 1, t.TempDir()+"/d", 1000); err == nil {
		t.Fatal("cap not enforced")
	}
	if _, st, err := sc.Listing(context.Background(), "com.acme.cache"); err != nil || st {
		t.Fatal(err)
	}
	before := hits
	if _, _, err := sc.Listing(context.Background(), "com.acme.cache"); err != nil || hits != before {
		t.Fatalf("cache not used (hits %d -> %d) %v", before, hits, err)
	}
	srv.Close() // store gone: stale answer, flagged
	sc.TTL = 1
	l, stale, err := sc.Listing(context.Background(), "com.acme.cache")
	if err != nil || !stale || l.Name != "C" {
		t.Fatalf("offline: %+v %v %v", l, stale, err)
	}
}
