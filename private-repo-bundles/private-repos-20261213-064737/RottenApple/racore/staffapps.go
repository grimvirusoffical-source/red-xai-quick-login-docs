package racore

import (
	"context"
)

// Admins and owners have full permissions on every app (Josh): they may edit any listing and its
// products, submit and withdraw any app's builds, and read any app's review state, as if they sat on the
// app's team. Every such action on another team's app is written to the hash-chained owner audit log
// ("staff.app.<action>"). Moderation limits (admins cannot act on owners or other admins' ACCOUNTS) are
// unchanged; this is about apps.

func isStaff(a *Account) bool { return a != nil && (a.HasRole(RoleOwner) || a.HasRole(RoleAdmin)) }

// appEditorLocked returns the team allowed to change app, for actor: the actor's own team (editor seat),
// or, for an admin or owner, the app's team (audited). Someone else's app looks like a missing app.
func (s *Service) appEditorLocked(ctx context.Context, actor *Account, app *CatalogApp, action string) (*Team, error) {
	if t, err := s.teamOfLocked(ctx, actor.ID); err == nil && t != nil && t.ID == app.Team {
		team, err := s.editorTeamLocked(ctx, actor)
		if err == nil || !isStaff(actor) {
			return team, err
		}
	}
	if !isStaff(actor) {
		if _, err := s.editorTeamLocked(ctx, actor); err != nil {
			return nil, err
		}
		return nil, errNotFound
	}
	team, err := s.Team(ctx, app.Team)
	if err != nil {
		return nil, err
	}
	src := "admin"
	if actor.HasRole(RoleOwner) {
		src = SourceOwner
	}
	if err := s.ownerAuditLocked(ctx, actor.ID, src, "staff.app."+action, "app:"+itoa(app.ID), "", "staff full access to every app", "appId="+app.AppID+" team="+itoa(app.Team)); err != nil {
		return nil, err
	}
	return team, nil
}

// TeamApps lists any team's apps for an admin or owner (audited as staff.apps.list); anyone else sees
// only their own team's, and another team looks empty-and-missing.
func (s *Service) TeamApps(ctx context.Context, actor *Account, team int64) ([]CatalogApp, error) {
	s.mu.Lock()
	own, err := s.teamOfLocked(ctx, actor.ID)
	if err == nil && (own == nil || own.ID != team) {
		if !isStaff(actor) {
			s.mu.Unlock()
			return nil, errNotFound
		}
		src := "admin"
		if actor.HasRole(RoleOwner) {
			src = SourceOwner
		}
		err = s.ownerAuditLocked(ctx, actor.ID, src, "staff.apps.list", "team:"+itoa(team), "", "staff full access to every app", "")
	}
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	out := []CatalogApp{}
	for _, a := range all {
		if a.Team == team {
			out = append(out, a)
		}
	}
	return out, nil
}
