// Package server is the HTTP layer: JSON API, OIDC endpoints and the hosted pages.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/oidc"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/web"
)

// CookieName is the hosted pages' session cookie.
const CookieName = "rxa_session"

// CSP is the Content-Security-Policy of every response.
const CSP = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"

// Server wires the HTTP handlers.
type Server struct {
	Svc  *accounts.Service
	OIDC *oidc.Provider
	// Issuer is the public origin (scheme://host[:port]); cookie-authenticated writes must come from it.
	Issuer string
	// SecureCookies marks the session cookie Secure (on outside --dev).
	SecureCookies bool
	// TrustProxy takes the client IP from X-Forwarded-For (only behind a trusted reverse proxy).
	TrustProxy bool
	mux        *http.ServeMux
}

// Handler builds the router.
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	s.mux = m
	// OIDC
	m.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.OIDC.Discovery()) })
	m.HandleFunc("GET /oauth2/jwks", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.OIDC.Keys.JWKS()) })
	m.HandleFunc("GET /oauth2/authorize", s.authorize)
	m.HandleFunc("POST /oauth2/token", s.token)
	m.HandleFunc("GET /oauth2/userinfo", s.userinfo)
	m.HandleFunc("POST /oauth2/userinfo", s.userinfo)
	m.HandleFunc("POST /oauth2/revoke", s.revoke)
	// public API
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"ok": true}) })
	m.HandleFunc("GET /v1/rules", s.rules)
	m.HandleFunc("GET /v1/tos", s.tos)
	m.HandleFunc("POST /v1/tos/read", s.tosRead)
	m.HandleFunc("POST /v1/tos/agree", s.tosAgree)
	m.HandleFunc("POST /v1/validate/username", s.validateUsername)
	m.HandleFunc("POST /v1/validate/password", s.validatePassword)
	m.HandleFunc("POST /v1/validate/email", s.validateEmail)
	m.HandleFunc("POST /v1/validate/dob", s.validateDOB)
	m.HandleFunc("POST /v1/signup", s.signup)
	m.HandleFunc("POST /v1/login", s.login)
	m.HandleFunc("POST /v1/login/2fa", s.login2fa)
	m.HandleFunc("POST /v1/login/2fa/resend", s.login2faResend)
	m.HandleFunc("POST /v1/logout", s.authed(false, s.logout))
	m.HandleFunc("POST /v1/email/verify", s.verifyEmail)
	m.HandleFunc("POST /v1/email/resend", s.authed(false, s.resendEmail))
	m.HandleFunc("POST /v1/password/forgot", s.forgot)
	m.HandleFunc("POST /v1/password/reset", s.reset)
	m.HandleFunc("POST /v1/webhooks/didit", s.didit)
	// signed-in
	m.HandleFunc("GET /v1/me", s.authed(false, s.me))
	m.HandleFunc("POST /v1/me/tos", s.authed(false, s.meTos))
	m.HandleFunc("POST /v1/me/2fa/setup", s.authed(false, s.setup2fa))
	m.HandleFunc("POST /v1/me/2fa/confirm", s.authed(false, s.confirm2fa))
	m.HandleFunc("POST /v1/me/2fa/send-code", s.authed(false, s.sendCode))
	m.HandleFunc("POST /v1/signup/resend-sms", s.authed(false, s.resendSignupSMS))
	m.HandleFunc("POST /v1/me/2fa/disable", s.authed(true, s.disable2fa))
	m.HandleFunc("GET /v1/me/sessions", s.authed(true, s.sessions))
	m.HandleFunc("POST /v1/me/sessions/revoke", s.authed(true, s.revokeSession))
	m.HandleFunc("POST /v1/me/sessions/revoke-all", s.authed(true, s.revokeAll))
	m.HandleFunc("POST /v1/me/developer", s.authed(true, s.developer))
	m.HandleFunc("POST /v1/me/password", s.authed(true, s.changePassword))
	m.HandleFunc("POST /v1/me/delete", s.authed(false, s.deleteMe))
	m.HandleFunc("POST /v1/me/age-verification", s.authed(true, s.ageVerification))
	// app back channel
	m.HandleFunc("GET /v1/apps/accounts/{sub}/status", s.appAuthed(s.appStatus))
	m.HandleFunc("GET /v1/apps/events", s.appAuthed(s.appEvents))
	// owner
	m.HandleFunc("GET /v1/owner/accounts", s.owner(s.ownerList))
	m.HandleFunc("GET /v1/owner/accounts/{id}", s.owner(s.ownerGet))
	m.HandleFunc("POST /v1/owner/accounts/{id}/{action}", s.owner(s.ownerAction))
	m.HandleFunc("GET /v1/owner/audit", s.owner(s.ownerAudit))
	m.HandleFunc("GET /v1/owner/audit/verify", s.owner(s.ownerAuditVerify))
	m.HandleFunc("GET /v1/owner/apps", s.owner(s.ownerApps))
	m.HandleFunc("POST /v1/owner/apps", s.owner(s.ownerRegisterApp))
	m.HandleFunc("POST /v1/owner/import", s.owner(s.ownerImport))
	// hosted pages
	static, _ := fs.Sub(web.Files, "static")
	m.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))
	for _, p := range []string{"signup", "signin", "verify-email", "reset-password", "forgot-password", "account", "tos", "privacy"} {
		page := p
		m.HandleFunc("GET /"+page, func(w http.ResponseWriter, r *http.Request) { s.page(w, page) })
	}
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/signin", http.StatusFound) })
	return s.headers(m)
}

