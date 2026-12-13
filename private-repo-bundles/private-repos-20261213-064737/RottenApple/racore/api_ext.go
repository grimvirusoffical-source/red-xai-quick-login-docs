package racore

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTP routes for recovery, profile tokens, the store catalog and review.
//
// Who may call what:
//   - session routes accept only ra_sess_… bearers;
//   - API key routes accept only ra_sk_… bearers (unchanged);
//   - "principal" routes accept a session at step ok OR a profile token (ra_pat_…) whose scope list
//     covers the route. A token can never reach a session-only route, and never mint tokens,
//     touch 2FA or recovery, or buy anything.

type principal struct {
	acct *Account
	sess *Session   // set for people
	tok  *TokenAuth // set for tokens
}

const ctxPrincipal ctxKey = 100

func princOf(r *http.Request) *principal { return r.Context().Value(ctxPrincipal).(*principal) }

// authPrincipal resolves the bearer to a session at step ok or a profile token. A missing bearer
// is (nil, nil) when optional.
func (s *Service) authPrincipal(r *http.Request, optional bool) (*principal, error) {
	tok := bearer(r)
	switch {
	case tok == "" && optional:
		return nil, nil
	case strings.HasPrefix(tok, tokenPrefix):
		ta, err := s.AuthenticateToken(r.Context(), tok, s.clientIP(r))
		if err != nil {
			return nil, err
		}
		return &principal{acct: ta.Account, tok: ta}, nil
	default:
		sess, acct, err := s.SessionFromToken(r.Context(), tok)
		if err != nil {
			return nil, err
		}
		if sess.Step != StepOK {
			return nil, aerr(403, "2fa_required", "finish signing in first")
		}
		return &principal{acct: acct, sess: sess}, nil
	}
}

// withPrincipal guards a route with a scope. Sessions are not scoped (they are the person); the
// service checks their roles. Tokens are audited at every use, and the audit is mandatory.
func (s *Service) withPrincipal(scope string, h apiHandler) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.authPrincipal(r, false)
		if err != nil {
			return err
		}
		if p.tok != nil {
			if p.tok.Token.App != AppStore {
				return aerr(403, "scope_denied", "this token is for the %s app, not the store", p.tok.Token.App)
			}
			if err := p.tok.Authorize(r.Context(), scope); err != nil {
				return err
			}
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipal, p)))
	}
}

// withOptionalPrincipal is for public routes that show more to a signed-in adult.
func (s *Service) withOptionalPrincipal(scope string, h apiHandler) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		p, err := s.authPrincipal(r, true)
		if err != nil {
			return err
		}
		if p != nil && p.tok != nil {
			if p.tok.Token.App != AppStore {
				return aerr(403, "scope_denied", "this token is for the %s app, not the store", p.tok.Token.App)
			}
			if err := p.tok.Authorize(r.Context(), scope); err != nil {
				return err
			}
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), ctxPrincipal, p)))
	}
}

