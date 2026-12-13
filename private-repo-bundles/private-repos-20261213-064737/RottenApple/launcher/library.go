package launcher

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rottenapple/rarxai"
)

// Launcher owns one library directory:
//
//	<Dir>/apps/<appId>/state.json        what is installed, and the one previous build kept for rollback
//	<Dir>/apps/<appId>/builds/<build>/   the extracted payload
//	<Dir>/data/<appId>/                  the app's own data; survives updates, removed on uninstall if asked
//	<Dir>/tmp/                           staging (same filesystem, so the final step is an atomic rename)
//	<Dir>/run/                           per-launch sockets
type Launcher struct {
	Dir        string
	Roots      []rarxai.TrustRoot // pinned developer-CA roots
	Production bool               // refuse test certificates and test roots
	OS, Arch   string             // the host: macos|windows, arm64|x86_64
	OSVersion  string             // e.g. "14.2"; empty = do not check minOS
	Version    string             // this launcher's version, for update.minLauncher
	Revoked    func(fp string) bool
	// StoreKeys pins the store's receipt/status key(s) (ra-core --store-key). When set, store installs need
	// a review receipt for the exact build and the cached status ticket can revoke apps (status.go).
	StoreKeys []ed25519.PublicKey
	// StatusSource fetches the store's signed status ticket. When set, every launch and update refreshes
	// the cached ticket first (QA B6); offline, the cached ticket decides within the offline grace.
	StatusSource func(ctx context.Context) (*rarxai.Signed, error)
	// StatusMaxAge: a cached ticket issued less than this long ago is used without asking the store again
	// (0 = DefaultStatusMaxAge). It only saves round trips on quick relaunches; it never extends a ticket.
	StatusMaxAge time.Duration
	Now          func() time.Time
	Limits       rarxai.Limits // zero = rarxai.DefaultLimits

	// LicenseSource fetches the signed-in account's signed license ticket (paid installs, license.go).
	LicenseSource func(ctx context.Context) (*rarxai.Signed, error)
	// LicenseMaxAge: a cached license ticket issued less than this long ago is used without asking again
	// (0 = DefaultLicenseMaxAge).
	LicenseMaxAge time.Duration

	mu       sync.Mutex
	statusMu sync.Mutex
	licMu    sync.Mutex
}

// Errors the UI can show by name.
var (
	ErrIncompatible = errors.New("this build does not run on this computer")
	ErrDowngrade    = errors.New("refusing to install an older build over a newer one")
	ErrNotInstalled = errors.New("not installed")
	ErrNoRollback   = errors.New("there is no previous build to go back to")
	ErrLauncherOld  = errors.New("this build needs a newer launcher")
)

func (l *Launcher) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Installed is one library entry (state.json).
type Installed struct {
	AppID       string           `json:"appId"`
	Name        string           `json:"name"`
	Version     string           `json:"version"`
	Build       int              `json:"build"`
	Channel     string           `json:"channel"`
	Entry       string           `json:"entry"` // path of the app inside the build directory
	Services    []string         `json:"services"`
	SplashMode  string           `json:"splashMode"`
	SplashAsset string           `json:"splashAsset,omitempty"` // custom splash file, relative to the build folder
	SplashMs    int              `json:"splashMs,omitempty"`
	Style       string           `json:"style"`
	StylePick   bool             `json:"stylePick"`
	ProfilePic  bool             `json:"profilePicture"`
	Root        string           `json:"root"` // pinned root that vouched for it
	Signer      string           `json:"signer"`
	InstalledMs int64            `json:"installedMs"`
	Previous    *Prev            `json:"previous,omitempty"`
	Settings    []rarxai.Setting `json:"settings,omitempty"`
	MinLauncher string           `json:"minLauncher,omitempty"`
	// Data and Links come from the verified manifest (docs/CONNECT.md).
	Data  *rarxai.Data  `json:"data,omitempty"`
	Links []rarxai.Link `json:"links,omitempty"`
	// PayloadRoot identifies the exact build for revocation; Reviewed is true when a store review receipt
	// for it was checked at install.
	PayloadRoot string `json:"payloadRoot,omitempty"`
	Reviewed    bool   `json:"reviewed,omitempty"`
	AgeRating   string `json:"ageRating,omitempty"` // the manifest's own declaration
	// StoreRating is the store-confirmed listing rating from the signed review receipt (QA B11).
	StoreRating string `json:"storeRating,omitempty"`
	// TesterBuild is the store's build id of a tester build (signed tester receipt); the launcher records
	// test sessions against it (C17). 0 for reviewed builds.
	TesterBuild int64 `json:"testerBuild,omitempty"`
	// UpdateSources are the manifest's update sources (R61: a github source is checked by UpdateFromGitHub).
	UpdateSources []rarxai.UpdateSource `json:"updateSources,omitempty"`
	// ReviewedServices are the services the store approved for this build (from the receipt); nil for
	// a build without a receipt.
	ReviewedServices []string `json:"reviewedServices,omitempty"`
}