func (s *Server) page(w http.ResponseWriter, name string) {
	b, err := web.Files.ReadFile("static/" + name + ".html")
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (s *Server) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", CSP)
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("X-Frame-Options", "DENY")
		hd.Set("Referrer-Policy", "same-origin") // not no-referrer: Chrome then sends "Origin: null" on same-origin POSTs
		hd.Set("Cross-Origin-Opener-Policy", "same-origin")
		hd.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		if s.SecureCookies {
			hd.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		limit := int64(64 << 10)
		if r.URL.Path == "/v1/owner/import" {
			limit = 1 << 20
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		h.ServeHTTP(w, r)
	})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	e := accounts.AsError(err)
	if e.Status == 429 {
		w.Header().Set("Retry-After", strconv.Itoa(accounts.RetryAfter(e)))
	}
	st := e.Status
	if st == 0 {
		st = 400
	}
	writeJSON(w, st, e)
}

func readJSON(r *http.Request, v any) error {
	ct := r.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		return &accounts.Error{Status: 415, Code: "bad_content_type", Message: "Send JSON (Content-Type: application/json)."}
	}
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return &accounts.Error{Status: 400, Code: "bad_json", Message: "The request body is not valid JSON."}
	}
	return nil
}

// ClientIPHeader carries the end user's IP from a registered confidential client's backend.
const ClientIPHeader = "X-RedXAI-Client-IP"

// ip is the client IP for rate limits and IP hashes. X-RedXAI-Client-IP is honoured only when the request is
// authenticated as a registered confidential client by its client secret (HTTP Basic, or client_secret in a
// form body that was already parsed); from anyone else it is ignored.
func (s *Server) ip(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get(ClientIPHeader)); v != "" {
		if fwd := net.ParseIP(v); fwd != nil && s.confidentialClient(r) {
			return fwd.String()
		}
	}
	return s.directIP(r)
}

func (s *Server) confidentialClient(r *http.Request) bool {
	id, secret, ok := r.BasicAuth()
	if !ok && r.PostForm != nil {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id == "" || secret == "" {
		return false
	}
	app, err := s.Svc.AuthenticateApp(r.Context(), id, secret)
	return err == nil && !app.Public
}

func (s *Server) directIP(r *http.Request) string {
	if s.TrustProxy {
		if f := r.Header.Get("X-Forwarded-For"); f != "" {
			return strings.TrimSpace(strings.Split(f, ",")[0])
		}
	}
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return h
}

// sameOrigin is true when Origin (or, failing that, Referer) is the issuer.
func (s *Server) sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		if ref := r.Header.Get("Referer"); ref != "" {
			if u, err := url.Parse(ref); err == nil {
				o = u.Scheme + "://" + u.Host
			}
		}
	}
	return o != "" && o == s.Issuer
}

func (s *Server) setCookie(w http.ResponseWriter, tok string, maxAge ...int) {
	age := int(accounts.SessionLifetime.Seconds())
	if len(maxAge) > 0 {
		age = maxAge[0]
	}
	cookie := &http.Cookie{Name: CookieName, Value: tok, Path: "/", HttpOnly: true, Secure: s.SecureCookies,
		SameSite: http.SameSiteLaxMode}
	// MaxAge=0 intentionally creates a browser-session cookie.
	if age > 0 {
		cookie.MaxAge = age
	}
	http.SetCookie(w, cookie)
}