func (s *Service) extRoutes(mux *http.ServeMux, pub func(string, apiHandler), ses func(string, bool, apiHandler)) {
	prin := func(pattern, scope string, h apiHandler) { mux.HandleFunc(pattern, s.wrap(s.withPrincipal(scope, h))) }

	// recovery codes and delayed recovery
	ses("POST /v1/2fa/recovery-code", false, s.hRecoveryCodeUse)
	ses("GET /v1/2fa/recovery-codes", true, s.hRecoveryCodesCount)
	ses("POST /v1/2fa/recovery-codes", true, s.hRecoveryCodesNew)
	pub("POST /v1/recovery/request", s.hRecoveryRequest)
	pub("POST /v1/recovery/complete", s.hRecoveryComplete)
	pub("POST /v1/recovery/cancel", s.hRecoveryCancelToken)
	ses("GET /v1/recovery/requests", true, s.hRecoveryList)
	ses("POST /v1/recovery/requests/{id}/decision", true, s.hRecoveryDecide)
	ses("POST /v1/recovery/requests/{id}/cancel", true, s.hRecoveryCancel)

	// profile tokens: made and managed by a session only; a token proves itself at whoami
	ses("POST /v1/tokens", true, s.hTokenCreate)
	ses("GET /v1/tokens", true, s.hTokenList)
	ses("DELETE /v1/tokens/{id}", true, s.hTokenRevoke)
	pub("GET /v1/token/whoami", s.hTokenWhoami)

	// catalog
	pub("GET /v1/catalog/genres", s.hGenres)
	mux.HandleFunc("GET /v1/catalog/apps", s.wrap(s.withOptionalPrincipal("store.read", s.hCatalogSearch)))
	mux.HandleFunc("GET /v1/catalog/apps/{id}", s.wrap(s.withOptionalPrincipal("store.read", s.hCatalogGet)))
	mux.HandleFunc("GET /v1/catalog/lookup", s.wrap(s.withOptionalPrincipal("store.read", s.hCatalogLookup)))

	prin("POST /v1/dev/apps", "store.listings.write", s.hDevAppCreate)
	prin("GET /v1/dev/apps", "store.read", s.hDevApps)
	prin("GET /v1/dev/apps/{id}", "store.read", s.hDevApp)
	prin("PUT /v1/dev/apps/{id}/listing", "store.listings.write", s.hDevListing)
	prin("GET /v1/dev/apps/{id}/versions", "store.builds.read", s.hDevVersions)
	prin("POST /v1/dev/apps/{id}/submit", "store.builds.submit", s.hDevSubmit)
	prin("GET /v1/dev/versions/{id}", "store.builds.read", s.hDevVersion)
	prin("POST /v1/dev/versions/{id}/withdraw", "store.builds.submit", s.hDevWithdraw)

	s.testHoursRoutes(prin)
	s.reviewKitRoutes(prin)
	s.listingReviewRoutes(prin)
	s.levelRoutes(prin)
	s.testerRoutes(ses, prin)

	prin("GET /v1/review/queue", "store.review", s.hReviewQueue)
	prin("POST /v1/review/versions/{id}/decision", "store.review", s.hReviewDecide)
}

// ---- recovery

func (s *Service) hRecoveryCodeUse(w http.ResponseWriter, r *http.Request) error {
	var in codeIn
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, _ := sessOf(r)
	if err := s.CompleteWithRecoveryCode(r.Context(), sess, in.Code); err != nil {
		return err
	}
	// the session is now enrol-only: it can set up a new authenticator and nothing else
	writeJSON(w, 200, map[string]string{"step": StepEnroll})
	return nil
}

func (s *Service) hRecoveryCodesCount(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	n, err := s.RecoveryCodesRemaining(r.Context(), a.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]int{"remaining": n})
	return nil
}

func (s *Service) hRecoveryCodesNew(w http.ResponseWriter, r *http.Request) error {
	sess, _ := sessOf(r)
	codes, err := s.RegenerateRecoveryCodes(r.Context(), sess)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"recoveryCodes": codes}) // shown once
	return nil
}

func (s *Service) hRecoveryRequest(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email, Password, DeviceID, Note string
	}
	if err := decodeLoose(r, &in); err != nil {
		return err
	}
	claim, req, err := s.RequestRecovery(r.Context(), RecoveryRequestInput{Email: in.Email, Password: in.Password, IP: s.clientIP(r), DeviceID: in.DeviceID, Note: in.Note})
	if err != nil {
		return err
	}
	writeJSON(w, 202, map[string]interface{}{"claim": claim, "request": req,
		"message": "The account holder has been warned by email. Nothing can happen before earliestMs, and only after the owner approves."})
	return nil
}

func (s *Service) hRecoveryComplete(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Email, Password, Claim, DeviceID string
	}
	if err := decodeLoose(r, &in); err != nil {
		return err
	}
	res, err := s.CompleteRecovery(r.Context(), CompleteRecoveryInput{Email: in.Email, Password: in.Password, Claim: in.Claim, IP: s.clientIP(r), DeviceID: in.DeviceID})
	if err != nil {
		return err
	}
	writeJSON(w, 200, res) // an enrol-only session
	return nil
}