// Prev is the build kept for rollback.
type Prev struct {
	Version     string           `json:"version"`
	Build       int              `json:"build"`
	Entry       string           `json:"entry"`
	Services    []string         `json:"services"`
	SplashMode  string           `json:"splashMode"`
	SplashAsset string           `json:"splashAsset,omitempty"`
	SplashMs    int              `json:"splashMs,omitempty"`
	Style       string           `json:"style"`
	StylePick   bool             `json:"stylePick"`
	ProfilePic  bool             `json:"profilePicture"`
	Settings    []rarxai.Setting `json:"settings,omitempty"`
	Name        string           `json:"name"`
	Data        *rarxai.Data     `json:"data,omitempty"`
	Links       []rarxai.Link    `json:"links,omitempty"`
	Signer      string           `json:"signer,omitempty"`
	PayloadRoot string           `json:"payloadRoot,omitempty"`
	Reviewed    bool             `json:"reviewed,omitempty"`
}

func (l *Launcher) appDir(id string) string  { return filepath.Join(l.Dir, "apps", id) }
func (l *Launcher) DataDir(id string) string { return filepath.Join(l.Dir, "data", id) }

func (l *Launcher) readState(id string) (*Installed, error) {
	if !ValidAppID(id) {
		return nil, errors.New("bad app id")
	}
	b, err := os.ReadFile(filepath.Join(l.appDir(id), "state.json"))
	if os.IsNotExist(err) {
		return nil, ErrNotInstalled
	}
	if err != nil {
		return nil, err
	}
	var in Installed
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, fmt.Errorf("library record for %s is damaged: %w", id, err)
	}
	if in.AppID != id {
		return nil, fmt.Errorf("library record for %s names a different app", id)
	}
	return &in, nil
}

func (l *Launcher) writeState(in *Installed) error {
	b, _ := json.MarshalIndent(in, "", "  ")
	return writeFileAtomic(filepath.Join(l.appDir(in.AppID), "state.json"), b, 0o600)
}

// Get returns one installed app.
func (l *Launcher) Get(id string) (*Installed, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readState(id)
}

