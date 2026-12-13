package racore

import (
	"net/http"
	"strings"

	"rottenapple/rarxai"
)

// HTTP routes of the developer account hub (devhub.go, docs/DEV_HUB_API.md).
//
// /v1/devhub/... is what RottenCore and QuickLaunch call (a build API key, plus a registered device's
// signature where it matters); /v1/dev/... is the Dev page (a signed-in session).

// errBuildKeyRequired is what a dev-hub client gets without an API key: it tells the person where to make one.
var errBuildKeyRequired = aerr(401, "build_key_required", "building and uploading need a build API key: create one in the Rotten Apple store (Developer > API keys) and give it to RottenCore or QuickLaunch")

// errBuildKeyKind is what a general (non-build) API key gets on the dev-hub routes (QA B5).
var errBuildKeyKind = aerr(403, "build_key_kind_required", "this is a general API key; the dev hub needs a build API key: create one in the Rotten Apple store (Developer > API keys, \"Build key\")")

// withBuildKey is withKey with the dev hub's "create a key in the store" answer when no key is sent, and
// only for keys made as build keys.
func (s *Service) withBuildKey(h apiHandler) apiHandler {
	inner := s.withKey(func(w http.ResponseWriter, r *http.Request) error {
		if k := keyOf(r); k == nil || k.Key == nil || k.Key.Kind != KeyKindBuild {
			return errBuildKeyKind
		}
		return h(w, r)
	})
	return func(w http.ResponseWriter, r *http.Request) error {
		if !strings.HasPrefix(bearer(r), keyPrefix) {
			return errBuildKeyRequired
		}
		return inner(w, r)
	}
}

// AccountsKeyHeader carries the account's Red-XAI Accounts key (keys.go KeyKindAccounts) on dev-hub requests.
const AccountsKeyHeader = "X-RedX-Accounts-Key"

// accountsKey resolves X-RedX-Accounts-Key (nil when the header is absent).
func (s *Service) accountsKey(r *http.Request) (*KeyAuth, error) {
	raw := strings.TrimSpace(r.Header.Get(AccountsKeyHeader))
	if raw == "" {
		return nil, nil
	}
	return s.AuthenticateAccountsKey(r.Context(), raw, s.clientIP(r))
}

// withAccountsKeyMatch: when X-RedX-Accounts-Key is sent with a build key, both must belong to one account.
func (s *Service) withAccountsKeyMatch(h apiHandler) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		ak, err := s.accountsKey(r)
		if err != nil {
			return err
		}
		if ak != nil && ak.Account.ID != keyOf(r).Account.ID {
			return aerr(403, "accounts_key_mismatch", "the Red-XAI Accounts key and the build API key belong to different accounts")
		}
		return h(w, r)
	}
}

