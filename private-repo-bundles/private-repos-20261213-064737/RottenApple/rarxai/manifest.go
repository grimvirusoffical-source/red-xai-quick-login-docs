// Package rarxai implements the .rarxai build package: a strict container holding a canonical
// JSON manifest, a SHA-256 Merkle tree over 1 MiB payload chunks, a deterministic archive payload
// and an Ed25519 signature block with a certificate chain (SPEC §8).
//
// What differs from the spec's description, honestly:
//   - the manifest is canonical *for this implementation* (fixed struct order, compact, no HTML
//     escaping, re-encoding must reproduce the exact bytes); it is not RFC 8785 JCS;
//   - the payload is stored uncompressed (the standard library has no zstd);
//   - the signature block is a small JSON structure with Ed25519, not COSE_Sign1, and
//     certificates are a small JSON format, not X.509.
package rarxai

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"rottenapple/services"
)

// FormatVersion is the manifest "format" value this code understands.
const FormatVersion = 1

// MaxManifestBytes is the manifest size limit (SPEC §8.2).
const MaxManifestBytes = 256 << 10

// Manifest is SPEC §8.3. Field order here is the canonical order.
type Manifest struct {
	Format    int        `json:"format"`
	AppID     string     `json:"appId"`
	Name      string     `json:"name"`
	Version   string     `json:"version"`
	Build     int        `json:"build"`
	Channel   string     `json:"channel"`
	Team      string     `json:"team"`
	Platforms []Platform `json:"platforms"`
	Entry     EntryPoint `json:"entry"`
	Runtime   Runtime    `json:"runtime"`
	Hardware  Hardware   `json:"hardware"`
	Services  []Service  `json:"services"`
	// SDKs are the dev-hub SDK ids the developer selected for this app (services.SDKCatalog). The store
	// checks them against the app's selection at upload. Omitted when empty, so older packages keep their
	// exact canonical bytes.
	SDKs    []string `json:"sdks,omitempty"`
	Network Network  `json:"network"`
	// Data and Links are the connection contract (docs/CONNECT.md, joint design section 6.2). Both are omitted
	// when empty, so a package without them keeps its exact canonical bytes. An absent Data block means the
	// app declares that it keeps no database on RedX.
	Data      *Data     `json:"data,omitempty"`
	Links     []Link    `json:"links,omitempty"`
	Privacy   Privacy   `json:"privacy"`
	Age       Age       `json:"age"`
	Launcher  Launcher  `json:"launcher"`
	Update    Update    `json:"update"`
	Integrity Integrity `json:"integrity"`
	Signer    Signer    `json:"signer"`
	CreatedAt string    `json:"createdAt"`
}

type Platform struct {
	OS    string   `json:"os"`
	Arch  []string `json:"arch"`
	MinOS string   `json:"minOS"`
}

// IsFile: exe, apk and web entries name a file; an app-bundle entry names a directory.
func (e EntryPoint) IsFile() bool { return e.Type == "exe" || e.Type == "apk" || e.Type == "web" }

// APKFolder reports the folder form of an Android entry: entry.type app-bundle on android, naming a
// folder whose only top-level .apk is the app (the layout QuickLaunch up to d0438bb writes,
// Payload/<package>/<package>.apk). The canonical form is entry.type apk naming the file.
func (m *Manifest) APKFolder() bool {
	return m.Entry.Type == "app-bundle" && len(m.Platforms) > 0 && m.Platforms[0].OS == "android"
}

// apkInFolder counts the .apk files directly inside dir.
func apkInFolder(dir string, files map[string]int64) int {
	n := 0
	for p := range files {
		if strings.HasPrefix(p, dir+"/") && !strings.Contains(p[len(dir)+1:], "/") && strings.HasSuffix(strings.ToLower(p), ".apk") {
			n++
		}
	}
	return n
}

func (e EntryPoint) kindWord() string {
	if e.IsFile() {
		return "a file"
	}
	return "a directory"
}

type EntryPoint struct {
	Type     string `json:"type"` // app-bundle
	Path     string `json:"path"`
	BundleID string `json:"bundleId"`
}

