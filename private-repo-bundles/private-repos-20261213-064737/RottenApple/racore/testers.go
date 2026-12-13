package racore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"

	"rottenapple/rarxai"
	"rottenapple/scan"
)

// The invite-only tester channel (R39; DECISIONS D21).
//
// A developer invites testers to one app by email and releases builds to them. Only accepted testers can
// download a tester build and only their test sessions count toward the 15 test hours (testhours.go):
//   - by default a tester must have a verified email address (Config.AllowUnverifiedTesters turns the
//     check off; it is OFF in production), so 15 hours cannot come from throwaway sign-ups;
//   - the app's own team cannot be its testers (nobody tests their own build into review);
//   - under-13 accounts cannot be testers, and the app's age rating applies (a tester build is unreviewed);
//   - a build released to testers is scanned first; a "block" verdict is refused;
//   - tester packages carry a store-signed receipt marked Tester, so the launcher installs them as
//     "test build, not reviewed" and records test sessions against StoreBuild.

// Tester invite states.
const (
	TesterInvited  = "invited"
	TesterAccepted = "accepted"
	TesterDeclined = "declined"
	TesterRemoved  = "removed"
)

// MaxTestersPerApp caps live invites (invited or accepted) per app.
const MaxTestersPerApp = 100

// TesterInvite is one invitation to test an app.
type TesterInvite struct {
	ID         int64  `rx:",id" json:"id"`
	App        int64  `rx:"App" json:"app"`     // catalog app id
	AppID      string `rx:"AppId" json:"appId"` // bundle id
	AppName    string `rx:"AppName" json:"appName"`
	Team       int64  `rx:"Team" json:"team"`
	Email      string `rx:"Email" json:"email"` // folded
	Account    int64  `rx:"Account" json:"account,omitempty"`
	State      string `rx:"State" json:"state"`
	InvitedBy  int64  `rx:"InvitedBy" json:"-"`
	CreatedMs  int64  `rx:"CreatedMs" json:"createdMs"`
	AcceptedMs int64  `rx:"AcceptedMs" json:"acceptedMs,omitempty"`
}

// TesterRelease records a build handed to an app's testers (record id = build id).
type TesterRelease struct {
	ID         int64  `rx:",id" json:"build"`
	App        int64  `rx:"App" json:"app"`
	Version    string `rx:"Version" json:"version"`
	BuildNum   int    `rx:"BuildNum" json:"buildNum"`
	ReleasedBy int64  `rx:"ReleasedBy" json:"-"`
	ReleasedMs int64  `rx:"ReleasedMs" json:"releasedMs"`
	Verdict    string `rx:"Verdict" json:"scanVerdict"`
}

