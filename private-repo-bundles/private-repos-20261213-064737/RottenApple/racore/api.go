package racore

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// HTTP API. Authentication is a bearer token in the Authorization header: ra_sess_… for people
// (sessions) and ra_sk_… for API keys. There are no cookies, so there is no CSRF surface.

const maxJSONBody = 1 << 20

type ctxKey int

const (
	ctxSession ctxKey = iota
	ctxAccount
	ctxKeyAuth
)

type apiHandler func(w http.ResponseWriter, r *http.Request) error

// Handler returns ra-core's HTTP handler.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	pub := func(pattern string, h apiHandler) { mux.HandleFunc(pattern, s.wrap(h)) }
	ses := func(pattern string, needOK bool, h apiHandler) {
		mux.HandleFunc(pattern, s.wrap(s.withSession(needOK, h)))
	}
	key := func(pattern string, h apiHandler) { mux.HandleFunc(pattern, s.wrap(s.withKey(h))) }

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	pub("POST /v1/signup", s.hSignup)
	pub("POST /v1/login", s.hLogin)

	ses("POST /v1/logout", false, s.hLogout)
	ses("GET /v1/me", false, s.hMe)
	ses("POST /v1/account/age", false, s.hDeclareAge)
	s.selfServiceRoutes(pub, ses)
	ses("POST /v1/2fa/verify", false, s.hTOTPVerify)
	ses("POST /v1/2fa/enroll", false, s.hTOTPEnroll)
	ses("POST /v1/2fa/confirm", false, s.hTOTPConfirm)
	ses("POST /v1/2fa/step-up", true, s.hStepUp)

	ses("POST /v1/teams", true, s.hTeamCreate)
	ses("GET /v1/team", true, s.hTeamGet)
	ses("PUT /v1/teams/{id}/seats/{slot}", true, s.hSeatPut)
	ses("DELETE /v1/teams/{id}/seats/{slot}", true, s.hSeatDelete)
	ses("PUT /v1/teams/{id}/level", true, s.hTeamLevel)

	ses("POST /v1/keys", true, s.hKeyCreate)
	ses("GET /v1/keys", true, s.hKeyList)
	ses("DELETE /v1/keys/{id}", true, s.hKeyRevoke)
	s.deviceRoutes(ses, key)
	s.devHubRoutes(pub, ses, key)
	s.testHoursKeyRoutes(key)
	s.analyticsOptOutRoutes(func(p, sc string, h apiHandler) { mux.HandleFunc(p, s.wrap(s.withPrincipal(sc, h))) }, key)
	s.ageCheckRoutes(pub, ses)
	s.twoFactorRoutes(pub, ses)

	ses("POST /v1/mod", true, s.hMod)
	ses("GET /v1/mod/actions", true, s.hModList)
	ses("POST /v1/mod/actions/{id}/decision", true, s.hModDecide)
	ses("POST /v1/mod/actions/{id}/cancel", true, s.hModCancel)
	ses("GET /v1/mod/approvals", true, s.hApprovalsGet)
	ses("PUT /v1/mod/approvals", true, s.hApprovalsPut)
	ses("POST /v1/admins", true, s.hAdminGrant)
	ses("DELETE /v1/admins/{id}", true, s.hAdminRevoke)
	ses("POST /v1/admins/{id}/suspend", true, s.hAdminSuspend)
	ses("GET /v1/audit", true, s.hAudit)

	key("GET /v1/context", s.hContext)
	key("POST /v1/uploads", s.hUploadInit)
	key("GET /v1/uploads/{id}", s.hUploadStatus)
	key("PUT /v1/uploads/{id}/chunks/{n}", s.hUploadChunk)
	key("POST /v1/uploads/{id}/commit", s.hUploadCommit)
	key("DELETE /v1/uploads/{id}", s.hUploadAbort)
	key("GET /v1/builds", s.hBuilds)

	s.extRoutes(mux, pub, ses)
	s.commerceRoutes(mux, pub, ses)
	s.ownerRoutes(mux, pub, ses)

	return s.recoverer(s.cors(mux))
}