type Runtime struct {
	Kind      string   `json:"kind"` // native | electron | python | java | web | other
	Languages []string `json:"languages"`
	Bundled   bool     `json:"bundled"`
}

type Hardware struct {
	MinRAMMB     int    `json:"minRamMB"`
	MinDiskMB    int    `json:"minDiskMB"`
	GPU          string `json:"gpu"` // none | metal
	NeuralEngine bool   `json:"neuralEngine"`
	Source       string `json:"source"` // declared | guessed | measured
}

type Service struct {
	ID     string `json:"id"`
	V      int    `json:"v"`
	Reason string `json:"reason"`
}

type Network struct {
	DeclaredHosts []string `json:"declaredHosts"`
}

type Privacy struct {
	TCC           []string `json:"tcc"`
	DataCollected []string `json:"dataCollected"`
	PolicyURL     string   `json:"policyUrl"`
}

type Age struct {
	Rating       string   `json:"rating"` // everyone | 13+ | 18+
	ContentFlags []string `json:"contentFlags"`
}

type Launcher struct {
	Splash         Splash    `json:"splash"`
	Style          Style     `json:"style"`
	ProfilePicture bool      `json:"profilePicture"`
	Settings       []Setting `json:"settings"`
}

// Splash is the launcher splash request. For mode "custom" the package carries one file.
//
// ASSUMPTION (docs/DECISIONS.md D17, to confirm with Josh): a custom splash is ONE file inside the payload,
// named by Asset (a relative path), shown for DurationMs. Allowed types: still images (.png .jpg .jpeg .webp)
// and, once a flash-rate check exists, animated or video files (.gif .mp4 .webm). Limits: 15 MB, 5000 ms.
// Without a Mega license, or when the file cannot be played, the default splash plays.
type Splash struct {
	Mode       string `json:"mode"` // default | custom | skip
	Asset      string `json:"asset,omitempty"`
	DurationMs int    `json:"durationMs,omitempty"`
}

// SplashAssetExts lists the file types a custom splash may use.
var SplashAssetExts = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".mp4": true, ".webm": true}

// MaxSplashMs and MaxSplashBytes mirror the launcher's custom splash limits.
const (
	MaxSplashMs    = 5000
	MaxSplashBytes = 15 << 20
)

func validateSplash(sp Splash) error {
	if !splashModes[sp.Mode] {
		return mErr("launcher.splash.mode %q must be default, custom or skip", sp.Mode)
	}
	if sp.Mode != "custom" {
		if sp.Asset != "" || sp.DurationMs != 0 {
			return mErr("launcher.splash.asset and durationMs are only for mode custom")
		}
		return nil
	}
	if sp.Asset == "" || sp.DurationMs == 0 {
		return mErr("a custom splash needs launcher.splash.asset and launcher.splash.durationMs")
	}
	if sp.DurationMs < 1 || sp.DurationMs > MaxSplashMs {
		return mErr("launcher.splash.durationMs must be 1 to %d", MaxSplashMs)
	}
	a := sp.Asset
	if strings.HasPrefix(a, "/") || strings.Contains(a, "\\") || strings.Contains(a, "\x00") || len(a) > 200 {
		return mErr("launcher.splash.asset must be a plain relative path")
	}
	for _, seg := range strings.Split(a, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return mErr("launcher.splash.asset must be a plain relative path")
		}
	}
	if !SplashAssetExts[strings.ToLower(path.Ext(a))] {
		return mErr("launcher.splash.asset must be a .png, .jpg, .jpeg, .webp, .gif, .mp4 or .webm file")
	}
	return nil
}

// Data is where the app keeps its data. RedX is the only database type: "RedX is the required database
// type" is enforced when packing, again by the store on upload, and again by the launcher.
type Data struct {
	Database DataDatabase `json:"database"`
	Storage  *DataStorage `json:"storage,omitempty"`
}

