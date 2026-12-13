package engine

// Android: detect the toolchain, build an APK/AAB from a project (Gradle, Flutter, Godot, Unity, or a
// plain manifest+sources project that QuickLaunch builds itself with aapt2/javac/d8), sign it with the
// Android key kept in the secret store, verify it, and wrap it as a .rarxai (platform android).
// The keystore and its password never touch disk except as a 0600 temp file during a signing step,
// and are passed to the Android tools through environment variables, never on the command line.

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"rottenapple"
	rq "rottenapple/quicklaunch"
	"rottenapple/rarxai"
	"rottenapple/services"
)

const (
	SecAndroidKeystore = "android.keystore"          // PKCS12, base64
	SecAndroidKSPass   = "android.keystore_password" // store and key password
)

// AndroidOptions are pack choices for Android.
type AndroidOptions struct {
	Format   string `json:"format,omitempty"`   // apk (default) | aab, for project builds
	Engine   string `json:"engine,omitempty"`   // auto | gradle | flutter | godot | unity | direct
	Preset   string `json:"preset,omitempty"`   // Godot export preset (default "Android")
	Unsigned bool   `json:"unsigned,omitempty"` // tests only: skip signing (the store refuses unsigned builds)
}

// AndroidReport is what InspectAndroid found.
type AndroidReport struct {
	Path        string            `json:"path"`
	Kind        string            `json:"kind"`   // project | apk | aab
	Engine      string            `json:"engine"` // gradle | flutter | godot | unity | direct | prebuilt
	Package     string            `json:"package"`
	VersionName string            `json:"versionName"`
	VersionCode int               `json:"versionCode"`
	MinSdk      int               `json:"minSdk"`
	TargetSdk   int               `json:"targetSdk"`
	ABIs        []string          `json:"abis"` // from lib/<abi>/ (empty = no native code: every ABI)
	Toolchain   *AndroidToolchain `json:"toolchain"`
	Findings    []rq.Finding      `json:"findings"`
}

func (r *AndroidReport) add(sev rq.Severity, code, f string, a ...interface{}) {
	r.Findings = append(r.Findings, rq.Finding{Severity: sev, Code: code, Message: fmt.Sprintf(f, a...)})
}
func (r *AndroidReport) OK() bool { return len(r.Errors()) == 0 }
func (r *AndroidReport) Errors() []rq.Finding {
	out := []rq.Finding{}
	for _, f := range r.Findings {
		if f.Severity == rq.SevError {
			out = append(out, f)
		}
	}
	return out
}

// AndroidToolchain is what was found on this computer.
type AndroidToolchain struct {
	SDK        string   `json:"sdk"`
	BuildTools string   `json:"buildTools"` // version dir
	AndroidJar string   `json:"androidJar"`
	Platform   int      `json:"platform"`
	Java       string   `json:"java"`
	Javac      string   `json:"javac"`
	Keytool    string   `json:"keytool"`
	Jarsigner  string   `json:"jarsigner"`
	Gradle     string   `json:"gradle"`
	Flutter    string   `json:"flutter"`
	Godot      string   `json:"godot"`
	Unity      string   `json:"unity"`
	Missing    []string `json:"missing"`
}

func exeName(n string) string {
	if runtime.GOOS == "windows" {
		switch n {
		case "apksigner", "d8", "gradlew", "gradle", "flutter":
			return n + ".bat"
		}
		return n + ".exe"
	}
	return n
}

// Tool returns a build-tools program path.
func (t *AndroidToolchain) Tool(n string) string {
	return filepath.Join(t.BuildTools, exeName(n))
}

// AndroidSDKDirs are the places QuickLaunch looks for the SDK, in order.
func (e *Engine) AndroidSDKDirs() []string {
	var l []string
	for _, v := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if d := os.Getenv(v); d != "" {
			l = append(l, d)
		}
	}
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		l = append(l, filepath.Join(home, "Library", "Android", "sdk"))
	case "windows":
		l = append(l, filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk"))
	default:
		l = append(l, filepath.Join(home, "Android", "Sdk"))
	}
	return append(l, filepath.Join(e.Home, "android-sdk"))
}

