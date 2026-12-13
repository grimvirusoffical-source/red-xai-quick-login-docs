package launcher

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

// The launcher enforces the account's age group itself: a package rated above it is not installed even if
// a store serves it, and an installed one does not start for an account below its rating.
func TestLauncherEnforcesTheAccountAgeRating(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	teen := p.pack(t, "com.acme.teen", 1, func(m *rarxai.Manifest) { m.Age.Rating = "13+" })
	if _, err := l.InstallFile(teen, InstallOptions{MaxRating: "everyone"}); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("13+ app installed for an all-ages account: %v", err)
	}
	if _, err := l.InstallFile(p.pack(t, "com.acme.kids", 1, nil), InstallOptions{MaxRating: "everyone"}); err != nil {
		t.Fatalf("all-ages app refused: %v", err)
	}
	in, err := l.InstallFile(teen, InstallOptions{MaxRating: "13+"})
	if err != nil || in.AgeRating != "13+" {
		t.Fatalf("%v %+v", err, in)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	max := "everyone"
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st, MaxRating: func() string { return max }}
	if _, err := ls.Prepare("com.acme.teen"); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("13+ app started for an all-ages account: %v", err)
	}
	max = "18+"
	r, err := ls.Prepare("com.acme.teen")
	if err != nil {
		t.Fatal(err)
	}
	ls.Cancel(r.ID)
	for _, c := range []struct {
		rating, max string
		ok          bool
	}{{"everyone", "everyone", true}, {"13+", "everyone", false}, {"18+", "13+", false}, {"weird", "13+", false}, {"weird", "18+", true}, {"18+", "", true}} {
		if RatingAllowed(c.rating, c.max) != c.ok {
			t.Errorf("RatingAllowed(%q,%q) != %v", c.rating, c.max, c.ok)
		}
	}
}

// QA B7: the CLI `run` asks the store for the signed-in account's rating (MaxRatingFrom); a kid's token
// cannot start a 13+ app, and a store that does not answer means all-ages only.
func TestMaxRatingFromTheStore(t *testing.T) {
	answer := `{"maxRating":"everyone"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/me" || r.Header.Get("Authorization") != "Bearer ra_sess_kid" {
			http.Error(w, `{"error":"unauthorized"}`, 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(answer))
	}))
	defer srv.Close()
	p := newPKI(t)
	l := newLauncher(t, p)
	if _, err := l.InstallFile(p.pack(t, "com.acme.teen", 1, func(m *rarxai.Manifest) { m.Age.Rating = "13+" }), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	sc := &StoreClient{Base: srv.URL, Token: "ra_sess_kid"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st, MaxRating: MaxRatingFrom(sc)}
	if _, err := ls.Prepare("com.acme.teen"); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("kid started a 13+ app: %v", err)
	}
	answer = `{"maxRating":"13+"}`
	r, err := ls.Prepare("com.acme.teen")
	if err != nil {
		t.Fatal(err)
	}
	ls.Cancel(r.ID)
	sc.Token = "ra_sess_wrong" // the store does not answer for this token: fail closed
	if _, err := ls.Prepare("com.acme.teen"); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("unanswered store allowed a 13+ app: %v", err)
	}
}

// QA B11: a package that declares "everyone" while its store listing is 18+ is gated on the store's
// rating: the one in the signed review receipt, and a later raise carried by the status ticket.
// QA B12: signed out (MaxRating "everyone"), only All-Ages apps start, with a sign-in hint.
func TestStoreConfirmedRatingWinsOverTheManifest(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	pub, priv := storeKey(t)
	l.StoreKeys = []ed25519.PublicKey{pub}
	ticketRatings := map[string]string{}
	l.StatusSource = func(context.Context) (*rarxai.Signed, error) {
		return rarxai.SignStatus(priv, rarxai.StatusTicket{IssuedMs: l.now().UnixMilli(), ExpiresMs: l.now().Add(rarxai.StatusTicketTTL).UnixMilli(), Ratings: ticketRatings})
	}
	now := time.Now()
	l.Now = func() time.Time { return now }
	sign := func(path, rating string) *rarxai.Signed {
		v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: l.Roots, Now: l.now()}})
		if err != nil {
			t.Fatal(err)
		}
		m := v.Manifest
		s, err := rarxai.SignReceipt(priv, rarxai.ReviewReceipt{AppID: m.AppID, Version: m.Version, Build: m.Build, PayloadRoot: m.Integrity.PayloadRoot,
			Services: m.ServiceIDs(), Channel: m.Channel, ReviewedMs: time.Now().UnixMilli(), AgeRating: rating})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	// the manifest understates: "everyone"; the store confirmed 18+
	rot := p.pack(t, "com.acme.nightrot", 1, nil)
	if _, err := l.InstallFile(rot, InstallOptions{Receipt: sign(rot, "18+"), MaxRating: "13+"}); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("an 18+ listing installed for a teen because the manifest said everyone: %v", err)
	}
	in, err := l.InstallFile(rot, InstallOptions{Receipt: sign(rot, "18+"), MaxRating: "18+"})
	if err != nil || in.StoreRating != "18+" || in.AgeRating != "everyone" {
		t.Fatalf("%v %+v", err, in)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	max, signedIn := "13+", true
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st, MaxRating: func() string { return max }, SignedIn: func() bool { return signedIn }}
	if _, err := ls.Prepare("com.acme.nightrot"); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("a teen started an 18+ listing: %v", err)
	}
	// a listing raised after install: the receipt said everyone, the fresh ticket says 13+
	quiet := p.pack(t, "com.acme.quiet", 1, nil)
	if _, err := l.InstallFile(quiet, InstallOptions{Receipt: sign(quiet, "everyone"), MaxRating: "everyone"}); err != nil {
		t.Fatal(err)
	}
	max = "everyone"
	r, err := ls.Prepare("com.acme.quiet")
	if err != nil {
		t.Fatal(err)
	}
	ls.Cancel(r.ID)
	ticketRatings["com.acme.quiet"] = "13+"
	now = now.Add(2 * DefaultStatusMaxAge) // the next launch fetches a new ticket
	if _, err := ls.Prepare("com.acme.quiet"); !errors.Is(err, ErrAgeRating) {
		t.Fatalf("a raised listing still started for a kid: %v", err)
	}
	// signed out: only All-Ages, and the refusal says to sign in
	signedIn = false
	if _, err := ls.Prepare("com.acme.nightrot"); !errors.Is(err, ErrAgeRating) || !strings.Contains(err.Error(), "sign in") {
		t.Fatalf("signed out: %v", err)
	}
	delete(ticketRatings, "com.acme.quiet")
	now = now.Add(2 * DefaultStatusMaxAge)
	if r, err := ls.Prepare("com.acme.quiet"); err != nil {
		t.Fatalf("an all-ages app refused while signed out: %v", err)
	} else {
		ls.Cancel(r.ID)
	}
}

// The UI server's MaxRating is "everyone" when nobody is signed in (QA B12).
func TestSignedOutWindowIsAllAgesOnly(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	NewUIServer(l, st, ls.Host, ls)
	if ls.MaxRating() != "everyone" || ls.SignedIn() {
		t.Fatal(ls.MaxRating())
	}
}