func (s *Service) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				s.cfg.Logf("panic serving %s %s: %v", r.Method, r.URL.Path, v)
				writeJSON(w, 500, map[string]string{"error": "internal"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func (s *Service) wrap(h apiHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			var ae *APIError
			if errors.As(err, &ae) {
				if ae.RetryAfter > 0 {
					w.Header().Set("Retry-After", strconv.Itoa(ae.RetryAfter))
				}
				writeJSON(w, ae.Status, ae)
				return
			}
			s.cfg.Logf("internal error on %s %s: %v", r.Method, r.URL.Path, err) // never includes bodies or headers
			writeJSON(w, 500, map[string]string{"error": "internal"})
		}
	}
}

func decode(r *http.Request, v interface{}) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return aerr(400, "bad_json", "the request body is not valid for this endpoint")
	}
	if dec.More() {
		return aerr(400, "bad_json", "unexpected data after the JSON value")
	}
	return nil
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// clientIP returns the caller's address. Behind a trusted reverse proxy set ClientIPHeader (for
// example X-Forwarded-For); the right-most entry is used because that is the one the proxy added.
func (s *Service) clientIP(r *http.Request) string {
	if s.cfg.ClientIPHeader != "" {
		if v := r.Header.Get(s.cfg.ClientIPHeader); v != "" {
			parts := strings.Split(v, ",")
			return strings.TrimSpace(parts[len(parts)-1])
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Service) withSession(needOK bool, h apiHandler) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		sess, acct, err := s.SessionFromToken(r.Context(), bearer(r))
		if err != nil {
			return err
		}
		if needOK && sess.Step != StepOK {
			e := aerr(403, "2fa_required", "finish signing in first")
			return e
		}
		if needOK && s.termsOwed(acct) && !termsExempt(r.URL.Path) {
			return aerr(403, "tos_required", "the Terms of Service changed (or were never accepted): read and accept them to continue")
		}
		ctx := context.WithValue(r.Context(), ctxSession, sess)
		ctx = context.WithValue(ctx, ctxAccount, acct)
		return h(w, r.WithContext(ctx))
	}
}

func (s *Service) withKey(h apiHandler) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		tok := bearer(r)
		if !strings.HasPrefix(tok, keyPrefix) {
			return errUnauthorized
		}
		ka, err := s.AuthenticateKey(r.Context(), tok, s.clientIP(r))
		if err != nil {
			return err
		}
		return h(w, r.WithContext(context.WithValue(r.Context(), ctxKeyAuth, ka)))
	}
}

func sessOf(r *http.Request) (*Session, *Account) {
	return r.Context().Value(ctxSession).(*Session), r.Context().Value(ctxAccount).(*Account)
}

func keyOf(r *http.Request) *KeyAuth { return r.Context().Value(ctxKeyAuth).(*KeyAuth) }

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, errNotFound
	}
	return id, nil
}

// ---- views (what leaves the server)

type accountView struct {
	ID     int64    `json:"id"`
	Email  string   `json:"email"`
	Roles  []string `json:"roles"`
	Status string   `json:"status"`
	Totp   bool     `json:"totp"`
	Flags  []string `json:"flags,omitempty"`
	// AgeBand is the self-declared band (under13, 13to17, 18plus) or "" for an account that has not declared one.
	AgeBand string `json:"ageBand"`
	// TermsVersion is the version of the store Terms this account accepted, "" if none.
	TermsVersion string `json:"termsVersion"`
}

func viewAccount(a *Account) accountView {
	return accountView{ID: a.ID, Email: a.Email, Roles: a.Roles, Status: a.Status, Totp: a.Totp, Flags: a.Flags, AgeBand: a.AgeBand, TermsVersion: a.TosVersion}
}

type teamView struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	SeatsMax  int        `json:"seatsMax"`
	Level     int        `json:"level"`
	Seats     []seatView `json:"seats"`
	ChangesIn int        `json:"seatChangesThisWeek"`
	Owner     int64      `json:"ownerAccount"`
}

type seatView struct {
	Slot        int64  `json:"slot"`
	Account     int64  `json:"account"`
	Role        string `json:"role"`
	ChangedAtMs int64  `json:"changedAtMs"`
}