func lookAny(names ...string) string {
	for _, n := range names {
		if n == "" {
			continue
		}
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// FindAndroidToolchain looks for the SDK (build-tools, a platform), a JDK and the engines.
func (e *Engine) FindAndroidToolchain() *AndroidToolchain {
	t := &AndroidToolchain{}
	for _, d := range e.AndroidSDKDirs() {
		if st, err := os.Stat(filepath.Join(d, "build-tools")); err == nil && st.IsDir() {
			t.SDK = d
			break
		}
	}
	if t.SDK != "" {
		if bt := newestDir(filepath.Join(t.SDK, "build-tools"), func(n string) bool {
			_, err := os.Stat(filepath.Join(t.SDK, "build-tools", n, exeName("aapt2")))
			return err == nil
		}); bt != "" {
			t.BuildTools = filepath.Join(t.SDK, "build-tools", bt)
		}
		if pl := newestDir(filepath.Join(t.SDK, "platforms"), func(n string) bool {
			_, err := os.Stat(filepath.Join(t.SDK, "platforms", n, "android.jar"))
			return err == nil
		}); pl != "" {
			t.AndroidJar = filepath.Join(t.SDK, "platforms", pl, "android.jar")
			t.Platform, _ = strconv.Atoi(strings.TrimPrefix(pl, "android-"))
		}
	}
	jh := os.Getenv("JAVA_HOME")
	jb := func(n string) string {
		if jh != "" {
			p := filepath.Join(jh, "bin", exeName(n))
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
		return lookAny(n)
	}
	t.Java, t.Javac, t.Keytool, t.Jarsigner = jb("java"), jb("javac"), jb("keytool"), jb("jarsigner")
	t.Gradle = lookAny("gradle")
	t.Flutter = lookAny("flutter")
	t.Godot = lookAny(os.Getenv("GODOT"), "godot", "godot4")
	t.Unity = lookAny(os.Getenv("UNITY_PATH"), "Unity", "unity-editor")
	if t.SDK == "" {
		t.Missing = append(t.Missing, "Android SDK (set ANDROID_HOME, or run `quicklaunch android setup --accept-licenses`)")
	} else {
		if t.BuildTools == "" {
			t.Missing = append(t.Missing, "Android build-tools (sdkmanager \"build-tools;35.0.0\")")
		}
		if t.AndroidJar == "" {
			t.Missing = append(t.Missing, "an Android platform (sdkmanager \"platforms;android-35\")")
		}
	}
	if t.Java == "" || t.Keytool == "" {
		t.Missing = append(t.Missing, "a Java JDK 17+ (java, keytool, jarsigner; set JAVA_HOME)")
	}
	return t
}

func newestDir(dir string, ok func(string) bool) string {
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if e.IsDir() && ok(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return verLess(names[i], names[j]) })
	if len(names) == 0 {
		return ""
	}
	return names[len(names)-1]
}

func verLess(a, b string) bool {
	num := func(s string) []int {
		var out []int
		for _, p := range regexp.MustCompile(`\d+`).FindAllString(s, -1) {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	x, y := num(a), num(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isAndroidProject(p string) bool {
	return exists(filepath.Join(p, "AndroidManifest.xml")) ||
		exists(filepath.Join(p, "app", "src", "main", "AndroidManifest.xml")) ||
		(exists(filepath.Join(p, "project.godot")) && exists(filepath.Join(p, "export_presets.cfg")) && grepFile(filepath.Join(p, "export_presets.cfg"), `platform="Android"`)) ||
		(exists(filepath.Join(p, "pubspec.yaml")) && exists(filepath.Join(p, "android"))) ||
		(exists(filepath.Join(p, "ProjectSettings", "ProjectVersion.txt")) && os.Getenv("QUICKLAUNCH_UNITY_TARGET") == "android")
}

func isIOSProject(p string) bool {
	ents, _ := os.ReadDir(p)
	for _, e := range ents {
		if x := filepath.Ext(e.Name()); x == ".xcodeproj" || x == ".xcworkspace" {
			return true
		}
	}
	return false
}

func grepFile(p, s string) bool {
	b, err := os.ReadFile(p)
	return err == nil && bytes.Contains(b, []byte(s))
}

type androidManifestXML struct {
	Package     string `xml:"package,attr"`
	VersionCode string `xml:"http://schemas.android.com/apk/res/android versionCode,attr"`
	VersionName string `xml:"http://schemas.android.com/apk/res/android versionName,attr"`
	UsesSdk     struct {
		Min    string `xml:"http://schemas.android.com/apk/res/android minSdkVersion,attr"`
		Target string `xml:"http://schemas.android.com/apk/res/android targetSdkVersion,attr"`
	} `xml:"uses-sdk"`
}

var (
	reAppID   = regexp.MustCompile(`(?m)^\s*(?:applicationId|namespace)\s*=?\s*["']([\w.]+)["']`)
	reVCode   = regexp.MustCompile(`(?m)^\s*versionCode\s*=?\s*(\d+)`)
	reVName   = regexp.MustCompile(`(?m)^\s*versionName\s*=?\s*["']([^"']+)["']`)
	reMinSdk  = regexp.MustCompile(`(?m)^\s*minSdk(?:Version)?\s*=?\s*(\d+)`)
	reTgtSdk  = regexp.MustCompile(`(?m)^\s*targetSdk(?:Version)?\s*=?\s*(\d+)`)
	reGodotID = regexp.MustCompile(`(?m)^package/unique_name="([^"]+)"`)
	reGodotVN = regexp.MustCompile(`(?m)^version/name="([^"]+)"`)
	reGodotVC = regexp.MustCompile(`(?m)^version/code=(\d+)`)
)

// InspectAndroid reads an Android project or package without building it.
func InspectAndroid(p string) (*AndroidReport, error) {
	return defaultEngineForInspect.inspectAndroid(p)
}

// defaultEngineForInspect lets InspectAndroid find a toolchain without an engine (uses env/defaults).
var defaultEngineForInspect = &Engine{}

func (e *Engine) inspectAndroid(p string) (*AndroidReport, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return nil, err
	}
	r := &AndroidReport{Path: abs, Findings: []rq.Finding{}, ABIs: []string{}, Toolchain: e.FindAndroidToolchain()}
	switch strings.ToLower(filepath.Ext(abs)) {
	case ".apk":
		r.Kind, r.Engine = "apk", "prebuilt"
		if err := r.readAPK(abs); err != nil {
			r.add(rq.SevError, "bad_apk", "%v", err)
		}
		return r, nil
	case ".aab":
		r.Kind, r.Engine = "aab", "prebuilt"
		r.ABIs = zipABIs(abs, "base/lib/")
		r.add(rq.SevWarn, "aab_metadata", "an .aab's manifest is protobuf; give --app-id, --version and --build")
		return r, nil
	}
	r.Kind = "project"
	switch {
	case exists(filepath.Join(abs, "project.godot")):
		r.Engine = "godot"
		b, _ := os.ReadFile(filepath.Join(abs, "export_presets.cfg"))
		r.Package, r.VersionName = sub(reGodotID, b), sub(reGodotVN, b)
		r.VersionCode, _ = strconv.Atoi(sub(reGodotVC, b))
		if r.Toolchain.Godot == "" {
			r.add(rq.SevError, "no_godot", "Godot is not installed (set GODOT to the editor binary); Android export templates are needed too")
		}
	case exists(filepath.Join(abs, "pubspec.yaml")):
		r.Engine = "flutter"
		r.readGradle(filepath.Join(abs, "android", "app"))
		if r.Toolchain.Flutter == "" {
			r.add(rq.SevError, "no_flutter", "Flutter is not installed")
		}
	case exists(filepath.Join(abs, "ProjectSettings", "ProjectVersion.txt")):
		r.Engine = "unity"
		if r.Toolchain.Unity == "" {
			r.add(rq.SevError, "no_unity", "the Unity editor was not found (set UNITY_PATH); the project also needs a build method (UNITY_BUILD_METHOD)")
		}
	case exists(filepath.Join(abs, "app", "src", "main", "AndroidManifest.xml")):
		r.Engine = "gradle"
		r.readGradle(filepath.Join(abs, "app"))
		if !exists(filepath.Join(abs, exeName("gradlew"))) && r.Toolchain.Gradle == "" {
			r.add(rq.SevError, "no_gradle", "no gradlew in the project and no gradle on PATH")
		}
	case exists(filepath.Join(abs, "AndroidManifest.xml")):
		r.Engine = "direct"
		b, _ := os.ReadFile(filepath.Join(abs, "AndroidManifest.xml"))
		var m androidManifestXML
		if err := xml.Unmarshal(b, &m); err != nil {
			r.add(rq.SevError, "bad_manifest", "AndroidManifest.xml: %v", err)
		}
		r.Package, r.VersionName = m.Package, m.VersionName
		r.VersionCode, _ = strconv.Atoi(m.VersionCode)
		r.MinSdk, _ = strconv.Atoi(m.UsesSdk.Min)
		r.TargetSdk, _ = strconv.Atoi(m.UsesSdk.Target)
		if exists(filepath.Join(abs, "jniLibs")) {
			ents, _ := os.ReadDir(filepath.Join(abs, "jniLibs"))
			for _, en := range ents {
				r.ABIs = append(r.ABIs, en.Name())
			}
		}
	default:
		return nil, fmt.Errorf("%s is not an Android project QuickLaunch knows", p)
	}
	for _, m := range r.Toolchain.Missing {
		if r.Engine == "direct" || r.Engine == "gradle" || strings.Contains(m, "JDK") {
			r.add(rq.SevError, "toolchain", "missing: %s", m)
		}
	}
	if r.Package == "" && r.Engine != "unity" {
		r.add(rq.SevError, "no_package", "could not read the application id (package name)")
	}
	return r, nil
}

func sub(re *regexp.Regexp, b []byte) string {
	m := re.FindSubmatch(b)
	if m == nil {
		return ""
	}
	return string(m[1])
}

func (r *AndroidReport) readGradle(dir string) {
	var b []byte
	for _, n := range []string{"build.gradle.kts", "build.gradle"} {
		if x, err := os.ReadFile(filepath.Join(dir, n)); err == nil {
			b = x
			break
		}
	}
	r.Package, r.VersionName = sub(reAppID, b), sub(reVName, b)
	r.VersionCode, _ = strconv.Atoi(sub(reVCode, b))
	r.MinSdk, _ = strconv.Atoi(sub(reMinSdk, b))
	r.TargetSdk, _ = strconv.Atoi(sub(reTgtSdk, b))
}

var reBadging = map[string]*regexp.Regexp{
	"pkg": regexp.MustCompile(`package: name='([^']+)'`), "vc": regexp.MustCompile(`versionCode='(\d+)'`),
	"vn": regexp.MustCompile(`versionName='([^']*)'`), "min": regexp.MustCompile(`(?m)^(?:sdkVersion|minSdkVersion):'(\d+)'`),
	"tgt": regexp.MustCompile(`(?m)^targetSdkVersion:'(\d+)'`),
}

func (r *AndroidReport) readAPK(p string) error {
	r.ABIs = zipABIs(p, "lib/")
	if r.Toolchain.BuildTools == "" {
		return errors.New("reading an APK needs the Android build-tools (aapt2)")
	}
	out, err := exec.Command(r.Toolchain.Tool("aapt2"), "dump", "badging", p).CombinedOutput()
	if err != nil {
		return fmt.Errorf("aapt2 could not read it: %s", firstLine(out))
	}
	f := func(k string) string { return sub(reBadging[k], out) }
	r.Package, r.VersionName = f("pkg"), f("vn")
	r.VersionCode, _ = strconv.Atoi(f("vc"))
	r.MinSdk, _ = strconv.Atoi(f("min"))
	r.TargetSdk, _ = strconv.Atoi(f("tgt"))
	return nil
}

func zipABIs(p, prefix string) []string {
	z, err := zip.OpenReader(p)
	if err != nil {
		return []string{}
	}
	defer z.Close()
	seen := map[string]bool{}
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, prefix) {
			if parts := strings.Split(strings.TrimPrefix(f.Name, prefix), "/"); len(parts) > 1 && parts[0] != "" {
				seen[parts[0]] = true
			}
		}
	}
	out := []string{}
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func firstLine(b []byte) string {
	s := strings.TrimSpace(string(b))
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	return s
}

// ---- keystore (in the secret store) ----

// AndroidKeyInfo is the public part of the Android signing key.
type AndroidKeyInfo struct {
	Alias      string `json:"alias"`
	CertSHA256 string `json:"certSha256"`
	Subject    string `json:"subject"`
}

// AndroidKey reports the stored key (no secret parts), or an error if there is none.
func (e *Engine) AndroidKey() (*AndroidKeyInfo, error) {
	c := e.Config()
	if c.Android.KeyAlias == "" {
		return nil, errors.New("no Android signing key yet: `quicklaunch android key create` or `quicklaunch android key import FILE`")
	}
	if _, err := e.Secrets.Get(SecAndroidKeystore); err != nil {
		return nil, errors.New("the Android keystore is missing from the secret store; import it again")
	}
	return &AndroidKeyInfo{Alias: c.Android.KeyAlias, CertSHA256: c.Android.CertSHA256, Subject: c.Android.Subject}, nil
}

// withKeystore writes the keystore to a 0600 temp file for one signing step and removes it after.
func (e *Engine) withKeystore(fn func(path, passEnv string, env []string) error) error {
	ks, err := e.Secrets.Get(SecAndroidKeystore)
	if err != nil {
		return errors.New("no Android signing key in the secret store (`quicklaunch android key create`)")
	}
	pass, err := e.Secrets.Get(SecAndroidKSPass)
	if err != nil {
		return errors.New("the Android keystore password is missing from the secret store")
	}
	raw, err := base64.StdEncoding.DecodeString(string(ks))
	wipe(ks)
	if err != nil {
		return errors.New("the stored Android keystore is damaged")
	}
	dir, err := os.MkdirTemp("", "ql-ks-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "ks.p12")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		return err
	}
	wipe(raw)
	defer shredFile(p)
	// the password goes to the child process through its environment only (never argv, never ours)
	env := []string{"QL_ANDROID_KS_PASS=" + string(pass)}
	wipe(pass)
	return fn(p, "QL_ANDROID_KS_PASS", env)
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func shredFile(p string) {
	if fi, err := os.Stat(p); err == nil {
		if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
			z := make([]byte, fi.Size())
			rand.Read(z)
			f.Write(z)
			f.Sync()
			f.Close()
		}
	}
	os.Remove(p)
}

func randPass() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// CreateAndroidKey makes a new RSA-4096 key (valid ~27 years, as Google Play expects) in a PKCS12
// keystore and stores keystore and a random password in the secret store.
func (e *Engine) CreateAndroidKey(alias, dname string) (*AndroidKeyInfo, error) {
	if c := e.Config(); c.Android.KeyAlias != "" {
		return nil, errors.New("an Android signing key already exists; apps signed with it can only be updated with the same key (delete it deliberately with `quicklaunch secrets delete android.keystore` first)")
	}
	tc := e.FindAndroidToolchain()
	if tc.Keytool == "" {
		return nil, errors.New("keytool (from a Java JDK) is needed to make an Android key")
	}
	if alias == "" {
		alias = "quicklaunch"
	}
	if dname == "" {
		dname = "CN=QuickLaunch developer"
	}
	dir, err := os.MkdirTemp("", "ql-ks-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	p := filepath.Join(dir, "ks.p12")
	pass := randPass()
	cmd := exec.Command(tc.Keytool, "-genkeypair", "-keystore", p, "-storetype", "PKCS12", "-alias", alias, "-keyalg", "RSA", "-keysize", "4096",
		"-validity", "10000", "-dname", dname, "-storepass:env", "QL_KS_NEW", "-keypass:env", "QL_KS_NEW")
	cmd.Env = append(os.Environ(), "QL_KS_NEW="+pass)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("keytool: %s", firstLine(out))
	}
	defer shredFile(p)
	return e.storeAndroidKeystore(p, alias, pass)
}

// ImportAndroidKey stores an existing PKCS12/JKS keystore (password from the caller, never echoed).
func (e *Engine) ImportAndroidKey(file, alias, pass string) (*AndroidKeyInfo, error) {
	tc := e.FindAndroidToolchain()
	if tc.Keytool == "" {
		return nil, errors.New("keytool (from a Java JDK) is needed to read the keystore")
	}
	dir, err := os.MkdirTemp("", "ql-ks-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	// normalise to PKCS12 with one password for store and key
	p := filepath.Join(dir, "ks.p12")
	cmd := exec.Command(tc.Keytool, "-importkeystore", "-srckeystore", file, "-destkeystore", p, "-deststoretype", "PKCS12", "-srcalias", alias, "-destalias", alias,
		"-srcstorepass:env", "QL_KS_SRC", "-srckeypass:env", "QL_KS_SRC", "-deststorepass:env", "QL_KS_SRC", "-destkeypass:env", "QL_KS_SRC", "-noprompt")
	cmd.Env = append(os.Environ(), "QL_KS_SRC="+pass)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("keytool could not read the keystore: %s", firstLine(out))
	}
	defer shredFile(p)
	return e.storeAndroidKeystore(p, alias, pass)
}

var reSHA256 = regexp.MustCompile(`SHA256:\s*([0-9A-F:]{95})`)
var reOwner = regexp.MustCompile(`(?m)^Owner:\s*(.+)$`)

func (e *Engine) storeAndroidKeystore(p, alias, pass string) (*AndroidKeyInfo, error) {
	tc := e.FindAndroidToolchain()
	cmd := exec.Command(tc.Keytool, "-list", "-v", "-keystore", p, "-storetype", "PKCS12", "-alias", alias, "-storepass:env", "QL_KS_L")
	cmd.Env = append(os.Environ(), "QL_KS_L="+pass)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("keytool: %s", firstLine(out))
	}
	info := &AndroidKeyInfo{Alias: alias, CertSHA256: strings.ToLower(strings.ReplaceAll(sub(reSHA256, out), ":", "")), Subject: strings.TrimSpace(sub(reOwner, out))}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	if err := e.setSecret(SecAndroidKeystore, base64.StdEncoding.EncodeToString(raw), "Android signing"); err != nil {
		return nil, err
	}
	wipe(raw)
	if err := e.setSecret(SecAndroidKSPass, pass, "Android signing"); err != nil {
		return nil, err
	}
	err = e.Update(func(c *Config) {
		c.Android.KeyAlias, c.Android.CertSHA256, c.Android.Subject = alias, info.CertSHA256, info.Subject
	})
	return info, err
}

// ---- build, sign, verify ----

// AndroidBuild is a built and signed Android app.
type AndroidBuild struct {
	Artifact   string `json:"artifact"`
	Format     string `json:"format"` // apk | aab
	Signed     bool   `json:"signed"`
	CertSHA256 string `json:"certSha256,omitempty"`
	Schemes    string `json:"schemes,omitempty"` // e.g. "v2,v3"
	Log        string `json:"-"`
}

func run(dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s failed: %s", filepath.Base(name), lastLines(out, 6))
	}
	return string(out), nil
}

func lastLines(b []byte, n int) string {
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " | ")
}

// BuildAndroid builds (for a project), signs and verifies; the result is in work.
func (e *Engine) BuildAndroid(r *AndroidReport, o AndroidOptions, work string) (*AndroidBuild, error) {
	tc := r.Toolchain
	env := []string{}
	if tc.SDK != "" {
		env = append(env, "ANDROID_HOME="+tc.SDK, "ANDROID_SDK_ROOT="+tc.SDK)
	}
	format := "apk"
	if o.Format == "aab" || r.Kind == "aab" {
		format = "aab"
	}
	var unsigned string
	var err error
	switch r.Engine {
	case "prebuilt":
		unsigned = r.Path
	case "direct":
		unsigned, err = e.buildDirect(r, work)
	case "gradle":
		task := "assembleRelease"
		if format == "aab" {
			task = "bundleRelease"
		}
		g := filepath.Join(r.Path, exeName("gradlew"))
		if !exists(g) {
			g = tc.Gradle
		}
		if _, err = run(r.Path, env, g, "--no-daemon", "-q", task); err == nil {
			unsigned, err = findOutput(filepath.Join(r.Path, "app", "build", "outputs"), "."+format)
		}
	case "flutter":
		args := []string{"build", "apk", "--release"}
		if format == "aab" {
			args[1] = "appbundle"
		}
		if _, err = run(r.Path, env, tc.Flutter, args...); err == nil {
			unsigned, err = findOutput(filepath.Join(r.Path, "build", "app", "outputs"), "."+format)
		}
	case "godot":
		preset := o.Preset
		if preset == "" {
			preset = "Android"
		}
		unsigned = filepath.Join(work, "godot-export."+format)
		_, err = run(r.Path, env, tc.Godot, "--headless", "--export-release", preset, unsigned)
	case "unity":
		m := os.Getenv("UNITY_BUILD_METHOD")
		if m == "" {
			return nil, errors.New("Unity needs a build script: set UNITY_BUILD_METHOD (e.g. BuildScript.Android) that writes the APK to QUICKLAUNCH_OUT")
		}
		unsigned = filepath.Join(work, "unity."+format)
		_, err = run(r.Path, append(env, "QUICKLAUNCH_OUT="+unsigned), tc.Unity, "-batchmode", "-quit", "-nographics", "-projectPath", r.Path, "-buildTarget", "Android", "-executeMethod", m)
	default:
		return nil, fmt.Errorf("unknown Android engine %q", r.Engine)
	}
	if err != nil {
		return nil, err
	}
	b := &AndroidBuild{Format: format}
	out := filepath.Join(work, r.Package+"."+format)
	if o.Unsigned {
		return b, copyFileMode(unsigned, out, 0o644)
	}
	if format == "aab" {
		if err := copyFileMode(unsigned, out, 0o644); err != nil {
			return nil, err
		}
		if err := e.withKeystore(func(ks, passEnv string, kenv []string) error {
			_, err := run("", kenv, tc.Jarsigner, "-keystore", ks, "-storetype", "PKCS12", "-storepass:env", passEnv, "-keypass:env", passEnv, "-sigalg", "SHA256withRSA", "-digestalg", "SHA-256", out, e.Config().Android.KeyAlias)
			return err
		}); err != nil {
			return nil, err
		}
		v, err := run("", nil, tc.Jarsigner, "-verify", "-strict", out)
		if err != nil || !strings.Contains(v, "jar verified") {
			return nil, fmt.Errorf("the signed bundle does not verify: %s", lastLines([]byte(v), 3))
		}
		b.Artifact, b.Signed, b.Schemes, b.CertSHA256 = out, true, "jar", e.Config().Android.CertSHA256
		return b, nil
	}
	aligned := filepath.Join(work, "aligned.apk")
	if _, err := run("", nil, tc.Tool("zipalign"), "-f", "-p", "4", unsigned, aligned); err != nil {
		return nil, err
	}
	if err := e.withKeystore(func(ks, passEnv string, kenv []string) error {
		_, err := run("", kenv, tc.Tool("apksigner"), "sign", "--ks", ks, "--ks-type", "PKCS12", "--ks-key-alias", e.Config().Android.KeyAlias,
			"--ks-pass", "env:"+passEnv, "--key-pass", "env:"+passEnv, "--out", out, aligned)
		return err
	}); err != nil {
		return nil, err
	}
	os.Remove(out + ".idsig")
	info, err := VerifyAPK(tc, out)
	if err != nil {
		return nil, err
	}
	b.Artifact, b.Signed, b.CertSHA256, b.Schemes = out, true, info.CertSHA256, strings.Join(info.Schemes, ",")
	if want := e.Config().Android.CertSHA256; want != "" && want != b.CertSHA256 {
		return nil, fmt.Errorf("the APK is signed by %s, not by the stored key %s", b.CertSHA256, want)
	}
	return b, nil
}

// APKSignature is what apksigner verify reported.
type APKSignature struct {
	CertSHA256 string   `json:"certSha256"`
	Schemes    []string `json:"schemes"`
}

var reScheme = regexp.MustCompile(`Verified using (v\d(?:\.\d)?) scheme[^:]*: true`)
var reSignerSHA = regexp.MustCompile(`Signer #1 certificate SHA-256 digest: ([0-9a-f]{64})`)

// VerifyAPK runs apksigner verify.
func VerifyAPK(tc *AndroidToolchain, apk string) (*APKSignature, error) {
	out, err := run("", nil, tc.Tool("apksigner"), "verify", "--verbose", "--print-certs", apk)
	if err != nil {
		return nil, fmt.Errorf("apksigner verify: %v", err)
	}
	s := &APKSignature{CertSHA256: sub(reSignerSHA, []byte(out))}
	for _, m := range reScheme.FindAllStringSubmatch(out, -1) {
		s.Schemes = append(s.Schemes, m[1])
	}
	if s.CertSHA256 == "" || len(s.Schemes) == 0 {
		return nil, fmt.Errorf("apksigner did not confirm a signature: %s", lastLines([]byte(out), 4))
	}
	return s, nil
}

func findOutput(dir, ext string) (string, error) {
	var best string
	var bestT int64
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.HasSuffix(p, ext) && strings.Contains(p, "release") && fi.ModTime().UnixNano() > bestT {
			best, bestT = p, fi.ModTime().UnixNano()
		}
		return nil
	})
	if best == "" {
		return "", fmt.Errorf("the build finished but no release %s was found under %s", ext, dir)
	}
	return best, nil
}

