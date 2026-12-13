package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	rq "rottenapple/quicklaunch"
)

// Project is quicklaunch.json in a project folder: everything needed to push a build for review.
type Project struct {
	AppID    string            `json:"appId"`
	Name     string            `json:"name"`
	Build    string            `json:"build"` // path to the built .app, relative to the project
	Services []string          `json:"services"`
	Channel  string            `json:"channel"`
	Rating   string            `json:"rating"`
	Flags    []string          `json:"contentFlags"`
	Splash   SplashOptions     `json:"splash"`
	Hardware *rq.HardwareGuess `json:"hardware,omitempty"`
	Listing  *ListingDraft     `json:"listing,omitempty"`
	Review   *KitInput         `json:"review,omitempty"`
	Submit   string            `json:"submit"` // "" = upload only; auto | mega | paid | testdata
}

// LoadProject reads dir/quicklaunch.json; relative paths resolve against dir.
func LoadProject(dir string) (*Project, error) {
	b, err := os.ReadFile(filepath.Join(dir, "quicklaunch.json"))
	if err != nil {
		return nil, fmt.Errorf("no quicklaunch.json in %s (run `quicklaunch init`)", dir)
	}
	var p Project
	dec := json.NewDecoder(bytesReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("quicklaunch.json: %w", err)
	}
	if p.Build == "" {
		return nil, errors.New("quicklaunch.json: set \"build\" to the built .app")
	}
	abs := func(s string) string {
		if s == "" || filepath.IsAbs(s) {
			return s
		}
		return filepath.Join(dir, s)
	}
	p.Build = abs(p.Build)
	if p.Review != nil {
		for i := range p.Review.Screenshots {
			p.Review.Screenshots[i] = abs(p.Review.Screenshots[i])
		}
	}
	return &p, nil
}

// PushResult is every step's outcome.
type PushResult struct {
	Pack   *PackResult   `json:"pack"`
	Upload interface{}   `json:"upload"`
	App    interface{}   `json:"app"`
	Submit *SubmitResult `json:"submit,omitempty"`
	Notes  []string      `json:"notes"`
}

// Push checks, packs, signs, uploads, fills the listing and (if asked) submits a project.
func (e *Engine) Push(ctx context.Context, dir, submitOverride, code string) (*PushResult, error) {
	p, err := LoadProject(dir)
	if err != nil {
		return nil, err
	}
	res := &PushResult{}
	allowed := false
	if p.Splash.Mode == "custom" || p.Splash.Mode == "skip" {
		if pol, err := e.Policy(ctx, 0); err == nil && pol.Splash.Custom {
			allowed = true
		}
	}
	pk, err := e.Pack(PackRequest{Path: p.Build, Services: p.Services, Channel: p.Channel, Rating: p.Rating, Flags: p.Flags, Name: p.Name, Splash: p.Splash, Hardware: p.Hardware, SplashAllowed: allowed})
	res.Pack = pk
	if err != nil {
		return res, err
	}
	b, err := e.Upload(ctx, pk.Out, "", nil)
	if err != nil {
		return res, err
	}
	res.Upload = b
	app, err := e.EnsureApp(ctx, b.AppID, firstOf(p.Name, b.AppID))
	if err != nil {
		return res, err
	}
	res.App = app
	if p.Listing != nil {
		if _, err := e.PushListing(ctx, app.ID, *p.Listing); err != nil {
			return res, fmt.Errorf("listing: %w", err)
		}
	}
	sub := p.Submit
	if submitOverride != "" {
		sub = submitOverride
	}
	if sub == "" || sub == "none" {
		res.Notes = append(res.Notes, fmt.Sprintf("uploaded build %d; submit with `quicklaunch submit --build %d`", b.ID, b.ID))
		return res, nil
	}
	kit := p.Review
	if kit == nil {
		kit = &KitInput{}
	}
	kit.Listing = nil // already pushed
	sr, err := e.Submit(ctx, SubmitRequest{BuildID: b.ID, AppID: b.AppID, Path: sub, Code: code, Kit: kit})
	res.Submit = sr
	return res, err
}

// InitProject writes a starter quicklaunch.json.
func InitProject(dir, appID, name, build string) (string, error) {
	p := filepath.Join(dir, "quicklaunch.json")
	if _, err := os.Stat(p); err == nil {
		return "", fmt.Errorf("%s already exists", p)
	}
	l := Template(name, "utilities")
	pr := Project{AppID: appID, Name: name, Build: build, Services: []string{}, Channel: "production", Rating: "everyone", Splash: SplashOptions{Mode: "default"},
		Listing: &l, Review: &KitInput{Notes: "What reviewers should try first.", Steps: []string{"Open the app", "…"}, TestAccounts: []TestAccount{}, Screenshots: []string{}}}
	b, _ := json.MarshalIndent(pr, "", "  ")
	return p, os.WriteFile(p, b, 0o644)
}

func firstOf(a ...string) string {
	for _, s := range a {
		if s != "" {
			return s
		}
	}
	return ""
}
