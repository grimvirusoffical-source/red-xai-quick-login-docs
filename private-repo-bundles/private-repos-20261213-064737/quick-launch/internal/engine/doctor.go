package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"time"

	"quicklaunch/internal/secrets"

	"rottenapple/rarxai"
)

// Check is one doctor line.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok | warn | fail | skip
	Detail string `json:"detail"`
}

// Doctor runs local self-checks. It never prints a secret.
func (e *Engine) Doctor(ctx context.Context) []DoctorCheck {
	var out []DoctorCheck
	add := func(n, s, f string, a ...interface{}) { out = append(out, DoctorCheck{n, s, fmt.Sprintf(f, a...)}) }
	add("version", "ok", "QuickLaunch %s on %s/%s", Version, runtime.GOOS, runtime.GOARCH)
	be := e.Secrets.Backend()
	if v := e.Secrets.VaultOf(); v != nil {
		mode := v.Mode()
		if mode == "device-key" {
			add("secret store", "warn", "encrypted file vault (AES-256-GCM, key: %s, a random key file on this computer); for a passphrase set QUICKLAUNCH_PASSPHRASE and run `quicklaunch secrets rekey`", mode)
		} else {
			add("secret store", "ok", "encrypted file vault (AES-256-GCM, key from your passphrase via %s)", mode)
		}
	} else {
		add("secret store", "ok", "%s", be)
	}
	probe := fmt.Sprintf("doctor.probe.%d", time.Now().UnixNano())
	if err := e.Secrets.Set(probe, []byte("probe"), secrets.SetOptions{}); err != nil {
		add("secret round trip", "fail", "%v", err)
	} else if b, err := e.Secrets.Get(probe); err != nil || string(b) != "probe" {
		add("secret round trip", "fail", "read back failed: %v", err)
	} else {
		add("secret round trip", "ok", "write, read and delete work")
	}
	e.Secrets.Delete(probe)
	if l, err := e.Secrets.List(); err == nil {
		add("secrets", "ok", "%d stored (names only: `quicklaunch secrets list`)", len(l))
	}
	cf := e.Config()
	if cf.Store.CertPath == "" {
		add("developer certificate", "warn", "none imported (`quicklaunch keys import`)")
	} else if b, err := os.ReadFile(cf.Store.CertPath); err != nil {
		add("developer certificate", "fail", "%v", err)
	} else {
		var c rarxai.Cert
		json.Unmarshal(b, &c)
		left := time.Until(time.Unix(c.NotAfter, 0))
		st := "ok"
		if left < 14*24*time.Hour {
			st = "warn"
		}
		if left <= 0 {
			st = "fail"
		}
		test := ""
		if c.Test {
			test = " (TEST certificate: a production store refuses it)"
		}
		add("developer certificate", st, "team %s, expires in %d days%s", c.Subject.TeamID, int(left.Hours()/24), test)
		if k, _ := e.secret(SecSigningKey); k == "" {
			add("signing key", "fail", "the certificate is imported but the key is missing from the secret store")
		} else {
			add("signing key", "ok", "in the secret store")
		}
	}
	for _, l := range e.Connections(ctx) {
		st := "skip"
		switch l.Live {
		case "ok":
			st = "ok"
		case "unreachable", "refused":
			st = "fail"
		}
		d := l.Detail
		if !l.Connected && l.Service != "store" || l.Service == "store" && cf.Store.URL == "" {
			d = "not connected"
		}
		add("connection: "+l.Service, st, "%s", d)
	}
	if runtime.GOOS == "darwin" {
		for _, t := range []string{"codesign", "lipo", "plutil"} {
			if _, err := exec.LookPath(t); err != nil {
				add("tool "+t, "warn", "not found (Xcode command line tools)")
			} else {
				add("tool "+t, "ok", "found")
			}
		}
	}
	return out
}