// List returns everything installed, by name.
func (l *Launcher) List() ([]Installed, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ents, err := os.ReadDir(filepath.Join(l.Dir, "apps"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Installed
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		in, err := l.readState(e.Name())
		if err != nil {
			continue // a half-written or foreign directory is not an app
		}
		out = append(out, *in)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// EntryPath is the absolute path of the installed app's entry.
func (l *Launcher) EntryPath(in *Installed) string {
	return filepath.Join(l.appDir(in.AppID), in.Entry)
}

// versionNums compares dotted numeric versions ("1.10.0" > "1.9"); pre-release suffixes are ignored.
func versionNums(v string) []int {
	if i := strings.IndexByte(v, '-'); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		out = append(out, n)
	}
	return out
}

// CompareVersions returns -1, 0 or 1.
func CompareVersions(a, b string) int {
	x, y := versionNums(a), versionNums(b)
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			if p < q {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Compatible says whether the manifest has a platform entry for this host.
func (l *Launcher) Compatible(m *rarxai.Manifest) error {
	for _, p := range m.Platforms {
		if !rarxai.RunsOn(p.OS, l.OS) && !(p.OS == "web" && l.OS == "") {
			continue
		}
		okArch := p.OS == "web" // a web project runs on any chip
		for _, a := range p.Arch {
			if rarxai.NormArch(a) == rarxai.NormArch(l.Arch) {
				okArch = true
			}
		}
		if !okArch {
			continue
		}
		if p.MinOS != "" && l.OSVersion != "" && CompareVersions(l.OSVersion, p.MinOS) < 0 {
			return fmt.Errorf("%w: it needs %s %s or newer, this is %s", ErrIncompatible, p.OS, p.MinOS, l.OSVersion)
		}
		return nil
	}
	return fmt.Errorf("%w: it is built for a different system or chip", ErrIncompatible)
}

// InstallOptions tune InstallFile.
type InstallOptions struct {
	AllowDowngrade bool // a deliberate rollback to an older store build
	// Receipt is the store's signed review receipt for this build (the download's X-RA-Receipt).
	Receipt *rarxai.Signed
	// Local marks a file the person picked from disk rather than a store download. A development
	// launcher installs it without a receipt (marked not reviewed); a production one still needs one.
	Local bool
	// MaxRating is the highest age rating the signed-in account may install (from the store's /v1/me);
	// a package rated above it is refused even if a store served it. "" = no account limit known.
	MaxRating string
}

// ErrAgeRating is returned when a package is rated above what the account may install.
var ErrAgeRating = errors.New("this app's age rating is above what this account may install")

var ratingRank = map[string]int{"everyone": 0, "13+": 1, "18+": 2}

// RatingAllowed reports whether an app rated `rating` may be installed or started under `max`. An unknown
// rating counts as 18+; an empty max means no limit is known.
func RatingAllowed(rating, max string) bool {
	if max == "" {
		return true
	}
	need, ok := ratingRank[rating]
	if !ok {
		need = 2
	}
	have, ok := ratingRank[max]
	if !ok {
		have = 0
	}
	return need <= have
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// InstallFile verifies a .rarxai and installs (or updates to) it. Nothing in the library changes unless
// every check passes: signature chain to a pinned root, payload hashes, strict archive rules, the
// service re-scan, platform, and minimum launcher. The new build is extracted into staging and
// renamed into place; the old build is kept once for rollback and the one before it is removed.
func (l *Launcher) InstallFile(path string, o InstallOptions) (*Installed, error) {
	v, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Limits: l.Limits, Chain: rarxai.ChainPolicy{
		Roots: l.Roots, Production: l.Production, Now: l.now(), Revoked: l.revokedChain}})
	if err != nil {
		return nil, err
	}
	m := v.Manifest
	if why := l.revokedReason(m.AppID, m.Integrity.PayloadRoot, []string{m.Signer.CertFingerprint}); why != "" {
		return nil, fmt.Errorf("%w: %s", ErrRevoked, why)
	}
	if err := l.CheckLicense(context.Background(), m.AppID); err != nil { // paid installs
		return nil, err
	}
	reviewed, rcpt, err := l.checkReceiptFull(m, o)
	if err != nil {
		return nil, err
	}
	var storeRating string
	var reviewedSvcs []string
	var testerBuild int64
	if rcpt != nil {
		storeRating, reviewedSvcs = rcpt.AgeRating, append([]string{}, rcpt.Services...)
		if rcpt.Tester {
			testerBuild = rcpt.StoreBuild
		}
	}
	{
		t, _, _ := l.Status()
		if r := rarxai.HighestRating(m.Age.Rating, storeRating, t.Rating(m.AppID)); !RatingAllowed(r, o.MaxRating) {
			return nil, fmt.Errorf("%w (app %s, account up to %s)", ErrAgeRating, r, o.MaxRating)
		}
	}
	if !ValidAppID(m.AppID) {
		return nil, fmt.Errorf("package has an app id this launcher does not accept: %q", m.AppID)
	}
	if err := l.Compatible(m); err != nil {
		return nil, err
	}
	if min := m.Update.MinLauncher; min != "" && l.Version != "" && CompareVersions(l.Version, min) < 0 {
		return nil, fmt.Errorf("%w: needs launcher %s, this is %s", ErrLauncherOld, min, l.Version)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.readState(m.AppID)
	if err != nil && !errors.Is(err, ErrNotInstalled) {
		return nil, err
	}
	if cur != nil && m.Build < cur.Build && !o.AllowDowngrade {
		return nil, fmt.Errorf("%w (installed build %d, package build %d)", ErrDowngrade, cur.Build, m.Build)
	}
	if cur != nil && m.Build == cur.Build && m.Version == cur.Version {
		return cur, nil // already there
	}

	tmpRoot := filepath.Join(l.Dir, "tmp")
	if err := os.MkdirAll(tmpRoot, 0o700); err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp(tmpRoot, "install-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	pkg, err := rarxai.Parse(f, st.Size())
	if err != nil {
		return nil, err
	}
	lim := l.Limits
	if lim == (rarxai.Limits{}) {
		lim = rarxai.DefaultLimits()
	}
	payload := filepath.Join(stage, "payload")
	if err := os.Mkdir(payload, 0o700); err != nil {
		return nil, err
	}
	if _, err := rarxai.Extract(pkg.Payload(), payload, lim); err != nil {
		return nil, err
	}
	entry := filepath.Join(payload, filepath.FromSlash(m.Entry.Path))
	if _, err := os.Lstat(entry); err != nil {
		return nil, fmt.Errorf("the package's entry %q is not in its payload", m.Entry.Path)
	}

	buildsDir := filepath.Join(l.appDir(m.AppID), "builds")
	if err := os.MkdirAll(buildsDir, 0o700); err != nil {
		return nil, err
	}
	final := filepath.Join(buildsDir, fmt.Sprintf("%d-%s", m.Build, randHex(3)))
	if err := os.Rename(payload, final); err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(l.appDir(m.AppID), filepath.Join(final, filepath.FromSlash(m.Entry.Path)))
	in := &Installed{AppID: m.AppID, Name: m.Name, Version: m.Version, Build: m.Build, Channel: m.Channel, Entry: filepath.ToSlash(rel),
		Services: m.ServiceIDs(), SplashMode: m.Launcher.Splash.Mode, SplashAsset: m.Launcher.Splash.Asset, SplashMs: m.Launcher.Splash.DurationMs, Style: m.Launcher.Style.Default, StylePick: m.Launcher.Style.UserPick,
		ProfilePic: m.Launcher.ProfilePicture, Root: v.Root, Signer: m.Signer.CertFingerprint, InstalledMs: l.now().UnixMilli(),
		Settings: m.Launcher.Settings, MinLauncher: m.Update.MinLauncher, Data: m.Data, Links: m.Links,
		PayloadRoot: m.Integrity.PayloadRoot, Reviewed: reviewed, AgeRating: m.Age.Rating, StoreRating: storeRating, ReviewedServices: reviewedSvcs, TesterBuild: testerBuild,
		UpdateSources: m.Update.Sources}
	var drop string
	if cur != nil {
		in.Previous = &Prev{Version: cur.Version, Build: cur.Build, Entry: cur.Entry, Services: cur.Services, SplashMode: cur.SplashMode, SplashAsset: cur.SplashAsset, SplashMs: cur.SplashMs,
			Style: cur.Style, StylePick: cur.StylePick, ProfilePic: cur.ProfilePic, Settings: cur.Settings, Name: cur.Name, Data: cur.Data, Links: cur.Links,
			Signer: cur.Signer, PayloadRoot: cur.PayloadRoot, Reviewed: cur.Reviewed}
		if cur.Previous != nil {
			drop = buildDirOf(l.appDir(m.AppID), cur.Previous.Entry)
		}
	}
	if err := l.writeState(in); err != nil {
		os.RemoveAll(final)
		return nil, err
	}
	if drop != "" {
		os.RemoveAll(drop)
	}
	_ = os.MkdirAll(l.DataDir(m.AppID), 0o700)
	return in, nil
}

// buildDirOf returns <app>/builds/<name> for an entry path "builds/<name>/...".
func buildDirOf(appDir, entry string) string {
	parts := strings.Split(entry, "/")
	if len(parts) < 3 || parts[0] != "builds" {
		return ""
	}
	return filepath.Join(appDir, parts[0], parts[1])
}

// Rollback makes the previous build current again. The build being replaced is deleted; there is
// only ever one step back.
func (l *Launcher) Rollback(id string) (*Installed, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur, err := l.readState(id)
	if err != nil {
		return nil, err
	}
	p := cur.Previous
	if p == nil {
		return nil, ErrNoRollback
	}
	if _, err := os.Stat(buildDirOf(l.appDir(id), p.Entry)); err != nil {
		return nil, ErrNoRollback
	}
	signer := p.Signer
	if signer == "" { // state written before the signer was kept per build
		signer = cur.Signer
	}
	if why := l.revokedReason(id, p.PayloadRoot, []string{signer}); why != "" {
		return nil, fmt.Errorf("%w: %s", ErrRevoked, why)
	}
	old := buildDirOf(l.appDir(id), cur.Entry)
	in := *cur
	in.Version, in.Build, in.Entry, in.Services, in.SplashMode = p.Version, p.Build, p.Entry, p.Services, p.SplashMode
	in.SplashAsset, in.SplashMs = p.SplashAsset, p.SplashMs
	in.Style, in.StylePick, in.ProfilePic, in.Settings, in.Name = p.Style, p.StylePick, p.ProfilePic, p.Settings, p.Name
	in.Data, in.Links = p.Data, p.Links
	in.Signer, in.PayloadRoot, in.Reviewed = signer, p.PayloadRoot, p.Reviewed
	in.Previous = nil
	if err := l.writeState(&in); err != nil {
		return nil, err
	}
	if old != "" {
		os.RemoveAll(old)
	}
	return &in, nil
}

// Uninstall removes the app. Its data directory is removed too unless keepData.
func (l *Launcher) Uninstall(id string, keepData bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.readState(id); err != nil {
		return err
	}
	if err := os.RemoveAll(l.appDir(id)); err != nil {
		return err
	}
	if !keepData {
		return os.RemoveAll(l.DataDir(id))
	}
	return nil
}

// CompatibleListing is the same question asked of the store listing, so nobody pays for something that
// will not run on their computer. The package's own manifest is checked again at install.
func (l *Launcher) CompatibleListing(li *Listing) error {
	if len(li.Platforms) > 0 && l.OS != "" { // "os-arch" keys from the live build (docs/PLATFORMS.md)
		ok := false
		for _, k := range li.Platforms {
			ok = ok || k == l.OS+"-"+rarxai.NormArch(l.Arch) || strings.HasPrefix(k, "web-")
		}
		if !ok {
			return fmt.Errorf("%w: the listing says it is built for %s, this computer is %s-%s", ErrIncompatible, strings.Join(li.Platforms, ", "), l.OS, rarxai.NormArch(l.Arch))
		}
	}
	if len(li.Archs) > 0 {
		ok := false
		for _, a := range li.Archs {
			ok = ok || rarxai.NormArch(a) == rarxai.NormArch(l.Arch)
		}
		if !ok {
			return fmt.Errorf("%w: the listing says it is built for %s, this computer is %s", ErrIncompatible, strings.Join(li.Archs, ", "), l.Arch)
		}
	}
	if li.MinOS != "" && l.OSVersion != "" && CompareVersions(l.OSVersion, li.MinOS) < 0 {
		return fmt.Errorf("%w: it needs %s or newer, this is %s", ErrIncompatible, li.MinOS, l.OSVersion)
	}
	return nil
}
