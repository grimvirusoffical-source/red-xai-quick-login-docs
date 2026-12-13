package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/oidc"
)

func oauthErr(w http.ResponseWriter, status int, code, desc string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func redirectErr(w http.ResponseWriter, r *http.Request, redirect, state, code, desc, iss string) {
	u, _ := url.Parse(redirect)
	q := u.Query()
	q.Set("error", code)
	q.Set("error_description", desc)
	if state != "" {
		q.Set("state", state)
	}
	q.Set("iss", iss)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func errorPage(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(400)
	_, _ = w.Write([]byte("Red-XAI Accounts: " + msg + "\n"))
}

// authorize: GET /oauth2/authorize (authorization code + PKCE S256 only).
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	app, err := s.Svc.App(r.Context(), q.Get("client_id"))
	if err != nil || app.ID == accounts.AccountsApp && q.Get("client_id") == "" {
		errorPage(w, "unknown client_id")
		return
	}
	redirect := q.Get("redirect_uri")
	if redirect == "" || !app.RedirectAllowed(redirect) {
		errorPage(w, "redirect_uri is not registered for this app")
		return
	}
	state := q.Get("state")
	if q.Get("response_type") != "code" {
		redirectErr(w, r, redirect, state, "unsupported_response_type", "only response_type=code is supported", s.Issuer)
		return
	}
	scope, ok := oidc.NormalizeScope(q.Get("scope"))
	if !ok {
		redirectErr(w, r, redirect, state, "invalid_scope", "the openid scope is required", s.Issuer)
		return
	}
	ch := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || len(ch) != 43 {
		redirectErr(w, r, redirect, state, "invalid_request", "PKCE with code_challenge_method=S256 is required", s.Issuer)
		return
	}
	var sess *accounts.Session
	var acct *accounts.Account
	if c, err := r.Cookie(CookieName); err == nil && c.Value != "" {
		sess, acct, _ = s.Svc.Authenticate(r.Context(), c.Value)
	}
	if sess == nil || !sess.Full() || q.Get("prompt") == "login" {
		if q.Get("prompt") == "none" {
			redirectErr(w, r, redirect, state, "login_required", "sign in first", s.Issuer)
			return
		}
		ret := "/oauth2/authorize?" + strings.Replace(r.URL.RawQuery, "prompt=login", "prompt=", 1)
		page := "/signin"
		if q.Get("screen_hint") == "signup" {
			page = "/signup"
		}
		http.Redirect(w, r, page+"?app="+url.QueryEscape(app.ID)+"&return="+url.QueryEscape(ret), http.StatusFound)
		return
	}
	code, err := s.Svc.IssueCode(r.Context(), sess, acct, app, redirect, scope, q.Get("nonce"), ch)
	if err != nil {
		e := accounts.AsError(err)
		if e.Code == "under_min_age" {
			redirectErr(w, r, redirect, state, "access_denied", e.Message, s.Issuer)
			return
		}
		redirectErr(w, r, redirect, state, "server_error", "try again", s.Issuer)
		return
	}
	u, _ := url.Parse(redirect)
	rq := u.Query()
	rq.Set("code", code)
	if state != "" {
		rq.Set("state", state)
	}
	rq.Set("iss", s.Issuer)
	u.RawQuery = rq.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// clientAuth authenticates the client at the token endpoint: public clients send client_id only; confidential
// clients use HTTP Basic or client_secret in the form.
func (s *Server) clientAuth(r *http.Request) (*accounts.App, bool) {
	id, secret, basic := r.BasicAuth()
	if !basic {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	app, err := s.Svc.App(r.Context(), id)
	if err != nil || id == "" {
		return nil, false
	}
	if app.Public {
		return app, secret == ""
	}
	if _, err := s.Svc.AuthenticateApp(r.Context(), id, secret); err != nil {
		return nil, false
	}
	return app, true
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "bad form body")
		return
	}
	app, ok := s.clientAuth(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", `Basic realm="red-xai-accounts"`)
		oauthErr(w, 401, "invalid_client", "unknown client or bad client authentication")
		return
	}
	f := r.PostForm
	ctx := r.Context()
	switch f.Get("grant_type") {
	case "authorization_code":
		c, a, err := s.Svc.RedeemCode(ctx, app.ID, f.Get("code"), f.Get("redirect_uri"), f.Get("code_verifier"))
		if err != nil {
			oauthErr(w, 400, "invalid_grant", accounts.AsError(err).Message)
			return
		}
		res, err := s.OIDC.Issue(ctx, a, app.ID, c.Scope, c.Nonce, c.SID, c.AMR, c.AuthTimeMs, "", "")
		if err != nil {
			oauthErr(w, 500, "server_error", "try again")
			return
		}
		writeJSON(w, 200, res)
	case "refresh_token":
		rt, a, next, err := s.Svc.RotateRefresh(ctx, app.ID, f.Get("refresh_token"))
		if err != nil {
			oauthErr(w, 400, "invalid_grant", accounts.AsError(err).Message)
			return
		}
		res, err := s.OIDC.Issue(ctx, a, app.ID, rt.Scope, "", rt.SID, rt.AMR, rt.AuthTimeMs, rt.Family, next)
		if err != nil {
			oauthErr(w, 500, "server_error", "try again")
			return
		}
		writeJSON(w, 200, res)
	case oidc.SessionGrant:
		scope, ok := oidc.NormalizeScope(f.Get("scope"))
		if !ok {
			oauthErr(w, 400, "invalid_scope", "the openid scope is required")
			return
		}
		sess, a, err := s.Svc.ExchangeSession(ctx, app.ID, f.Get("subject_token"))
		if err != nil {
			e := accounts.AsError(err)
			code := "invalid_grant"
			if e.Code == "unauthorized_client" {
				code = e.Code
			}
			oauthErr(w, 400, code, e.Message)
			return
		}
		res, err := s.OIDC.Issue(ctx, a, app.ID, scope, f.Get("nonce"), sess.ID, strings.Join(sess.AMR, " "), sess.CreatedMs, "", "")
		if err != nil {
			oauthErr(w, 500, "server_error", "try again")
			return
		}
		writeJSON(w, 200, res)
	default:
		oauthErr(w, 400, "unsupported_grant_type", "use authorization_code, refresh_token or "+oidc.SessionGrant)
	}
}

func (s *Server) userinfo(w http.ResponseWriter, r *http.Request) {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		oauthErr(w, 401, "invalid_token", "access token required")
		return
	}
	c, a, err := s.OIDC.VerifyAccess(r.Context(), strings.TrimPrefix(h, "Bearer "))
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		oauthErr(w, 401, "invalid_token", "the access token is invalid or expired")
		return
	}
	scope, _ := c["scope"].(string)
	app, _ := c["aud"].(string)
	out := s.OIDC.Claims(a, scope, s.Svc.Now())
	if strings.Contains(" "+scope+" ", " profile ") {
		out["twofactor"], out["twofactor_state"] = a.TwoFactor, a.TwoFactorState
	}
	if v := a.AppTosVersion(app); v != "" {
		out["app_tos_version"] = v
	}
	writeJSON(w, 200, out)
}

func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "bad form body")
		return
	}
	app, ok := s.clientAuth(r)
	if !ok {
		oauthErr(w, 401, "invalid_client", "unknown client or bad client authentication")
		return
	}
	_ = s.Svc.RevokeRefresh(r.Context(), app.ID, r.PostForm.Get("token"))
	w.WriteHeader(200)
}
