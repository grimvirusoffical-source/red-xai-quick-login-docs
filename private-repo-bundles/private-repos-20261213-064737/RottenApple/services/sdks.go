package services

import "sort"

// SDKs (docs/SDK_LEVELS.md §1) are what a developer picks per app in the dev hub. An in-app SDK is a
// named group of catalog services; a developer (tool) SDK talks to ra-core with an API key and adds no
// manifest service. The level of an SDK is the highest level among its services (1 for developer SDKs),
// so a riskier SDK unlocks only when every service under it is unlocked for the team.
type SDK struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // inapp | developer
	Services []string `json:"services"`
	About    string   `json:"about"`
}

// SDK kinds.
const (
	SDKInApp     = "inapp"
	SDKDeveloper = "developer"
)

// SDKCatalog is the SDK list of docs/SDK_LEVELS.md §1, in its order. Every in-app service of the catalog
// belongs to at least one SDK (TestEveryServiceHasAnSDK).
var SDKCatalog = []SDK{
	{ID: "accounts", Name: "Red-XAI Accounts", Kind: SDKDeveloper, About: "account, team and key management with a full-access key"},
	{ID: "store-listing", Name: "Store Listing", Kind: SDKDeveloper, About: "edit the app's store listing, media and products"},
	{ID: "quicklaunch", Name: "QuickLaunch", Kind: SDKDeveloper, About: "build, pack and upload with a build API key and a registered device"},
	{ID: "launcher-basics", Name: "Settings, Window and Listing read", Kind: SDKInApp, Services: []string{"launcher.settings", "launcher.window", "store.listing"}, About: "the launcher's settings, window and listing calls"},
	{ID: "crash", Name: "Crash reporting", Kind: SDKInApp, Services: []string{"crash"}, About: "crash reports and breadcrumbs"},
	{ID: "datalink", Name: "Data link", Kind: SDKInApp, Services: []string{"data.redx"}, About: "the app's own database workspace, through the launcher"},
	{ID: "storage", Name: "Storage binding", Kind: SDKInApp, Services: []string{"data.storage"}, About: "optional storage behind the data link"},
	{ID: "notifications", Name: "Notifications", Kind: SDKInApp, Services: []string{"notifications"}, About: "off by default per app"},
	{ID: "analytics", Name: "Analytics", Kind: SDKInApp, Services: []string{"analytics"}, About: "events and screens; per-build opt-out"},
	{ID: "updates", Name: "Updates", Kind: SDKInApp, Services: []string{"updates"}, About: "update status from the launcher"},
	{ID: "licensing", Name: "Licensing", Kind: SDKInApp, Services: []string{"license"}, About: "license and entitlement checks"},
	{ID: "coreplayers", Name: "Core Players", Kind: SDKInApp, Services: []string{"coreplayers", "cloudsave"}, About: "social features and cloud saves"},
	{ID: "remoteconfig", Name: "Remote config", Kind: SDKInApp, Services: []string{"remoteconfig"}, About: "server-side settings"},
	{ID: "corepay", Name: "Core Pay / IAP", Kind: SDKInApp, Services: []string{"corepay"}, About: "in-app purchases (payout set up)"},
	{ID: "profile", Name: "Profile read", Kind: SDKInApp, Services: []string{"profile.read"}, About: "read the player's profile"},
	{ID: "background", Name: "Background agent", Kind: SDKInApp, Services: []string{"background"}, About: "run when the app is closed"},
	{ID: "music", Name: "Music", Kind: SDKInApp, Services: []string{"music.api"}, About: "the store's music catalog"},
	{ID: "ai-gateway", Name: "AI gateway", Kind: SDKInApp, Services: []string{"ai.gateway"}, About: "filtered AI completions"},
	{ID: "ads", Name: "Ads", Kind: SDKInApp, Services: []string{"ads"}, About: "show store ads"},
	{ID: "realmoney", Name: "Real money", Kind: SDKInApp, Services: []string{"realmoney"}, About: "by approval, with documents"},
	{ID: "ai-unfiltered", Name: "Unfiltered AI", Kind: SDKInApp, Services: []string{"ai.unfiltered"}, About: "by approval, with documents"},
	{ID: "matching", Name: "Matching / location", Kind: SDKInApp, Services: []string{"hookup.data"}, About: "by approval, with documents"},
	{ID: "redx", Name: "RedX", Kind: SDKInApp, Services: []string{"redx", "data.redx"}, About: "the person's RedX database host"},
	{ID: "gendragoon", Name: "Gendragoon", Kind: SDKInApp, Services: []string{"gendragoon", "data.storage"}, About: "Gendragoon storage and services"},
}

var sdkByID = func() map[string]*SDK {
	m := make(map[string]*SDK, len(SDKCatalog))
	for i := range SDKCatalog {
		m[SDKCatalog[i].ID] = &SDKCatalog[i]
	}
	return m
}()

// LookupSDK returns the SDK with id.
func LookupSDK(id string) (SDK, bool) {
	d, ok := sdkByID[id]
	if !ok {
		return SDK{}, false
	}
	return *d, true
}

// ValidSDK reports whether id is an SDK of the catalog.
func ValidSDK(id string) bool { _, ok := sdkByID[id]; return ok }

// Level is the unlock level of the SDK: the highest level of its services, 1 for developer SDKs.
func (d SDK) Level() int {
	l := 1
	for _, id := range d.Services {
		if s, ok := Lookup(id); ok && s.Level > l {
			l = s.Level
		}
	}
	return l
}

// Unlocked reports whether a team with this unlocked service set (and level) may use the SDK. A developer
// SDK needs level 1 (developer license, verified ID, device registered: SDK_LEVELS §2); an in-app SDK needs
// every one of its services unlocked.
func (d SDK) Unlocked(level int, teamUnlocked Set) bool {
	if level < 1 {
		return false
	}
	for _, id := range d.Services {
		if !teamUnlocked.Has(id) {
			return false
		}
	}
	return true
}

// SDKServices is the union of the services of the given SDK ids (unknown ids are ignored).
func SDKServices(ids []string) Set {
	out := Set{}
	for _, id := range ids {
		if d, ok := sdkByID[id]; ok {
			for _, s := range d.Services {
				out[s] = struct{}{}
			}
		}
	}
	return out
}

// SDKsFor returns the in-app SDK ids that contain service id, sorted.
func SDKsFor(service string) []string {
	var out []string
	for _, d := range SDKCatalog {
		for _, s := range d.Services {
			if s == service {
				out = append(out, d.ID)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
