package racore

import (
	"testing"
	"time"
)

func TestAddBusinessDays(t *testing.T) {
	fri := time.Date(2026, 10, 16, 15, 0, 0, 0, time.UTC) // a Friday
	if got := AddBusinessDays(fri, 7); got.Format("2006-01-02 Mon") != "2026-10-27 Tue" {
		t.Fatal(got)
	}
	sat := time.Date(2026, 10, 17, 9, 0, 0, 0, time.UTC)
	if got := AddBusinessDays(sat, 1); got.Weekday() != time.Monday {
		t.Fatal(got)
	}
}

func TestLiveListingChangesWaitForReview(t *testing.T) {
	c := newCatEnv(t)
	v := c.mustSubmit(1)
	v, err := c.svc.ScanVersion(c.ctx, v.ID)
	c.must(err)
	_, err = c.decide(v, "approve", "other")
	c.must(err)
	before, err := c.svc.GetCatalogApp(c.ctx, nil, c.app.ID)
	c.must(err)

	// the dev edits the description and raises the rating: the rating applies, the text waits
	got, err := c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{Description: str("A brand new description of the drift game."), AgeRating: str("13+")})
	c.must(err)
	if got.Description != before.Description || got.AgeRating != "13+" || got.PendingChange == 0 {
		t.Fatalf("%+v", got)
	}
	first := got.PendingChange
	// a second edit supersedes the first
	got, err = c.svc.UpdateListing(c.ctx, c.lead, c.app.ID, ListingInput{Description: str("The second description of the drift game.")})
	c.must(err)
	if got.PendingChange == first || got.Description != before.Description {
		t.Fatalf("%+v", got)
	}
	q, err := c.svc.PendingListingChanges(c.ctx, c.reviewer, 0)
	c.must(err)
	if len(q) != 1 || q[0].Proposed.Description != "The second description of the drift game." || q[0].Current.Description != before.Description {
		t.Fatalf("%+v", q)
	}
	if due := time.UnixMilli(q[0].DueMs).Sub(time.UnixMilli(q[0].SubmittedMs)); due < 7*24*time.Hour || due > 11*24*time.Hour {
		t.Fatal(due)
	}
	// developers cannot see the queue or approve
	_, err = c.svc.PendingListingChanges(c.ctx, c.lead, 0)
	wantCode(t, err, 403, "forbidden")
	_, err = c.svc.DecideListingChange(c.ctx, c.lead, q[0].ID, true, "")
	wantCode(t, err, 403, "forbidden")
	mine, err := c.svc.PendingListingChanges(c.ctx, c.lead, c.app.ID)
	c.must(err)
	if len(mine) != 2 || mine[0].State != "superseded" {
		t.Fatalf("%+v", mine)
	}
	_, err = c.svc.DecideListingChange(c.ctx, c.reviewer, first, true, "")
	wantCode(t, err, 409, "not_pending")
	_, err = c.svc.DecideListingChange(c.ctx, c.reviewer, q[0].ID, false, "")
	wantCode(t, err, 400, "bad_reason")
	_, err = c.svc.DecideListingChange(c.ctx, c.reviewer, q[0].ID, true, "")
	c.must(err)
	after, err := c.svc.loadApp(c.ctx, c.app.ID) // 13+ now: hidden from a signed-out viewer
	c.must(err)
	if after.Description != "The second description of the drift game." {
		t.Fatalf("%+v", after)
	}
}
