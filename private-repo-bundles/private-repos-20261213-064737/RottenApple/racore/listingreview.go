package racore

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Listing changes on a LIVE app (docs/SDK_LEVELS.md §4): the presentational fields (name, tagline,
// description, genres, tags) go through a free review with a target of ListingReviewBusinessDays; the
// live listing stays as it was until a reviewer approves. Changes that only make the listing stricter or
// more accurate (a higher age rating, more content flags, hardware) and the price apply at once, as
// before. A newer pending change supersedes the older one. Staff edits apply at once.

// ListingReviewBusinessDays is the review target for a live listing change.
const ListingReviewBusinessDays = 7

// ListingChange is one pending edit of a live listing.
type ListingChange struct {
	ID          int64  `rx:",id" json:"id"`
	App         int64  `rx:"App" json:"app"`
	AppID       string `rx:"AppId" json:"appId"`
	Team        int64  `rx:"Team" json:"team"`
	By          int64  `rx:"By" json:"by"`
	Proposed    string `rx:"Proposed" json:"-"`  // JSON of listingFields
	State       string `rx:"State" json:"state"` // pending | approved | rejected | superseded
	SubmittedMs int64  `rx:"SubmittedMs" json:"submittedMs"`
	DueMs       int64  `rx:"DueMs" json:"dueMs"`
	DecidedBy   int64  `rx:"DecidedBy" json:"decidedBy,omitempty"`
	DecidedMs   int64  `rx:"DecidedMs" json:"decidedMs,omitempty"`
	Note        string `rx:"Note" json:"note,omitempty"`
}

// listingFields are the fields that need review on a live app.
type listingFields struct {
	Name        string   `json:"name"`
	Tagline     string   `json:"tagline"`
	Description string   `json:"description"`
	Genres      []string `json:"genres"`
	Tags        []string `json:"tags"`
}

func listingFieldsOf(a *CatalogApp) listingFields {
	return listingFields{Name: a.Name, Tagline: a.Tagline, Description: a.Description, Genres: nz(a.Genres), Tags: nz(a.Tags)}
}

func (f listingFields) applyTo(a *CatalogApp) {
	a.Name, a.Tagline, a.Description, a.Genres, a.Tags = f.Name, f.Tagline, f.Description, f.Genres, f.Tags
}

func (f listingFields) equal(g listingFields) bool {
	a, _ := json.Marshal(f)
	b, _ := json.Marshal(g)
	return string(a) == string(b)
}

// AddBusinessDays adds n weekdays (Monday to Friday, UTC) to t. Public holidays are not counted out.
func AddBusinessDays(t time.Time, n int) time.Time {
	t = t.UTC()
	for n > 0 {
		t = t.AddDate(0, 0, 1)
		if wd := t.Weekday(); wd != time.Saturday && wd != time.Sunday {
			n--
		}
	}
	return t
}

// stashListingChangeLocked records a pending change of a live app's reviewable fields and returns its
// id. Older pending changes of the app are superseded.
func (s *Service) stashListingChangeLocked(ctx context.Context, actor *Account, app *CatalogApp, f listingFields) (*ListingChange, error) {
	all, err := s.listingChangesLocked(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if c := &all[i]; c.App == app.ID && c.State == "pending" {
			c.State, c.DecidedMs = "superseded", s.nowMs()
			if err := s.put(ctx, fCatalog, "ListingChange", c.ID, c, nil); err != nil {
				return nil, err
			}
		}
	}
	id, err := s.nextID(ctx, fCatalog, "listingchange")
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(f)
	now := s.now()
	c := &ListingChange{ID: id, App: app.ID, AppID: app.AppID, Team: app.Team, By: actor.ID, Proposed: string(b), State: "pending",
		SubmittedMs: now.UnixMilli(), DueMs: AddBusinessDays(now, ListingReviewBusinessDays).UnixMilli()}
	if err := s.put(ctx, fCatalog, "ListingChange", c.ID, c, nil); err != nil {
		return nil, err
	}
	return c, s.audit(ctx, actor.ID, "listing.change.submitted", "app:"+app.AppID, 0, "")
}

func (s *Service) listingChangesLocked(ctx context.Context) ([]ListingChange, error) {
	recs, err := s.st.List(ctx, fCatalog, "ListingChange")
	if err != nil {
		return nil, err
	}
	out := make([]ListingChange, 0, len(recs))
	for _, r := range recs {
		var c ListingChange
		if err := DecodeRecord(r.ID, r.Body, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ListingChangeView is a pending change with the before and after a reviewer compares.
type ListingChangeView struct {
	ListingChange
	Current  listingFields `json:"current"`
	Proposed listingFields `json:"proposed"`
	Overdue  bool          `json:"overdue"`
}

// PendingListingChanges lists changes waiting for review, oldest first (reviewers), or a team's own
// (team developers, appID filter).
func (s *Service) PendingListingChanges(ctx context.Context, viewer *Account, appID int64) ([]ListingChangeView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if appID != 0 {
		app, err := s.loadApp(ctx, appID)
		if err != nil {
			return nil, errNotFound
		}
		if _, err := s.appEditorLocked(ctx, viewer, app, "listing.read"); err != nil {
			return nil, err
		}
	} else if !canReview(viewer) {
		return nil, errForbidden
	}
	all, err := s.listingChangesLocked(ctx)
	if err != nil {
		return nil, err
	}
	var out []ListingChangeView
	now := s.nowMs()
	for _, c := range all {
		if appID != 0 && c.App != appID || appID == 0 && c.State != "pending" {
			continue
		}
		app, err := s.loadApp(ctx, c.App)
		if err != nil {
			continue
		}
		v := ListingChangeView{ListingChange: c, Current: listingFieldsOf(app), Overdue: c.State == "pending" && now > c.DueMs}
		_ = json.Unmarshal([]byte(c.Proposed), &v.Proposed)
		out = append(out, v)
	}
	return out, nil
}

// DecideListingChange approves (applies) or rejects a pending live-listing change.
func (s *Service) DecideListingChange(ctx context.Context, reviewer *Account, id int64, approve bool, note string) (*ListingChange, error) {
	if !canReview(reviewer) {
		return nil, errForbidden
	}
	note = strings.TrimSpace(note)
	if !approve && (len(note) < 3 || len(note) > 1000) {
		return nil, aerr(400, "bad_reason", "a rejection needs a reason of 3 to 1000 characters")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var c ListingChange
	ok, err := s.get(ctx, fCatalog, "ListingChange", id, &c)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	if c.State != "pending" {
		return nil, aerr(409, "not_pending", "this listing change is %s", c.State)
	}
	if approve {
		app, err := s.loadApp(ctx, c.App)
		if err != nil {
			return nil, err
		}
		var f listingFields
		if err := json.Unmarshal([]byte(c.Proposed), &f); err != nil {
			return nil, err
		}
		f.applyTo(app)
		if err := s.putApp(ctx, app); err != nil {
			return nil, err
		}
		c.State = "approved"
	} else {
		c.State = "rejected"
	}
	c.DecidedBy, c.DecidedMs, c.Note = reviewer.ID, s.nowMs(), note
	if err := s.put(ctx, fCatalog, "ListingChange", c.ID, &c, nil); err != nil {
		return nil, err
	}
	return &c, s.audit(ctx, reviewer.ID, "listing.change."+c.State, "app:"+c.AppID, 0, note)
}

func (s *Service) listingReviewRoutes(prin func(string, string, apiHandler)) {
	prin("GET /v1/review/listing-changes", "store.review", func(w http.ResponseWriter, r *http.Request) error {
		out, err := s.PendingListingChanges(r.Context(), princOf(r).acct, 0)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"changes": nz2(out), "targetBusinessDays": ListingReviewBusinessDays})
		return nil
	})
	prin("POST /v1/review/listing-changes/{id}", "store.review", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in struct {
			Approve bool   `json:"approve"`
			Note    string `json:"note"`
		}
		if err := decode(r, &in); err != nil {
			return err
		}
		c, err := s.DecideListingChange(r.Context(), princOf(r).acct, id, in.Approve, in.Note)
		if err != nil {
			return err
		}
		writeJSON(w, 200, c)
		return nil
	})
	prin("GET /v1/dev/apps/{id}/listing-changes", "store.read", func(w http.ResponseWriter, r *http.Request) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		out, err := s.PendingListingChanges(r.Context(), princOf(r).acct, id)
		if err != nil {
			return err
		}
		writeJSON(w, 200, map[string]interface{}{"changes": nz2(out)})
		return nil
	})
}

func nz2(l []ListingChangeView) []ListingChangeView {
	if l == nil {
		return []ListingChangeView{}
	}
	return l
}
