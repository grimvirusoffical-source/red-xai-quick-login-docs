package racore

import (
	"strings"
	"testing"

	"rottenapple/rarxai"
)

func TestRequirementsComeFromTheSignedManifest(t *testing.T) {
	c := newComEnv(t)
	c.data = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "redx", Required: true, MinRedx: "0.4.0", Mode: "user", Scope: "write", Reason: "saves"},
		Storage: &rarxai.DataStorage{Kind: "gendragoon", Purpose: []string{"cloudsave"}}}
	c.links = []rarxai.Link{{AppID: "com.redxai.redx", Cap: "db", Role: "uses", Required: true}}
	_, err := c.svc.SetTeamLevel(c.ctx, c.owner, c.team.ID, 2, nil) // data.storage is a level 2 service
	c.must(err)
	a := c.live(0)
	r, err := c.svc.LiveRequirements(c.ctx, nil, a.ID)
	c.must(err)
	if r.Data == nil || r.Data.Database.Kind != "redx" || r.Data.Database.MinRedx != "0.4.0" || r.Data.Storage.Kind != "gendragoon" || len(r.Links) != 1 || r.AppID != "com.acme.drift" {
		t.Fatalf("%+v", r)
	}
	if _, err := c.svc.LiveRequirements(c.ctx, nil, 999999); err == nil {
		t.Fatal("unknown app")
	}
}

func TestRequirementsEmptyForAnAppWithoutData(t *testing.T) {
	c := newComEnv(t)
	a := c.live(0)
	r, err := c.svc.LiveRequirements(c.ctx, nil, a.ID)
	c.must(err)
	if r.Data != nil || len(r.Links) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestUploadRefusesANonRedXDatabase(t *testing.T) {
	c := newComEnv(t)
	// a package that claims another database type cannot even be packed by the honest tool; build the
	// manifest bytes by hand and check the parser that the store's verify uses refuses them
	m := rarxai.Manifest{Data: &rarxai.Data{Database: rarxai.DataDatabase{Kind: "firebase"}}}
	b, _ := m.Canonical()
	if _, err := rarxai.ParseManifest(b); err == nil || !strings.Contains(err.Error(), "invalid manifest") {
		t.Fatalf("%v", err)
	}
	_ = c
}