func (s *Server) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: CookieName, Value: "", Path: "/", HttpOnly: true, Secure: s.SecureCookies, SameSite: http.SameSiteLaxMode, MaxAge: -1})
}

type ctxKey int

type authInfo struct {
	sess   *accounts.Session
	acct   *accounts.Account
	cookie bool
}

// session finds the session from Bearer or cookie. Cookie-authenticated writes must be same-origin (CSRF).
func (s *Server) session(r *http.Request) (*authInfo, error) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer rxa_s_") {
		sess, a, err := s.Svc.Authenticate(r.Context(), strings.TrimPrefix(h, "Bearer "))
		if err != nil {
			return nil, err
		}
		return &authInfo{sess: sess, acct: a}, nil
	}
	c, err := r.Cookie(CookieName)
	if err != nil || c.Value == "" {
		return nil, &accounts.Error{Status: 401, Code: "unauthorized", Message: "Sign in to continue."}
	}
	if r.Method != http.MethodGet && !s.sameOrigin(r) {
		return nil, &accounts.Error{Status: 403, Code: "bad_origin", Message: "This request must come from the Red-XAI Accounts site."}
	}
	sess, a, err := s.Svc.Authenticate(r.Context(), c.Value)
	if err != nil {
		return nil, err
	}
	return &authInfo{sess: sess, acct: a, cookie: true}, nil
}

func (s *Server) authed(full bool, h func(http.ResponseWriter, *http.Request, *authInfo)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ai, err := s.session(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if full {
			if err := accounts.RequireFull(ai.sess); err != nil {
				writeErr(w, err)
				return
			}
		}
		h(w, r, ai)
	}
}

func (s *Server) appAuthed(h func(http.ResponseWriter, *http.Request, *accounts.App)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		if !ok {
			writeErr(w, &accounts.Error{Status: 401, Code: "invalid_client", Message: "App credentials required (HTTP Basic)."})
			return
		}
		app, err := s.Svc.AuthenticateApp(r.Context(), id, secret)
		if err != nil {
			writeErr(w, err)
			return
		}
		h(w, r, app)
	}
}

func (s *Server) owner(h func(http.ResponseWriter, *http.Request, accounts.Owner)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hd := r.Header.Get("Authorization"); strings.HasPrefix(hd, "Bearer ") && !strings.HasPrefix(hd, "Bearer rxa_") {
			s.ownerByToken(w, r, strings.TrimPrefix(hd, "Bearer "), h)
			return
		}
		ai, err := s.session(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		if err := s.Svc.RequireOwner(ai.acct, ai.sess); err != nil {
			writeErr(w, err)
			return
		}
		h(w, r, accounts.Owner{Account: ai.acct, Session: ai.sess, IP: s.ip(r)})
	}
}

