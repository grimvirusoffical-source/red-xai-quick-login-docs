package storeapi

import (
	"context"
	"fmt"
	"net/http"

	"quicklaunch/internal/testhours"
)

// Test hours: ra-core's real contract (racore/testhours.go, branch audit-fill, uncommitted when this was
// written: re-check before relying on it).

// TestSession is ra-core's TestSession (the device hash and signature stay on the server).
type TestSession struct {
	ID      int64  `json:"id"`
	Build   int64  `json:"build"`
	AppID   string `json:"appId"`
	Account int64  `json:"account"`
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
}

// StartedSession is POST /v1/test-sessions.
type StartedSession struct {
	Session        TestSession `json:"session"`
	Ticket         string      `json:"ticket"`
	CapMs          int64       `json:"capMs"`
	HeartbeatMs    int64       `json:"heartbeatMs,omitempty"`    // how often the store wants a heartbeat (60 s)
	AbandonAfterMs int64       `json:"abandonAfterMs,omitempty"` // silence after which the session stops counting (15 min)
}

// StartTestSession opens a server-timed session for a build on this device.
func (c *Client) StartTestSession(ctx context.Context, buildID int64, device string) (*StartedSession, error) {
	var s StartedSession
	h := http.Header{}
	h.Set("X-RA-Device", device)
	return &s, c.DoH(ctx, "POST", "/v1/test-sessions", h, map[string]interface{}{"buildId": buildID, "heartbeats": true}, &s)
}

// HeartbeatTestSession is POST /v1/test-sessions/{id}/heartbeat. ra-core counts every session only up to
// its last heartbeat once it has been silent for abandonAfterMs (QA B13, strict for every session).
func (c *Client) HeartbeatTestSession(ctx context.Context, id int64, ticket string) error {
	var s struct {
		Session TestSession `json:"session"`
	}
	return c.Do(ctx, "POST", fmt.Sprintf("/v1/test-sessions/%d/heartbeat", id), map[string]string{"ticket": ticket}, &s)
}

// EndedSession is POST /v1/test-sessions/{id}/end.
type EndedSession struct {
	Session  TestSession             `json:"session"`
	Progress testhours.StoreProgress `json:"progress"`
}

func (c *Client) EndTestSession(ctx context.Context, id int64, ticket string) (*EndedSession, error) {
	var s EndedSession
	return &s, c.Do(ctx, "POST", fmt.Sprintf("/v1/test-sessions/%d/end", id), map[string]string{"ticket": ticket}, &s)
}

// ReviewEligibility is GET /v1/dev/builds/{id}/review-eligibility.
func (c *Client) ReviewEligibility(ctx context.Context, buildID int64) (*testhours.Eligibility, error) {
	var e testhours.Eligibility
	return &e, c.Do(ctx, "GET", fmt.Sprintf("/v1/dev/builds/%d/review-eligibility", buildID), nil, &e)
}

// The two routes below are QuickLaunch PROPOSALS (docs/STORE_CONTRACT.md) that ra-core does not have.
// A 404 means "not on this store"; QuickLaunch then keeps the kit and the evidence locally. The dev
// store (internal/fakestore) implements them, labelled FAKE.

// BundleRef names a stored reviewer bundle.
type BundleRef struct {
	BundleID string             `json:"bundleId"`
	SHA256   string             `json:"sha256"`
	Progress testhours.Progress `json:"progress"`
	Source   string             `json:"source"`
}

// PutTestEvidence uploads this computer's signed session records for reviewers (not counted).
func (c *Client) PutTestEvidence(ctx context.Context, buildID int64, b testhours.Bundle) (*BundleRef, error) {
	var r BundleRef
	return &r, c.Do(ctx, "PUT", fmt.Sprintf("/v1/dev/builds/%d/test-evidence", buildID), b, &r)
}

// PutReviewKit uploads reviewer notes, steps, test accounts and screenshots.
func (c *Client) PutReviewKit(ctx context.Context, buildID int64, kit interface{}) (*BundleRef, error) {
	var b BundleRef
	return &b, c.Do(ctx, "PUT", fmt.Sprintf("/v1/dev/builds/%d/review-kit", buildID), kit, &b)
}
