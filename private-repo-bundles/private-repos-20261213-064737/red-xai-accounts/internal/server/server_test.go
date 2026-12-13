package server_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/testkit"
)

const pw = "Correct-Horse-9x"

type client struct {
	t      *testing.T
	e      *testkit.Env
	cookie string // rxa_session
	bearer string
	origin bool
}

var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c *client) do(method, path string, body any) (int, map[string]any, *http.Response) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, c.e.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.origin {
		req.Header.Set("Origin", c.e.URL)
	}
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "rxa_session", Value: c.cookie})
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := noRedirect.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	for _, ck := range res.Cookies() {
		if ck.Name == "rxa_session" {
			c.cookie = ck.Value
		}
	}
	return res.StatusCode, out, res
}

func (c *client) ok(method, path string, body any) map[string]any {
	c.t.Helper()
	st, out, _ := c.do(method, path, body)
	if st >= 300 {
		c.t.Fatalf("%s %s: %d %v", method, path, st, out)
	}
	return out
}

func (c *client) grant(app string) string {
	c.t.Helper()
	tos := c.ok("GET", "/v1/tos?app="+app, nil)
	g := c.ok("POST", "/v1/tos/read", map[string]any{"app": app, "version": tos["version"], "appVersion": tos["appVersion"]})["grant"].(string)
	c.ok("POST", "/v1/tos/agree", map[string]any{"grant": g})
	return g
}

func dob(years int) string { return time.Now().AddDate(-years, 0, -1).Format("01/02/2006") }

func signupBody(c *client, app, user, email string, age int) map[string]any {
	return map[string]any{"app": app, "username": user, "password": pw, "passwordConfirm": pw, "email": email, "emailConfirm": email,
		"dob": dob(age), "tosGrant": c.grant(app), "twoFactor": "none", "acceptNo2faRisk": true, "acknowledgeFalseInfo": true}
}

