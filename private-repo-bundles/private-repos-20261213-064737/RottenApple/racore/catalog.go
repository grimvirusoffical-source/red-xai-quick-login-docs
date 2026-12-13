package racore

import (
	"context"
	"regexp"
	"rottenapple/rarxai"
	"sort"
	"strings"
	"unicode/utf8"
)

// Store catalog backend (SPEC §9.7, §13, §17): apps, listings, genres, the Core Players opt-in,
// age rating and content flags, and the 18+ gate. The review state machine is in review.go and
// the scan hookup in reviewscan.go. Nothing here takes money, shows UI, or talks to the launcher.
//
// Search is a plain in-memory filter over a full list of the catalog box. It is correct and fine
// for hundreds of apps; the RedX text index (SPEC §20.3) is the follow-up for more.

// Genres are the allowed genre ids. The game genres make an app eligible for Core Players.
var Genres = []string{"games", "action", "adventure", "puzzle", "strategy", "simulation", "sports", "racing", "role-playing", "casual", "card", "board",
	"music", "entertainment", "productivity", "developer-tools", "utilities", "education", "social", "creative", "photo-video",
	"finance", "health-fitness", "lifestyle", "news", "reference", "travel", "ai", "other"}

var gameGenres = map[string]bool{"games": true, "action": true, "adventure": true, "puzzle": true, "strategy": true, "simulation": true,
	"sports": true, "racing": true, "role-playing": true, "casual": true, "card": true, "board": true}

// Age ratings, lowest first.
var ageRank = map[string]int{"everyone": 0, "13+": 1, "18+": 2}

// ContentFlags are the known flags. Flags in force18 can only be on an 18+ listing; flags in
// prohibitedFlags are refused outright (SPEC §17.1; the realistic-gore reading is an assumption
// pending D4/D12: fictional or stylised combat uses "fictional-violence" and is allowed).
//
// The first five are the signed manifest's own vocabulary (rarxai: any of them forces 18+), so a
// manifest's flags can be compared with the listing's. The last three exist only in the listing.
var ContentFlags = []string{"adult", "gambling", "hookup", "ai-unfiltered", "user-generated", "fictional-violence", "mature-themes", "in-app-purchases"}

var force18 = map[string]bool{"adult": true, "gambling": true, "hookup": true, "ai-unfiltered": true, "user-generated": true}
var prohibitedFlags = map[string]bool{"realistic-gore": true, "real-violence": true, "csam": true}

var (
	appIDRe  = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9-]+)+$`)
	tagRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,23}$`)
	osVerRe  = regexp.MustCompile(`^[0-9]{1,2}(\.[0-9]{1,2}){0,2}$`)
	validArc = map[string]bool{"arm64": true, "x86_64": true}
)

func validGenre(g string) bool {
	for _, x := range Genres {
		if x == g {
			return true
		}
	}
	return false
}

func validFlag(f string) bool { return contains(ContentFlags, f) }

// cleanText trims, rejects invalid UTF-8 and control characters other than newline and tab.
func cleanText(s string, max int) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > max || !utf8.ValidString(s) {
		return "", false
	}
	for _, r := range s {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return "", false
		}
	}
	return s, true
}

// teamSeat returns the team the account sits on and its seat when that seat may edit (not a viewer).
func (s *Service) editorTeamLocked(ctx context.Context, a *Account) (*Team, error) {
	t, err := s.teamOfLocked(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, aerr(409, "no_team", "join or create a team first")
	}
	seat := t.seatOf(a.ID)
	if seat == nil || seat.Role == SeatViewer || t.Status != "active" {
		return nil, errForbidden
	}
	return t, nil
}

func (s *Service) loadApp(ctx context.Context, id int64) (*CatalogApp, error) {
	var a CatalogApp
	ok, err := s.get(ctx, fCatalog, "App", id, &a)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errNotFound
	}
	return &a, nil
}

func (s *Service) putApp(ctx context.Context, a *CatalogApp) error {
	a.UpdatedMs = s.nowMs()
	return s.put(ctx, fCatalog, "App", a.ID, a, nil)
}

// CatalogAppOwner returns the team that owns a catalog app id (bundle id), or 0.
func (s *Service) catalogOwnerLocked(ctx context.Context, appID string) (int64, error) {
	var ck CatalogKey
	ok, err := s.getKeyed(ctx, fCatalog, "AppKey", appID, &ck, func() string { return ck.Key })
	if err != nil || !ok {
		return 0, err
	}
	app, err := s.loadApp(ctx, ck.App)
	if err != nil {
		if err == errNotFound { // a lookup row whose app record was never written (crash): free again
			return 0, nil
		}
		return 0, err
	}
	return app.Team, nil
}

