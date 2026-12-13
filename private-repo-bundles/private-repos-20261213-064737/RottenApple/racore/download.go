package racore

import (
	"context"
	"io"

	"rottenapple/rarxai"
)

// OpenLivePackage streams the signed .rarxai package of an app's live version to a person who
// owns the app (bought it, or claimed it free). The launcher downloads this and verifies the
// signature itself; the server's word is never taken for it. A person who does not own the app, or
// cannot see it (18+ gate), gets 404/403 exactly like a purchase would.
func (s *Service) OpenLivePackage(ctx context.Context, viewer *Account, appID int64) (io.ReadCloser, *AppVersion, *CatalogApp, error) {
	app, err := s.loadApp(ctx, appID)
	if err != nil {
		return nil, nil, nil, err
	}
	vis, err := s.visibleTo(ctx, app, viewer)
	if err != nil {
		return nil, nil, nil, err
	}
	if !vis {
		return nil, nil, nil, errNotFound
	}
	if err := s.requireMayInstall(viewer); err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	q, _, err := s.quoteLocked(ctx, app, viewer)
	s.mu.Unlock()
	if err != nil {
		return nil, nil, nil, err
	}
	if !q.Owned {
		return nil, nil, nil, aerr(403, "not_owned", "get this app first (buy it or add it to your library)")
	}
	v, err := s.loadVersion(ctx, app.LiveVersion)
	if err != nil {
		return nil, nil, nil, err
	}
	rc, b, err := s.OpenBuildPack(ctx, app.Team, v.Build)
	if err != nil {
		return nil, nil, nil, err
	}
	why, err := s.buildRevoked(ctx, b)
	if err == nil && why != "" {
		err = aerr(410, "revoked", "%s", why)
	}
	if err != nil {
		rc.Close()
		return nil, nil, nil, err
	}
	return rc, v, app, nil
}

// LiveReceipt signs the review receipt for an app's live version (nil when the store has no key).
func (s *Service) LiveReceipt(ctx context.Context, v *AppVersion, app *CatalogApp) (*rarxai.Signed, error) {
	b, err := s.getBuild(ctx, v.Build)
	if err != nil {
		return nil, err
	}
	if b == nil || b.Team != app.Team {
		return nil, errNotFound
	}
	return s.receiptFor(v, b, app.AgeRating)
}

// LookupApp finds a visible app by its bundle id (the id deep links carry).
func (s *Service) LookupApp(ctx context.Context, viewer *Account, bundleID string) (*CatalogView, error) {
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].AppID == bundleID {
			return s.GetCatalogApp(ctx, viewer, all[i].ID)
		}
	}
	return nil, errNotFound
}
