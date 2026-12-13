package main

import (
	"strings"
	"testing"

	"rottenapple/rarxai"
)

// `ql pack --storage` needs --data redx for ordinary apps, but a storage provider package (Gendragoon) that
// declares --link <app>:storage:provides may use it without RedX.
func TestPackStorageFlagRules(t *testing.T) {
	provides := []rarxai.Link{{AppID: "com.redxai.redx", Cap: "storage", Role: "provides"}}
	d, err := storageData(nil, "gendragoon", []string{"media"}, provides)
	if err != nil || d.Database.Kind != "none" || d.Storage.Kind != "gendragoon" {
		t.Fatalf("provider: %+v %v", d, err)
	}
	if _, err := storageData(nil, "gendragoon", []string{"media"}, nil); err == nil || !strings.Contains(err.Error(), "--storage needs --data redx") {
		t.Fatalf("ordinary app without --data: %v", err)
	}
	none := &rarxai.Data{Database: rarxai.DataDatabase{Kind: "none"}}
	if _, err := storageData(none, "gendragoon", []string{"media"}, nil); err == nil {
		t.Fatal("--data none --storage accepted for an ordinary app")
	}
	none = &rarxai.Data{Database: rarxai.DataDatabase{Kind: "none"}}
	if d, err := storageData(none, "custom", []string{"backups"}, provides); err != nil || d.Storage.Kind != "custom" {
		t.Fatalf("provider with --data none: %v", err)
	}
	redx := &rarxai.Data{Database: rarxai.DataDatabase{Kind: "redx", Required: true}}
	if d, err := storageData(redx, "gendragoon", []string{"cloudsave"}, nil); err != nil || d.Database.Kind != "redx" || d.Storage == nil {
		t.Fatalf("ordinary RedX app: %v", err)
	}
}