func (s *Service) viewTeam(t *Team) teamView {
	v := teamView{ID: t.ID, Name: t.Name, Kind: t.Kind, SeatsMax: t.SeatsMax, Level: t.Level, ChangesIn: len(t.changesInWindow(s.now())), Owner: t.OwnerAccount}
	for _, st := range t.Seats {
		v.Seats = append(v.Seats, seatView{Slot: st.ID, Account: st.Account, Role: st.Role, ChangedAtMs: st.ChangedAtMs})
	}
	return v
}

// ---- handlers: accounts

type credsIn struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	DeviceID string `json:"deviceId"`
	// Sign-up only. BirthDate (YYYY-MM-DD) is turned into a band and NOT stored; AgeBand may be sent instead.
	BirthDate string `json:"birthDate"`
	AgeBand   string `json:"ageBand"`
	// Sign-up only: the version of the Terms the person accepted (from GET /v1/legal).
	AcceptTerms string `json:"acceptTerms"`
}

func (s *Service) hSignup(w http.ResponseWriter, r *http.Request) error {
	var in credsIn
	if err := decode(r, &in); err != nil {
		return err
	}
	band := in.AgeBand
	if in.BirthDate != "" {
		b, err := BandFromBirthDate(in.BirthDate, s.now())
		if err != nil {
			return err
		}
		band = b
	}
	if band == "" {
		return aerr(400, "age_required", "tell us your age: send birthDate (YYYY-MM-DD) or ageBand")
	}
	a, err := s.SignupAccepting(r.Context(), in.Email, in.Password, s.clientIP(r), band, in.AcceptTerms)
	if err != nil {
		return err
	}
	writeJSON(w, 201, viewAccount(a))
	return nil
}

func (s *Service) hLogin(w http.ResponseWriter, r *http.Request) error {
	var in credsIn
	if err := decode(r, &in); err != nil {
		return err
	}
	res, err := s.Login(r.Context(), LoginInput{Email: in.Email, Password: in.Password, DeviceID: in.DeviceID, IP: s.clientIP(r)})
	if err != nil {
		return err
	}
	writeJSON(w, 200, res)
	return nil
}

func (s *Service) hLogout(w http.ResponseWriter, r *http.Request) error {
	sess, _ := sessOf(r)
	if err := s.Logout(r.Context(), sess); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hMe(w http.ResponseWriter, r *http.Request) error {
	sess, a := sessOf(r)
	cur := s.CurrentTerms()
	rank, _ := s.MaxRatingRank(r.Context(), a)
	del, _ := s.DeletionOf(r.Context(), a.ID)
	if !del.pending() {
		del = nil
	}
	writeJSON(w, 200, map[string]interface{}{"account": viewAccount(a), "step": sess.Step,
		"maxRating": RatingName(rank), "under13Closed": a.AgeBand == BandUnder13,
		"emailVerified": a.EmailVerifiedMs != 0, "deletion": del,
		"terms": map[string]interface{}{"current": cur.Version, "accepted": a.TosVersion, "required": s.termsOwed(a)}})
	return nil
}

type codeIn struct {
	Code string `json:"code"`
}

func (s *Service) hTOTPVerify(w http.ResponseWriter, r *http.Request) error {
	var in codeIn
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, _ := sessOf(r)
	if err := s.CompleteTOTP(r.Context(), sess, in.Code); err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"step": StepOK})
	return nil
}

func (s *Service) hTOTPEnroll(w http.ResponseWriter, r *http.Request) error {
	sess, _ := sessOf(r)
	secret, uri, err := s.EnrollTOTP(r.Context(), sess)
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]string{"secret": secret, "uri": uri}) // the only time the seed is shown
	return nil
}

func (s *Service) hTOTPConfirm(w http.ResponseWriter, r *http.Request) error {
	var in codeIn
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, _ := sessOf(r)
	codes, err := s.ConfirmTOTPWithRecovery(r.Context(), sess, in.Code)
	if err != nil {
		return err
	}
	// the recovery codes are shown here once and never again
	writeJSON(w, 200, map[string]interface{}{"step": StepOK, "recoveryCodes": codes})
	return nil
}

