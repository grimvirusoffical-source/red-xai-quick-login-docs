package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/testkit"
)

func browser(t *testing.T) *Browser {
	t.Helper()
	if testing.Short() || os.Getenv("RXA_SKIP_E2E") == "1" {
		t.Skip("e2e skipped (-short or RXA_SKIP_E2E=1)")
	}
	bin := FindChrome()
	if bin == "" {
		if os.Getenv("RXA_REQUIRE_E2E") == "1" {
			t.Fatal("Chrome not found and RXA_REQUIRE_E2E=1")
		}
		t.Skip("Chrome not found")
	}
	b, err := Launch(context.Background(), bin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func js(s string) string { b, _ := json.Marshal(s); return string(b) }

// set types into a field the way a user does (value + input event).
func set(t *testing.T, b *Browser, id, v string) {
	t.Helper()
	if err := b.Eval(fmt.Sprintf(`(()=>{const e=document.getElementById(%s); e.focus(); e.value=%s; e.dispatchEvent(new Event('input',{bubbles:true})); e.dispatchEvent(new Event('change',{bubbles:true}));})()`, js(id), js(v)), nil); err != nil {
		t.Fatal(err)
	}
}

func click(t *testing.T, b *Browser, id string) {
	t.Helper()
	if err := b.Eval(fmt.Sprintf(`document.getElementById(%s).click()`, js(id)), nil); err != nil {
		t.Fatal(err)
	}
}

// hints returns {req: "ok"|"bad"} for a hint list.
func hints(t *testing.T, b *Browser, list string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := b.Eval(fmt.Sprintf(`Object.fromEntries([...document.querySelectorAll('#%s li[data-req]')].map(li=>[li.dataset.req, li.classList.contains('ok')?'ok':(li.classList.contains('bad')?'bad':'?')]))`, list), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func color(t *testing.T, b *Browser, sel string) string {
	t.Helper()
	var c string
	if err := b.Eval(fmt.Sprintf(`getComputedStyle(document.querySelector(%s)).color`, js(sel)), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func boolJS(t *testing.T, b *Browser, expr string) bool {
	t.Helper()
	var v bool
	if err := b.Eval(expr, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSignupPageE2E(t *testing.T) {
	b := browser(t)
	e, _ := testkit.Start(t)
	if err := b.Navigate(e.URL + "/signup"); err != nil {
		t.Fatal(err)
	}
	if err := b.WaitFor(`document.getElementById('tos-box').textContent.length > 1000`, 15*time.Second); err != nil {
		t.Fatal(err)
	}

	// Dark theme by default.
	var bg string
	_ = b.Eval(`getComputedStyle(document.body).backgroundColor`, &bg)
	if bg != "rgb(13, 15, 20)" {
		t.Errorf("dark background expected, got %s", bg)
	}

	// Username hints: red, then green.
	set(t, b, "username", "ab")
	h := hints(t, b, "username-reqs")
	if h["length"] != "bad" || h["letters"] != "bad" || h["chars"] != "ok" || h["edges"] != "ok" {
		t.Fatalf("username 'ab' hints: %v", h)
	}
	red := color(t, b, `#username-reqs li[data-req="length"]`)
	set(t, b, "username", "abcdefg") // 7
	if hints(t, b, "username-reqs")["length"] != "bad" {
		t.Fatal("7 characters must be red")
	}
	set(t, b, "username", "_abcdefgh")
	if hints(t, b, "username-reqs")["edges"] != "bad" {
		t.Fatal("leading underscore must be red")
	}
	set(t, b, "username", "ab123456")
	if hints(t, b, "username-reqs")["letters"] != "bad" {
		t.Fatal("2 letters must be red")
	}
	set(t, b, "username", "e2e_user1") // 9 chars, ≥3 letters
	for k, v := range hints(t, b, "username-reqs") {
		if v != "ok" {
			t.Fatalf("username hint %s should be green: %v", k, v)
		}
	}
	green := color(t, b, `#username-reqs li[data-req="length"]`)
	if red == green || red != "rgb(255, 92, 92)" || green != "rgb(63, 212, 122)" {
		t.Fatalf("hint colors: red=%s green=%s", red, green)
	}
	if err := b.WaitFor(`document.getElementById('username-status').textContent.includes('available')`, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	// Password hints at the boundaries.
	set(t, b, "password", "Aa1!aaaaaaa") // 11
	h = hints(t, b, "password-reqs")
	if h["length"] != "bad" || h["upper"] != "ok" || h["special"] != "ok" {
		t.Fatalf("password 11 hints: %v", h)
	}
	set(t, b, "password", "aaaaaaaaaaaa")
	h = hints(t, b, "password-reqs")
	if h["length"] != "ok" || h["upper"] != "bad" || h["digit"] != "bad" || h["special"] != "bad" {
		t.Fatalf("password lower-only hints: %v", h)
	}
	set(t, b, "password", "Aa1 aaaaaaaa")
	if hints(t, b, "password-reqs")["chars"] != "bad" {
		t.Fatal("a space must be red")
	}
	pw := "Correct-Horse-9x"
	set(t, b, "password", pw)
	for k, v := range hints(t, b, "password-reqs") {
		if v != "ok" {
			t.Fatalf("password hint %s should be green", k)
		}
	}

	// Copy arrows.
	set(t, b, "email", "e2e@red-xai.test")
	click(t, b, "copy-email")
	var ec string
	_ = b.Eval(`document.getElementById('emailConfirm').value`, &ec)
	if ec != "e2e@red-xai.test" || !boolJS(t, b, `document.getElementById('email-match').classList.contains('ok')`) {
		t.Fatalf("email copy arrow: %q", ec)
	}
	click(t, b, "copy-password")
	var pc string
	_ = b.Eval(`document.getElementById('passwordConfirm').value`, &pc)
	if pc != pw || !boolJS(t, b, `document.getElementById('password-match').classList.contains('ok')`) {
		t.Fatal("password copy arrow did not copy")
	}
	if !boolJS(t, b, `document.getElementById('copy-email').getAttribute('aria-label').length > 10`) {
		t.Fatal("copy arrows need an accessible label")
	}

	// DOB from the calendar picker.
	set(t, b, "dob-picker", "1995-05-17")
	var dob string
	_ = b.Eval(`document.getElementById('dob').value`, &dob)
	if dob != "05/17/1995" {
		t.Fatalf("calendar → DOB: %q", dob)
	}
	if err := b.WaitFor(`document.getElementById('dob-status').classList.contains('ok')`, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	// 2FA choices: Red-XAI Auth is shown but disabled; No 2FA shows the warning.
	if !boolJS(t, b, `document.querySelector('input[value=redxai_auth]').disabled && document.body.textContent.includes('Coming soon')`) {
		t.Fatal("Red-XAI Auth must be shown as Coming soon and disabled")
	}
	click(t, b, "acknowledgeFalseInfo")
	if err := b.Eval(`(()=>{const r=document.querySelector('input[value=none]'); r.click();})()`, nil); err != nil {
		t.Fatal(err)
	}
	if boolJS(t, b, `document.getElementById('no2fa-wrap').hidden`) {
		t.Fatal("No-2FA warning must show")
	}
	click(t, b, "acceptNo2faRisk")

	// ToS scroll gate.
	if !boolJS(t, b, `document.getElementById('tos-read').disabled && document.getElementById('tos-agree').disabled`) {
		t.Fatal("Read/Agree must start disabled")
	}
	if !boolJS(t, b, `document.getElementById('create').disabled`) {
		t.Fatal("Create must be disabled before the ToS is agreed")
	}
	_ = b.Eval(`(()=>{const x=document.getElementById('tos-box'); x.scrollTop = x.scrollHeight/3;})()`, nil)
	time.Sleep(200 * time.Millisecond)
	if !boolJS(t, b, `document.getElementById('tos-read').disabled`) {
		t.Fatal("Read ToS must stay disabled until the bottom")
	}
	click(t, b, "tos-agree") // disabled: no effect
	_ = b.Eval(`(()=>{const x=document.getElementById('tos-box'); x.scrollTop = x.scrollHeight;})()`, nil)
	if err := b.WaitFor(`!document.getElementById('tos-read').disabled`, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if !boolJS(t, b, `document.getElementById('tos-agree').disabled`) {
		t.Fatal("Agree must stay disabled until Read ToS")
	}
	click(t, b, "tos-read")
	if err := b.WaitFor(`!document.getElementById('tos-agree').disabled`, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	click(t, b, "tos-agree")
	if err := b.WaitFor(`!document.getElementById('create').disabled`, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	// Create the account and land on the account page (cookie session).
	click(t, b, "create")
	if err := b.WaitFor(`location.pathname === '/account' && document.getElementById('info').textContent.includes('e2e_user1')`, 15*time.Second); err != nil {
		var errText string
		_ = b.Eval(`document.getElementById('form-error') ? document.getElementById('form-error').textContent : ''`, &errText)
		t.Fatalf("%v (form error: %q)", err, errText)
	}
	if _, ok := e.Mail.Last("e2e@red-xai.test"); !ok {
		t.Fatal("verification email not sent")
	}

	for _, p := range b.ConsoleProblems() {
		if strings.Contains(p, "Content Security Policy") || strings.HasPrefix(p, "exception") {
			t.Errorf("browser problem: %s", p)
		}
	}
}

func TestHostedPagesE2E(t *testing.T) {
	b := browser(t)
	e, _ := testkit.Start(t)
	// Every hosted page loads under the CSP without errors.
	for _, p := range []string{"/signin", "/forgot-password", "/reset-password", "/verify-email", "/tos", "/privacy"} {
		if err := b.Navigate(e.URL + p); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	if err := b.WaitFor(`document.getElementById('legal').textContent.includes('DRAFT — REQUIRES LAWYER REVIEW')`, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, p := range b.ConsoleProblems() {
		if strings.Contains(p, "Content Security Policy") || strings.HasPrefix(p, "exception") {
			t.Errorf("browser problem: %s", p)
		}
	}
}

func TestCSPViolationsAreDetected(t *testing.T) {
	b := browser(t)
	e, _ := testkit.Start(t)
	if err := b.Navigate(e.URL + "/signin"); err != nil {
		t.Fatal(err)
	}
	_ = b.Eval(`(()=>{const s=document.createElement('style'); s.textContent='body{color:red}'; document.head.appendChild(s);})()`, nil)
	if err := waitProblem(b, "Content Security Policy"); err != nil {
		t.Fatal("the CSP must block inline styles and the e2e must notice: ", err)
	}
}

func waitProblem(b *Browser, sub string) error {
	for i := 0; i < 50; i++ {
		for _, p := range b.ConsoleProblems() {
			if strings.Contains(p, sub) {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("no %q in %v", sub, b.ConsoleProblems())
}

func TestSigninWith2FAE2E(t *testing.T) {
	b := browser(t)
	clk := &testkit.Clock{T: time.Now()}
	e, _ := testkit.Start(t, testkit.Options{Now: clk.Now})
	ctx := context.Background()
	g, err := e.Svc.TosRead(ctx, "accounts", e.Svc.Terms().Version)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.TosAgree(ctx, g); err != nil {
		t.Fatal(err)
	}
	pw := "Correct-Horse-9x"
	res, err := e.Svc.Signup(ctx, accounts.SignupInput{App: "accounts", Username: "totp_user1", Password: pw, PasswordConfirm: pw,
		Email: "totp@red-xai.test", EmailConfirm: "totp@red-xai.test", DOB: time.Now().AddDate(-30, 0, 0).Format("01/02/2006"),
		TosGrant: g, TwoFactor: "app", AcknowledgeFalseInfo: true, IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	key, _ := crypto.DecodeTOTPSecret(res.TOTP.Secret)
	sess, _, err := e.Svc.Authenticate(ctx, res.Session)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.Confirm2FA(ctx, sess, crypto.TOTP(key, clk.Now()), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	clk.Add(31 * time.Second)

	if err := b.Navigate(e.URL + "/signin"); err != nil {
		t.Fatal(err)
	}
	set(t, b, "login", "totp_user1")
	set(t, b, "password", pw)
	click(t, b, "signin-btn")
	if err := b.WaitFor(`!document.getElementById('twofa').hidden`, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	set(t, b, "code", crypto.TOTP(key, clk.Now()))
	_ = b.Eval(`document.querySelector('#twofa button[type=submit]').click()`, nil)
	if err := b.WaitFor(`location.pathname === '/account' && document.getElementById('info').textContent.includes('totp_user1')`, 10*time.Second); err != nil {
		t.Fatal(err)
	}
}