// ownerByToken serves an owner endpoint for an OIDC access token with the "owner" scope. The owner checks are
// re-run on every request and every use is audit-logged before the handler runs.
func (s *Server) ownerByToken(w http.ResponseWriter, r *http.Request, tok string, h func(http.ResponseWriter, *http.Request, accounts.Owner)) {
	c, a, err := s.OIDC.VerifyAccess(r.Context(), tok)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		writeErr(w, &accounts.Error{Status: 401, Code: "invalid_token", Message: "The access token is invalid or expired."})
		return
	}
	scope, _ := c["scope"].(string)
	if !oidc.HasScope(scope, oidc.OwnerScope) {
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="owner"`)
		writeErr(w, &accounts.Error{Status: 403, Code: "insufficient_scope", Message: "This token does not carry the owner scope."})
		return
	}
	var amr []string
	if l, ok := c["amr"].([]any); ok {
		for _, x := range l {
			if v, ok := x.(string); ok {
				amr = append(amr, v)
			}
		}
	}
	if err := s.Svc.OwnerTokenCheck(a, amr); err != nil {
		writeErr(w, err)
		return
	}
	client, _ := c["client_id"].(string)
	jti, _ := c["jti"].(string)
	o := accounts.Owner{Account: a, IP: s.ip(r), Via: "token client=" + client + " jti=" + jti}
	if err := s.Svc.OwnerTokenUse(r.Context(), o, r.Method, r.URL.Path); err != nil {
		writeErr(w, err)
		return
	}
	h(w, r, o)
}

// --- public handlers ---

func (s *Server) rules(w http.ResponseWriter, r *http.Request) {
	app, err := s.Svc.App(r.Context(), r.URL.Query().Get("app"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"username":         map[string]any{"min": rules.UsernameMin, "max": rules.UsernameMax, "minLetters": rules.UsernameMinLetters, "allowed": "A-Z a-z 0-9 _ . -"},
		"password":         map[string]any{"min": rules.PasswordMin, "max": rules.PasswordMax, "safeSpecials": rules.SafeSpecials},
		"dob":              map[string]any{"format": "MM/DD/YYYY", "minAgeRange": 0, "maxAge": rules.MaxAge},
		"centralMinAge":    rules.CentralMinAge,
		"minAge":           rules.EffectiveMinAge(app.MinAge), // effective minimum for this app (never below 13)
		"appMinAge":        rules.EffectiveMinAge(app.MinAge), // deprecated alias of minAge (v1.0)
		"app":              map[string]any{"id": app.ID, "name": app.Name},
		"twoFactor":        []map[string]any{{"id": "phone", "label": "Phone (SMS)", "enabled": true}, {"id": "app", "label": "Authenticator app", "enabled": true}, {"id": "redxai_auth", "label": "Red-XAI Auth", "enabled": false, "note": "Coming soon"}, {"id": "none", "label": "No 2FA", "enabled": true, "warning": rules.No2FAWarning}},
		"falseInfoWarning": rules.FalseInfoWarning,
		"no2faWarning":     rules.No2FAWarning,
	})
}

func (s *Server) tos(w http.ResponseWriter, r *http.Request) {
	app, err := s.Svc.App(r.Context(), r.URL.Query().Get("app"))
	if err != nil {
		writeErr(w, err)
		return
	}
	t := s.Svc.Terms()
	writeJSON(w, 200, map[string]any{"version": t.Version, "title": t.Title, "text": stripComments(t.Text), "privacyVersion": t.PrivacyVersion,
		"privacyText": stripComments(t.PrivacyText), "app": app.ID, "appName": app.Name, "appVersion": app.TosVersion, "appTitle": app.TosTitle,
		"appText": stripComments(app.TosText), "falseInfoWarning": rules.FalseInfoWarning, "no2faWarning": rules.No2FAWarning})
}

var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// stripComments removes HTML comments (e.g. "<!-- Draft … -->" notes in Markdown sources) from served terms.
func stripComments(t string) string {
	t = htmlComment.ReplaceAllString(t, "")
	t = regexp.MustCompile(`\n{3,}`).ReplaceAllString(t, "\n\n")
	return strings.TrimSpace(t)
}

func (s *Server) tosRead(w http.ResponseWriter, r *http.Request) {
	var in struct{ App, Version, AppVersion string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	g, err := s.Svc.TosRead(r.Context(), in.App, in.Version, in.AppVersion)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"grant": g, "stage": "read"})
}

func (s *Server) tosAgree(w http.ResponseWriter, r *http.Request) {
	var in struct{ Grant string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.TosAgree(r.Context(), in.Grant); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"grant": in.Grant, "stage": "agreed"})
}

func (s *Server) validateUsername(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Svc.ValidateUsername(r.Context(), in.Username, s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) validatePassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Svc.ValidatePassword(in.Password, s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) validateEmail(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	res, err := s.Svc.ValidateEmail(ctx, in.Email, s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

func (s *Server) validateDOB(w http.ResponseWriter, r *http.Request) {
	var in struct{ DOB, App string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Svc.ValidateDOB(r.Context(), in.DOB, in.App, s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, res)
}

// sessionOut sets the cookie for the hosted pages (same-origin) and returns the token in the body only to apps.
func (s *Server) sessionOut(w http.ResponseWriter, r *http.Request, tok string, maxAge ...int) string {
	if tok != "" && s.sameOrigin(r) {
		s.setCookie(w, tok, maxAge...)
		return ""
	}
	return tok
}

func (s *Server) signup(w http.ResponseWriter, r *http.Request) {
	var in accounts.SignupInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	in.IP, in.UserAgent = s.ip(r), r.UserAgent()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	res, err := s.Svc.Signup(ctx, in)
	if err != nil {
		writeErr(w, err)
		return
	}
	res.Session = s.sessionOut(w, r, res.Session)
	writeJSON(w, 201, res)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in accounts.LoginInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	in.IP, in.UserAgent = s.ip(r), r.UserAgent()
	res, err := s.Svc.Login(r.Context(), in)
	if err != nil {
		writeErr(w, err)
		return
	}
	res.Session = s.sessionOut(w, r, res.Session, res.CookieMaxAge)
	writeJSON(w, 200, res)
}

func (s *Server) login2fa(w http.ResponseWriter, r *http.Request) {
	var in struct{ Challenge, Code string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Svc.Login2FA(r.Context(), in.Challenge, strings.TrimSpace(in.Code), s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	res.Session = s.sessionOut(w, r, res.Session, res.CookieMaxAge)
	writeJSON(w, 200, res)
}

func (s *Server) login2faResend(w http.ResponseWriter, r *http.Request) {
	var in struct{ Challenge string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.ResendLoginSMS(r.Context(), in.Challenge); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) resendSignupSMS(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	if err := s.Svc.ResendSignupSMS(r.Context(), ai.sess, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "phoneMasked": ai.acct.PhoneMasked})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	s.Svc.Logout(r.Context(), ai.sess)
	s.clearCookie(w)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) verifyEmail(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.VerifyEmail(r.Context(), in.Token, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) resendEmail(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	if err := s.Svc.ResendVerification(r.Context(), ai.sess); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) forgot(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.ForgotPassword(r.Context(), in.Email, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true, "message": "If an account uses that email, a reset link is on its way."})
}

func (s *Server) reset(w http.ResponseWriter, r *http.Request) {
	var in struct{ Token, Password, PasswordConfirm string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.ResetPassword(r.Context(), in.Token, in.Password, in.PasswordConfirm, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) didit(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, &accounts.Error{Status: 400, Code: "bad_body", Message: "Bad body."})
		return
	}
	if err := s.Svc.DiditWebhook(r.Context(), r.Header, b); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// --- signed-in handlers ---

func (s *Server) me(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	writeJSON(w, 200, s.Svc.MeOf(ai.acct, ai.sess))
}

func (s *Server) meTos(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct{ Grant string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.AcceptTos(r.Context(), ai.sess, in.Grant, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pending": ai.sess.Pending})
}

func (s *Server) setup2fa(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct{ Method, Phone string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	t, err := s.Svc.Setup2FA(r.Context(), ai.sess, in.Method, in.Phone)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "totp": t})
}

func (s *Server) confirm2fa(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct{ Code string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.Confirm2FA(r.Context(), ai.sess, strings.TrimSpace(in.Code), s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "pending": ai.sess.Pending})
}

func (s *Server) sendCode(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	if err := s.Svc.SendCode(r.Context(), ai.sess); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) disable2fa(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct {
		Password, Code  string
		AcceptNo2faRisk bool
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.Disable2FA(r.Context(), ai.sess, in.Password, in.Code, in.AcceptNo2faRisk, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) sessions(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	l, err := s.Svc.Sessions(r.Context(), ai.sess)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, l)
}

func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct{ ID string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.RevokeSession(r.Context(), ai.sess, in.ID); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) revokeAll(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	if err := s.Svc.RevokeAll(r.Context(), ai.acct.ID, ""); err != nil {
		writeErr(w, err)
		return
	}
	s.clearCookie(w)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) developer(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	a, err := s.Svc.BecomeDeveloper(r.Context(), ai.sess, s.ip(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, s.Svc.MeOf(a, ai.sess))
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in struct{ Current, Password, PasswordConfirm string }
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.ChangePassword(r.Context(), ai.sess, in.Current, in.Password, in.PasswordConfirm, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	var in accounts.DeleteInput
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Svc.DeleteAccount(r.Context(), ai.sess, in, s.ip(r)); err != nil {
		writeErr(w, err)
		return
	}
	s.clearCookie(w)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) ageVerification(w http.ResponseWriter, r *http.Request, ai *authInfo) {
	u, err := s.Svc.StartAgeVerification(r.Context(), ai.sess)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"url": u})
}

// --- app back channel ---

func (s *Server) appStatus(w http.ResponseWriter, r *http.Request, app *accounts.App) {
	st, err := s.Svc.AccountStatus(r.Context(), r.PathValue("sub"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) appEvents(w http.ResponseWriter, r *http.Request, app *accounts.App) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	ev, next, err := s.Svc.Events(r.Context(), since, limit+1)
	if err != nil {
		writeErr(w, err)
		return
	}
	more := len(ev) > limit
	if more {
		ev = ev[:limit]
		next = ev[len(ev)-1].Seq
	}
	out := make([]eventView, 0, len(ev))
	for _, e := range ev {
		out = append(out, eventView{Seq: e.Seq, AtMs: e.AtMs, Type: e.Type, Account: e.Account, UntilMs: e.UntilMs, Reason: e.Reason})
	}
	writeJSON(w, 200, map[string]any{"events": out, "next": next, "hasMore": more})
}

// eventView is one /v1/apps/events entry (docs/API.md "Account events").
type eventView struct {
	Seq     int64  `json:"seq"`
	AtMs    int64  `json:"atMs"`
	Type    string `json:"type"`
	Account string `json:"account"`
	UntilMs int64  `json:"untilMs,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// --- owner ---

func (s *Server) ownerList(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	l, total, err := s.Svc.ListAccounts(r.Context(), o, q.Get("q"), limit, offset)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"accounts": l, "total": total})
}

