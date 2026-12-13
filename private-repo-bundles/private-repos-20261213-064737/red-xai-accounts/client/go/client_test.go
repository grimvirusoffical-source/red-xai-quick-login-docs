package redxaccounts_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"

	redxaccounts "github.com/grimvirusoffical-source/red-xai-accounts/client/go"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/testkit"
)

func TestClientEndToEnd(t *testing.T) {
	e, secret := testkit.Start(t)
	ctx := context.Background()
	c := redxaccounts.New(e.URL, "gendragoon", "")
	r, err := c.Rules(ctx)
	if err != nil || r.MinAge != 13 || r.Password.Min != 12 {
		t.Fatalf("rules %+v %v", r, err)
	}
	terms, err := c.Terms(ctx)
	if err != nil || terms.AppVersion != "gendragoon-tos-2026-10-19" {
		t.Fatalf("terms %v", err)
	}
	g, err := c.TosRead(ctx, terms)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.TosAgree(ctx, g); err != nil {
		t.Fatal(err)
	}
	pw := "Correct-Horse-9x"
	in := redxaccounts.SignupInput{Username: "client_user1", Password: pw, PasswordConfirm: pw, Email: "client@red-xai.test",
		EmailConfirm: "client@red-xai.test", DOB: time.Now().AddDate(-20, 0, -1).Format("01/02/2006"), TosGrant: g, TwoFactor: "none",
		AcceptNo2FARisk: true, AcknowledgeFalseInfo: true}
	res, err := c.Signup(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	// Errors decode with a stable code.
	in.Username = "abcdefg"
	if _, err := c.Signup(ctx, in); err == nil || err.(*redxaccounts.Error).Code != "username_short" {
		t.Fatalf("want username_short, got %v", err)
	}
	me, err := c.Me(redxaccounts.WithSession(ctx, res.Session))
	if err != nil || me.Username != "client_user1" {
		t.Fatalf("me %+v %v", me, err)
	}
	m, _ := e.Mail.Last("client@red-xai.test")
	tok := regexp.MustCompile(`#token=(rxa_e_[A-Za-z0-9_-]+)`).FindStringSubmatch(m.Body)[1]
	if err := c.VerifyEmail(ctx, tok); err != nil {
		t.Fatal(err)
	}
	tokens, err := c.ExchangeSession(ctx, res.Session, "openid profile email")
	if err != nil {
		t.Fatal(err)
	}
	v := c.NewVerifier()
	claims, err := v.VerifyAccess(ctx, tokens.AccessToken)
	if err != nil || claims["preferred_username"] != "client_user1" || claims["email_verified"] != true {
		t.Fatalf("verify %v %v", claims, err)
	}
	if amr := redxaccounts.AMR(claims); len(amr) != 1 || amr[0] != "pwd" {
		t.Fatalf("amr %v", amr)
	}
	if _, err := v.VerifyID(ctx, tokens.IDToken); err != nil {
		t.Fatal(err)
	}
	if _, err := v.VerifyAccess(ctx, tokens.IDToken); err == nil {
		t.Fatal("an ID token is not an access token")
	}
	if _, err := redxaccounts.New(e.URL, "rotten-apple", "").NewVerifier().VerifyAccess(ctx, tokens.AccessToken); err == nil {
		t.Fatal("audience must be checked")
	}
	t2, err := c.Refresh(ctx, tokens.RefreshToken)
	if err != nil || t2.RefreshToken == tokens.RefreshToken {
		t.Fatalf("refresh %v", err)
	}
	ui, err := c.Userinfo(ctx, t2.AccessToken)
	if err != nil || ui["email"] != "client@red-xai.test" {
		t.Fatalf("userinfo %v %v", ui, err)
	}

	// PKCE + authorize URL shape.
	p := redxaccounts.NewPKCE()
	u, _ := url.Parse(c.AuthorizeURL("http://127.0.0.1:5000/oauth2/callback", "openid", "s", "n", p))
	if u.Query().Get("code_challenge_method") != "S256" || len(p.Verifier) != 43 || len(u.Query().Get("code_challenge")) != 43 {
		t.Fatalf("pkce url %v", u)
	}
	req, _ := http.NewRequest("GET", u.String(), nil)
	resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil || resp.StatusCode != 302 {
		t.Fatalf("authorize %v", err)
	}
	resp.Body.Close()

	// Back-channel with the confidential client.
	b := redxaccounts.New(e.URL, "gendragoon-backend", secret)
	st, err := b.AccountStatus(redxaccounts.WithClientIP(ctx, "203.0.113.5"), me.ID)
	if err != nil || !st.Active || st.AgeBand != "18plus" {
		t.Fatalf("status %+v %v", st, err)
	}
	page, err := b.Events(ctx, 0, 50)
	if err != nil || page.Events == nil {
		t.Fatalf("events %+v %v", page, err)
	}
}
