package oidc

import (
	"context"
	"strings"
	"time"

	"github.com/grimvirusoffical-source/red-xai-accounts/internal/accounts"
	"github.com/grimvirusoffical-source/red-xai-accounts/internal/rules"
)

// Token lifetimes.
const (
	AccessLifetime = 10 * time.Minute
	IDLifetime     = 10 * time.Minute
)

// SessionGrant is the first-party grant that exchanges a fresh rxa_s_ session for tokens.
const SessionGrant = "urn:red-xai:grant-type:session"

// Supported scopes.
var Scopes = []string{"openid", "profile", "email", "offline_access", OwnerScope}

// OwnerScope lets an owner call the moderation API (/v1/owner/*) with an access token. It is granted only to
// REDXAI_OWNER_EMAILS accounts with a verified email, active 2FA and amr including otp or sms; for anyone else
// it is silently dropped from the granted scope.
const OwnerScope = "owner"

// Provider issues tokens for the accounts service.
type Provider struct {
	Svc    *accounts.Service
	Keys   *Keys
	Issuer string
}

// Discovery is /.well-known/openid-configuration.
func (p *Provider) Discovery() map[string]any {
	i := p.Issuer
	return map[string]any{
		"issuer":                                i,
		"authorization_endpoint":                i + "/oauth2/authorize",
		"token_endpoint":                        i + "/oauth2/token",
		"userinfo_endpoint":                     i + "/oauth2/userinfo",
		"jwks_uri":                              i + "/oauth2/jwks",
		"revocation_endpoint":                   i + "/oauth2/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token", SessionGrant},
		"subject_types_supported":               []string{"public"},
		"id_token_signing_alg_values_supported": []string{"ES256"},
		"code_challenge_methods_supported":      []string{"S256"},
		"scopes_supported":                      Scopes,
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"claims_supported": []string{"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "amr", "sid",
			"preferred_username", "email", "email_verified", "age_band", "adult_verified", "app_tos_version", "twofactor", "twofactor_state"},
	}
}

// NormalizeScope keeps known scopes; openid is required.
func NormalizeScope(s string) (string, bool) {
	var out []string
	seen := map[string]bool{}
	for _, x := range strings.Fields(s) {
		for _, k := range Scopes {
			if x == k && !seen[x] {
				out = append(out, x)
				seen[x] = true
			}
		}
	}
	return strings.Join(out, " "), seen["openid"]
}

func dropScope(scope, s string) string {
	var out []string
	for _, x := range strings.Fields(scope) {
		if x != s {
			out = append(out, x)
		}
	}
	return strings.Join(out, " ")
}

// HasScope reports whether a space-separated scope list contains s.
func HasScope(scope, s string) bool { return has(scope, s) }

func has(scope, s string) bool {
	for _, x := range strings.Fields(scope) {
		if x == s {
			return true
		}
	}
	return false
}

// Claims are the identity claims for a scope.
func (p *Provider) Claims(a *accounts.Account, scope string, now time.Time) map[string]any {
	c := map[string]any{"sub": a.ID}
	if has(scope, "profile") {
		age := a.Age(now)
		c["preferred_username"] = a.Username
		c["age_band"] = rules.Band(age)
		c["adult_verified"] = a.AdultVerified && age >= rules.AdultAge
	}
	if has(scope, "email") {
		c["email"] = a.Email
		c["email_verified"] = a.EmailVerified
	}
	return c
}

// TokenResponse is the /oauth2/token answer.
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token,omitempty"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
}

// Issue signs the access and ID tokens and, with offline_access, a refresh token.
func (p *Provider) Issue(ctx context.Context, a *accounts.Account, app, scope, nonce, sid, amr string, authTimeMs int64, family string, refresh string) (*TokenResponse, error) {
	now := p.Svc.Now()
	if has(scope, OwnerScope) {
		if p.Svc.OwnerTokenCheck(a, strings.Fields(amr)) != nil {
			scope = dropScope(scope, OwnerScope)
		} else {
			p.Svc.OwnerTokenIssued(ctx, a, app)
		}
	}
	atc := p.Claims(a, scope, now)
	atc["iss"], atc["aud"], atc["client_id"], atc["scope"], atc["sid"] = p.Issuer, app, app, scope, sid
	atc["iat"], atc["exp"], atc["jti"] = now.Unix(), now.Add(AccessLifetime).Unix(), randID()
	atc["auth_time"], atc["amr"] = authTimeMs/1000, strings.Fields(amr)
	if v := a.AppTosVersion(app); v != "" {
		atc["app_tos_version"] = v
	}
	at, err := p.Keys.Sign(atc, "at+jwt")
	if err != nil {
		return nil, err
	}
	id := p.Claims(a, scope, now)
	id["iss"], id["aud"], id["iat"], id["exp"], id["auth_time"], id["sid"] = p.Issuer, app, now.Unix(), now.Add(IDLifetime).Unix(), authTimeMs/1000, sid
	id["amr"] = strings.Fields(amr)
	if v := a.AppTosVersion(app); v != "" {
		id["app_tos_version"] = v
	}
	if nonce != "" {
		id["nonce"] = nonce
	}
	it, err := p.Keys.Sign(id, "JWT")
	if err != nil {
		return nil, err
	}
	r := &TokenResponse{AccessToken: at, TokenType: "Bearer", ExpiresIn: int(AccessLifetime.Seconds()), IDToken: it, Scope: scope}
	if refresh != "" {
		r.RefreshToken = refresh
	} else {
		// Every code exchange returns a rotating refresh token (offline_access is accepted but not required).
		rt, err := p.Svc.IssueRefresh(ctx, family, app, a.ID, scope, sid, amr, authTimeMs)
		if err != nil {
			return nil, err
		}
		r.RefreshToken = rt
	}
	return r, nil
}

// VerifyAccess checks an access token and that the account is still active.
func (p *Provider) VerifyAccess(ctx context.Context, tok string) (map[string]any, *accounts.Account, error) {
	c, err := p.Keys.Verify(tok, "at+jwt", p.Issuer, "", p.Svc.Now())
	if err != nil {
		return nil, nil, err
	}
	sub, _ := c["sub"].(string)
	a, err := p.Svc.Account(ctx, sub)
	if err != nil || !p.Svc.AccountActive(ctx, sub) {
		return nil, nil, ErrToken
	}
	return c, a, nil
}