func (s *Server) ownerGet(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	v, err := s.Svc.OwnerGetAccount(r.Context(), o, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, v)
}

func (s *Server) ownerAction(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	var in struct {
		Reason  string `json:"reason"`
		UntilMs int64  `json:"untilMs"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	var err error
	switch r.PathValue("action") {
	case "kick":
		err = s.Svc.Kick(r.Context(), o, id, in.Reason)
	case "ban":
		err = s.Svc.Ban(r.Context(), o, id, in.Reason, in.UntilMs)
	case "unban":
		err = s.Svc.Unban(r.Context(), o, id, in.Reason)
	case "terminate":
		err = s.Svc.Terminate(r.Context(), o, id, in.Reason)
	default:
		err = &accounts.Error{Status: 404, Code: "not_found", Message: "Unknown action."}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) ownerAudit(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	l, err := s.Svc.AuditLog(r.Context(), o, since, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"entries": l})
}

func (s *Server) ownerAuditVerify(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	bad, n, err := s.Svc.VerifyAudit(r.Context(), o)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"intact": bad == 0, "brokenAt": bad, "entries": n})
}

// appView is the owner view of a registered app (never the secret hash).
type appView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirectUris"`
	Public       bool     `json:"public"`
	FirstParty   bool     `json:"firstParty"`
	MinAge       int      `json:"minAge"`
	TosVersion   string   `json:"tosVersion,omitempty"`
	TosTitle     string   `json:"tosTitle,omitempty"`
	CreatedMs    int64    `json:"createdMs"`
}

func (s *Server) ownerApps(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	l, err := s.Svc.Apps(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]appView, 0, len(l))
	for _, a := range l {
		out = append(out, appView{ID: a.ID, Name: a.Name, RedirectURIs: a.RedirectURIs, Public: a.Public, FirstParty: a.FirstParty,
			MinAge: a.MinAge, TosVersion: a.TosVersion, TosTitle: a.TosTitle, CreatedMs: a.CreatedMs})
	}
	writeJSON(w, 200, map[string]any{"apps": out})
}

func (s *Server) ownerRegisterApp(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	var in struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		RedirectURIs []string `json:"redirectUris"`
		Public       bool     `json:"public"`
		FirstParty   bool     `json:"firstParty"`
		MinAge       int      `json:"minAge"`
		TosVersion   string   `json:"tosVersion"`
		TosTitle     string   `json:"tosTitle"`
		TosText      string   `json:"tosText"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	app := accounts.App{ID: in.ID, Name: in.Name, RedirectURIs: in.RedirectURIs, Public: in.Public, FirstParty: in.FirstParty,
		MinAge: in.MinAge, TosVersion: in.TosVersion, TosTitle: in.TosTitle, TosText: in.TosText}
	sec, err := s.Svc.RegisterApp(r.Context(), o.Account.ID+" <"+o.Account.Email+">", app)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"ok": true, "clientSecret": sec})
}

func (s *Server) ownerImport(w http.ResponseWriter, r *http.Request, o accounts.Owner) {
	var in struct {
		App   string                `json:"app"`
		Users []accounts.ImportUser `json:"users"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	res, err := s.Svc.Import(r.Context(), o, in.App, in.Users)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"results": res})
}