func (s *Service) hRecoveryCancelToken(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.CancelRecoveryByToken(r.Context(), in.Token, s.clientIP(r)); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hRecoveryList(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.RecoveryRequests(r.Context(), a)
	if err != nil {
		return err
	}
	if l == nil {
		l = []RecoveryRequest{}
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Service) hRecoveryDecide(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Approve bool   `json:"approve"`
		Note    string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	sess, a := sessOf(r)
	req, err := s.DecideRecovery(r.Context(), a, sess, id, in.Approve, in.Note)
	if err != nil {
		return err
	}
	writeJSON(w, 200, req)
	return nil
}

func (s *Service) hRecoveryCancel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.CancelRecovery(r.Context(), a, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// decodeLoose is decode for structs without json tags (field names match case-insensitively).
func decodeLoose(r *http.Request, v interface{}) error { return decode(r, v) }

// ---- profile tokens

func (s *Service) hTokenCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name         string   `json:"name"`
		App          string   `json:"app"`
		Scopes       []string `json:"scopes"`
		ExpiresAt    string   `json:"expiresAt"` // RFC 3339
		Never        bool     `json:"never"`
		ConfirmNever string   `json:"confirmNever"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	ci := CreateTokenInput{Name: in.Name, App: in.App, Scopes: in.Scopes, Never: in.Never, ConfirmNever: in.ConfirmNever}
	if in.ExpiresAt != "" {
		t, err := time.Parse(time.RFC3339, in.ExpiresAt)
		if err != nil {
			return aerr(400, "bad_expiry", "expiresAt must be an RFC 3339 time, like 2027-01-31T00:00:00Z")
		}
		ci.ExpiresAt = t
	}
	sess, a := sessOf(r)
	secret, t, err := s.CreateToken(r.Context(), a, sess, ci)
	if err != nil {
		return err
	}
	writeJSON(w, 201, map[string]interface{}{"token": secret, "info": t}) // the secret is shown once
	return nil
}

func (s *Service) hTokenList(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	l, err := s.ListTokens(r.Context(), a)
	if err != nil {
		return err
	}
	if l == nil {
		l = []ProfileToken{}
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Service) hTokenRevoke(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.RevokeToken(r.Context(), a, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// hTokenWhoami lets a token (and tools like the MCP server) learn what it may do. It is not
// scoped: any live token may ask about itself. It does not touch the audit log.
func (s *Service) hTokenWhoami(w http.ResponseWriter, r *http.Request) error {
	tok := bearer(r)
	if !strings.HasPrefix(tok, tokenPrefix) {
		return errUnauthorized
	}
	ta, err := s.AuthenticateToken(r.Context(), tok, s.clientIP(r))
	if err != nil {
		return err
	}
	t := ta.Token
	writeJSON(w, 200, map[string]interface{}{"id": t.ID, "name": t.Name, "app": t.App, "scopes": t.Scopes, "expiresMs": t.ExpiresMs,
		"neverExpires": t.NeverExpires, "dangerous": t.Dangerous, "account": ta.Account.ID, "roles": ta.Account.Roles})
	return nil
}

// ---- catalog

func (s *Service) hGenres(w http.ResponseWriter, r *http.Request) error {
	writeJSON(w, 200, map[string]interface{}{"genres": Genres, "contentFlags": ContentFlags, "ageRatings": []string{"everyone", "13+", "18+"}})
	return nil
}

func viewerOf(r *http.Request) *Account {
	if p, _ := r.Context().Value(ctxPrincipal).(*principal); p != nil {
		return p.acct
	}
	return nil
}

func (s *Service) hCatalogSearch(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := atoiStrict(v)
		if err != nil {
			return aerr(400, "bad_limit", "limit must be a number")
		}
		limit = n
	}
	out, err := s.SearchCatalogOn(r.Context(), viewerOf(r), q.Get("q"), q.Get("genre"), q.Get("platform"), limit)
	if err != nil {
		return err
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Service) hCatalogGet(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.GetCatalogApp(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

// ---- developer routes

func (s *Service) hDevAppCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		AppID string `json:"appId"`
		Name  string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	a, err := s.CreateCatalogApp(r.Context(), princOf(r).acct, in.AppID, in.Name)
	if err != nil {
		return err
	}
	writeJSON(w, 201, a)
	return nil
}

func (s *Service) hDevApps(w http.ResponseWriter, r *http.Request) error {
	if tq := r.URL.Query().Get("team"); tq != "" { // admins and owners: any team's apps (D23, audited)
		team, err := atoiStrict(tq)
		if err != nil || team <= 0 {
			return aerr(400, "bad_team", "team must be a team id")
		}
		l, err := s.TeamApps(r.Context(), princOf(r).acct, int64(team))
		if err != nil {
			return err
		}
		writeJSON(w, 200, l)
		return nil
	}
	l, err := s.OwnApps(r.Context(), princOf(r).acct)
	if err != nil {
		return err
	}
	if l == nil {
		l = []CatalogApp{}
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Service) hDevApp(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.OwnApp(r.Context(), princOf(r).acct, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, a)
	return nil
}

func (s *Service) hDevListing(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name         *string  `json:"name"`
		Tagline      *string  `json:"tagline"`
		Description  *string  `json:"description"`
		Genres       []string `json:"genres"`
		Tags         []string `json:"tags"`
		AgeRating    *string  `json:"ageRating"`
		ContentFlags []string `json:"contentFlags"`
		CorePlayers  *string  `json:"corePlayers"`
		MinOS        *string  `json:"minOS"`
		MinRAMMB     *int     `json:"minRamMB"`
		Archs        []string `json:"archs"`
		ReqSource    *string  `json:"reqSource"`
		PriceCents   *int64   `json:"priceCents"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	a, err := s.UpdateListing(r.Context(), princOf(r).acct, id, ListingInput{Name: in.Name, Tagline: in.Tagline, Description: in.Description, Genres: in.Genres,
		Tags: in.Tags, AgeRating: in.AgeRating, ContentFlags: in.ContentFlags, CorePlayers: in.CorePlayers, MinOS: in.MinOS, MinRAMMB: in.MinRAMMB, Archs: in.Archs, ReqSource: in.ReqSource, PriceCents: in.PriceCents})
	if err != nil {
		return err
	}
	writeJSON(w, 200, a)
	return nil
}

func (s *Service) hDevVersions(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	l, err := s.AppVersions(r.Context(), princOf(r).acct, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Service) hDevVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.ReviewStatus(r.Context(), princOf(r).acct, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func (s *Service) hDevSubmit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		BuildID     int64 `json:"buildId"`
		FastReview  bool  `json:"fastReview"`
		Expedited   bool  `json:"expedited"`
		ConfirmPaid bool  `json:"confirmPaid"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := princOf(r)
	if in.FastReview || in.Expedited || in.ConfirmPaid {
		// money (an expedite may be free for a Mega team, but asking to buy one is paying intent):
		// a signed-in person with a fresh 2FA step, never a token
		if p.tok != nil {
			return p.tok.Interactive("buying a review")
		}
		if err := s.RequireFresh2FA(p.sess); err != nil {
			return err
		}
	}
	v, err := s.SubmitVersion(r.Context(), p.acct, id, SubmitInput{BuildID: in.BuildID, FastReview: in.FastReview, Expedited: in.Expedited, ConfirmPaid: in.ConfirmPaid})
	if err != nil {
		return err
	}
	writeJSON(w, 201, v)
	return nil
}

func (s *Service) hDevWithdraw(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := s.WithdrawVersion(r.Context(), princOf(r).acct, id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

// ---- review routes

func (s *Service) hReviewQueue(w http.ResponseWriter, r *http.Request) error {
	l, err := s.ReviewQueue(r.Context(), princOf(r).acct)
	if err != nil {
		return err
	}
	writeJSON(w, 200, l)
	return nil
}

func (s *Service) hReviewDecide(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Result string `json:"result"`
		Code   string `json:"code"`
		Reason string `json:"reason"`
		// RatingConfirmed: the age rating the reviewer checked the app against; required to approve.
		RatingConfirmed string `json:"ratingConfirmed"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p := princOf(r)
	if p.sess != nil { // a person's decision needs a fresh two-factor step
		if err := s.RequireFresh2FA(p.sess); err != nil {
			return err
		}
	}
	v, err := s.DecideVersion(r.Context(), p.acct, id, ReviewDecision{Result: in.Result, Code: in.Code, Reason: in.Reason, RatingConfirmed: in.RatingConfirmed})
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}

func atoiStrict(v string) (int, error) {
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, errNotFound
	}
	return n, nil
}

// hCatalogLookup resolves a bundle id (what a rottenapple:// link carries) to its listing.
func (s *Service) hCatalogLookup(w http.ResponseWriter, r *http.Request) error {
	id := r.URL.Query().Get("appId")
	if id == "" || len(id) > 155 {
		return aerr(400, "bad_app_id", "appId is required")
	}
	v, err := s.LookupApp(r.Context(), viewerOf(r), id)
	if err != nil {
		return err
	}
	writeJSON(w, 200, v)
	return nil
}
