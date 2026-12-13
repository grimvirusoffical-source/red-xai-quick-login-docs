package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/crypto"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/store"
)

// AuthCode is an OAuth authorization code (single use, 60 s, PKCE S256 bound).
type AuthCode struct {
	Key           string `json:"key"`
	App           string `json:"app"`
	Account       string `json:"account"`
	RedirectURI   string `json:"redirectUri"`
	Scope         string `json:"scope"`
	Nonce         string `json:"nonce"`
	CodeChallenge string `json:"codeChallenge"`
	AuthTimeMs    int64  `json:"authTimeMs"`
	SID           string `json:"sid"`
	AMR           string `json:"amr"`
	ExpiresMs     int64  `json:"expiresMs"`
	Used          bool   `json:"used"`
}

// RefreshToken is a rotating refresh token.
type RefreshToken struct {
	Key        string `json:"key"`
	Family     string `json:"family"`
	App        string `json:"app"`
	Account    string `json:"account"`
	Scope      string `json:"scope"`
	SID        string `json:"sid"`
	AMR        string `json:"amr"`
	AuthTimeMs int64  `json:"authTimeMs"`
	CreatedMs  int64  `json:"createdMs"`
	ExpiresMs  int64  `json:"expiresMs"`
	Revoked    bool   `json:"revoked"`
	ReplacedBy string `json:"replacedBy"`
}

// IssueCode stores a code for a fully signed-in session that passes the app's age check.
func (s *Service) IssueCode(ctx context.Context, sess *Session, a *Account, app *App, redirectURI, scope, nonce, challenge string) (string, error) {
	if err := RequireFull(sess); err != nil {
		return "", err
	}
	if a.Age(s.now()) < rules.EffectiveMinAge(app.MinAge) {
		return "", aerr(403, "under_min_age", "You must be at least "+itoa(rules.EffectiveMinAge(app.MinAge))+" years old to use "+app.Name+".")
	}
	tok := crypto.Token("rxa_c_")
	c := AuthCode{App: app.ID, Account: a.ID, RedirectURI: redirectURI, Scope: scope, Nonce: nonce, CodeChallenge: challenge,
		AuthTimeMs: sess.CreatedMs, SID: sess.ID, AMR: strings.Join(sess.AMR, " "), ExpiresMs: s.now().Add(CodeLifetime).UnixMilli()}
	s.audit(ctx, a.ID, "oauth.authorized", app.ID, app.ID, "", scope)
	return tok, store.PutAs(ctx, s.st, kindAuthCode, crypto.HashToken(tok), &c)
}

// PKCES256 is BASE64URL(SHA256(verifier)).
func PKCES256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

var errGrant = aerr(400, "invalid_grant", "The code or refresh token is invalid or expired.")

// RedeemCode exchanges a code (PKCE verified) once. A second use is refused.
func (s *Service) RedeemCode(ctx context.Context, appID, code, redirectURI, verifier string) (*AuthCode, *Account, error) {
	key := crypto.HashToken(code)
	s.mu.Lock()
	var c AuthCode
	ok, err := store.GetAs(ctx, s.st, kindAuthCode, key, &c)
	if err == nil && ok && !c.Used {
		c.Used = true
		err = store.PutAs(ctx, s.st, kindAuthCode, key, &c)
		c.Used = false
	}
	s.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	if !ok || c.Used || s.nowMs() > c.ExpiresMs || c.App != appID || c.RedirectURI != redirectURI {
		return nil, nil, errGrant
	}
	if len(verifier) < 43 || len(verifier) > 128 || !constEq(PKCES256(verifier), c.CodeChallenge) {
		return nil, nil, aerr(400, "invalid_grant", "PKCE verification failed.")
	}
	a, err := s.loadAccount(ctx, c.Account)
	if err != nil {
		return nil, nil, errGrant
	}
	if e := s.statusError(a); e != nil {
		return nil, nil, e
	}
	return &c, a, nil
}

// IssueRefresh creates a refresh token (family "" starts a new family).
func (s *Service) IssueRefresh(ctx context.Context, family, app, account, scope, sid, amr string, authTime int64) (string, error) {
	tok := crypto.Token("rxa_r_")
	if family == "" {
		family = crypto.ID("fam_")
	}
	now := s.nowMs()
	r := RefreshToken{Family: family, App: app, Account: account, Scope: scope, SID: sid, AMR: amr, AuthTimeMs: authTime, CreatedMs: now,
		ExpiresMs: now + RefreshLifetime.Milliseconds()}
	key := crypto.HashToken(tok)
	if err := store.PutAs(ctx, s.st, kindRefresh, key, &r); err != nil {
		return "", err
	}
	return tok, s.addToIndex(ctx, kindRefreshIdx, account, key)
}