// CreateCatalogApp claims a bundle id for the actor's team in the catalog (status draft).
func (s *Service) CreateCatalogApp(ctx context.Context, actor *Account, appID, name string) (*CatalogApp, error) {
	appID = strings.TrimSpace(appID)
	if !appIDRe.MatchString(appID) || len(appID) > 155 {
		return nil, aerr(400, "bad_app_id", "the app id must be reverse-DNS in lower case, like com.acme.stardrift")
	}
	name, ok := cleanText(name, 80)
	if !ok || name == "" {
		return nil, aerr(400, "bad_name", "the app name must be 1 to 80 characters of plain text")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	team, err := s.editorTeamLocked(ctx, actor)
	if err != nil {
		return nil, err
	}
	if owner, err := s.catalogOwnerLocked(ctx, appID); err != nil {
		return nil, err
	} else if owner != 0 {
		if owner == team.ID {
			return nil, aerr(409, "app_exists", "your team already has a catalog entry for %s", appID)
		}
		return nil, aerr(409, "app_owned_by_other_team", "app id %q belongs to another team", appID)
	}
	// builds.App is the other claim on an app id: first upload wins
	var b App
	if found, err := s.getKeyed(ctx, fBuilds, "App", appID, &b, func() string { return b.AppID }); err != nil {
		return nil, err
	} else if found && b.Team != team.ID {
		return nil, aerr(409, "app_owned_by_other_team", "app id %q belongs to another team", appID)
	}
	id, err := s.nextID(ctx, fCatalog, "app")
	if err != nil {
		return nil, err
	}
	app := &CatalogApp{ID: id, AppID: appID, Team: team.ID, Name: name, Genres: []string{}, Tags: []string{}, ContentFlags: []string{}, Archs: []string{},
		Status: "draft", CreatedMs: s.nowMs()}
	if err := s.putApp(ctx, app); err != nil {
		return nil, err
	}
	// the key row last: a crash in between leaves an app nobody can find by bundle id, never the reverse
	if err := s.put(ctx, fCatalog, "AppKey", hid(appID), &CatalogKey{ID: hid(appID), Key: appID, App: id}, nil); err != nil {
		return nil, err
	}
	return app, nil
}

// ListingInput is the editable part of an app. Nil means "leave unchanged".
type ListingInput struct {
	Name         *string
	Tagline      *string
	Description  *string
	Genres       []string // nil = unchanged
	Tags         []string
	AgeRating    *string
	ContentFlags []string
	CorePlayers  *string // "", "in", "out"
	MinOS        *string
	MinRAMMB     *int
	Archs        []string
	ReqSource    *string
	PriceCents   *int64 // list price in US cents; 0 = free
}

// UpdateListing edits the listing of a team's app.
func (s *Service) UpdateListing(ctx context.Context, actor *Account, id int64, in ListingInput) (*CatalogApp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, err := s.loadApp(ctx, id)
	if err != nil {
		return nil, errNotFound
	}
	if _, err := s.appEditorLocked(ctx, actor, app, "listing"); err != nil {
		return nil, err // someone else's app looks like a missing app
	}
	next := *app
	if in.Name != nil {
		v, ok := cleanText(*in.Name, 80)
		if !ok || v == "" {
			return nil, aerr(400, "bad_name", "the app name must be 1 to 80 characters of plain text")
		}
		next.Name = v
	}
	if in.Tagline != nil {
		v, ok := cleanText(*in.Tagline, 100)
		if !ok {
			return nil, aerr(400, "bad_tagline", "the tagline must be at most 100 characters of plain text")
		}
		next.Tagline = v
	}
	if in.Description != nil {
		v, ok := cleanText(*in.Description, 4000)
		if !ok {
			return nil, aerr(400, "bad_description", "the description must be at most 4000 characters of plain text")
		}
		next.Description = v
	}
	if in.Genres != nil {
		g := dedupSorted(in.Genres)
		if len(g) == 0 || len(g) > 3 {
			return nil, aerr(400, "bad_genres", "choose 1 to 3 genres")
		}
		for _, x := range g {
			if !validGenre(x) {
				return nil, aerr(400, "bad_genres", "unknown genre %q", x)
			}
		}
		next.Genres = g
	}
	if in.Tags != nil {
		tg := dedupSorted(in.Tags)
		if len(tg) > 10 {
			return nil, aerr(400, "bad_tags", "at most 10 tags")
		}
		for _, x := range tg {
			if !tagRe.MatchString(x) {
				return nil, aerr(400, "bad_tags", "tag %q must be 2 to 24 characters: a-z, 0-9, dash", x)
			}
		}
		next.Tags = tg
	}
	if in.AgeRating != nil {
		if _, ok := ageRank[*in.AgeRating]; !ok {
			return nil, aerr(400, "bad_age_rating", "age rating must be everyone, 13+ or 18+")
		}
		next.AgeRating = *in.AgeRating
	}
	if in.ContentFlags != nil {
		fl := dedupSorted(in.ContentFlags)
		for _, x := range fl {
			if prohibitedFlags[x] {
				return nil, aerr(422, "prohibited_content", "%q content is not allowed in the store", x)
			}
			if !validFlag(x) {
				return nil, aerr(400, "bad_content_flags", "unknown content flag %q", x)
			}
		}
		next.ContentFlags = fl
	}
	if in.CorePlayers != nil {
		if v := *in.CorePlayers; v != "" && v != "in" && v != "out" {
			return nil, aerr(400, "bad_core_players", "core players must be empty (genre default), in or out")
		}
		next.CorePlayers = *in.CorePlayers
	}
	if in.MinOS != nil {
		if *in.MinOS != "" && !osVerRe.MatchString(*in.MinOS) {
			return nil, aerr(400, "bad_hardware", "minOS must look like 13 or 13.0")
		}
		next.MinOS = *in.MinOS
	}
	if in.MinRAMMB != nil {
		if *in.MinRAMMB < 0 || *in.MinRAMMB > 1<<20 {
			return nil, aerr(400, "bad_hardware", "minRamMB must be 0 to 1048576")
		}
		next.MinRAMMB = *in.MinRAMMB
	}
	if in.Archs != nil {
		ar := dedupSorted(in.Archs)
		for _, x := range ar {
			if !validArc[x] {
				return nil, aerr(400, "bad_hardware", "architecture must be arm64 or x86_64")
			}
		}
		next.Archs = ar
	}
	if in.ReqSource != nil {
		switch *in.ReqSource {
		case "", "declared", "guessed", "measured":
			next.ReqSource = *in.ReqSource
		default:
			return nil, aerr(400, "bad_hardware", "source must be declared, guessed or measured")
		}
	}
	if in.PriceCents != nil {
		if *in.PriceCents < 0 || *in.PriceCents > 1_000_000 {
			return nil, aerr(400, "bad_price", "price must be between 0 and $10,000.00")
		}
		next.PriceCents = *in.PriceCents
	}
	// 18+ consistency: a flag that forces 18+ cannot sit on a lower rating
	if next.AgeRating != "" {
		for _, f := range next.ContentFlags {
			if force18[f] && next.AgeRating != "18+" {
				return nil, aerr(422, "rating_too_low", "content flag %q requires an 18+ rating", f)
			}
		}
	}
	// a live app cannot quietly lower its age rating or drop a content flag: that goes through review
	if app.LiveVersion != 0 {
		if ageRank[next.AgeRating] < ageRank[app.AgeRating] || !subset(app.ContentFlags, next.ContentFlags) {
			return nil, aerr(409, "rating_change_needs_review", "a live app cannot lower its age rating or remove content flags without a new review")
		}
	}
	next.Genres, next.Tags, next.ContentFlags, next.Archs = nz(next.Genres), nz(next.Tags), nz(next.ContentFlags), nz(next.Archs)
	// a live app's presentational fields go through the free listing review (listingreview.go); the
	// rest applies now. Staff edits apply at once.
	next.PendingChange = app.PendingChange
	if app.LiveVersion != 0 && !isAdminish(actor) {
		if want := listingFieldsOf(&next); !want.equal(listingFieldsOf(app)) {
			c, err := s.stashListingChangeLocked(ctx, actor, app, want)
			if err != nil {
				return nil, err
			}
			listingFieldsOf(app).applyTo(&next)
			next.PendingChange = c.ID
		}
	}
	if err := s.putApp(ctx, &next); err != nil {
		return nil, err
	}
	return &next, nil
}

func nz(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func subset(small, big []string) bool {
	for _, x := range small {
		if !contains(big, x) {
			return false
		}
	}
	return true
}

// EffectiveCorePlayers resolves the Core Players choice: an explicit in or out wins; otherwise
// game genres are offered by default and everything else is off (SPEC §9.7).
func (a *CatalogApp) EffectiveCorePlayers() bool {
	switch a.CorePlayers {
	case "in":
		return true
	case "out":
		return false
	}
	for _, g := range a.Genres {
		if gameGenres[g] {
			return true
		}
	}
	return false
}

// listingProblems lists what is missing before an app can be submitted.
func (a *CatalogApp) listingProblems() []string {
	var p []string
	if a.Name == "" {
		p = append(p, "name")
	}
	if a.Tagline == "" {
		p = append(p, "tagline")
	}
	if len(a.Description) < 20 {
		p = append(p, "description (at least 20 characters)")
	}
	if len(a.Genres) == 0 {
		p = append(p, "genres")
	}
	if a.AgeRating == "" {
		p = append(p, "ageRating")
	}
	return p
}

// OwnApps lists the apps of the actor's team.
func (s *Service) OwnApps(ctx context.Context, actor *Account) ([]CatalogApp, error) {
	s.mu.Lock()
	t, err := s.teamOfLocked(ctx, actor.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, nil
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var out []CatalogApp
	for _, a := range all {
		if a.Team == t.ID {
			out = append(out, a)
		}
	}
	return out, nil
}

// OwnApp returns one app of the actor's team (anyone else's looks missing).
func (s *Service) OwnApp(ctx context.Context, actor *Account, id int64) (*CatalogApp, error) {
	s.mu.Lock()
	t, err := s.teamOfLocked(ctx, actor.ID)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	app, err := s.loadApp(ctx, id)
	if err != nil {
		return nil, errNotFound
	}
	if (t == nil || app.Team != t.ID) && !isStaff(actor) { // admins and owners may read every app (D23)
		return nil, errNotFound
	}
	return app, nil
}

func (s *Service) allApps(ctx context.Context) ([]CatalogApp, error) {
	recs, err := s.st.List(ctx, fCatalog, "App")
	if err != nil {
		return nil, err
	}
	out := make([]CatalogApp, 0, len(recs))
	for _, r := range recs {
		var a CatalogApp
		if err := DecodeRecord(r.ID, r.Body, &a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ---- public catalog

// CatalogView is what the public catalog shows: no team, no counters, no review internals.
type CatalogView struct {
	ID           int64    `json:"id"`
	AppID        string   `json:"appId"`
	Name         string   `json:"name"`
	Tagline      string   `json:"tagline"`
	Description  string   `json:"description"`
	Genres       []string `json:"genres"`
	Tags         []string `json:"tags"`
	AgeRating    string   `json:"ageRating"`
	ContentFlags []string `json:"contentFlags"`
	CorePlayers  bool     `json:"corePlayers"`
	MinOS        string   `json:"minOS,omitempty"`
	MinRAMMB     int      `json:"minRamMB,omitempty"`
	Archs        []string `json:"archs"`
	Platforms    []string `json:"platforms"` // "os-arch" of the live build (docs/PLATFORMS.md)
	ReqSource    string   `json:"reqSource,omitempty"`
	PriceCents   int64    `json:"priceCents"`
	Version      string   `json:"version"`
	Build        int      `json:"build,omitempty"` // live build number (set when one app is fetched by id)
	UpdatedMs    int64    `json:"updatedMs"`
}

func viewOf(a *CatalogApp, version string) CatalogView {
	return CatalogView{ID: a.ID, AppID: a.AppID, Name: a.Name, Tagline: a.Tagline, Description: a.Description, Genres: nz(a.Genres), Tags: nz(a.Tags),
		AgeRating: a.AgeRating, ContentFlags: nz(a.ContentFlags), CorePlayers: a.EffectiveCorePlayers(), MinOS: a.MinOS, MinRAMMB: a.MinRAMMB,
		Archs: nz(a.Archs), Platforms: platformsOf(a), ReqSource: a.ReqSource, PriceCents: a.PriceCents, Version: version, UpdatedMs: a.UpdatedMs}
}

// platformsOf is the live build's "os-arch" list; apps approved before it was recorded are macOS apps.
func platformsOf(a *CatalogApp) []string {
	if len(a.Platforms) > 0 {
		return a.Platforms
	}
	out := []string{}
	for _, x := range a.Archs {
		out = append(out, "macos-"+x)
	}
	return out
}

// PlatformOS are the systems a listing can be filtered by. Only macOS and Windows have a launcher;
// Android and iOS packages are listed for the store and QuickLaunch (docs/PLATFORMS.md).
var PlatformOS = map[string]bool{"macos": true, "windows": true, "android": true, "ios": true, "web": true}

// matchesPlatform: "" matches everything; "windows" matches any windows-* key; "windows-x64" (any
// accepted chip spelling) matches that exact key.
func matchesPlatform(keys []string, want string) bool {
	if want == "" {
		return true
	}
	os, arch, exact := strings.Cut(want, "-")
	for _, k := range keys {
		kos, karch, _ := strings.Cut(k, "-")
		if kos == os && (!exact || karch == rarxai.NormArch(arch)) {
			return true
		}
		if kos == "web" && rarxai.DesktopOS(os) { // a web project runs on every desktop launcher
			return true
		}
	}
	return false
}

func validPlatformFilter(p string) bool {
	if p == "" {
		return true
	}
	os, arch, exact := strings.Cut(p, "-")
	if !PlatformOS[os] {
		return false
	}
	return !exact || len(arch) > 0 && len(arch) <= 10
}

// visibleTo applies the age rules (agebands.go). viewer may be nil (anonymous, all-ages apps only). An app
// above the viewer's age group is invisible, not "forbidden": it never shows in lists, search or by id.
func (s *Service) visibleTo(ctx context.Context, a *CatalogApp, viewer *Account) (bool, error) {
	if a.Status != "live" || a.LiveVersion == 0 {
		return false, nil
	}
	if lv, err := s.loadVersion(ctx, a.LiveVersion); err != nil || lv.State != VApproved {
		return false, nil
	}
	if a.modHidden(s.nowMs()) {
		return false, nil // held or removed by the owner (appmod.go)
	}
	// An app with no rating yet is treated as 18+ (it should not be live without one).
	need, ok := ageRank[a.AgeRating]
	if !ok {
		need = ageRank["18+"]
	}
	if need == 0 {
		return true, nil
	}
	have, err := s.MaxRatingRank(ctx, viewer)
	if err != nil {
		return false, err
	}
	return have >= need, nil
}

func (s *Service) liveVersionString(ctx context.Context, a *CatalogApp) string {
	var v AppVersion
	if ok, err := s.get(ctx, fCatalog, "Version", a.LiveVersion, &v); err == nil && ok {
		return v.Version
	}
	return ""
}

// SearchCatalog lists live apps the viewer may see, optionally filtered by words (all must match
// name, tagline, tags or genres) and one genre.
func (s *Service) SearchCatalog(ctx context.Context, viewer *Account, q, genre string, limit int) ([]CatalogView, error) {
	return s.SearchCatalogOn(ctx, viewer, q, genre, "", limit)
}

// SearchCatalogOn is SearchCatalog limited to one platform ("windows", "android-arm64", ...).
func (s *Service) SearchCatalogOn(ctx context.Context, viewer *Account, q, genre, platform string, limit int) ([]CatalogView, error) {
	platform = strings.ToLower(strings.TrimSpace(platform))
	if !validPlatformFilter(platform) {
		return nil, aerr(400, "bad_platform", "platform must be macos, windows, android or ios, optionally with a chip (windows-x64)")
	}
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	if genre != "" && !validGenre(genre) {
		return nil, aerr(400, "bad_genre", "unknown genre %q", genre)
	}
	words := strings.Fields(strings.ToLower(q))
	if len(words) > 8 || len(q) > 200 {
		return nil, aerr(400, "bad_query", "the search is too long")
	}
	all, err := s.allApps(ctx)
	if err != nil {
		return nil, err
	}
	var out []CatalogView
	for i := range all {
		a := &all[i]
		vis, err := s.visibleTo(ctx, a, viewer)
		if err != nil {
			return nil, err
		}
		if !vis || (genre != "" && !contains(a.Genres, genre)) || !matchesPlatform(platformsOf(a), platform) {
			continue
		}
		hay := strings.ToLower(a.Name + " " + a.Tagline + " " + strings.Join(a.Tags, " ") + " " + strings.Join(a.Genres, " "))
		match := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				match = false
				break
			}
		}
		if match {
			out = append(out, viewOf(a, s.liveVersionString(ctx, a)))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if li, lj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); li != lj {
			return li < lj
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []CatalogView{}
	}
	return out, nil
}

// GetCatalogApp returns one live app the viewer may see; anything else is not found.
func (s *Service) GetCatalogApp(ctx context.Context, viewer *Account, id int64) (*CatalogView, error) {
	a, err := s.loadApp(ctx, id)
	if err != nil {
		return nil, err
	}
	vis, err := s.visibleTo(ctx, a, viewer)
	if err != nil {
		return nil, err
	}
	if !vis {
		return nil, errNotFound
	}
	v := viewOf(a, s.liveVersionString(ctx, a))
	if lv, err := s.loadVersion(ctx, a.LiveVersion); err == nil {
		v.Build = lv.BuildNum
	}
	return &v, nil
}
