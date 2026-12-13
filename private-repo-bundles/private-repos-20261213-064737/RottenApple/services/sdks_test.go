package services

import "testing"

func TestEveryServiceHasAnSDK(t *testing.T) {
	for _, d := range Catalog {
		if len(SDKsFor(d.ID)) == 0 {
			t.Errorf("service %s belongs to no SDK", d.ID)
		}
	}
	seen := map[string]bool{}
	for _, s := range SDKCatalog {
		if seen[s.ID] {
			t.Errorf("duplicate SDK %s", s.ID)
		}
		seen[s.ID] = true
		for _, id := range s.Services {
			if !Valid(id) {
				t.Errorf("SDK %s names unknown service %s", s.ID, id)
			}
		}
		if (s.Kind == SDKDeveloper) != (len(s.Services) == 0) {
			t.Errorf("SDK %s: developer SDKs and only they have no services", s.ID)
		}
	}
}

func TestSDKLevelsAndUnlock(t *testing.T) {
	lv := func(id string) int {
		d, ok := LookupSDK(id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		return d.Level()
	}
	for id, want := range map[string]int{"accounts": 1, "quicklaunch": 1, "redx": 1, "gendragoon": 2, "notifications": 2, "corepay": 3, "ads": 3, "realmoney": 4} {
		if got := lv(id); got != want {
			t.Errorf("%s level %d, want %d", id, got, want)
		}
	}
	g, _ := LookupSDK("gendragoon")
	if g.Unlocked(1, ForLevel(1)) {
		t.Error("gendragoon needs data.storage (level 2)")
	}
	if !g.Unlocked(2, ForLevel(2)) {
		t.Error("gendragoon at level 2")
	}
	rm, _ := LookupSDK("realmoney")
	if rm.Unlocked(3, ForLevel(3)) {
		t.Error("real money is never unlocked by level")
	}
	if !rm.Unlocked(3, NewSet("realmoney")) {
		t.Error("real money with a manual unlock")
	}
	a, _ := LookupSDK("accounts")
	if a.Unlocked(0, ForLevel(0)) || !a.Unlocked(1, ForLevel(1)) {
		t.Error("developer SDKs need level 1")
	}
	if s := SDKServices([]string{"redx", "gendragoon", "nope"}); !s.Has("data.redx") || !s.Has("data.storage") || len(s) != 4 {
		t.Errorf("union %v", s.Sorted())
	}
	if ValidSDK("nope") || !ValidSDK("redx") {
		t.Error("ValidSDK")
	}
}