// RotateRefresh redeems a refresh token and returns the record plus a new token. Reusing an already rotated
// token revokes the whole family (token theft detection).
func (s *Service) RotateRefresh(ctx context.Context, appID, tok string) (*RefreshToken, *Account, string, error) {
	key := crypto.HashToken(tok)
	s.mu.Lock()
	var r RefreshToken
	ok, err := store.GetAs(ctx, s.st, kindRefresh, key, &r)
	if err != nil {
		s.mu.Unlock()
		return nil, nil, "", err
	}
	if !ok || r.App != appID {
		s.mu.Unlock()
		return nil, nil, "", errGrant
	}
	if r.Revoked || r.ReplacedBy != "" {
		s.mu.Unlock()
		if r.ReplacedBy != "" {
			s.revokeFamily(ctx, r.Account, r.Family)
			s.audit(ctx, "system", "oauth.refresh_reuse", r.Account, appID, "", "family revoked")
		}
		return nil, nil, "", errGrant
	}
	if s.nowMs() > r.ExpiresMs {
		s.mu.Unlock()
		return nil, nil, "", errGrant
	}
	r.ReplacedBy = "rotated"
	err = store.PutAs(ctx, s.st, kindRefresh, key, &r)
	s.mu.Unlock()
	if err != nil {
		return nil, nil, "", err
	}
	a, err := s.loadAccount(ctx, r.Account)
	if err != nil {
		return nil, nil, "", errGrant
	}
	if e := s.statusError(a); e != nil {
		return nil, nil, "", e
	}
	app, err := s.App(ctx, appID)
	if err != nil {
		return nil, nil, "", err
	}
	if a.Age(s.now()) < rules.EffectiveMinAge(app.MinAge) {
		return nil, nil, "", errGrant
	}
	nt, err := s.IssueRefresh(ctx, r.Family, appID, r.Account, r.Scope, r.SID, r.AMR, r.AuthTimeMs)
	if err != nil {
		return nil, nil, "", err
	}
	_ = s.removeFromIndex(ctx, kindRefreshIdx, r.Account, key)
	return &r, a, nt, nil
}

// RevokeRefresh revokes one refresh token (RFC 7009; unknown tokens are not an error).
func (s *Service) RevokeRefresh(ctx context.Context, appID, tok string) error {
	key := crypto.HashToken(tok)
	var r RefreshToken
	ok, err := store.GetAs(ctx, s.st, kindRefresh, key, &r)
	if err != nil || !ok || r.App != appID {
		return err
	}
	r.Revoked = true
	if err := store.PutAs(ctx, s.st, kindRefresh, key, &r); err != nil {
		return err
	}
	return s.removeFromIndex(ctx, kindRefreshIdx, r.Account, key)
}

func (s *Service) revokeFamily(ctx context.Context, account, family string) {
	keys, _ := s.indexItems(ctx, kindRefreshIdx, account)
	for _, k := range keys {
		var r RefreshToken
		if ok, _ := store.GetAs(ctx, s.st, kindRefresh, k, &r); ok && r.Family == family {
			r.Revoked = true
			_ = store.PutAs(ctx, s.st, kindRefresh, k, &r)
			_ = s.removeFromIndex(ctx, kindRefreshIdx, account, k)
		}
	}
}

func (s *Service) revokeRefreshForAccount(ctx context.Context, account string) error {
	keys, err := s.indexItems(ctx, kindRefreshIdx, account)
	if err != nil {
		return err
	}
	for _, k := range keys {
		var r RefreshToken
		if ok, _ := store.GetAs(ctx, s.st, kindRefresh, k, &r); ok {
			r.Revoked = true
			if err := store.PutAs(ctx, s.st, kindRefresh, k, &r); err != nil {
				return err
			}
		}
	}
	return s.st.Delete(ctx, kindRefreshIdx, account)
}

// SessionAlive reports whether a session id still exists for the account (for userinfo / sid checks).
func (s *Service) AccountActive(ctx context.Context, id string) bool {
	a, err := s.loadAccount(ctx, id)
	return err == nil && s.statusError(a) == nil
}

// Now exposes the clock (for token lifetimes in the OIDC layer).
func (s *Service) Now() time.Time { return s.now() }