// DataDatabase asks for a workspace (a database) on the user's RedX, or an app-hosted one.
type DataDatabase struct {
	Kind     string   `json:"kind"` // redx | none | postgres | mysql | sqlite | mongodb | http (ExternalDBKinds)
	Required bool     `json:"required"`
	MinRedx  string   `json:"minRedx,omitempty"` // x.y.z, checked by the launcher against RedX's /healthz
	Mode     string   `json:"mode,omitempty"`    // user | app
	Scope    string   `json:"scope,omitempty"`   // read | write, never admin
	Prefix   string   `json:"prefix,omitempty"`
	Engines  []string `json:"engines,omitempty"`
	Reason   string   `json:"reason,omitempty"`
	// Host is the developer's server for an external kind in mode app (host or host:port, listed in
	// network.declaredHosts). Empty for redx, sqlite and mode user.
	Host string `json:"host,omitempty"`
}

// ExternalDBKinds are databases the app connects to itself (docs/SDK_LEVELS.md §6): the launcher only
// shows them and asks for consent; it holds no key for them. RedX stays the recommended kind.
var ExternalDBKinds = map[string]string{
	"postgres": "PostgreSQL", "mysql": "MySQL", "sqlite": "SQLite", "mongodb": "MongoDB", "http": "web API",
}

// DataStorage is optional storage behind the workspace. In v1 it is never required.
type DataStorage struct {
	Kind           string   `json:"kind"` // none | gendragoon | custom
	Required       bool     `json:"required"`
	Purpose        []string `json:"purpose,omitempty"`
	EstimatedBytes int64    `json:"estimatedBytes,omitempty"`
	Reason         string   `json:"reason,omitempty"`
}

// Link names another app this one works with. Only listed apps are visible to it through the launcher.
type Link struct {
	AppID    string `json:"appId"`
	Cap      string `json:"cap"`  // db | storage
	Role     string `json:"role"` // uses | provides
	Required bool   `json:"required"`
}

// Limits for the data block.
const (
	MaxLinks      = 4
	maxDataReason = 200
	maxEstimated  = int64(1) << 50
	maxDataPrefix = 100
)

var (
	redxVerRe    = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,4}$`)
	dataPrefixRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*(/[A-Za-z0-9][A-Za-z0-9_.-]*)*$`)
	dataEngines  = map[string]bool{"cold": true, "qs": true, "qs-ls": true, "pack": true, "media": true}
	dataPurposes = map[string]bool{"cloudsave": true, "media": true, "backups": true, "builds": true}
	storageKinds = map[string]bool{"none": true, "gendragoon": true, "custom": true}
)

func uniqueIn(vs []string, ok map[string]bool, what string, max int) error {
	if len(vs) > max {
		return mErr("%s lists more than %d entries", what, max)
	}
	seen := map[string]bool{}
	for _, v := range vs {
		if !ok[v] {
			return mErr("%s has an unknown entry %q", what, v)
		}
		if seen[v] {
			return mErr("%s lists %q twice", what, v)
		}
		seen[v] = true
	}
	return nil
}

