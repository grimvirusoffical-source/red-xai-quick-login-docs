package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"quicklaunch/internal/storeapi"
)

// The invite-only tester channel (ra-core testers.go). Only accepted testers of an app can record test
// time for it, only on builds released to testers, and never the app's own team. A tester needs a
// verified email (production default).

// TesterInvite is ra-core's TesterInvite.
type TesterInvite struct {
	ID         int64  `json:"id"`
	App        int64  `json:"app"`
	AppID      string `json:"appId"`
	AppName    string `json:"appName"`
	Team       int64  `json:"team"`
	Email      string `json:"email"`
	Account    int64  `json:"account,omitempty"`
	State      string `json:"state"`
	CreatedMs  int64  `json:"createdMs"`
	AcceptedMs int64  `json:"acceptedMs,omitempty"`
}

// TesterRelease is a build handed to testers.
type TesterRelease struct {
	Build    int64  `json:"build"`
	App      int64  `json:"app"`
	Version  string `json:"version"`
	BuildNum int    `json:"buildNum"`
}

// TesterList is GET /v1/dev/apps/{id}/testers.
type TesterList struct {
	Testers          []TesterInvite  `json:"testers"`
	Releases         []TesterRelease `json:"releases"`
	Max              int             `json:"max"`
	VerifiedRequired bool            `json:"verifiedEmailRequired"`
}

func (e *Engine) devApp(ctx context.Context, appID string) (*storeapi.App, *storeapi.Client, error) {
	c, err := e.TokenClient()
	if err != nil {
		return nil, nil, err
	}
	a, err := e.EnsureApp(ctx, appID, appID)
	return a, c, err
}

// Testers lists an app's tester invites and tester builds.
func (e *Engine) Testers(ctx context.Context, appID string) (*TesterList, error) {
	a, c, err := e.devApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	var l TesterList
	return &l, c.Do(ctx, "GET", fmt.Sprintf("/v1/dev/apps/%d/testers", a.ID), nil, &l)
}

// InviteTester invites an email address to test an app.
func (e *Engine) InviteTester(ctx context.Context, appID, email string) (*TesterInvite, error) {
	a, c, err := e.devApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	var t TesterInvite
	return &t, c.Do(ctx, "POST", fmt.Sprintf("/v1/dev/apps/%d/testers", a.ID), map[string]string{"email": email}, &t)
}

// RemoveTester withdraws an invite.
func (e *Engine) RemoveTester(ctx context.Context, appID string, invite int64) error {
	a, c, err := e.devApp(ctx, appID)
	if err != nil {
		return err
	}
	return c.Do(ctx, "DELETE", fmt.Sprintf("/v1/dev/apps/%d/testers/%d", a.ID, invite), nil, nil)
}

// ReleaseToTesters hands a build to the app's testers (the store scans it first).
func (e *Engine) ReleaseToTesters(ctx context.Context, buildID int64, appID string) (*TesterRelease, error) {
	if appID == "" {
		if u, ok := e.FindUpload(buildID); ok {
			appID = u.AppID
		}
	}
	if appID == "" {
		return nil, errors.New("give the app id")
	}
	a, c, err := e.devApp(ctx, appID)
	if err != nil {
		return nil, err
	}
	var r TesterRelease
	return &r, c.Do(ctx, "POST", fmt.Sprintf("/v1/dev/apps/%d/tester-builds", a.ID), map[string]int64{"buildId": buildID}, &r)
}

// ---- tester side (session sign-in) ----

// MyInvites lists invites addressed to the signed-in account.
func (e *Engine) MyInvites(ctx context.Context) ([]TesterInvite, string, error) {
	sc, err := e.SessionClient()
	if err != nil {
		return nil, "", errors.New("sign in with `quicklaunch login --email …` to see tester invites")
	}
	var r struct {
		Invites []TesterInvite `json:"invites"`
		Notice  string         `json:"notice"`
	}
	return r.Invites, r.Notice, sc.Do(ctx, "GET", "/v1/tester/invites", nil, &r)
}

// AnswerInvite accepts or declines (needs a fresh two-factor code).
func (e *Engine) AnswerInvite(ctx context.Context, id int64, accept bool, code string) (*TesterInvite, error) {
	sc, err := e.SessionClient()
	if err != nil {
		return nil, err
	}
	if code == "" {
		return nil, errors.New("answering an invite needs a fresh two-factor code")
	}
	if err := sc.StepUp(ctx, code); err != nil {
		return nil, err
	}
	verb := "decline"
	if accept {
		verb = "accept"
	}
	var r struct {
		Invite TesterInvite `json:"invite"`
	}
	return &r.Invite, sc.Do(ctx, "POST", fmt.Sprintf("/v1/tester/invites/%d/%s", id, verb), nil, &r)
}

// TesterApp is an app the signed-in account tests.
type TesterApp struct {
	Invite TesterInvite   `json:"invite"`
	Latest *TesterRelease `json:"latest"`
	Notice string         `json:"notice"`
}

func (e *Engine) TesterApps(ctx context.Context) ([]TesterApp, error) {
	sc, err := e.SessionClient()
	if err != nil {
		return nil, err
	}
	var r struct {
		Apps []TesterApp `json:"apps"`
	}
	return r.Apps, sc.Do(ctx, "GET", "/v1/tester/apps", nil, &r)
}

// DownloadTesterBuild saves the newest tester build of an app (catalog id from TesterApps) and remembers
// its build id so `test record` can find it. It needs a fresh two-factor code.
func (e *Engine) DownloadTesterBuild(ctx context.Context, app int64, code, dir string) (string, int64, error) {
	sc, err := e.SessionClient()
	if err != nil {
		return "", 0, err
	}
	if code != "" {
		if err := sc.StepUp(ctx, code); err != nil {
			return "", 0, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/v1/tester/apps/%d/download", sc.Base, app), nil)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+sc.Bearer)
	resp, err := sc.HTTP.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", 0, fmt.Errorf("download refused (HTTP %d): %s", resp.StatusCode, b)
	}
	build, _ := strconv.ParseInt(resp.Header.Get("X-RA-Build-Id"), 10, 64)
	if dir == "" {
		dir = filepath.Join(e.Home, "tester-builds")
	}
	os.MkdirAll(dir, 0o700)
	p := filepath.Join(dir, fmt.Sprintf("%s-%d-test.rarxai", safeFile(resp.Header.Get("X-RA-Build")), build))
	f, err := os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 8<<30))
	f.Close()
	if err != nil {
		return "", 0, err
	}
	if m, err := PackageInfo(p); err == nil && build > 0 {
		e.Update(func(cf *Config) {
			cf.Uploads = append(cf.Uploads, UploadRec{BuildID: build, AppID: m.AppID, Version: m.Version, BuildNum: m.Build, File: p, At: time.Now().UTC().Format(time.RFC3339)})
		})
	}
	return p, build, nil
}

func safeFile(s string) string {
	out := []rune{}
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			out = append(out, r)
		}
	}
	if len(out) == 0 {
		return "build"
	}
	return string(out)
}