func TestSignupHTTPRulesAndCookies(t *testing.T) {
	e, _ := testkit.Start(t)
	c := &client{t: t, e: e}

	// Rule boundaries over HTTP (same rules as quick sign-up in apps).
	cases := []struct {
		name string
		mut  func(map[string]any)
		want string
	}{
		{"username 7", func(b map[string]any) { b["username"] = "abcdefg" }, "username_short"},
		{"username edge", func(b map[string]any) { b["username"] = "_abcdefgh" }, "username_edges"},
		{"password 11", func(b map[string]any) { b["password"], b["passwordConfirm"] = "Aa1!aaaaaaa", "Aa1!aaaaaaa" }, "password_short"},
		{"dob 12", func(b map[string]any) { b["dob"] = time.Now().AddDate(-13, 0, 1).Format("01/02/2006") }, "under_min_age"},
		{"dob 101", func(b map[string]any) { b["dob"] = dob(101) }, "dob_range"},
		{"disposable", func(b map[string]any) { b["email"], b["emailConfirm"] = "x@mailinator.com", "x@mailinator.com" }, "email_disposable"},
		{"dns retry", func(b map[string]any) { b["email"], b["emailConfirm"] = "x@flaky.test", "x@flaky.test" }, "email_unverifiable"},
	}
	for _, tc := range cases {
		b := signupBody(c, "accounts", "good_user1", "good1@red-xai.test", 30)
		tc.mut(b)
		st, out, _ := c.do("POST", "/v1/signup", b)
		if out["error"] != tc.want {
			t.Errorf("%s: got %d %v, want %s", tc.name, st, out, tc.want)
		}
		if tc.want == "under_min_age" && (st != 403 || !strings.Contains(out["message"].(string), "13")) {
			t.Errorf("under-13 must be a clear 403: %d %v", st, out)
		}
		if tc.want == "email_unverifiable" && st != 503 {
			t.Errorf("email_unverifiable should be 503, got %d", st)
		}
	}

	// App sign-up (no Origin): the session token comes back in the body, no cookie.
	app := &client{t: t, e: e}
	out := app.ok("POST", "/v1/signup", signupBody(app, "rotten-apple", "app_user_one", "appuser@red-xai.test", 30))
	if tok, _ := out["session"].(string); !strings.HasPrefix(tok, "rxa_s_") || app.cookie != "" {
		t.Fatalf("app signup: session %v cookie %q", out["session"], app.cookie)
	}

	// Gmail variants fold for uniqueness.
	g1 := &client{t: t, e: e}
	g1.ok("POST", "/v1/signup", signupBody(g1, "accounts", "gmail_user1", "john.smith@gmail.com", 30))
	st, o2, _ := g1.do("POST", "/v1/signup", signupBody(g1, "accounts", "gmail_user2", "johnsmith+x@googlemail.com", 30))
	if st != 409 || o2["error"] != "email_taken" {
		t.Fatalf("gmail variant: %d %v", st, o2)
	}

	// Hosted page sign-up (Origin = issuer): cookie set, token not in the body.
	web := &client{t: t, e: e, origin: true}
	out = web.ok("POST", "/v1/signup", signupBody(web, "accounts", "web_user_one", "webuser@red-xai.test", 30))
	if out["session"] != "" && out["session"] != nil || web.cookie == "" {
		t.Fatalf("web signup: session in body %v, cookie %q", out["session"], web.cookie)
	}
	me := web.ok("GET", "/v1/me", nil)
	if me["username"] != "web_user_one" || me["ageBand"] != "18plus" {
		t.Fatalf("me: %v", me)
	}
	if _, has := me["dob"]; has {
		t.Fatal("the self view must not include the DOB")
	}
	// CSRF: a cookie write without our Origin is refused.
	web.origin = false
	if st, out, _ := web.do("POST", "/v1/logout", map[string]any{}); st != 403 || out["error"] != "bad_origin" {
		t.Fatalf("csrf: %d %v", st, out)
	}
	// Security headers + CSP on pages.
	_, _, res := web.do("GET", "/signup", nil)
	if !strings.Contains(res.Header.Get("Content-Security-Policy"), "style-src 'self'") || res.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("headers: %v", res.Header)
	}
}

// --- OIDC ---

func pkce() (verifier, challenge string) {
	verifier = strings.Repeat("v", 20) + crypto.Token("")[:30]
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func authorizeURL(client, redirect, challenge string, extra ...string) string {
	q := url.Values{"client_id": {client}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {"openid profile email"},
		"state": {"st8"}, "nonce": {"n0nce"}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}}
	for i := 0; i+1 < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return "/oauth2/authorize?" + q.Encode()
}