func (s *Service) testerInvitesLocked(ctx context.Context, match func(*TesterInvite) bool) ([]TesterInvite, error) {
	recs, err := s.st.List(ctx, fCatalog, "TesterInvite")
	if err != nil {
		return nil, err
	}
	out := []TesterInvite{}
	for _, r := range recs {
		var t TesterInvite
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		if match(&t) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func liveInvite(t *TesterInvite) bool { return t.State == TesterInvited || t.State == TesterAccepted }

// devAppLocked loads a catalog app the actor may edit.
func (s *Service) devAppLocked(ctx context.Context, actor *Account, appID int64) (*CatalogApp, *Team, error) {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, nil, err
	}
	// team editors, or an admin/owner on any team's app (audited as staff.app.testers; D23)
	t, err := s.appEditorLocked(ctx, actor, app, "testers")
	if err != nil {
		return nil, nil, err
	}
	return app, t, nil
}

// InviteTester invites an email address to test an app. The address need not have an account yet.
func (s *Service) InviteTester(ctx context.Context, actor *Account, appID int64, email string) (*TesterInvite, error) {
	folded := foldEmail(email)
	if !validEmail(folded) {
		return nil, aerr(400, "bad_email", "enter the tester's email address")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	app, team, err := s.devAppLocked(ctx, actor, appID)
	if err != nil {
		return nil, err
	}
	if a, err := s.accountByEmailLocked(ctx, folded); err == nil && a != nil && team.seatOf(a.ID) != nil {
		return nil, aerr(409, "own_team", "members of the app's own team cannot be its testers")
	}
	all, err := s.testerInvitesLocked(ctx, func(t *TesterInvite) bool { return t.App == app.ID && liveInvite(t) })
	if err != nil {
		return nil, err
	}
	for _, t := range all {
		if t.Email == folded {
			return nil, aerr(409, "already_invited", "that address is already invited")
		}
	}
	if len(all) >= MaxTestersPerApp {
		return nil, aerr(409, "too_many_testers", "an app can have at most %d testers", MaxTestersPerApp)
	}
	id, err := s.nextID(ctx, fCatalog, "testerinvite")
	if err != nil {
		return nil, err
	}
	t := &TesterInvite{ID: id, App: app.ID, AppID: app.AppID, AppName: app.Name, Team: app.Team, Email: folded, State: TesterInvited,
		InvitedBy: actor.ID, CreatedMs: s.nowMs()}
	if err := s.put(ctx, fCatalog, "TesterInvite", id, t, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "tester.invite", fmt.Sprintf("app:%d", app.ID), id, ""); err != nil {
		return nil, err
	}
	s.notify(ctx, Notice{Kind: "tester.invited", Email: folded, Detail: fmt.Sprintf("You were invited to test %s. Sign in to the store to accept; test builds are not reviewed.", app.Name)})
	return t, nil
}

// Testers lists an app's invites (developer view).
func (s *Service) Testers(ctx context.Context, actor *Account, appID int64) ([]TesterInvite, []TesterRelease, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, _, err := s.devAppLocked(ctx, actor, appID)
	if err != nil {
		return nil, nil, err
	}
	inv, err := s.testerInvitesLocked(ctx, func(t *TesterInvite) bool { return t.App == app.ID })
	if err != nil {
		return nil, nil, err
	}
	rel, err := s.testerReleasesLocked(ctx, app.ID)
	return inv, rel, err
}

// RemoveTester ends an invite; the tester's past sessions stay counted, new ones are refused.
func (s *Service) RemoveTester(ctx context.Context, actor *Account, appID, inviteID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, _, err := s.devAppLocked(ctx, actor, appID)
	if err != nil {
		return err
	}
	var t TesterInvite
	ok, err := s.get(ctx, fCatalog, "TesterInvite", inviteID, &t)
	if err != nil {
		return err
	}
	if !ok || t.App != app.ID {
		return errNotFound
	}
	t.State = TesterRemoved
	if err := s.put(ctx, fCatalog, "TesterInvite", t.ID, &t, nil); err != nil {
		return err
	}
	return s.audit(ctx, actor.ID, "tester.remove", fmt.Sprintf("app:%d", app.ID), t.ID, "")
}

func (s *Service) testerReleasesLocked(ctx context.Context, app int64) ([]TesterRelease, error) {
	recs, err := s.st.List(ctx, fCatalog, "TesterRelease")
	if err != nil {
		return nil, err
	}
	out := []TesterRelease{}
	for _, r := range recs {
		var t TesterRelease
		if err := DecodeRecord(r.ID, r.Body, &t); err != nil {
			return nil, err
		}
		if t.App == app {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReleasedMs != out[j].ReleasedMs {
			return out[i].ReleasedMs > out[j].ReleasedMs
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// ReleaseToTesters scans a build of the app and, unless the scan blocks it, hands it to the testers.
func (s *Service) ReleaseToTesters(ctx context.Context, actor *Account, appID, buildID int64) (*TesterRelease, error) {
	s.mu.Lock()
	app, _, err := s.devAppLocked(ctx, actor, appID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, err
	}
	if b == nil || b.Team != app.Team || b.AppID != app.AppID {
		return nil, errNotFound
	}
	if why, err := s.buildRevoked(ctx, b); err != nil {
		return nil, err
	} else if why != "" {
		return nil, aerr(410, "revoked", "%s", why)
	}
	res, err := s.scanBuild(ctx, b)
	if err != nil {
		return nil, aerr(503, "scan_failed", "the build could not be scanned: %v", err)
	}
	if res.Verdict == scan.VerdictBlock {
		return nil, aerr(422, "scan_blocked", "the scan blocked this build: %s", summarize(res))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := &TesterRelease{ID: b.ID, App: app.ID, Version: b.Version, BuildNum: b.BuildNum, ReleasedBy: actor.ID, ReleasedMs: s.nowMs(), Verdict: string(res.Verdict)}
	if err := s.put(ctx, fCatalog, "TesterRelease", r.ID, r, nil); err != nil {
		return nil, err
	}
	if err := s.audit(ctx, actor.ID, "tester.release", fmt.Sprintf("app:%d", app.ID), b.ID, string(res.Verdict)); err != nil {
		return nil, err
	}
	return r, nil
}

// TesterInvitesFor lists the invites addressed to an account's email (and those it accepted).
func (s *Service) TesterInvitesFor(ctx context.Context, acct *Account) ([]TesterInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.testerInvitesLocked(ctx, func(t *TesterInvite) bool {
		return liveInvite(t) && (t.Email == acct.EmailFolded || t.Account == acct.ID)
	})
}

// testerEligible applies the account rules for testers (verified email by default, not under 13).
func (s *Service) testerEligible(acct *Account) error {
	if e := s.requireNotRestricted(acct); e != nil {
		return e
	}
	if acct.AgeBand == BandUnder13 {
		return aerr(403, "tester_age", "accounts under 13 cannot test unreviewed builds")
	}
	if acct.EmailVerifiedMs == 0 && !s.cfg.AllowUnverifiedTesters {
		return aerr(403, "email_unverified", "verify your email address before testing (Account page)")
	}
	return nil
}

// AnswerTesterInvite accepts or declines an invite. Accepting says plainly that tester builds are not reviewed.
func (s *Service) AnswerTesterInvite(ctx context.Context, acct *Account, inviteID int64, accept bool) (*TesterInvite, error) {
	if accept {
		if err := s.testerEligible(acct); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var t TesterInvite
	ok, err := s.get(ctx, fCatalog, "TesterInvite", inviteID, &t)
	if err != nil {
		return nil, err
	}
	if !ok || t.Email != acct.EmailFolded || t.State != TesterInvited {
		return nil, errNotFound
	}
	if !accept {
		t.State = TesterDeclined
		return &t, s.put(ctx, fCatalog, "TesterInvite", t.ID, &t, nil)
	}
	team, err := s.Team(ctx, t.Team)
	if err != nil {
		return nil, err
	}
	if team != nil && team.seatOf(acct.ID) != nil {
		return nil, aerr(409, "own_team", "members of the app's own team cannot be its testers")
	}
	t.State, t.Account, t.AcceptedMs = TesterAccepted, acct.ID, s.nowMs()
	if err := s.put(ctx, fCatalog, "TesterInvite", t.ID, &t, nil); err != nil {
		return nil, err
	}
	return &t, s.audit(ctx, acct.ID, "tester.accept", fmt.Sprintf("app:%d", t.App), t.ID, "")
}

// testerOfLocked reports whether acct is an accepted tester of the team's app (bundle id).
func (s *Service) testerOfLocked(ctx context.Context, acct int64, team int64, bundle string) (bool, error) {
	l, err := s.testerInvitesLocked(ctx, func(t *TesterInvite) bool {
		return t.State == TesterAccepted && t.Account == acct && t.Team == team && t.AppID == bundle
	})
	return len(l) > 0, err
}

// requireTesterLocked is the gate for test sessions: an accepted, eligible tester of a build that was
// released to testers.
func (s *Service) requireTesterLocked(ctx context.Context, acct *Account, b *Build) error {
	if err := s.testerEligible(acct); err != nil {
		return err
	}
	ok, err := s.testerOfLocked(ctx, acct.ID, b.Team, b.AppID)
	if err != nil {
		return err
	}
	if !ok {
		return aerr(403, "not_tester", "only invited testers who accepted can record test time for this app")
	}
	var r TesterRelease
	found, err := s.get(ctx, fCatalog, "TesterRelease", b.ID, &r)
	if err != nil {
		return err
	}
	if !found {
		return aerr(409, "not_released", "this build was not released to testers")
	}
	return nil
}

// TesterApp is one app in a tester's list, with the newest build released to testers.
type TesterApp struct {
	Invite TesterInvite   `json:"invite"`
	Latest *TesterRelease `json:"latest"`
	Notice string         `json:"notice"`
}

const testerNotice = "Test build: this build has NOT been reviewed by the store. Install it only if you trust the developer."

// TesterApps lists the apps an account tests.
func (s *Service) TesterApps(ctx context.Context, acct *Account) ([]TesterApp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, err := s.testerInvitesLocked(ctx, func(t *TesterInvite) bool { return t.State == TesterAccepted && t.Account == acct.ID })
	if err != nil {
		return nil, err
	}
	out := []TesterApp{}
	for _, t := range inv {
		rel, err := s.testerReleasesLocked(ctx, t.App)
		if err != nil {
			return nil, err
		}
		ta := TesterApp{Invite: t, Notice: testerNotice}
		if len(rel) > 0 {
			ta.Latest = &rel[0]
		}
		out = append(out, ta)
	}
	return out, nil
}

// OpenTesterPackage streams the newest tester build of an app to an accepted tester, with a store-signed
// receipt marked Tester (nil without a store key).
func (s *Service) OpenTesterPackage(ctx context.Context, acct *Account, appID int64) (io.ReadCloser, *Build, *rarxai.Signed, error) {
	if err := s.testerEligible(acct); err != nil {
		return nil, nil, nil, err
	}
	if err := s.requireMayInstall(acct); err != nil {
		return nil, nil, nil, err
	}
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	ok, err := s.testerOfLocked(ctx, acct.ID, app.Team, app.AppID)
	var rel []TesterRelease
	if err == nil && ok {
		rel, err = s.testerReleasesLocked(ctx, app.ID)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, nil, nil, err
	}
	if !ok {
		return nil, nil, nil, errNotFound
	}
	if len(rel) == 0 {
		return nil, nil, nil, aerr(409, "not_released", "the developer has not released a build to testers yet")
	}
	need, known := ageRank[app.AgeRating]
	if !known {
		need = ageRank["18+"]
	}
	have, err := s.MaxRatingRank(ctx, acct)
	if err != nil {
		return nil, nil, nil, err
	}
	if have < need {
		return nil, nil, nil, aerr(403, "age_rating", "this app's age rating is above what this account may install")
	}
	rc, b, err := s.OpenBuildPack(ctx, app.Team, rel[0].ID)
	if err != nil {
		return nil, nil, nil, err
	}
	if why, err := s.buildRevoked(ctx, b); err != nil || why != "" {
		rc.Close()
		if err == nil {
			err = aerr(410, "revoked", "%s", why)
		}
		return nil, nil, nil, err
	}
	var rcpt *rarxai.Signed
	if s.cfg.StoreKey != nil {
		rcpt, err = rarxai.SignReceipt(s.cfg.StoreKey, rarxai.ReviewReceipt{AppID: b.AppID, Version: b.Version, Build: b.BuildNum,
			PayloadRoot: b.PayloadRoot, Services: b.Allowed, Channel: b.Channel, Tester: true, StoreBuild: b.ID,
			AgeRating: rarxai.HighestRating(app.AgeRating, b.AgeRating)})
		if err != nil {
			rc.Close()
			return nil, nil, nil, err
		}
	}
	return rc, b, rcpt, nil
}

func (s *Service) testerRoutes(ses func(string, bool, apiHandler), prin func(string, string, apiHandler)) {
	prin("GET /v1/dev/apps/{id}/testers", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		inv, rel, err := s.Testers(r.Context(), princOf(r).acct, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"testers": inv, "releases": rel, "max": MaxTestersPerApp,
			"verifiedEmailRequired": !s.cfg.AllowUnverifiedTesters})
		return nil
	})
	prin("POST /v1/dev/apps/{id}/testers", "store.listings.write", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Email string `json:"email"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		t, err := s.InviteTester(r.Context(), princOf(r).acct, id, in.Email)
		if err != nil {
			return err
		}
		writeJSON(w, 201, t)
		return nil
	})
	prin("DELETE /v1/dev/apps/{id}/testers/{invite}", "store.listings.write", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		inv, err := pathID(r, "invite")
		if err != nil {
			return err
		}
		if err := s.RemoveTester(r.Context(), princOf(r).acct, id, inv); err != nil {
			return err
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		return nil
	})
	prin("POST /v1/dev/apps/{id}/tester-builds", "store.listings.write", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			BuildID int64 `json:"buildId"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		rel, err := s.ReleaseToTesters(r.Context(), princOf(r).acct, id, in.BuildID)
		if err != nil {
			return err
		}
		writeJSON(w, 201, rel)
		return nil
	})
	ses("GET /v1/tester/invites", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.TesterInvitesFor(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"invites": l, "notice": testerNotice})
		return nil
	})
	answer := func(accept bool) apiHandler {
		return func(w http.ResponseWriter, r *http.Request) error {
			id, err := pathID(r, "id")
			if err != nil {
				return err
			}
			_, a := sessOf(r)
			t, err := s.AnswerTesterInvite(r.Context(), a, id, accept)
			if err != nil {
				return err
			}
			writeJSON(w, 200, map[string]interface{}{"invite": t, "notice": testerNotice})
			return nil
		}
	}
	ses("POST /v1/tester/invites/{id}/accept", true, answer(true))
	ses("POST /v1/tester/invites/{id}/decline", true, answer(false))
	ses("GET /v1/tester/apps", false, func(w http.ResponseWriter, r *http.Request) error {
		_, a := sessOf(r)
		l, err := s.TesterApps(r.Context(), a)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"apps": l})
		return nil
	})
	ses("GET /v1/tester/apps/{id}/download", true, func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		_, a := sessOf(r)
		rc, b, rcpt, err := s.OpenTesterPackage(r.Context(), a, id)
		if err != nil {
			return err
		}
		defer rc.Close()
		if err := s.launcherGate(r, b); err != nil {
			return err
		}
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", `attachment; filename="`+b.AppID+`-test.rarxai"`)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, no-store")
		h.Set("X-RA-Version", b.Version)
		h.Set("X-RA-Build", strconv.Itoa(b.BuildNum))
		h.Set("X-RA-Build-Id", strconv.FormatInt(b.ID, 10))
		h.Set("X-RA-Tester", "1")
		if rcpt != nil {
			j, err := json.Marshal(rcpt)
			if err != nil {
				return err
			}
			h.Set("X-RA-Receipt", base64.StdEncoding.EncodeToString(j))
		}
		_, err = io.Copy(w, rc)
		return err
	})
}