func validateData(m *Manifest) error {
	d := m.Data
	hasSvc := func(id string) bool {
		for _, s := range m.Services {
			if s.ID == id {
				return true
			}
		}
		return false
	}
	if d == nil {
		if hasSvc("data.redx") || hasSvc("data.storage") {
			return mErr("services data.redx and data.storage need a data block that asks for them")
		}
		return validateLinks(m)
	}
	db := d.Database
	_, external := ExternalDBKinds[db.Kind]
	if db.Kind != "redx" && db.Kind != "none" && !external {
		return mErr("data.database.kind must be redx, none, postgres, mysql, sqlite, mongodb or http, not %q", db.Kind)
	}
	if len(db.Reason) > maxDataReason {
		return mErr("data.database.reason is longer than %d bytes", maxDataReason)
	}
	if db.Host != "" && (db.Kind == "redx" || db.Kind == "none") {
		return mErr("data.database.host is only for an external database kind")
	}
	if external {
		return validateExternalDB(m, d, hasSvc)
	}
	switch db.Kind {
	case "none":
		if db.Required || db.MinRedx != "" || db.Mode != "" || db.Scope != "" || db.Prefix != "" || len(db.Engines) > 0 || db.Reason != "" {
			return mErr("data.database kind none takes no other settings")
		}
		// A storage provider package (Gendragoon) is the storage itself: it may declare data.storage without a
		// RedX database when it says so with a "storage provides" link. Every other app keeps the rule that
		// storage sits behind its RedX workspace.
		if d.Storage != nil && !ProvidesStorage(m) {
			return mErr("an app with no database cannot declare storage (storage sits behind the RedX workspace); a storage provider package must declare a links entry with cap storage and role provides")
		}
		if hasSvc("data.redx") {
			return mErr("services data.redx and data.storage need data.database.kind redx")
		}
		if hasSvc("data.storage") && !ProvidesStorage(m) {
			return mErr("service data.storage needs data.database.kind redx, or a storage provider package (links cap storage, role provides)")
		}
	case "redx":
		if !db.Required {
			return mErr("data.database.required must be true when the kind is redx (declare kind none for an app with no database)")
		}
		if db.Mode != "user" && db.Mode != "app" {
			return mErr("data.database.mode must be user or app")
		}
		if db.Scope != "read" && db.Scope != "write" {
			return mErr("data.database.scope must be read or write, never admin")
		}
		if db.MinRedx != "" && !redxVerRe.MatchString(db.MinRedx) {
			return mErr("data.database.minRedx must look like 0.4.0")
		}
		if db.Prefix != "" {
			p := db.Prefix
			if len(p) > maxDataPrefix || !dataPrefixRe.MatchString(p) || strings.Contains(p, "..") {
				return mErr("data.database.prefix must be a plain relative path")
			}
		}
		if err := uniqueIn(db.Engines, dataEngines, "data.database.engines", 5); err != nil {
			return err
		}
		if strings.TrimSpace(db.Reason) == "" {
			return mErr("data.database.reason is required: the person is told why the app needs RedX")
		}
		if db.Mode == "app" && len(m.Network.DeclaredHosts) == 0 {
			return mErr("data.database.mode app sends data to the developer's own RedX, so network.declaredHosts must name the host")
		}
		if !hasSvc("data.redx") {
			return mErr("data.database.kind redx needs the data.redx service in services")
		}
	}
	st := d.Storage
	if st == nil {
		if hasSvc("data.storage") {
			return mErr("service data.storage needs data.storage in the data block")
		}
	} else {
		if !storageKinds[st.Kind] {
			return mErr("data.storage.kind must be none, gendragoon or custom")
		}
		if st.Required {
			return mErr("data.storage.required must be false: storage is optional (the person can use Gendragoon or their own)")
		}
		if len(st.Reason) > maxDataReason {
			return mErr("data.storage.reason is longer than %d bytes", maxDataReason)
		}
		if st.EstimatedBytes < 0 || st.EstimatedBytes > maxEstimated {
			return mErr("data.storage.estimatedBytes is out of range")
		}
		if err := uniqueIn(st.Purpose, dataPurposes, "data.storage.purpose", 4); err != nil {
			return err
		}
		if st.Kind == "none" {
			if len(st.Purpose) > 0 || st.EstimatedBytes != 0 || st.Reason != "" {
				return mErr("data.storage kind none takes no other settings")
			}
			if hasSvc("data.storage") {
				return mErr("service data.storage needs a storage kind other than none")
			}
		} else {
			if len(st.Purpose) == 0 {
				return mErr("data.storage.purpose must say what the storage is for")
			}
			if !hasSvc("data.storage") {
				return mErr("data.storage kind %s needs the data.storage service in services", st.Kind)
			}
		}
	}
	return validateLinks(m)
}

// ProvidesStorage reports whether the package declares itself a storage provider (a links entry with cap
// storage and role provides), as Gendragoon does. Such a package may declare data.storage without RedX.
func ProvidesStorage(m *Manifest) bool {
	for _, l := range m.Links {
		if l.Cap == "storage" && l.Role == "provides" {
			return true
		}
	}
	return false
}

