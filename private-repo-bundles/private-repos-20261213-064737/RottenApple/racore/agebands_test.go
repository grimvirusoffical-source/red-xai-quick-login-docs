package racore

import (
	"context"
	"rottenapple/legal"
	"strings"
	"testing"
	"time"

	"rottenapple/payments"
)

func TestBandFromBirthDate(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	for date, want := range map[string]string{
		"2026-10-18": BandUnder13, "2014-10-20": BandUnder13, "2013-10-19": Band13to17, "2013-10-20": BandUnder13,
		"2008-10-20": Band13to17, "2008-10-19": Band18Plus, "1980-01-01": Band18Plus,
	} {
		got, err := BandFromBirthDate(date, now)
		if err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", date, got, err, want)
		}
	}
	for _, bad := range []string{"", "yesterday", "2026-10-20", "1800-01-01", "19-10-2000", "2000-13-01"} {
		if _, err := BandFromBirthDate(bad, now); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// demo accounts: owner/admin/dev/user are 18+, user is VERIFIED 18+, teen is 13 to 17; kid is a legacy
// under-13 account (no longer creatable).
func demoViewers(t *testing.T, w *DemoWorld) (anon, kid, teen, adult, verified *Account) {
	ctx := context.Background()
	get := func(email string) *Account {
		a, err := w.Svc.AccountByEmail(ctx, email)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	return nil, legacyUnder13(t, w.Svc, "kid@demo.test"), get(w.Emails.Teen), get(w.Emails.Dev), get(w.Emails.User)
}

func names(l []CatalogView) string {
	var n []string
	for _, v := range l {
		n = append(n, v.Name)
	}
	return strings.Join(n, ",")
}

func TestAgeBandsFilterTheCatalog(t *testing.T) {
	w, err := NewDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	anon, kid, teen, adult, verified := demoViewers(t, w)
	var grim, night int64
	for _, v := range mustSearch(t, w, verified) {
		switch v.Name {
		case "Grim Arena":
			grim = v.ID
		case "Night Rot":
			night = v.ID
		}
	}
	if grim == 0 || night == 0 {
		t.Fatal("the verified adult must see the 13+ and the 18+ demo apps")
	}
	for name, c := range map[string]struct {
		who         *Account
		g, n        bool // may see Grim Arena (13+), Night Rot (18+)
		visibleApps int
	}{
		"anonymous":     {anon, false, false, 4},
		"under 13":      {kid, false, false, 4},
		"13 to 17":      {teen, true, false, 5},
		"18+, unproved": {adult, true, false, 5},
		"verified 18+":  {verified, true, true, 6},
	} {
		list := mustSearch(t, w, c.who)
		if len(list) != c.visibleApps || strings.Contains(names(list), "Grim Arena") != c.g || strings.Contains(names(list), "Night Rot") != c.n {
			t.Errorf("%s sees %d apps: %s", name, len(list), names(list))
		}
		for id, want := range map[int64]bool{grim: c.g, night: c.n} {
			_, err := w.Svc.GetCatalogApp(ctx, c.who, id)
			if (err == nil) != want {
				t.Errorf("%s, app %d: visible=%v, want %v", name, id, err == nil, want)
			}
			if !want {
				wantCode(t, err, 404, "not_found") // hidden, not "forbidden"
			}
		}
	}
	// hidden apps cannot be downloaded or bought by id either
	if _, _, err := w.Svc.PurchaseApp(ctx, kid, night, payments.TokOK, "idem-night-1"); err == nil {
		t.Fatal("an under-13 account bought an 18+ app")
	}
}

func mustSearch(t *testing.T, w *DemoWorld, who *Account) []CatalogView {
	l, err := w.Svc.SearchCatalog(context.Background(), who, "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestUnder13CannotPayOrShare(t *testing.T) {
	w, err := NewDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	_, kid, teen, _, _ := demoViewers(t, w)
	star := w.Apps["Star Drift"] // a paid, all-ages app
	if _, _, err := w.Svc.PurchaseApp(ctx, kid, star, payments.TokOK, "idem-kid-1"); err == nil {
		t.Fatal("under-13 purchase accepted")
	} else {
		wantCode(t, err, 403, "age_restricted")
	}
	if _, _, err := w.Svc.PurchaseApp(ctx, teen, star, payments.TokOK, "idem-teen-1"); err != nil {
		t.Fatalf("a teenager may buy an all-ages app: %v", err)
	}
	if _, err := w.Svc.Subscribe(ctx, kid, "no-ads", payments.TokOK, "idem-kid-sub"); err == nil {
		t.Fatal("under-13 subscription accepted")
	}
	if _, err := w.Svc.SubmitAd(ctx, kid, AdInput{Placement: PlaceTop, Title: "x", About: "y", Link: "https://example.com", Method: payments.TokOK, Idem: "kid-ad-0001"}); err == nil {
		t.Fatal("under-13 advertiser accepted")
	}
	// a legacy under-13 account installs nothing, not even a free all-ages app
	wantCode(t, w.Svc.ClaimFree(ctx, kid, w.Apps["Quiet Notes"]), 403, "under13_closed")
	// no public, shared or collaborative playlists for a child; a private one is fine
	if _, err := w.Svc.CreatePlaylist(ctx, kid, "mine", "", true); err == nil {
		t.Fatal("public playlist for an under-13 account")
	}
	p, err := w.Svc.CreatePlaylist(ctx, kid, "mine", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Svc.SharePlaylist(ctx, kid, p.ID, false); err == nil {
		t.Fatal("share link for an under-13 account")
	}
	if err := w.Svc.SetCollaborator(ctx, kid, p.ID, teen.ID, true); err == nil {
		t.Fatal("collaborator for an under-13 account")
	}
	// no ads for anyone but a verified adult
	for _, who := range []*Account{nil, kid, teen} {
		if ad, err := w.Svc.ServeAd(ctx, who, PlaceTop); err != nil || ad != nil {
			t.Fatalf("an ad was served to %v: %v %v", who != nil, ad, err)
		}
	}
}

func TestExplicitMusicNeedsAVerifiedAdult(t *testing.T) {
	w, err := NewDemo(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx := context.Background()
	_, kid, teen, adult, verified := demoViewers(t, w)
	count := func(who *Account) (int, bool) {
		l, err := w.Svc.SearchTracksFor(ctx, who, "grave", 25)
		if err != nil {
			t.Fatal(err)
		}
		all, _ := w.Svc.SearchTracksFor(ctx, who, "morning", 25)
		return len(l), len(all) == 1
	}
	for name, c := range map[string]struct {
		who  *Account
		want int
	}{"anonymous": {nil, 0}, "under 13": {kid, 0}, "13 to 17": {teen, 0}, "18+, unproved": {adult, 0}, "verified": {verified, 1}} {
		if n, clean := count(c.who); n != c.want || !clean {
			t.Errorf("%s: %d explicit tracks, clean=%v", name, n, clean)
		}
	}
	l, _ := w.Svc.SearchTracksFor(ctx, verified, "grave", 25)
	if _, err := w.Svc.GetTrackFor(ctx, teen, l[0].ID); err == nil {
		t.Fatal("explicit track found by id for a teenager")
	}
	if _, _, err := w.Svc.Play(ctx, teen, l[0].ID); err == nil {
		t.Fatal("explicit track played for a teenager")
	}
	if _, _, err := w.Svc.Play(ctx, verified, l[0].ID); err != nil {
		t.Fatalf("a verified adult plays it: %v", err)
	}
}

func TestSignupNeedsAnAgeAndRecordsOnlyTheBand(t *testing.T) {
	e := newAPIEnv(t)
	post := func(email string, extra map[string]string) resp {
		body := map[string]string{"email": email, "password": testPW, "acceptTerms": legal.All()[0].Version}
		for k, v := range extra {
			body[k] = v
		}
		return e.call("POST", "/v1/signup", "", body)
	}
	if r := post("a1@example.com", nil); r.Status != 400 || !strings.Contains(string(r.Body), "age_required") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := post("a2@example.com", map[string]string{"ageBand": "ancient"}); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := post("a3@example.com", map[string]string{"birthDate": "nonsense"}); r.Status != 400 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Red-XAI Accounts are 13+: an under-13 birth date or band is refused and no account is made
	r := post("a4@example.com", map[string]string{"birthDate": time.Now().AddDate(-10, 0, 0).Format("2006-01-02")})
	if r.Status != 403 || !strings.Contains(string(r.Body), "under13_closed") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := post("a4b@example.com", map[string]string{"ageBand": BandUnder13}); r.Status != 403 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := e.svc.AccountByEmail(context.Background(), "a4@example.com"); err == nil {
		t.Fatal("an under-13 account was created")
	}
	r = post("a6@example.com", map[string]string{"birthDate": time.Now().AddDate(-14, 0, 0).Format("2006-01-02")})
	if r.Status != 201 || r.JSON()["ageBand"] != Band13to17 || strings.Contains(string(r.Body), "birth") {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if r := post("a5@example.com", map[string]string{"ageBand": Band18Plus}); r.Status != 201 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	if _, err := e.svc.SignupWithAge(e.ctx, "k@example.com", testPW, "198.51.100.7", BandUnder13); err == nil {
		t.Fatal("under-13 sign-up accepted")
	}
}

func TestDeclareAgeRaisesButNeverLowers(t *testing.T) {
	e := newBuildEnv(t)
	a, err := e.svc.SignupWithAge(e.ctx, "u@example.com", testPW, "198.51.100.7", Band13to17)
	e.must(err)
	if a, err = e.svc.DeclareAge(e.ctx, a, Band18Plus); err != nil || a.AgeBand != Band18Plus {
		t.Fatal(a, err)
	}
	if _, err := e.svc.DeclareAge(e.ctx, a, BandUnder13); err == nil {
		t.Fatal("age band lowered")
	}
	// 18plus alone does not unlock 18+ content: only the verifier does
	if r, _ := e.svc.MaxRatingRank(e.ctx, a); r != 1 {
		t.Fatalf("rank %d", r)
	}
	e.must(e.svc.setFlagForTest(e.ctx, a.ID, FlagAgeVerified))
	a, _ = e.svc.Account(e.ctx, a.ID)
	if r, _ := e.svc.MaxRatingRank(e.ctx, a); r != 2 {
		t.Fatalf("rank %d", r)
	}
	// a flag on an account that declared under 13 unlocks nothing
	k := legacyUnder13(t, e.svc, "k@example.com")
	e.must(e.svc.setFlagForTest(e.ctx, k.ID, FlagAgeVerified))
	k, _ = e.svc.Account(e.ctx, k.ID)
	if r, _ := e.svc.MaxRatingRank(e.ctx, k); r != 0 {
		t.Fatalf("an under-13 account with the verified flag has rank %d", r)
	}
}
