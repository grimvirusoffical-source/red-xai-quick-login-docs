package scan

import (
	"bytes"
	"context"
	"math"
	"path"
	"regexp"
	"strings"
)

// StaticScanner is the static string and heuristic scanner: byte-pattern rules over each file and
// an entropy check on script-like files. See the package comment: rules of thumb, not antivirus.
type StaticScanner struct{}

func (StaticScanner) Name() string { return "static" }

type rule struct {
	code string
	sev  Severity
	msg  string
	lit  []string       // any of these byte strings
	re   *regexp.Regexp // or this expression
}

// The EICAR test string is the standard harmless antivirus test signature. It is built from parts
// so this source file is not itself flagged by antivirus products.
var eicar = []byte(`X5O!P%@AP[4\PZX54(P^)7CC)7}$` + `EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`)

var rules = []rule{
	{code: "static.mining.pool", sev: High, msg: "contains a cryptocurrency mining pool URL (stratum)", lit: []string{"stratum+tcp://", "stratum+ssl://", "stratum2+tcp://"}},
	{code: "static.mining.miner", sev: Medium, msg: "mentions a known miner program", lit: []string{"xmrig", "cpuminer", "minerd "}},
	{code: "static.inject.dyld", sev: Medium, msg: "refers to DYLD_INSERT_LIBRARIES (library injection)", lit: []string{"DYLD_INSERT_LIBRARIES"}},
	{code: "static.shell.pipe", sev: Medium, msg: "downloads and pipes into a shell (curl|sh, wget|sh)",
		re: regexp.MustCompile(`(?:curl|wget)[^\n|;]{0,200}\|\s*(?:sudo\s+)?(?:ba|z|k)?sh\b`)},
	{code: "static.persist.launchd", sev: Medium, msg: "installs or loads launch agents/daemons (persistence)",
		re: regexp.MustCompile(`(?:Library/Launch(?:Agents|Daemons)/|launchctl\s+(?:load|bootstrap|submit))`)},
	{code: "static.priv.escalate", sev: Medium, msg: "asks for administrator rights programmatically", lit: []string{"AuthorizationExecuteWithPrivileges", "sudo -S"}},
	{code: "static.input.eventtap", sev: Medium, msg: "can observe keyboard or mouse input system-wide (CGEventTap)", lit: []string{"CGEventTapCreate"}},
	{code: "static.keychain.dump", sev: Medium, msg: "reads or dumps the keychain from the command line", lit: []string{"dump-keychain", "find-generic-password", "find-internet-password"}},
	{code: "static.browser.profile", sev: Medium, msg: "refers to browser profile or cookie stores",
		re: regexp.MustCompile(`(?:Application Support/(?:Google/Chrome|Firefox|BraveSoftware|Microsoft Edge)|Cookies\.binarycookies|Login Data)`)},
	{code: "static.quarantine.strip", sev: Medium, msg: "removes the macOS quarantine flag or tells users to", lit: []string{"com.apple.quarantine"}},
	{code: "static.wallet.files", sev: Medium, msg: "refers to cryptocurrency wallet files", lit: []string{"wallet.dat", "keystore/UTC--"}},
	{code: "static.exec.osascript", sev: Low, msg: "runs AppleScript with osascript", lit: []string{"osascript"}},
	// Bypass attempts (docs/SDK_LEVELS.md §3 layer 1): High, so the verdict blocks and review rejects.
	{code: "static.bypass.launcher_data", sev: High, msg: "refers to the launcher's private data (its directory, keystore entries or status files); apps talk to the launcher only through RA_SERVICE_SOCKET",
		lit: []string{"RottenAppleLauncher/", `RottenAppleLauncher\`, "connect-key-", "connect-verifier-"}},
	{code: "static.bypass.launcher_binary", sev: High, msg: "refers to the launcher's own executable (patching or hooking the launcher)",
		lit: []string{"Contents/MacOS/ra-launcher", "ra-launcher.exe"}},
	{code: "static.bypass.debug_attach", sev: High, msg: "attaches to other processes (task_for_pid / ptrace attach); not allowed in store apps",
		lit: []string{"task_for_pid", "PT_ATTACHEXC", "PTRACE_ATTACH", "PTRACE_SEIZE"}},
	{code: "static.secret.embedded_key", sev: High, msg: "contains a Rotten Apple or RedX key or token; keys never ship inside an app (the launcher holds them)",
		re: regexp.MustCompile(`(?:ra_(?:pat|sess|sk)_[A-Za-z0-9_-]{16,}|rx_live_[A-Za-z0-9]{43})`)},
	{code: "static.screen.capture", sev: Low, msg: "refers to screen capture APIs", lit: []string{"CGDisplayCreateImage", "CGWindowListCreateImage", "screencapture -"}},
}

// scriptExt are extensions whose content is expected to be readable text; very high entropy there
// suggests packed or obfuscated code.
var scriptExt = map[string]bool{".js": true, ".py": true, ".sh": true, ".rb": true, ".pl": true, ".command": true, ".applescript": true, ".lua": true, ".php": true}

const (
	entropyMinBytes = 4096
	entropyLimit    = 7.2 // bits per byte; base64 text is ~6, minified JS ~5.5, compressed/encrypted ~7.9
	entropySample   = 1 << 20
)

func (StaticScanner) Scan(ctx context.Context, t *Target) ([]Finding, error) {
	var out []Finding
	for i := range t.Files {
		if i%64 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		f := &t.Files[i]
		if bytes.Contains(f.Head, eicar) {
			out = append(out, Finding{Code: "static.test.eicar", Severity: High, Path: f.Path, Message: "contains the EICAR antivirus test string"})
		}
		for _, r := range rules {
			if matchRule(r, f.Head) {
				out = append(out, Finding{Code: r.code, Severity: r.sev, Path: f.Path, Message: r.msg})
			}
		}
		if scriptExt[strings.ToLower(path.Ext(f.Path))] && len(f.Head) >= entropyMinBytes {
			sample := f.Head
			if len(sample) > entropySample {
				sample = sample[:entropySample]
			}
			if e := Entropy(sample); e > entropyLimit {
				out = append(out, Finding{Code: "static.entropy.script", Severity: Medium, Path: f.Path,
					Message: "script has very high entropy, which suggests packed, encrypted or obfuscated code"})
			}
		}
		if f.Truncated {
			out = append(out, Finding{Code: "static.partial", Severity: Info, Path: f.Path, Message: "only the first part of this file was scanned"})
		}
	}
	return out, nil
}

func matchRule(r rule, data []byte) bool {
	if len(data) == 0 {
		return false
	}
	for _, l := range r.lit {
		if bytes.Contains(data, []byte(l)) {
			return true
		}
	}
	return r.re != nil && r.re.Match(data)
}

// Entropy returns the Shannon entropy of b in bits per byte (0 to 8).
func Entropy(b []byte) float64 {
	if len(b) == 0 {
		return 0
	}
	var hist [256]int
	for _, c := range b {
		hist[c]++
	}
	n := float64(len(b))
	var e float64
	for _, c := range hist {
		if c > 0 {
			p := float64(c) / n
			e -= p * math.Log2(p)
		}
	}
	return e
}