func copyFileMode(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// buildDirect builds a plain project (AndroidManifest.xml, res/, src/**/*.java, assets/, jniLibs/)
// with the SDK's own tools: aapt2 compile+link, javac, d8. No Gradle needed.
func (e *Engine) buildDirect(r *AndroidReport, work string) (string, error) {
	tc := r.Toolchain
	if tc.Javac == "" {
		return "", errors.New("javac (a Java JDK) is needed")
	}
	minSdk := r.MinSdk
	if minSdk == 0 {
		minSdk = 24
	}
	tgt := r.TargetSdk
	if tgt == 0 {
		tgt = tc.Platform
	}
	var flats []string
	if exists(filepath.Join(r.Path, "res")) {
		z := filepath.Join(work, "res.zip")
		if _, err := run("", nil, tc.Tool("aapt2"), "compile", "--dir", filepath.Join(r.Path, "res"), "-o", z); err != nil {
			return "", err
		}
		flats = append(flats, z)
	}
	gen := filepath.Join(work, "gen")
	os.MkdirAll(gen, 0o755)
	base := filepath.Join(work, "base.apk")
	args := []string{"link", "-o", base, "-I", tc.AndroidJar, "--manifest", filepath.Join(r.Path, "AndroidManifest.xml"), "--java", gen,
		"--min-sdk-version", strconv.Itoa(minSdk), "--target-sdk-version", strconv.Itoa(tgt)}
	if r.VersionCode > 0 {
		args = append(args, "--version-code", strconv.Itoa(r.VersionCode))
	}
	if r.VersionName != "" {
		args = append(args, "--version-name", r.VersionName)
	}
	if exists(filepath.Join(r.Path, "assets")) {
		args = append(args, "-A", filepath.Join(r.Path, "assets"))
	}
	if _, err := run("", nil, tc.Tool("aapt2"), append(args, flats...)...); err != nil {
		return "", err
	}
	var srcs []string
	for _, d := range []string{filepath.Join(r.Path, "src"), gen} {
		filepath.Walk(d, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && strings.HasSuffix(p, ".java") {
				srcs = append(srcs, p)
			}
			return nil
		})
	}
	if len(srcs) > 0 {
		classes := filepath.Join(work, "classes")
		os.MkdirAll(classes, 0o755)
		if _, err := run("", nil, tc.Javac, append([]string{"--release", "11", "-classpath", tc.AndroidJar, "-d", classes, "-nowarn"}, srcs...)...); err != nil {
			return "", err
		}
		var cls []string
		filepath.Walk(classes, func(p string, fi os.FileInfo, err error) error {
			if err == nil && strings.HasSuffix(p, ".class") {
				cls = append(cls, p)
			}
			return nil
		})
		dex := filepath.Join(work, "dex")
		os.MkdirAll(dex, 0o755)
		if _, err := run("", nil, tc.Tool("d8"), append([]string{"--release", "--lib", tc.AndroidJar, "--min-api", strconv.Itoa(minSdk), "--output", dex}, cls...)...); err != nil {
			return "", err
		}
		if err := addToZip(base, map[string]string{"classes.dex": filepath.Join(dex, "classes.dex")}, filepath.Join(r.Path, "jniLibs")); err != nil {
			return "", err
		}
	}
	return base, nil
}