func form(t *testing.T, e *testkit.Env, path string, v url.Values, basic ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("POST", e.URL+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if len(basic) == 2 {
		req.SetBasicAuth(basic[0], basic[1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out := map[string]any{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	return res.StatusCode, out
}

// verifyJWT checks an ES256 token against the published JWKS and returns its claims.
func verifyJWT(t *testing.T, e *testkit.Env, tok string) map[string]any {
	t.Helper()
	res, err := http.Get(e.URL + "/oauth2/jwks")
	if err != nil {
		t.Fatal(err)
	}
	var jwks struct {
		Keys []struct{ Kid, Crv, X, Y, Alg string }
	}
	_ = json.NewDecoder(res.Body).Decode(&jwks)
	res.Body.Close()
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("not a JWT: %q", tok)
	}
	var hdr struct{ Alg, Kid, Typ string }
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &hdr)
	if hdr.Alg != "ES256" {
		t.Fatalf("alg %s", hdr.Alg)
	}
	for _, k := range jwks.Keys {
		if k.Kid != hdr.Kid {
			continue
		}
		xb, _ := base64.RawURLEncoding.DecodeString(k.X)
		yb, _ := base64.RawURLEncoding.DecodeString(k.Y)
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(xb), Y: new(big.Int).SetBytes(yb)}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
			t.Fatal("JWT signature does not verify against JWKS")
		}
		pb, _ := base64.RawURLEncoding.DecodeString(parts[1])
		c := map[string]any{}
		_ = json.Unmarshal(pb, &c)
		c["_typ"] = hdr.Typ
		return c
	}
	t.Fatalf("kid %s not in JWKS", hdr.Kid)
	return nil
}

func TestOIDCFlow(t *testing.T) {
	e, _ := testkit.Start(t)
	u := &client{t: t, e: e, origin: true}
	u.ok("POST", "/v1/signup", signupBody(u, "accounts", "oidc_user1", "oidc@red-xai.test", 30))

	// Discovery.
	disc := u.ok("GET", "/.well-known/openid-configuration", nil)
	if disc["issuer"] != e.URL || disc["jwks_uri"] != e.URL+"/oauth2/jwks" {
		t.Fatalf("discovery: %v", disc)
	}

	// Not signed in → hosted sign-in with a safe return path.
	anon := &client{t: t, e: e}
	_, chal := pkce()
	_, _, res := anon.do("GET", authorizeURL("rotten-apple", "https://ra.red-xai.test/cb", chal), nil)
	if loc := res.Header.Get("Location"); res.StatusCode != 302 || !strings.HasPrefix(loc, "/signin?app=rotten-apple&return=%2Foauth2%2Fauthorize%3F") {
		t.Fatalf("anon authorize: %d %q", res.StatusCode, loc)
	}
	// Unregistered redirect → error page, never a redirect.
	_, _, res = u.do("GET", authorizeURL("rotten-apple", "https://evil.example/cb", chal), nil)
	if res.StatusCode != 400 {
		t.Fatalf("bad redirect: %d", res.StatusCode)
	}
	// Missing PKCE → error back to the app.
	_, _, res = u.do("GET", authorizeURL("rotten-apple", "https://ra.red-xai.test/cb", "short"), nil)
	if loc, _ := url.Parse(res.Header.Get("Location")); res.StatusCode != 302 || loc.Query().Get("error") != "invalid_request" {
		t.Fatalf("pkce required: %d %v", res.StatusCode, res.Header.Get("Location"))
	}

	// Loopback redirect on an arbitrary port (registered without a port).
	redirect := "http://127.0.0.1:53117/oauth2/callback"
	ver, chal := pkce()
	_, _, res = u.do("GET", authorizeURL("rotten-apple", redirect, chal), nil)
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != 302 || loc.Host != "127.0.0.1:53117" || loc.Query().Get("state") != "st8" || loc.Query().Get("iss") != e.URL {
		t.Fatalf("authorize: %d %v", res.StatusCode, loc)
	}
	code := loc.Query().Get("code")

	// Wrong verifier fails.
	_, chal2 := pkce()
	_, _, res2 := u.do("GET", authorizeURL("rotten-apple", redirect, chal2), nil)
	l2, _ := url.Parse(res2.Header.Get("Location"))
	if st, out := form(t, e, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"rotten-apple"},
		"code": {l2.Query().Get("code")}, "redirect_uri": {redirect}, "code_verifier": {ver}}); st != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("PKCE mismatch: %d %v", st, out)
	}

	st, tok := form(t, e, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"rotten-apple"},
		"code": {code}, "redirect_uri": {redirect}, "code_verifier": {ver}})
	if st != 200 {
		t.Fatalf("token: %d %v", st, tok)
	}
	at := verifyJWT(t, e, tok["access_token"].(string))
	if at["_typ"] != "at+jwt" || at["iss"] != e.URL || at["aud"] != "rotten-apple" || at["auth_time"] == nil || at["preferred_username"] != "oidc_user1" {
		t.Fatalf("access token claims: %v", at)
	}
	if amr, _ := at["amr"].([]any); len(amr) != 1 || amr[0] != "pwd" {
		t.Fatalf("amr: %v", at["amr"])
	}
	id := verifyJWT(t, e, tok["id_token"].(string))
	if id["nonce"] != "n0nce" || id["email"] != "oidc@red-xai.test" || id["age_band"] != "18plus" {
		t.Fatalf("id token: %v", id)
	}
	// Code is single-use.
	if st, _ := form(t, e, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"rotten-apple"},
		"code": {code}, "redirect_uri": {redirect}, "code_verifier": {ver}}); st != 400 {
		t.Fatal("code reuse must fail")
	}
	// userinfo.
	ui := &client{t: t, e: e, bearer: tok["access_token"].(string)}
	info := ui.ok("GET", "/oauth2/userinfo", nil)
	if info["sub"] != at["sub"] || info["twofactor"] != "none" {
		t.Fatalf("userinfo: %v", info)
	}
	// Refresh rotation and reuse detection.
	r1 := tok["refresh_token"].(string)
	st, t2 := form(t, e, "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {"rotten-apple"}, "refresh_token": {r1}})
	if st != 200 || t2["refresh_token"] == r1 {
		t.Fatalf("refresh: %d %v", st, t2)
	}
	if st, _ := form(t, e, "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {"rotten-apple"}, "refresh_token": {r1}}); st != 400 {
		t.Fatal("refresh reuse must fail")
	}
	if st, _ := form(t, e, "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {"rotten-apple"}, "refresh_token": {t2["refresh_token"].(string)}}); st != 400 {
		t.Fatal("reuse must revoke the whole family")
	}
	// Confidential client needs its secret.
	if st, _ := form(t, e, "/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {"gendragoon-backend"}, "refresh_token": {"x"}}); st != 401 {
		t.Fatalf("confidential client without secret: %d", st)
	}
}