func validateLinks(m *Manifest) error {
	if len(m.Links) > MaxLinks {
		return mErr("links lists more than %d apps", MaxLinks)
	}
	seen := map[string]bool{}
	for _, l := range m.Links {
		if !appIDRe.MatchString(l.AppID) || len(l.AppID) > 155 {
			return mErr("links appId %q must be reverse-DNS, lower case", l.AppID)
		}
		if l.AppID == m.AppID {
			return mErr("an app cannot link to itself")
		}
		if seen[l.AppID] {
			return mErr("links lists %q twice", l.AppID)
		}
		seen[l.AppID] = true
		if l.Cap != "db" && l.Cap != "storage" {
			return mErr("links cap must be db or storage")
		}
		if l.Role != "uses" && l.Role != "provides" {
			return mErr("links role must be uses or provides")
		}
		if l.Role == "provides" && l.Required {
			return mErr("a provider link cannot be required")
		}
		if l.Role == "uses" && l.Cap == "storage" && (m.Data == nil || m.Data.Storage == nil || m.Data.Storage.Kind == "none") {
			return mErr("a link that uses storage needs data.storage in the data block")
		}
		if l.Role == "uses" && l.Cap == "db" && (m.Data == nil || m.Data.Database.Kind != "redx") {
			return mErr("a link that uses a database needs data.database.kind redx")
		}
	}
	return nil
}

type Style struct {
	Default  string `json:"default"`
	UserPick bool   `json:"userPick"`
}

type Setting struct {
	ID      string   `json:"id"`
	Type    string   `json:"type"`
	Label   string   `json:"label"`
	Options []string `json:"options"`
	Default string   `json:"default"`
}

type Update struct {
	Sources     []UpdateSource `json:"sources"`
	MinLauncher string         `json:"minLauncher"`
}

type UpdateSource struct {
	Kind string `json:"kind"` // redx | github
	Repo string `json:"repo"`
}

type Integrity struct {
	PayloadRoot  string `json:"payloadRoot"` // "sha256:<hex>"
	PayloadBytes int64  `json:"payloadBytes"`
	FileCount    int    `json:"fileCount"`
}

type Signer struct {
	CertFingerprint string `json:"certFingerprint"` // "sha256:<hex>"
	Tool            string `json:"tool"`
}

var (
	appIDRe   = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9-]+)+$`)
	versionRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+){0,3}(-[0-9A-Za-z.-]+)?$`)
	hashRe    = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	teamRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	idRe      = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
)

// ErrManifest wraps manifest validation failures.
var ErrManifest = errors.New("invalid manifest")

// NormArch maps accepted spellings to the canonical chip name: x64 and amd64 are x86_64, aarch64 is
// arm64. Anything else is returned unchanged.
func NormArch(a string) string {
	switch strings.ToLower(a) {
	case "x64", "amd64", "x86_64":
		return "x86_64"
	case "aarch64", "arm64", "arm64-v8a": // arm64-v8a: Android ABI name (QuickLaunch, lib/<abi>/)
		return "arm64"
	case "armeabi-v7a", "armv7a", "armv7":
		return "armv7"
	case "x86", "i686", "i386":
		return "x86"
	}
	return a
}