// addToZip appends files (and jniLibs/<abi>/*.so as lib/<abi>/*.so, stored uncompressed) to an APK.
func addToZip(apk string, files map[string]string, jni string) error {
	in, err := zip.OpenReader(apk)
	if err != nil {
		return err
	}
	tmp := apk + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		in.Close()
		return err
	}
	w := zip.NewWriter(f)
	for _, zf := range in.File {
		if err := w.Copy(zf); err != nil {
			in.Close()
			f.Close()
			return err
		}
	}
	in.Close()
	add := func(name, p string, method uint16) error {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		hw, err := w.CreateHeader(&zip.FileHeader{Name: name, Method: method})
		if err != nil {
			return err
		}
		_, err = hw.Write(b)
		return err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := add(n, files[n], zip.Deflate); err != nil {
			return err
		}
	}
	if exists(jni) {
		filepath.Walk(jni, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && strings.HasSuffix(p, ".so") {
				rel, _ := filepath.Rel(jni, p)
				err = add("lib/"+filepath.ToSlash(rel), p, zip.Store)
			}
			return err
		})
	}
	if err := w.Close(); err != nil {
		f.Close()
		return err
	}
	f.Close()
	return os.Rename(tmp, apk)
}

// androidVersion maps an API level to the Android version the store's minOS field expects.
func androidVersion(api int) string {
	m := map[int]string{21: "5.0", 22: "5.1", 23: "6.0", 24: "7.0", 25: "7.1", 26: "8.0", 27: "8.1", 28: "9.0", 29: "10.0", 30: "11.0", 31: "12.0", 32: "12.1", 33: "13.0", 34: "14.0", 35: "15.0", 36: "16.0"}
	if v, ok := m[api]; ok {
		return v
	}
	if api > 36 {
		return strconv.Itoa(api-20) + ".0"
	}
	return "5.0"
}