func (s *Service) hStepUp(w http.ResponseWriter, r *http.Request) error {
	var in codeIn
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, _ := sessOf(r)
	if err := s.StepUp(r.Context(), sess, in.Code); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// ---- handlers: teams

func (s *Service) hTeamCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name  string `json:"name"`
		Seats int    `json:"seats"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	_, a := sessOf(r)
	t, err := s.CreateTeam(r.Context(), a, in.Name, in.Seats)
	if err != nil {
		return err
	}
	writeJSON(w, 201, s.viewTeam(t))
	return nil
}

func (s *Service) hTeamGet(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	t, err := s.TeamOf(r.Context(), a.ID)
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.viewTeam(t))
	return nil
}

func (s *Service) seatOp(w http.ResponseWriter, r *http.Request, op SeatOp) error {
	tid, err := pathID(r, "id")
	if err != nil {
		return err
	}
	slot, err := pathID(r, "slot")
	if err != nil {
		return err
	}
	op.Slot = slot
	sess, a := sessOf(r)
	res, err := s.ChangeSeat(r.Context(), a, sess, tid, op, r.URL.Query().Get("override") == "1")
	if err != nil {
		return err
	}
	writeJSON(w, 200, map[string]interface{}{"team": s.viewTeam(res.Team), "counted": res.Counted, "kind": res.Kind})
	return nil
}

func (s *Service) hSeatPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Account int64  `json:"account"`
		Role    string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Account == 0 {
		return aerr(400, "bad_account", "account is required; use DELETE to empty a seat")
	}
	return s.seatOp(w, r, SeatOp{Account: in.Account, Role: in.Role})
}

func (s *Service) hSeatDelete(w http.ResponseWriter, r *http.Request) error {
	return s.seatOp(w, r, SeatOp{})
}

func (s *Service) hTeamLevel(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapSetLevel) {
		return errForbidden
	}
	var in struct {
		Level         int      `json:"level"`
		ManualUnlocks []string `json:"manualUnlocks"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	tid, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	t, err := s.SetTeamLevel(r.Context(), a, tid, in.Level, in.ManualUnlocks)
	if err != nil {
		return err
	}
	writeJSON(w, 200, s.viewTeam(t))
	return nil
}

// ---- handlers: keys

type keyView struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Env         string   `json:"env"`
	LookupID    string   `json:"lookupId"`
	AllServices bool     `json:"allServices"`
	Services    []string `json:"services"`
	Status      string   `json:"status"`
	ExpiresMs   int64    `json:"expiresMs"`
	CreatedMs   int64    `json:"createdMs"`
	LastUsedMs  int64    `json:"lastUsedMs"`
	Kind        string   `json:"kind"`  // build | "" (older general key)
	Scope       string   `json:"scope"` // team | individual
	Apps        []string `json:"apps"`  // empty = every app of the team
	Account     int64    `json:"account"`
}

func viewKey(k *ApiKey) keyView {
	scope := k.Scope
	if scope == "" {
		scope = KeyScopeTeam
	}
	apps := k.Apps
	if apps == nil {
		apps = []string{}
	}
	return keyView{k.ID, k.Name, k.Env, k.LookupID, k.AllServices, k.Services, k.Status, k.ExpiresMs, k.CreatedMs, k.LastUsedMs, k.Kind, scope, apps, k.Account}
}

func (s *Service) hKeyCreate(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name        string   `json:"name"`
		Env         string   `json:"env"`
		Services    []string `json:"services"`
		ExpiresDays int      `json:"expiresDays"`
		Build       bool     `json:"build"`
		Scope       string   `json:"scope"`
		Apps        []string `json:"apps"`
		Accounts    bool     `json:"accounts"` // the Red-XAI Accounts key (X-RedX-Accounts-Key)
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	secret, k, err := s.CreateKey(r.Context(), a, sess, CreateKeyInput{Name: in.Name, Env: in.Env, Services: in.Services, ExpiresDays: in.ExpiresDays,
		Build: in.Build, Scope: in.Scope, Apps: in.Apps, Accounts: in.Accounts})
	if err != nil {
		return err
	}
	writeJSON(w, 201, map[string]interface{}{"key": secret, "info": viewKey(k), "inert": !a.Totp}) // the secret is shown once
	return nil
}