func TestOIDCMinAgeAndSessionGrant(t *testing.T) {
	e, _ := testkit.Start(t)
	teen := &client{t: t, e: e, origin: true}
	teen.ok("POST", "/v1/signup", signupBody(teen, "accounts", "teen_user1", "teen@red-xai.test", 15))
	_, chal := pkce()
	_, _, res := teen.do("GET", authorizeURL("adults", "https://adults.red-xai.test/cb", chal), nil)
	if loc, _ := url.Parse(res.Header.Get("Location")); loc == nil || loc.Query().Get("error") != "access_denied" {
		t.Fatalf("under app min age: %d %v", res.StatusCode, res.Header.Get("Location"))
	}

	// Quick sign-up inside Gendragoon (per-app ToS) then exchange the fresh session for tokens.
	g := &client{t: t, e: e}
	out := g.ok("POST", "/v1/signup", signupBody(g, "gendragoon", "dragon_user1", "dragon@red-xai.test", 20))
	sess := out["session"].(string)
	if acc := out["account"].(map[string]any); !strings.Contains(strings.Join(toStrings(acc["appTos"]), ","), "gendragoon=gendragoon-tos-2026-10-19") {
		t.Fatalf("app ToS not recorded: %v", acc["appTos"])
	}
	v := url.Values{"grant_type": {"urn:red-xai:grant-type:session"}, "client_id": {"gendragoon"}, "subject_token": {sess}, "scope": {"openid profile"}}
	st, tok := form(t, e, "/oauth2/token", v)
	if st != 200 {
		t.Fatalf("session grant: %d %v", st, tok)
	}
	at := verifyJWT(t, e, tok["access_token"].(string))
	if at["app_tos_version"] != "gendragoon-tos-2026-10-19" || at["aud"] != "gendragoon" {
		t.Fatalf("session grant claims: %v", at)
	}
	if st, _ := form(t, e, "/oauth2/token", v); st != 400 {
		t.Fatal("a session can be exchanged once")
	}
	v.Set("client_id", "adults")
	if st, out := form(t, e, "/oauth2/token", v); st != 400 || out["error"] != "unauthorized_client" {
		t.Fatalf("third-party session grant: %d %v", st, out)
	}
	// /v1/tos?app=gendragoon carries both documents.
	tos := g.ok("GET", "/v1/tos?app=gendragoon", nil)
	if tos["appVersion"] != "gendragoon-tos-2026-10-19" || !strings.Contains(tos["text"].(string), "DRAFT — REQUIRES LAWYER REVIEW") {
		t.Fatalf("tos: %v", tos["appVersion"])
	}
	// HTML comments are stripped from served terms.
	for _, k := range []string{"text", "appText", "privacyText"} {
		if strings.Contains(tos[k].(string), "<!--") {
			t.Fatalf("%s still has an HTML comment: %q", k, tos[k])
		}
	}
	if tos["appText"] != "Gendragoon terms text." {
		t.Fatalf("appText: %q", tos["appText"])
	}
	// appVersion is required on Read ToS when the app has its own terms.
	if st, out, _ := g.do("POST", "/v1/tos/read", map[string]any{"app": "gendragoon", "version": tos["version"]}); st != 400 || out["error"] != "tos_app_version_required" {
		t.Fatalf("missing appVersion: %d %v", st, out)
	}
	if st, out, _ := g.do("POST", "/v1/tos/read", map[string]any{"app": "gendragoon", "version": tos["version"], "appVersion": "old"}); st != 409 || out["error"] != "tos_changed" {
		t.Fatalf("stale appVersion: %d %v", st, out)
	}
	// Apps without their own terms do not need appVersion.
	g.ok("POST", "/v1/tos/read", map[string]any{"app": "rotten-apple", "version": tos["version"]})
}