var abiToArch = map[string]string{"arm64-v8a": "arm64", "x86_64": "x86_64", "armeabi-v7a": "armeabi-v7a", "x86": "x86"}

// androidManifest builds and signs the app, stages Payload/<package>/<package>.apk and returns the manifest.
func (e *Engine) androidManifest(r *AndroidReport, req PackRequest, team string, t Target) (rarxai.Manifest, string, string, string, []string, func(), error) {
	fail := func(err error) (rarxai.Manifest, string, string, string, []string, func(), error) {
		return rarxai.Manifest{}, "", "", "", nil, nil, err
	}
	if req.AppID != "" {
		r.Package = req.AppID
	}
	if r.Package == "" {
		return fail(errors.New("no application id: give --app-id"))
	}
	if !req.Android.Unsigned {
		if _, err := e.AndroidKey(); err != nil {
			return fail(err)
		}
	}
	for _, s := range req.Services {
		if !services.Valid(s) {
			return fail(fmt.Errorf("unknown service %q", s))
		}
	}
	work, err := os.MkdirTemp("", "ql-android-")
	if err != nil {
		return fail(err)
	}
	cleanup := func() { os.RemoveAll(work) }
	b, err := e.BuildAndroid(r, req.Android, work)
	if err != nil {
		cleanup()
		return fail(err)
	}
	// keep the signed app next to the other builds (it is useful on its own)
	ver := firstOf(req.Version, r.VersionName, "0.0.0")
	code := req.Build
	if code == 0 {
		code = r.VersionCode
	}
	keep := filepath.Join(e.Home, "builds", fmt.Sprintf("%s-%s-%d.%s", r.Package, ver, code, b.Format))
	os.MkdirAll(filepath.Dir(keep), 0o700)
	if err := copyFileMode(filepath.Join(work, r.Package+"."+b.Format), keep, 0o644); err != nil {
		cleanup()
		return fail(err)
	}
	stage := filepath.Join(work, "stage", r.Package)
	os.MkdirAll(stage, 0o755)
	if err := copyFileMode(keep, filepath.Join(stage, r.Package+"."+b.Format), 0o644); err != nil {
		cleanup()
		return fail(err)
	}
	var archs []string
	if t.Arch != "" {
		archs = []string{t.Arch}
	} else if len(r.ABIs) == 0 {
		archs = []string{"arm64", "x86_64"} // no native code: runs on any ABI
	} else {
		for _, a := range r.ABIs {
			if x := abiToArch[a]; x != "" {
				archs = append(archs, x)
			}
		}
	}
	if t.Arch != "" && len(r.ABIs) > 0 {
		ok := false
		for _, a := range r.ABIs {
			ok = ok || abiToArch[a] == t.Arch
		}
		if !ok {
			cleanup()
			return fail(fmt.Errorf("--target %s, but the app's native code is for %s", t, strings.Join(r.ABIs, ", ")))
		}
	}
	kind := "java"
	if r.Engine == "godot" || r.Engine == "unity" || r.Engine == "flutter" {
		kind = "other"
	}
	minSdk := r.MinSdk
	if minSdk == 0 {
		minSdk = 24
	}
	prefix := "Payload/" + r.Package
	m := rarxai.Manifest{
		Format: rarxai.FormatVersion, AppID: strings.ToLower(r.Package), Name: firstOf(req.Name, r.Package), Version: ver, Build: code,
		Channel: firstOf(req.Channel, "production"), Team: team,
		Platforms: []rarxai.Platform{{OS: "android", Arch: archs, MinOS: androidVersion(minSdk)}},
		Entry:     rarxai.EntryPoint{Type: "app-bundle", Path: prefix, BundleID: r.Package},
		Runtime:   rarxai.Runtime{Kind: kind, Languages: []string{}, Bundled: true},
		Hardware:  rarxai.Hardware{MinRAMMB: 1024, MinDiskMB: 100, GPU: "none", Source: "guessed"},
		Age:       rarxai.Age{Rating: firstOf(req.Rating, "everyone"), ContentFlags: req.Flags},
		Launcher:  rarxai.Launcher{Splash: rarxai.Splash{Mode: "default"}, Style: rarxai.Style{Default: "poison", UserPick: true}},
		Update:    rarxai.Update{Sources: []rarxai.UpdateSource{{Kind: "redx"}}, MinLauncher: rottenapple.Version()},
	}
	for _, s := range req.Services {
		m.Services = append(m.Services, rarxai.Service{ID: s, V: 1})
	}
	if len(req.Flags) > 0 {
		m.Age.Rating = "18+"
	}
	warns := []string{fmt.Sprintf("Android %s signed (%s, certificate SHA-256 %s): %s", b.Format, b.Schemes, short(b.CertSHA256), keep)}
	if req.Android.Unsigned {
		warns = []string{"UNSIGNED Android build (test option): " + keep}
	}
	return m, prefix, filepath.Join(work, "stage", r.Package), keep, warns, cleanup, nil
}

func short(h string) string {
	if len(h) > 16 {
		return h[:16] + "…"
	}
	return h
}

// sha256File is used by tests and the CLI.
func sha256File(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
