package racore

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Moderation of store apps (per app and per user). A held or removed app is invisible in the catalog, search
// and downloads, exactly like an app above the viewer's age group. "held" can end by itself (an automatic
// hold from a report spike lasts 72 hours); "removed" lasts until the owner restores it.

const autoHoldFor = 72 * time.Hour

func (a *CatalogApp) modHidden(now int64) bool {
	switch a.ModState {
	case "removed":
		return true
	case "held":
		return a.ModUntilMs == 0 || now < a.ModUntilMs
	}
	return false
}

// setAppModLocked sets state to "", "held" or "removed". Callers hold s.mu.
func (s *Service) setAppModLocked(ctx context.Context, actor int64, actorIP string, appID int64, state, reason string, untilMs int64, source string) error {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return err
	}
	app.ModState, app.ModReason, app.ModUntilMs, app.ModSource = state, reason, untilMs, source
	if state == "" {
		app.ModReason, app.ModUntilMs, app.ModSource = "", 0, ""
	}
	if err := s.putApp(ctx, app); err != nil {
		return err
	}
	kind := "app." + state
	if state == "" {
		kind = "app.restored"
	}
	src := SourceOwner
	if source == SourceAuto {
		src = SourceAuto
	}
	return s.ownerAuditLocked(ctx, actor, src, kind, "app:"+itoa(appID), actorIP, reason, fmt.Sprintf("%s (%s) until=%s", app.Name, app.AppID, endText(untilMs)))
}

// OwnerSetApp holds, removes or restores one app. state: held | removed | "" (restore).
func (s *Service) OwnerSetApp(ctx context.Context, owner int64, ownerIP string, appID int64, state, reason string, untilMs int64) error {
	if state != "held" && state != "removed" && state != "" {
		return aerr(400, "bad_state", "state must be held, removed or empty (restore)")
	}
	reason = strings.TrimSpace(reason)
	if len(reason) < 3 || len(reason) > 500 {
		return aerr(400, "reason_required", "write a reason of 3 to 500 characters")
	}
	if state != "held" {
		untilMs = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setAppModLocked(ctx, owner, ownerIP, appID, state, reason, untilMs, SourceOwner)
}

// OwnerSetUserApps holds, removes or restores every app of the teams an account sits on.
func (s *Service) OwnerSetUserApps(ctx context.Context, owner int64, ownerIP string, account int64, state, reason string) (int, error) {
	if state != "held" && state != "removed" && state != "" {
		return 0, aerr(400, "bad_state", "state must be held, removed or empty (restore)")
	}
	reason = strings.TrimSpace(reason)
	if len(reason) < 3 || len(reason) > 500 {
		return 0, aerr(400, "reason_required", "write a reason of 3 to 500 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, err := s.teamOfLocked(ctx, account)
	if err != nil {
		return 0, err
	}
	if t == nil {
		return 0, nil
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, a := range all {
		if a.Team != t.ID {
			continue
		}
		if err := s.setAppModLocked(ctx, owner, ownerIP, a.ID, state, reason, 0, SourceOwner); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ReportApp records a person's report of an app they can see (one per person and app). Five different people
// within 24 hours hold the app for 72 hours and ask the owner to decide.
func (s *Service) ReportApp(ctx context.Context, viewer *Account, appID int64, reason string) error {
	reason, ok := cleanText(reason, 300)
	if !ok || len(reason) < 3 {
		return aerr(400, "bad_reason", "tell us what is wrong, in 3 to 300 characters")
	}
	if viewer == nil {
		return errUnauthorized
	}
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return err
	}
	vis, err := s.visibleTo(ctx, app, viewer)
	if err != nil {
		return err
	}
	if !vis {
		return errNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "AppReport")
	if err != nil {
		return err
	}
	distinct := map[int64]bool{viewer.ID: true}
	cut := s.nowMs() - 24*time.Hour.Milliseconds()
	for _, r := range recs {
		var ar AppReport
		if err := DecodeRecord(r.ID, r.Body, &ar); err != nil {
			return err
		}
		if ar.App != appID {
			continue
		}
		if ar.Reporter == viewer.ID {
			return aerr(409, "already_reported", "you already reported this app")
		}
		if ar.CreatedMs >= cut {
			distinct[ar.Reporter] = true
		}
	}
	id, err := s.nextID(ctx, fMod, "appreport")
	if err != nil {
		return err
	}
	if err := s.put(ctx, fMod, "AppReport", id, &AppReport{ID: id, App: appID, Reporter: viewer.ID, Reason: reason, CreatedMs: s.nowMs()}, nil); err != nil {
		return err
	}
	if len(distinct) >= 5 && !app.modHidden(s.nowMs()) {
		why := fmt.Sprintf("%d people reported this app within a day", len(distinct))
		if err := s.setAppModLocked(ctx, 0, "", appID, "held", why+"; held while the owner looks at it", s.nowMs()+autoHoldFor.Milliseconds(), SourceAuto); err != nil {
			return err
		}
		return s.queueLocked(ctx, ReviewItem{Kind: ItemAppHold, App: appID, Rule: RuleReportSpike, Detail: why})
	}
	return nil
}

// OwnerAppRow is one app in the owner panel.
type OwnerAppRow struct {
	ID       int64  `json:"id"`
	AppID    string `json:"appId"`
	Name     string `json:"name"`
	Team     int64  `json:"team"`
	Status   string `json:"status"`
	ModState string `json:"modState"`
	Reason   string `json:"modReason"`
	Until    int64  `json:"modUntilMs"`
	Source   string `json:"modSource"`
	Reports  int    `json:"reports"`
	Rating   string `json:"ageRating"`
}

// OwnerApps lists apps with moderation state and report counts. q matches name or bundle id.
func (s *Service) OwnerApps(ctx context.Context, q string) ([]OwnerAppRow, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.st.List(ctx, fMod, "AppReport")
	if err != nil {
		return nil, err
	}
	reports := map[int64]int{}
	for _, r := range recs {
		var ar AppReport
		if err := DecodeRecord(r.ID, r.Body, &ar); err == nil {
			reports[ar.App]++
		}
	}
	q = strings.ToLower(strings.TrimSpace(q))
	out := []OwnerAppRow{}
	for _, a := range all {
		if q != "" && !strings.Contains(strings.ToLower(a.Name+" "+a.AppID), q) {
			continue
		}
		out = append(out, OwnerAppRow{ID: a.ID, AppID: a.AppID, Name: a.Name, Team: a.Team, Status: a.Status, ModState: a.ModState, Reason: a.ModReason,
			Until: a.ModUntilMs, Source: a.ModSource, Reports: reports[a.ID], Rating: a.AgeRating})
	}
	return out, nil
}
