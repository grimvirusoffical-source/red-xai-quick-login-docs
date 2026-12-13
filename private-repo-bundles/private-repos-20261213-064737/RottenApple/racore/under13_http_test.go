package racore

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Josh, 2026-10-19: Red-XAI Accounts are 13+. Sign-up and age changes under 13 are refused over HTTP; a
// legacy under-13 account (made before) is locked (no sign-in, sessions void) and listed for owners, who
// can delete it.
func TestUnder13IsClosedOverHTTP(t *testing.T) {
	w, err := NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	srv := httptest.NewServer(w.Svc.Handler())
	defer srv.Close()
	call := func(method, path, tok, body string) (int, string) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, srv.URL+path, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	terms := w.Svc.CurrentTerms().Version
	// QA MIN13 (e0a86b8 re-test): every under-13 sign-up is refused server-side, by date of birth (12 years
	// 364 days, 10, born 2019-03-03, born today) or by a declared band; exactly 13 today and adults are fine.
	now := w.Svc.now().UTC()
	dob := func(y, d int) string { return now.AddDate(-y, 0, d).Format("2006-01-02") }
	for i, bd := range []string{dob(13, 1), dob(10, 0), "2019-03-03", dob(0, 0)} {
		code, body := call("POST", "/v1/signup", "", `{"email":"kid`+itoa(int64(i))+`@x.test","password":"`+w.Password+`","birthDate":"`+bd+`","acceptTerms":"`+terms+`"}`)
		if code != 403 || !strings.Contains(body, "under13_closed") {
			t.Fatalf("under-13 sign-up (born %s) must be refused: %d %s", bd, code, body)
		}
	}
	code, body := call("POST", "/v1/signup", "", `{"email":"kidband@x.test","password":"`+w.Password+`","ageBand":"under13","acceptTerms":"`+terms+`"}`)
	if code != 403 || !strings.Contains(body, "under13_closed") {
		t.Fatalf("ageBand under13 sign-up must be refused: %d %s", code, body)
	}
	if code, body := call("POST", "/v1/signup", "", `{"email":"thirteen@x.test","password":"`+w.Password+`","birthDate":"`+dob(13, 0)+`","acceptTerms":"`+terms+`"}`); code != 201 || !strings.Contains(body, Band13to17) {
		t.Fatalf("exactly 13 today: %d %s", code, body)
	}
	if _, err := w.Svc.AccountByEmail(context.Background(), "kid1@x.test"); err == nil {
		t.Fatal("a refused sign-up left an account behind")
	}
	// age-band changes cannot go below 13 either
	teenTok := demoLogin(t, srv.URL, "thirteen@x.test", w.Password)
	for _, in := range []string{`{"ageBand":"under13"}`, `{"birthDate":"` + dob(9, 0) + `"}`} {
		if code, body := call("POST", "/v1/account/age", teenTok, in); code != 403 || !strings.Contains(body, "under13_closed") {
			t.Fatalf("age update %s: %d %s", in, code, body)
		}
	}

	// a legacy under-13 account (made before the rule) is locked: no sign-in, its old session stops
	// working, owners see it and can delete it
	// an open session of an account that turns out to be under 13 stops working
	old, err := w.Svc.SignupWithAge(context.Background(), "kidold@x.test", testPW, "198.51.100.7", Band13to17)
	if err != nil {
		t.Fatal(err)
	}
	oldTok := demoLogin(t, srv.URL, "kidold@x.test", testPW)
	old.AgeBand = BandUnder13
	if err := w.Svc.put(context.Background(), fAccounts, "Account", old.ID, old, nil); err != nil {
		t.Fatal(err)
	}
	if code, body := call("GET", "/v1/me", oldTok, ""); code != 403 || !strings.Contains(body, "under13_locked") {
		t.Fatalf("session of a locked account: %d %s", code, body)
	}
	if _, err := w.Svc.DeleteUnder13Account(context.Background(), mustOwner(t, w), old.ID, "198.51.100.1"); err != nil {
		t.Fatal(err)
	}
	kid := legacyUnder13(t, w.Svc, "kid2@x.test")
	code, body = call("POST", "/v1/login", "", `{"email":"kid2@x.test","password":"`+testPW+`"}`)
	if code != 403 || !strings.Contains(body, "under13_locked") {
		t.Fatalf("legacy under-13 sign-in must be refused: %d %s", code, body)
	}
	if code, _ := call("POST", "/v1/login", "", `{"email":"kid2@x.test","password":"wrong password 99"}`); code != 401 {
		t.Fatalf("a wrong password must not reveal the lock: %d", code)
	}
	if code, _ := call("POST", "/v1/account/parent-consent", teenTok, `{"parentEmail":"mum@example.org"}`); code != 404 && code != 405 {
		t.Fatalf("the parent-consent route still exists: %d", code)
	}
	l, err := w.Svc.Under13Accounts(context.Background())
	if err != nil || len(l) != 2 {
		t.Fatalf("owner list: %+v %v", l, err)
	}
	owner := mustOwner(t, w)
	teen, _ := w.Svc.AccountByEmail(context.Background(), "thirteen@x.test")
	if _, err := w.Svc.DeleteUnder13Account(context.Background(), owner, teen.ID, "198.51.100.1"); err == nil {
		t.Fatal("deleted a 13+ account as under-13")
	}
	if _, err := w.Svc.DeleteUnder13Account(context.Background(), owner, kid.ID, "198.51.100.1"); err != nil {
		t.Fatal(err)
	}
	if n, err := w.Svc.SweepDeletions(context.Background()); err != nil || n != 2 {
		t.Fatalf("sweep: %d %v", n, err)
	}
	if l, _ := w.Svc.Under13Accounts(context.Background()); len(l) != 0 {
		t.Fatalf("still listed: %+v", l)
	}
}

func mustOwner(t *testing.T, w *DemoWorld) *Account {
	t.Helper()
	o, err := w.Svc.AccountByEmail(context.Background(), w.Emails.Owner)
	if err != nil {
		t.Fatal(err)
	}
	return o
}