func (s *Service) devHubRoutes(pub func(string, apiHandler), ses func(string, bool, apiHandler), _ func(string, apiHandler)) {
	key := func(p string, h apiHandler) { pub(p, s.withBuildKey(s.withAccountsKeyMatch(h))) }

	// ---- device side (RottenCore / QuickLaunch)
	pub("POST /v1/devhub/pairings", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name      string `json:"name"`
			Platform  string `json:"platform"`
			Kind      string `json:"kind"`
			PublicKey string `json:"publicKey"`
			Signature string `json:"signature"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		ak, err := s.accountsKey(r)
		if err != nil {
			return err
		}
		var keyAcct int64
		if ak != nil {
			keyAcct = ak.Account.ID
		}
		p, err := s.StartPairingFor(r.Context(), keyAcct, s.clientIP(r), in.Name, in.Platform, in.Kind, in.PublicKey, in.Signature)
		if err != nil {
			return err
		}
		writeJSON(w, 201, p)
		return nil
	})
	pub("POST /v1/devhub/pairings/status", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Code       string `json:"code"`
			PollSecret string `json:"pollSecret"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		v, err := s.PairingStatus(r.Context(), in.Code, in.PollSecret)
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})
	pub("GET /v1/devhub/ca/chain", func(w http.ResponseWriter, r *http.Request) error {
		chain := s.cfg.CertIssuerChain
		if chain == nil {
			chain = []rarxai.Cert{}
		}
		writeJSON(w, 200, map[string]interface{}{"chain": chain, "issuing": s.cfg.CertIssuer != nil, "production": s.cfg.Production})
		return nil
	})
	key("POST /v1/devhub/challenge", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Purpose string `json:"purpose"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		n, exp, err := s.NewHubChallenge(r.Context(), keyOf(r), in.Purpose)
		if err != nil {
			return err
		}
		writeJSON(w, 201, map[string]interface{}{"nonce": n, "expiresMs": exp, "team": keyOf(r).Team.ID, "purpose": in.Purpose})
		return nil
	})
	key("POST /v1/devhub/certs", func(w http.ResponseWriter, r *http.Request) error {
		var in CertRequestIn
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.RequestDeviceCert(r.Context(), keyOf(r), in)
		if err != nil {
			return err
		}
		writeJSON(w, 201, c)
		return nil
	})
	key("POST /v1/devhub/keys/check", func(w http.ResponseWriter, r *http.Request) error {
		var in HubProof
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.CheckKey(r.Context(), keyOf(r), &in)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	key("GET /v1/devhub/context", func(w http.ResponseWriter, r *http.Request) error {
		c, err := s.HubContext(r.Context(), keyOf(r))
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	// Signing-time identity check: the Red-XAI Accounts key alone (no build key).
	accountStatus := func(w http.ResponseWriter, r *http.Request) error {
		ak, err := s.accountsKey(r)
		if err != nil {
			return err
		}
		if ak == nil {
			return aerr(401, "accounts_key_required", "send the account's Red-XAI Accounts key in %s (create it on the Dev page: Developer > API keys > Red-XAI Accounts key)", AccountsKeyHeader)
		}
		v, err := s.AccountStatusForKey(r.Context(), ak)
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	}
	pub("GET /v1/devhub/account-status", accountStatus)
	pub("POST /v1/devhub/account-status", accountStatus)
	key("GET /v1/devhub/apps/{appId}/sdks", func(w http.ResponseWriter, r *http.Request) error {
		v, err := s.KeyAppSDKs(r.Context(), keyOf(r), r.PathValue("appId"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})

	// ---- Dev page (session)
	ses("GET /v1/dev/hub", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		h, err := s.DevHub(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, h)
		return nil
	})
	ses("POST /v1/dev/hub/setup", true, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Kind  string `json:"kind"`
			Name  string `json:"name"`
			Seats int    `json:"seats"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		_, a := sessOf(r)
		t, err := s.SetupDevAccount(r.Context(), a, in.Kind, in.Name, in.Seats)
		if err != nil {
			return err
		}
		writeJSON(w, 201, s.viewTeam(t))
		return nil
	})
	ses("GET /v1/dev/hub/audit", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.HubAudit(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"entries": l})
		return nil
	})
	ses("GET /v1/dev/hub/certs", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.TeamCerts(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"certs": l})
		return nil
	})
	ses("GET /v1/dev/hub/invites", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.TeamInvites(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"invites": l})
		return nil
	})
	ses("POST /v1/dev/hub/invites", true, func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Email string `json:"email"`
			Role  string `json:"role"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		sess, a := sessOf(r)
		v, err := s.InviteToTeam(r.Context(), a, sess, in.Email, in.Role)
		if err != nil {
			return err
		}
		writeJSON(w, 201, v)
		return nil
	})
	ses("DELETE /v1/dev/hub/invites/{id}", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		_, a := sessOf(r)
		if err := s.RevokeInvite(r.Context(), a, id); err != nil {
			return err
		}
		w.WriteHeader(204)
		return nil
	})
	ses("GET /v1/dev/hub/my-invites", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.MyInvites(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"invites": l})
		return nil
	})
	ses("POST /v1/dev/hub/my-invites/{id}/accept", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		_, a := sessOf(r)
		t, err := s.AcceptInvite(r.Context(), a, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, s.viewTeam(t))
		return nil
	})
	ses("GET /v1/dev/devices/pairings/{code}", true, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		v, err := s.LookupPairing(r.Context(), a, r.PathValue("code"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})
	decide := func(approve bool) apiHandler {
		return func(w http.ResponseWriter, r *http.Request) error {
			var in struct {
				Name string `json:"name"`
			}
			if r.ContentLength != 0 {
				if err := decode(r, &in); err != nil {
					return err
				}
			}
			sess, a := sessOf(r)
			v, d, err := s.DecidePairing(r.Context(), a, sess, r.PathValue("code"), in.Name, approve)
			if err != nil {
				return err
			}
			writeJSON(w, 200, map[string]interface{}{"pairing": v, "device": d})
			return nil
		}
	}
	ses("POST /v1/dev/devices/pairings/{code}/approve", true, decide(true))
	ses("POST /v1/dev/devices/pairings/{code}/deny", true, decide(false))
	ses("GET /v1/dev/apps/{id}/sdks", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		_, a := sessOf(r)
		v, err := s.GetAppSDKs(r.Context(), a, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})
	ses("PUT /v1/dev/apps/{id}/sdks", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			SDKs []string `json:"sdks"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		_, a := sessOf(r)
		v, err := s.SetAppSDKs(r.Context(), a, id, in.SDKs)
		if err != nil {
			return err
		}
		writeJSON(w, 200, v)
		return nil
	})
}