// PlatformKeys lists "os-arch" for every platform entry (canonical arch names), e.g. "windows-x86_64".
func (m *Manifest) PlatformKeys() []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range m.Platforms {
		for _, a := range p.Arch {
			k := p.OS + "-" + NormArch(a)
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// DesktopOS reports whether the Rotten Apple launcher exists for this system (macOS, Windows). Android
// and iOS packages are accepted and listed by the store; there is no launcher for them yet.
func DesktopOS(os string) bool { return os == "macos" || os == "windows" }

// RunsOn says whether a platform entry can run on a launcher host: the same system, or a web project
// (any desktop launcher runs those in its web runtime).
func RunsOn(platformOS, hostOS string) bool {
	return platformOS == hostOS || platformOS == "web" && DesktopOS(hostOS)
}

func mErr(format string, a ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrManifest, fmt.Sprintf(format, a...))
}

var (
	oses = map[string]bool{"macos": true, "windows": true, "android": true, "ios": true, "web": true}
	// archesFor lists the chips each system may name (docs/PLATFORMS.md). "x64" and "amd64" are accepted
	// spellings of x86_64 (NormArch); "armv7" is 32-bit Android only.
	archesFor = map[string]map[string]bool{
		"macos":   {"arm64": true, "x86_64": true},
		"windows": {"arm64": true, "x86_64": true},
		"android": {"arm64": true, "x86_64": true, "armv7": true, "x86": true},
		"ios":     {"arm64": true},
		"web":     {"any": true}, // an HTML project: runs in the launcher's web runtime on any computer
	}
	// entryFor is the entry point each system runs: a .app bundle (macOS, iOS), an .exe (Windows) or an
	// .apk (Android).
	entryFor    = map[string]string{"macos": "app-bundle", "ios": "app-bundle", "windows": "exe", "android": "apk", "web": "web"}
	gpus        = map[string]bool{"": true, "none": true, "metal": true, "directx": true, "vulkan": true}
	channels    = map[string]bool{"production": true, "tester": true}
	runtimes    = map[string]bool{"native": true, "electron": true, "python": true, "java": true, "web": true, "other": true}
	hwSources   = map[string]bool{"declared": true, "guessed": true, "measured": true}
	ratings     = map[string]bool{"everyone": true, "13+": true, "18+": true}
	contentFlag = map[string]bool{"gambling": true, "adult": true, "hookup": true, "ai-unfiltered": true, "user-generated": true}
	splashModes = map[string]bool{"default": true, "custom": true, "skip": true}
	styles      = map[string]bool{"poison": true, "core": true, "rot": true, "bruise": true, "spore": true}
	settingTyps = map[string]bool{"toggle": true, "select": true, "slider": true, "text": true, "button": true, "section": true}
)

// Validate checks every field. It does not touch the payload (see Verify for that).
func (m *Manifest) Validate() error {
	if m.Format != FormatVersion {
		return mErr("format %d is not supported", m.Format)
	}
	if !appIDRe.MatchString(m.AppID) || len(m.AppID) > 155 {
		return mErr("appId %q must be reverse-DNS, lower case", m.AppID)
	}
	if n := strings.TrimSpace(m.Name); n == "" || len(m.Name) > 100 {
		return mErr("name is required (max 100 bytes)")
	}
	if !versionRe.MatchString(m.Version) {
		return mErr("version %q is not a version number", m.Version)
	}
	if m.Build < 0 {
		return mErr("build must be >= 0")
	}
	if !channels[m.Channel] {
		return mErr("channel %q must be production or tester", m.Channel)
	}
	if !teamRe.MatchString(m.Team) {
		return mErr("team %q is not a valid team id", m.Team)
	}
	if len(m.Platforms) == 0 || len(m.Platforms) > 4 {
		return mErr("platforms must list 1 to 4 entries")
	}
	for _, p := range m.Platforms {
		if !oses[p.OS] {
			return mErr("platform os %q is not supported", p.OS)
		}
		if len(p.Arch) == 0 {
			return mErr("platform %s needs at least one arch", p.OS)
		}
		for _, a := range p.Arch {
			if !archesFor[p.OS][NormArch(a)] {
				return mErr("arch %q is not supported on %s", a, p.OS)
			}
		}
		if want := entryFor[p.OS]; m.Entry.Type != want && !m.APKFolder() {
			return mErr("entry.type %q does not run on %s (it needs %s); package each system separately", m.Entry.Type, p.OS, want)
		}
		if p.MinOS != "" && !versionRe.MatchString(p.MinOS) {
			return mErr("minOS %q is not a version", p.MinOS)
		}
	}
	if err := ValidatePath(m.Entry.Path); err != nil {
		return mErr("entry.path: %v", err)
	}
	switch m.Entry.Type {
	case "exe":
		if !strings.HasSuffix(strings.ToLower(m.Entry.Path), ".exe") {
			return mErr("entry.path of an exe entry must end in .exe")
		}
	case "apk":
		if !strings.HasSuffix(strings.ToLower(m.Entry.Path), ".apk") {
			return mErr("entry.path of an apk entry must end in .apk")
		}
	case "web":
		if !strings.HasSuffix(strings.ToLower(m.Entry.Path), ".html") {
			return mErr("entry.path of a web entry must be its start page (.html)")
		}
		if m.Runtime.Kind != "web" {
			return mErr("a web entry needs runtime.kind web")
		}
	}
	if m.Entry.BundleID == "" {
		return mErr("entry.bundleId is required")
	}
	if !runtimes[m.Runtime.Kind] {
		return mErr("runtime.kind %q is not known", m.Runtime.Kind)
	}
	if m.Hardware.MinRAMMB < 0 || m.Hardware.MinDiskMB < 0 {
		return mErr("hardware values must be >= 0")
	}
	if !gpus[m.Hardware.GPU] {
		return mErr("hardware.gpu %q must be none, metal, directx or vulkan", m.Hardware.GPU)
	}
	if !hwSources[m.Hardware.Source] {
		return mErr("hardware.source %q must be declared, guessed or measured", m.Hardware.Source)
	}
	seen := map[string]bool{}
	for _, s := range m.Services {
		if !services.Valid(s.ID) {
			return mErr("service %q is not in the catalog", s.ID)
		}
		if seen[s.ID] {
			return mErr("service %q is declared twice", s.ID)
		}
		seen[s.ID] = true
		if s.V != 1 {
			return mErr("service %q: version %d is not supported", s.ID, s.V)
		}
		if len(s.Reason) > 500 {
			return mErr("service %q: reason too long", s.ID)
		}
	}
	sdkSeen := map[string]bool{}
	for _, id := range m.SDKs {
		if !services.ValidSDK(id) {
			return mErr("sdk %q is not in the SDK catalog", id)
		}
		if sdkSeen[id] {
			return mErr("sdk %q is listed twice", id)
		}
		sdkSeen[id] = true
	}
	if len(m.SDKs) > 0 {
		// every declared service must belong to a listed SDK, so the selection says everything the app uses
		cover := services.SDKServices(m.SDKs)
		for _, s := range m.Services {
			if !cover.Has(s.ID) {
				return mErr("service %q is not part of any listed sdk (add one of: %s)", s.ID, strings.Join(services.SDKsFor(s.ID), ", "))
			}
		}
	}
	if len(m.Network.DeclaredHosts) > 200 {
		return mErr("too many declared hosts")
	}
	if !ratings[m.Age.Rating] {
		return mErr("age.rating %q must be everyone, 13+ or 18+", m.Age.Rating)
	}
	for _, f := range m.Age.ContentFlags {
		if !contentFlag[f] {
			return mErr("unknown content flag %q", f)
		}
	}
	if len(m.Age.ContentFlags) > 0 && m.Age.Rating != "18+" {
		return mErr("content flags force age.rating 18+")
	}
	if err := validateSplash(m.Launcher.Splash); err != nil {
		return err
	}
	if m.Launcher.Style.Default != "" && !styles[m.Launcher.Style.Default] {
		return mErr("launcher.style.default %q is not a built-in style", m.Launcher.Style.Default)
	}
	for _, s := range m.Launcher.Settings {
		if !idRe.MatchString(s.ID) || !settingTyps[s.Type] {
			return mErr("launcher setting %q has a bad id or type", s.ID)
		}
	}
	for _, u := range m.Update.Sources {
		if u.Kind != "redx" && u.Kind != "github" {
			return mErr("update source kind %q must be redx or github", u.Kind)
		}
		if u.Kind == "github" && !strings.Contains(u.Repo, "/") {
			return mErr("github update source needs owner/repo")
		}
	}
	if !hashRe.MatchString(m.Integrity.PayloadRoot) {
		return mErr("integrity.payloadRoot must be sha256:<64 hex>")
	}
	if m.Integrity.PayloadBytes < 0 || m.Integrity.FileCount < 0 {
		return mErr("integrity counts must be >= 0")
	}
	if !hashRe.MatchString(m.Signer.CertFingerprint) {
		return mErr("signer.certFingerprint must be sha256:<64 hex>")
	}
	if _, err := time.Parse(time.RFC3339, m.CreatedAt); err != nil {
		return mErr("createdAt must be RFC 3339")
	}
	return validateData(m)
}

// ServiceIDs returns the declared service ids.
func (m *Manifest) ServiceIDs() []string {
	out := make([]string, len(m.Services))
	for i, s := range m.Services {
		out[i] = s.ID
	}
	return out
}

// Canonical returns the canonical manifest bytes: compact JSON in struct order with no HTML
// escaping and no trailing newline. Nil slices are encoded as [] so a decoded-then-encoded
// manifest is stable.
func (m *Manifest) Canonical() ([]byte, error) {
	c := *m
	c.normalize()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(&c); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (m *Manifest) normalize() {
	if m.Platforms == nil {
		m.Platforms = []Platform{}
	}
	ps := make([]Platform, len(m.Platforms))
	for i, p := range m.Platforms {
		if p.Arch == nil {
			p.Arch = []string{}
		}
		ps[i] = p
	}
	m.Platforms = ps
	if m.Runtime.Languages == nil {
		m.Runtime.Languages = []string{}
	}
	if m.Services == nil {
		m.Services = []Service{}
	}
	if m.Network.DeclaredHosts == nil {
		m.Network.DeclaredHosts = []string{}
	}
	if m.Privacy.TCC == nil {
		m.Privacy.TCC = []string{}
	}
	if m.Privacy.DataCollected == nil {
		m.Privacy.DataCollected = []string{}
	}
	if m.Age.ContentFlags == nil {
		m.Age.ContentFlags = []string{}
	}
	if m.Launcher.Settings == nil {
		m.Launcher.Settings = []Setting{}
	}
	ss := make([]Setting, len(m.Launcher.Settings))
	for i, s := range m.Launcher.Settings {
		if s.Options == nil {
			s.Options = []string{}
		}
		ss[i] = s
	}
	m.Launcher.Settings = ss
	if m.Update.Sources == nil {
		m.Update.Sources = []UpdateSource{}
	}
}

// ParseManifest decodes strictly (unknown keys rejected, a single JSON value, no trailing data),
// validates, and requires the input to be byte-identical to the canonical encoding, so there is
// exactly one valid byte string per manifest (no duplicate keys, no whitespace tricks).
func ParseManifest(b []byte) (*Manifest, error) {
	if len(b) > MaxManifestBytes {
		return nil, mErr("manifest is larger than %d bytes", MaxManifestBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, mErr("%v", err)
	}
	if dec.More() {
		return nil, mErr("trailing data after manifest")
	}
	if _, err := dec.Token(); err == nil {
		return nil, mErr("trailing data after manifest")
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	canon, err := m.Canonical()
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(canon, b) {
		return nil, mErr("manifest is not in canonical form")
	}
	return &m, nil
}

var dbHostRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?$`)

// validateExternalDB checks a database the app connects to itself (no RedX, no storage behind it).
func validateExternalDB(m *Manifest, d *Data, hasSvc func(string) bool) error {
	db := d.Database
	if db.MinRedx != "" || db.Scope != "" || db.Prefix != "" || len(db.Engines) > 0 {
		return mErr("data.database kind %s takes no minRedx, scope, prefix or engines (those are RedX settings)", db.Kind)
	}
	if strings.TrimSpace(db.Reason) == "" {
		return mErr("data.database.reason is required: the person is told why the app keeps data in %s", ExternalDBKinds[db.Kind])
	}
	if d.Storage != nil {
		return mErr("data.storage sits behind a RedX workspace; an external database cannot declare it")
	}
	if hasSvc("data.redx") || hasSvc("data.storage") {
		return mErr("services data.redx and data.storage need data.database.kind redx")
	}
	switch {
	case db.Kind == "sqlite":
		if db.Mode != "" || db.Host != "" {
			return mErr("data.database kind sqlite is a local file: no mode or host")
		}
	case db.Mode == "user":
		if db.Host != "" {
			return mErr("data.database mode user means the person enters their own server: no host")
		}
	case db.Mode == "app":
		h := strings.ToLower(db.Host)
		if h != db.Host || !dbHostRe.MatchString(h) || len(h) > 253 {
			return mErr("data.database.host must be a lower-case host name, optionally with :port")
		}
		name := h
		if i := strings.LastIndexByte(h, ':'); i > 0 {
			name = h[:i]
		}
		listed := false
		for _, dh := range m.Network.DeclaredHosts {
			if strings.EqualFold(dh, h) || strings.EqualFold(dh, name) {
				listed = true
			}
		}
		if !listed {
			return mErr("data.database.host %s must also be in network.declaredHosts", h)
		}
	default:
		return mErr("data.database.mode must be app (the developer's server, with host) or user (the person's own)")
	}
	return validateLinks(m)
}