func (s *Service) hKeyList(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	ks, err := s.ListKeys(r.Context(), a)
	if err != nil {
		return err
	}
	out := make([]keyView, 0, len(ks))
	for i := range ks {
		out = append(out, viewKey(&ks[i]))
	}
	writeJSON(w, 200, out)
	return nil
}

func (s *Service) hKeyRevoke(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.RevokeKey(r.Context(), a, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

// ---- handlers: moderation

func (s *Service) hMod(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !(acct.Can(CapWarnKick) || acct.Can(CapBan) || acct.Can(CapUnban) || acct.Can(CapApproveDev) || acct.Can(CapUnbanDevice)) {
		return errForbidden
	}
	var in struct {
		Command         string `json:"command"`
		Account         int64  `json:"account"`
		IP              string `json:"ip"`
		DeviceID        string `json:"deviceId"`
		ReasonCode      string `json:"reasonCode"`
		Reason          string `json:"reason"`
		DurationSeconds int64  `json:"durationSeconds"`
		Permanent       bool   `json:"permanent"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	out, err := s.Moderate(r.Context(), a, sess, ModRequest{Command: in.Command, Account: in.Account, IP: in.IP, DeviceID: in.DeviceID,
		ReasonCode: in.ReasonCode, Reason: in.Reason, Duration: time.Duration(in.DurationSeconds) * time.Second, Permanent: in.Permanent})
	if err != nil {
		return err
	}
	status := 200
	if out.Queued {
		status = 202
	}
	writeJSON(w, status, map[string]interface{}{"action": out.Action, "queued": out.Queued})
	return nil
}

func (s *Service) hModList(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	acts, err := s.Actions(r.Context(), a, r.URL.Query().Get("pending") == "1")
	if err != nil {
		return err
	}
	if acts == nil {
		acts = []ModAction{}
	}
	writeJSON(w, 200, acts)
	return nil
}

func (s *Service) hModDecide(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapApprovalsDecide) {
		return errForbidden
	}
	var in struct {
		Verdict string        `json:"verdict"`
		Note    string        `json:"note"`
		Modify  *Modification `json:"modify"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	sess, a := sessOf(r)
	act, err := s.Decide(r.Context(), a, sess, id, Decision{Verdict: in.Verdict, Note: in.Note, Modify: in.Modify})
	if err != nil {
		return err
	}
	writeJSON(w, 200, act)
	return nil
}

func (s *Service) hModCancel(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	_, a := sessOf(r)
	if err := s.CancelAction(r.Context(), a, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hApprovalsGet(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	if !a.Can(CapApprovalsConfig) {
		return errForbidden
	}
	c, err := s.Approvals(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, 200, c)
	return nil
}

func (s *Service) hApprovalsPut(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapApprovalsConfig) {
		return errForbidden
	}
	var in struct {
		Mode           string   `json:"mode"`
		SelectedAdmins []int64  `json:"selectedAdmins"`
		Commands       []string `json:"commands"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	if err := s.SetApprovals(r.Context(), a, sess, ApprovalConfig{Mode: in.Mode, SelectedAdmins: in.SelectedAdmins, Commands: in.Commands}); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

type accountIn struct {
	Account   int64 `json:"account"`
	Suspended bool  `json:"suspended"`
}

func (s *Service) hAdminGrant(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapAdminManage) {
		return errForbidden
	}
	var in accountIn
	if err := decode(r, &in); err != nil {
		return err
	}
	sess, a := sessOf(r)
	if err := s.GrantAdmin(r.Context(), a, sess, in.Account); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hAdminRevoke(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapAdminManage) {
		return errForbidden
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	sess, a := sessOf(r)
	if err := s.RevokeAdmin(r.Context(), a, sess, id); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hAdminSuspend(w http.ResponseWriter, r *http.Request) error {
	if _, acct := sessOf(r); !acct.Can(CapAdminManage) {
		return errForbidden
	}
	var in accountIn
	if err := decode(r, &in); err != nil {
		return err
	}
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	sess, a := sessOf(r)
	if err := s.SetAdminSuspended(r.Context(), a, sess, id, in.Suspended); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hAudit(w http.ResponseWriter, r *http.Request) error {
	_, a := sessOf(r)
	if !a.Can(CapAuditOwn) {
		return errForbidden
	}
	l, err := s.AuditLog(r.Context(), a)
	if err != nil {
		return err
	}
	if l == nil {
		l = []AuditEntry{}
	}
	writeJSON(w, 200, l)
	return nil
}

// ---- handlers: API key endpoints

func (s *Service) hContext(w http.ResponseWriter, r *http.Request) error {
	ci, err := s.Context(r.Context(), keyOf(r))
	if err != nil {
		return err
	}
	writeJSON(w, 200, ci)
	return nil
}

func (s *Service) hUploadInit(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Size   int64        `json:"size"`
		SHA256 string       `json:"sha256"`
		Device *DeviceProof `json:"device"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	info, err := s.InitDeviceUpload(r.Context(), keyOf(r), in.Size, in.SHA256, in.Device)
	if err != nil {
		return err
	}
	writeJSON(w, 201, info)
	return nil
}

func (s *Service) hUploadStatus(w http.ResponseWriter, r *http.Request) error {
	info, err := s.UploadStatus(r.Context(), keyOf(r), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, 200, info)
	return nil
}

func (s *Service) hUploadChunk(w http.ResponseWriter, r *http.Request) error {
	n, err := strconv.ParseInt(r.PathValue("n"), 10, 64)
	if err != nil {
		return aerr(400, "bad_chunk", "chunk number must be an integer")
	}
	body := http.MaxBytesReader(w, r.Body, s.cfg.UploadChunk+1)
	if err := s.PutChunk(r.Context(), keyOf(r), r.PathValue("id"), n, r.Header.Get("X-Chunk-SHA256"), body); err != nil {
		if _, ok := err.(*APIError); !ok && isTooLarge(err) {
			return aerr(413, "long_chunk", "chunk is larger than the chunk size")
		}
		return err
	}
	w.WriteHeader(204)
	return nil
}

func isTooLarge(err error) bool {
	var mbe *http.MaxBytesError
	return errors.As(err, &mbe)
}

func (s *Service) hUploadCommit(w http.ResponseWriter, r *http.Request) error {
	res, err := s.CommitUpload(r.Context(), keyOf(r), r.PathValue("id"))
	if err != nil {
		return err
	}
	status := 201
	if res.Existing {
		status = 200
	}
	writeJSON(w, status, res.Build)
	return nil
}

func (s *Service) hUploadAbort(w http.ResponseWriter, r *http.Request) error {
	if err := s.AbortUpload(r.Context(), keyOf(r), r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) hBuilds(w http.ResponseWriter, r *http.Request) error {
	k := keyOf(r)
	all, err := s.ListBuilds(r.Context(), k.Team.ID)
	if err != nil {
		return err
	}
	var bs []Build
	for _, b := range all {
		if keyAllowsApp(k.Key, b.AppID) { // an app-scoped key sees only its apps (QA B4)
			bs = append(bs, b)
		}
	}
	if bs == nil {
		bs = []Build{}
	}
	writeJSON(w, 200, bs)
	return nil
}

// hDeclareAge sets or raises the age band (BirthDate or AgeBand in the body). It exists for accounts made
// before the age model and for a child who has turned 13.
func (s *Service) hDeclareAge(w http.ResponseWriter, r *http.Request) error {
	var in credsIn
	if err := decode(r, &in); err != nil {
		return err
	}
	band := in.AgeBand
	if in.BirthDate != "" {
		b, err := BandFromBirthDate(in.BirthDate, s.now())
		if err != nil {
			return err
		}
		band = b
	}
	_, a := sessOf(r)
	cur, err := s.DeclareAge(r.Context(), a, band)
	if err != nil {
		return err
	}
	writeJSON(w, 200, viewAccount(cur))
	return nil
}