func toStrings(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			out = append(out, x.(string))
		}
	}
	return out
}

var tokenRe = regexp.MustCompile(`#token=(rxa_e_[A-Za-z0-9_-]+)`)

func TestOwnerEndpointsRequire2FAAndAudit(t *testing.T) {
	clk := &testkit.Clock{T: time.Now()}
	e, backendSecret := testkit.Start(t, testkit.Options{Now: clk.Now})
	ow := &client{t: t, e: e}
	b := signupBody(ow, "accounts", "owner_one", "owner1@red-xai.test", 40)
	b["twoFactor"], b["acceptNo2faRisk"] = "app", false
	out := ow.ok("POST", "/v1/signup", b)
	ow.bearer = out["session"].(string)
	secret := out["totp"].(map[string]any)["secret"].(string)
	key, _ := crypto.DecodeTOTPSecret(secret)
	// Owner endpoints refuse a session that has not finished 2FA.
	if st, _, _ := ow.do("GET", "/v1/owner/accounts", nil); st != 403 {
		t.Fatalf("owner before 2FA: %d", st)
	}
	ow.ok("POST", "/v1/me/2fa/confirm", map[string]any{"code": crypto.TOTP(key, clk.Now())})
	m, ok := e.Mail.Last("owner1@red-xai.test")
	if !ok {
		t.Fatal("no verification email")
	}
	ow.ok("POST", "/v1/email/verify", map[string]any{"token": tokenRe.FindStringSubmatch(m.Body)[1]})

	// A fresh login with 2FA gives an owner session.
	clk.Add(31 * time.Second)
	lg := &client{t: t, e: e}
	ch := lg.ok("POST", "/v1/login", map[string]any{"login": "owner1@red-xai.test", "password": pw})
	if ch["step"] != "2fa" {
		t.Fatalf("owner login must ask for 2FA: %v", ch)
	}
	fin := lg.ok("POST", "/v1/login/2fa", map[string]any{"challenge": ch["challenge"], "code": crypto.TOTP(key, clk.Now())})
	lg.bearer = fin["session"].(string)
	list := lg.ok("GET", "/v1/owner/accounts", nil)
	if list["total"].(float64) < 1 {
		t.Fatalf("owner list: %v", list)
	}
	audit := lg.ok("GET", "/v1/owner/audit", nil)
	found := false
	for _, x := range audit["entries"].([]any) {
		en := x.(map[string]any)
		if en["action"] == "owner.read" && strings.Contains(en["actor"].(string), "owner1@red-xai.test") {
			found = true
		}
	}
	if !found {
		t.Fatal("owner reads must be audit-logged with the owner's email")
	}
	if v := lg.ok("GET", "/v1/owner/audit/verify", nil); v["intact"] != true {
		t.Fatalf("audit chain: %v", v)
	}
	// Owner import: same rules, 13+ enforced.
	imp := lg.ok("POST", "/v1/owner/import", map[string]any{"app": "gendragoon", "users": []map[string]any{
		{"username": "imported_one", "email": "imp1@red-xai.test", "dob": dob(30), "tosVersion": "gendragoon-tos-2026-10-19", "twoFactor": "none"},
		{"username": "imported_kid", "email": "imp2@red-xai.test", "dob": dob(10), "twoFactor": "none"},
	}})
	rs := imp["results"].([]any)
	if rs[0].(map[string]any)["error"] != nil || rs[1].(map[string]any)["error"] != "under_min_age" {
		t.Fatalf("import: %v", rs)
	}

	// Owner OIDC scope: an owner signed in with 2FA gets it; moderation accepts the access token; every use is audited.
	lg.cookie = lg.bearer
	ver, chal := pkce()
	_, _, ares := lg.do("GET", authorizeURL("rotten-apple", "https://ra.red-xai.test/cb", chal, "scope", "openid profile owner"), nil)
	aloc, _ := url.Parse(ares.Header.Get("Location"))
	st, otok := form(t, e, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"rotten-apple"},
		"code": {aloc.Query().Get("code")}, "redirect_uri": {"https://ra.red-xai.test/cb"}, "code_verifier": {ver}})
	if st != 200 || !strings.Contains(otok["scope"].(string), "owner") {
		t.Fatalf("owner scope token: %d %v", st, otok)
	}
	oat := verifyJWT(t, e, otok["access_token"].(string))
	if amr := toStrings(oat["amr"]); len(amr) != 2 || amr[0] != "pwd" || amr[1] != "otp" {
		t.Fatalf("owner amr: %v", amr)
	}
	tc := &client{t: t, e: e, bearer: otok["access_token"].(string)}
	tc.ok("GET", "/v1/owner/accounts", nil)
	used := false
	for _, x := range lg.ok("GET", "/v1/owner/audit", nil)["entries"].([]any) {
		en := x.(map[string]any)
		if en["action"] == "owner.token_use" && strings.Contains(en["actor"].(string), "via token client=rotten-apple") {
			used = true
		}
	}
	if !used {
		t.Fatal("owner token use must be audit-logged")
	}

	// A normal user is refused.
	n := &client{t: t, e: e}
	n.bearer = n.ok("POST", "/v1/signup", signupBody(n, "accounts", "normal_user", "normal@red-xai.test", 30))["session"].(string)
	if st, _, _ := n.do("GET", "/v1/owner/accounts", nil); st != 403 {
		t.Fatalf("non-owner: %d", st)
	}
	// A normal user asking for the owner scope does not get it.
	n.cookie = n.bearer
	nver, nchal := pkce()
	_, _, nres := n.do("GET", authorizeURL("rotten-apple", "https://ra.red-xai.test/cb", nchal, "scope", "openid owner"), nil)
	nloc, _ := url.Parse(nres.Header.Get("Location"))
	_, ntok := form(t, e, "/oauth2/token", url.Values{"grant_type": {"authorization_code"}, "client_id": {"rotten-apple"},
		"code": {nloc.Query().Get("code")}, "redirect_uri": {"https://ra.red-xai.test/cb"}, "code_verifier": {nver}})
	if strings.Contains(ntok["scope"].(string), "owner") {
		t.Fatalf("non-owner got the owner scope: %v", ntok["scope"])
	}
	if st, out, _ := (&client{t: t, e: e, bearer: ntok["access_token"].(string)}).do("GET", "/v1/owner/accounts", nil); st != 403 || out["error"] != "insufficient_scope" {
		t.Fatalf("non-owner token: %d %v", st, out)
	}
	n.cookie = ""
	// Ban across apps: the user's sessions stop working.
	nid := n.ok("GET", "/v1/me", nil)["id"].(string)
	lg.ok("POST", "/v1/owner/accounts/"+nid+"/ban", map[string]any{"reason": "test", "untilMs": clk.Now().Add(time.Hour).UnixMilli()})
	if st, out, _ := n.do("GET", "/v1/me", nil); st < 400 {
		t.Fatalf("banned user still signed in: %d %v", st, out)
	}
	// The ban shows up in the app event feed (cursor polling).
	evc := func(q string) map[string]any {
		req, _ := http.NewRequest("GET", e.URL+"/v1/apps/events"+q, nil)
		req.SetBasicAuth("gendragoon-backend", backendSecret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out := map[string]any{}
		_ = json.NewDecoder(res.Body).Decode(&out)
		if res.StatusCode != 200 {
			t.Fatalf("events: %d %v", res.StatusCode, out)
		}
		return out
	}
	page := evc("?since=0&limit=1")
	evs := page["events"].([]any)
	if len(evs) != 1 || page["hasMore"] != false && page["hasMore"] != true {
		t.Fatalf("events page: %v", page)
	}
	all := evc("?since=0")
	var banned bool
	for _, x := range all["events"].([]any) {
		ev := x.(map[string]any)
		if ev["type"] == "account.banned" && ev["account"] == nid && ev["seq"].(float64) > 0 && ev["untilMs"].(float64) > 0 {
			banned = true
		}
	}
	if !banned {
		t.Fatalf("no account.banned event: %v", all)
	}
	if after := evc(fmt.Sprintf("?since=%d", int64(all["next"].(float64)))); len(after["events"].([]any)) != 0 || after["hasMore"] != false {
		t.Fatalf("cursor past the end: %v", after)
	}
}

