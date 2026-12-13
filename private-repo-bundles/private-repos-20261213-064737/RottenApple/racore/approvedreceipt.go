package racore

import (
	"context"
	"net/http"
	"strings"

	"rottenapple/rarxai"
)

// R61 / SPEC §11.9: GitHub is a transport only. A launcher that found a newer .rarxai in an app's GitHub
// releases asks the store for the review receipt of exactly that payload root; the store answers only
// for a build it approved (any approved version of a live, visible app), so an unreviewed release stays
// "pending review" and is not installed. Revoked builds are refused by the status ticket at install.

// ApprovedReceipt returns the signed receipt for an approved build of a live app with that payload root.
func (s *Service) ApprovedReceipt(ctx context.Context, bundleID, root string) (*rarxai.Signed, error) {
	if !strings.HasPrefix(root, "sha256:") || len(root) != 71 {
		return nil, aerr(400, "bad_root", "root must be the package's payload root (sha256:…)")
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var app *CatalogApp
	for i := range all {
		if all[i].AppID == bundleID {
			app = &all[i]
		}
	}
	if app == nil || app.LiveVersion == 0 || app.ModState != "" {
		return nil, errNotFound
	}
	s.mu.Lock()
	vs, err := s.versionsOfLocked(ctx, app.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	for i := range vs {
		v := &vs[i]
		if v.State != VApproved {
			continue
		}
		b, err := s.getBuild(ctx, v.Build)
		if err != nil {
			return nil, err
		}
		if b != nil && b.Team == app.Team && b.PayloadRoot == root {
			rc, err := s.receiptFor(v, b, app.AgeRating)
			if err != nil {
				return nil, err
			}
			if rc == nil {
				return nil, aerr(501, "no_store_key", "this store does not sign receipts")
			}
			return rc, nil
		}
	}
	return nil, aerr(404, "not_approved", "the store has not approved a build with this payload root")
}

func (s *Service) approvedReceiptRoutes(pub func(string, apiHandler)) {
	pub("GET /v1/catalog/receipts", func(w http.ResponseWriter, r *http.Request) error {
		q := r.URL.Query()
		rc, err := s.ApprovedReceipt(r.Context(), q.Get("app"), q.Get("root"))
		if err != nil {
			return err
		}
		writeJSON(w, 200, rc)
		return nil
	})
}
