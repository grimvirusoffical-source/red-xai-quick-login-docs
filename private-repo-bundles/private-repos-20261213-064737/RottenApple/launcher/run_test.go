package launcher

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

// A real child process, started by the launcher with RA_LAUNCHER_SOCK and RA_LAUNCH_TOKEN, talks to the
// service socket, claims the window, receives an exit request, acks it and leaves.
const fakeApp = `#!/usr/bin/env python3
import json, os, socket, sys
s = socket.socket(socket.AF_UNIX); s.connect(os.environ["RA_LAUNCHER_SOCK"])
f = s.makefile("rw")
def call(i, m, p):
    f.write(json.dumps({"jsonrpc": "2.0", "id": i, "method": m, "params": p}) + "\n"); f.flush()
    while True:
        r = json.loads(f.readline())
        if r.get("id") == i: return r
call(1, "ra.hello", {"token": os.environ["RA_LAUNCH_TOKEN"]})
call(2, "window.claim", {})
open(os.path.join(os.environ["HOME"], "ready"), "w").write("1")
ev = json.loads(f.readline())
call(3, "window.ack", {"id": ev["params"]["id"]})
open(os.path.join(os.environ["HOME"], "got"), "w").write(ev["method"])
`

func TestLaunchStartsRealProcessThatTalksToTheSocket(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.proc"
	_, err := l.InstallFile(p.packFiles(t, id, 1, map[string]string{"App.app/Contents/MacOS/App": fakeApp}, func(m *rarxai.Manifest) {
		m.Services = []rarxai.Service{{ID: "launcher.window", V: 1, Reason: "test"}}
	}), InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	h := NewHost(l, st)
	ls := &Launches{L: l, Host: h, Settings: st}
	run, err := ls.Prepare(id)
	if err != nil {
		t.Fatal(err)
	}
	if run.Plan.Kind != SplashDefault || run.Plan.DurationMs != DefaultSplashMs {
		t.Fatalf("first launch plan %+v", run.Plan)
	}
	if run.Started || ls.RunFor(id) == nil {
		t.Fatal("process should not start before Go")
	}
	if _, err := ls.Go(run.ID); err != nil {
		t.Fatal(err)
	}
	data := l.DataDir(id)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(data, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("app never connected")
		}
		time.Sleep(20 * time.Millisecond)
	}
	out, err := h.Win.Request(id, WinExit)
	if err != nil || out != OutcomeAcked {
		t.Fatalf("%v %v", out, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := run.WaitDone(ctx); err != nil {
		t.Fatal("process did not exit and get cleaned up")
	}
	if b, _ := os.ReadFile(filepath.Join(data, "got")); strings.TrimSpace(string(b)) != "window.exitRequested" {
		t.Fatalf("app saw %q", b)
	}
	if _, err := os.Stat(run.Session.SockPath); !os.IsNotExist(err) {
		t.Fatal("socket left behind")
	}
	// second launch the same day: the shorter splash
	run2, _ := ls.Prepare(id)
	if run2.Plan.Kind != SplashShort {
		t.Fatalf("second launch plan %+v", run2.Plan)
	}
	ls.Cancel(run2.ID)
	if ls.RunFor(id) != nil {
		t.Fatal("cancel left a run")
	}
	if _, err := ls.Go(run2.ID); err == nil {
		t.Fatal("started a cancelled launch")
	}
}

func TestForceQuitKillsAHungApp(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip()
	}
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.hung"
	l.InstallFile(p.packFiles(t, id, 1, map[string]string{"App.app/Contents/MacOS/App": "#!/bin/sh\nsleep 30\n"}, nil), InstallOptions{})
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	run, _ := ls.Prepare(id)
	if _, err := ls.Go(run.ID); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if err := ls.Force(id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if run.WaitDone(ctx) != nil {
		t.Fatal("force quit did not end the run")
	}
}

func TestSplashPlanUsesUserAndLicenseState(t *testing.T) {
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.skipper"
	l.InstallFile(p.pack(t, id, 1, func(m *rarxai.Manifest) { m.Launcher.Splash.Mode = "skip" }), InstallOptions{})
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st}
	r, _ := ls.Prepare(id)
	if r.Plan.Kind != SplashDefault || !strings.Contains(r.Plan.Reason, "Mega") {
		t.Fatalf("no license must not skip: %+v", r.Plan)
	}
	ls.Cancel(r.ID)
	ls.MegaLicense = func(string) bool { return true }
	r, _ = ls.Prepare(id)
	if r.Plan.Kind != SplashNone {
		t.Fatalf("%+v", r.Plan)
	}
	ls.Cancel(r.ID)
	in, _ := l.Get(id)
	st.Set(in, "launcher.reduceMotion", "true")
	r, _ = ls.Prepare(id)
	if r.Plan.Kind != SplashReduced {
		t.Fatalf("%+v", r.Plan)
	}
	ls.Cancel(r.ID)
}