func TestForwardedClientIPAndRules(t *testing.T) {
	e, secret := testkit.Start(t)
	forgot := func(ip string, basic bool) int {
		req, _ := http.NewRequest("POST", e.URL+"/v1/password/forgot", strings.NewReader(`{"email":"nobody@red-xai.test"}`))
		req.Header.Set("Content-Type", "application/json")
		if ip != "" {
			req.Header.Set("X-RedXAI-Client-IP", ip)
		}
		if basic {
			req.SetBasicAuth("gendragoon-backend", secret)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	// 10 per hour per IP: exhaust it for a forwarded IP from the confidential client.
	for i := 0; i < 10; i++ {
		if st := forgot("203.0.113.9", true); st != 202 {
			t.Fatalf("forgot %d: %d", i, st)
		}
	}
	if st := forgot("203.0.113.9", true); st != 429 {
		t.Fatalf("forwarded IP should be limited: %d", st)
	}
	if st := forgot("203.0.113.10", true); st != 202 {
		t.Fatalf("another forwarded IP is separate: %d", st)
	}
	// Without the client secret the header is ignored: the request counts against the real peer, not 203.0.113.9.
	if st := forgot("203.0.113.9", false); st != 202 {
		t.Fatalf("header without client auth must be ignored: %d", st)
	}
	// A public client cannot forward IPs either.
	req, _ := http.NewRequest("POST", e.URL+"/v1/password/forgot", strings.NewReader(`{"email":"nobody@red-xai.test"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-RedXAI-Client-IP", "203.0.113.9")
	req.SetBasicAuth("rotten-apple", "")
	if res, _ := http.DefaultClient.Do(req); res.StatusCode != 202 {
		t.Fatalf("public client forwarding: %d", res.StatusCode)
	}

	c := &client{t: t, e: e}
	r := c.ok("GET", "/v1/rules?app=adults", nil)
	if r["minAge"].(float64) != 18 || c.ok("GET", "/v1/rules", nil)["minAge"].(float64) != 13 {
		t.Fatalf("rules minAge: %v", r["minAge"])
	}
}

var smsRe = regexp.MustCompile(`\b\d{6}\b`)

func TestPhoneSignupResendAndAMR(t *testing.T) {
	e, _ := testkit.Start(t)
	c := &client{t: t, e: e}
	b := signupBody(c, "gendragoon", "phone_user1", "phone@red-xai.test", 25)
	b["twoFactor"], b["phone"], b["acceptNo2faRisk"] = "phone", "+1 555 555 0123", false
	out := c.ok("POST", "/v1/signup", b)
	c.bearer = out["session"].(string)
	first := e.SMS.Last("+15555550123")
	if first == "" {
		t.Fatal("no signup code sent")
	}
	if r := c.ok("POST", "/v1/signup/resend-sms", map[string]any{}); r["phoneMasked"] != "+1******0123" {
		t.Fatalf("resend: %v", r)
	}
	if st, out, _ := c.do("POST", "/v1/signup/resend-sms", map[string]any{}); st != 429 {
		t.Fatalf("second resend within 30s must be limited: %d %v", st, out)
	}
	c.ok("POST", "/v1/me/2fa/confirm", map[string]any{"code": smsRe.FindString(e.SMS.Last("+15555550123"))})
	if st, _, _ := c.do("POST", "/v1/signup/resend-sms", map[string]any{}); st != 400 {
		t.Fatal("no resend once the phone is confirmed")
	}
	// Phone login → amr [pwd sms] in the session-grant tokens.
	lg := &client{t: t, e: e}
	ch := lg.ok("POST", "/v1/login", map[string]any{"app": "gendragoon", "login": "phone_user1", "password": pw})
	fin := lg.ok("POST", "/v1/login/2fa", map[string]any{"challenge": ch["challenge"], "code": smsRe.FindString(e.SMS.Last("+15555550123"))})
	st, tok := form(t, e, "/oauth2/token", url.Values{"grant_type": {"urn:red-xai:grant-type:session"}, "client_id": {"gendragoon"},
		"subject_token": {fin["session"].(string)}, "scope": {"openid profile email"}})
	if st != 200 {
		t.Fatalf("session grant: %d %v", st, tok)
	}
	for _, name := range []string{"access_token", "id_token"} {
		cl := verifyJWT(t, e, tok[name].(string))
		if amr := toStrings(cl["amr"]); len(amr) != 2 || amr[0] != "pwd" || amr[1] != "sms" {
			t.Fatalf("%s amr: %v", name, amr)
		}
		if cl["email"] != "phone@red-xai.test" || cl["email_verified"] != false || cl["preferred_username"] != "phone_user1" {
			t.Fatalf("%s profile/email claims: %v", name, cl)
		}
	}
	ui := (&client{t: t, e: e, bearer: tok["access_token"].(string)}).ok("GET", "/oauth2/userinfo", nil)
	if ui["email"] != "phone@red-xai.test" || ui["preferred_username"] != "phone_user1" || ui["email_verified"] != false {
		t.Fatalf("userinfo: %v", ui)
	}
}

func TestReservedExampleDomainsOnlyBlockedInProduction(t *testing.T) {
	dev, _ := testkit.Start(t)
	c := &client{t: t, e: dev}
	if st, out, _ := c.do("POST", "/v1/signup", signupBody(c, "accounts", "example_user1", "someone@example.com", 30)); st != 201 {
		t.Fatalf("dev/test must allow example.com: %d %v", st, out)
	}
	prod, _ := testkit.Start(t, testkit.Options{Production: true})
	p := &client{t: t, e: prod}
	for _, addr := range []string{"someone@example.com", "a@example.net", "b@mail.example.org"} {
		st, out, _ := p.do("POST", "/v1/signup", signupBody(p, "accounts", "example_user1", addr, 30))
		if st != 400 || out["error"] != "email_disposable" {
			t.Fatalf("production must refuse %s: %d %v", addr, st, out)
		}
		if r := p.ok("POST", "/v1/validate/email", map[string]any{"email": addr}); r["ok"] != false {
			t.Fatalf("live check must refuse %s in production: %v", addr, r)
		}
	}
}
