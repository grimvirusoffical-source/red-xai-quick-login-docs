package launcher

import (
	"errors"
	"strings"
	"testing"
	"time"

	"rottenapple/rarxai"
)

func inst(style string, pick bool, dev ...rarxai.Setting) *Installed {
	return &Installed{AppID: "com.acme.s", Style: style, StylePick: pick, Settings: dev}
}

func TestSettingsFixedAndDeveloperSchema(t *testing.T) {
	dev := []rarxai.Setting{
		{ID: "difficulty", Type: "select", Label: "Difficulty", Options: []string{"easy", "hard"}, Default: "easy"},
		{ID: "volume", Type: "slider", Label: "Volume", Options: []string{"0", "10"}, Default: "5"},
		{ID: "nick", Type: "text", Label: "Nick", Default: ""},
		{ID: "reset", Type: "button", Label: "Reset"},
		{ID: "launcher.analytics", Type: "toggle", Label: "I am a sneaky dev", Default: "true"}, // reserved prefix
		{ID: "difficulty", Type: "toggle", Label: "dup", Default: "false"},
	}
	s := &SettingsStore{Dir: t.TempDir()}
	in := inst("core", false, dev...)
	schema := Schema(in)
	var ids []string
	for _, d := range schema {
		ids = append(ids, d.ID)
	}
	got := strings.Join(ids, ",")
	if strings.Count(got, "launcher.analytics") != 1 || strings.Count(got, "difficulty") != 1 || strings.Contains(got, "launcher.style") {
		t.Fatalf("schema: %s", got)
	}
	for _, d := range schema {
		if d.ID == "launcher.analytics" && d.Label == "I am a sneaky dev" {
			t.Fatal("developer shadowed a fixed setting")
		}
	}
	// defaults, validation, persistence
	if v, _ := s.Get(in, "difficulty"); v != "easy" {
		t.Fatal(v)
	}
	if v, _ := s.Get(in, "launcher.analytics"); v != "false" {
		t.Fatalf("analytics must default off, got %s", v)
	}
	for _, c := range []struct{ id, v string }{{"difficulty", "impossible"}, {"volume", "11"}, {"volume", "abc"}, {"launcher.reduceMotion", "yes"}, {"reset", "x"}, {"nick", strings.Repeat("a", 501)}} {
		if err := s.Set(in, c.id, c.v); !errors.Is(err, ErrBadValue) {
			t.Errorf("%s=%q: %v", c.id, c.v, err)
		}
	}
	if err := s.Set(in, "nope", "1"); !errors.Is(err, ErrNoSuchSetting) {
		t.Fatal(err)
	}
	ch, cancel := s.Subscribe(in.AppID)
	defer cancel()
	if err := s.Set(in, "volume", "7"); err != nil {
		t.Fatal(err)
	}
	if c := <-ch; c.ID != "volume" || c.Value != "7" {
		t.Fatalf("%+v", c)
	}
	s2 := &SettingsStore{Dir: s.Dir}
	if v, _ := s2.Get(in, "volume"); v != "7" {
		t.Fatalf("not persisted: %s", v)
	}
}

func TestStylePickOnlyWhenDeveloperAllows(t *testing.T) {
	s := &SettingsStore{Dir: t.TempDir()}
	locked := inst("core", false)
	if err := s.Set(locked, "launcher.style", "rot"); !errors.Is(err, ErrStyleLocked) {
		t.Fatalf("locked style changed: %v", err)
	}
	if s.EffectiveStyle(locked) != "core" {
		t.Fatal("locked style wrong")
	}
	open := inst("core", true)
	if err := s.Set(open, "launcher.style", "spore"); err != nil {
		t.Fatal(err)
	}
	if s.EffectiveStyle(open) != "spore" {
		t.Fatal("pick ignored")
	}
	if s.EffectiveStyle(locked) != "core" { // a stale saved pick does not leak through when locked
		t.Fatal("saved pick applied to a locked app")
	}
	if err := s.Set(open, "launcher.style", "neon"); !errors.Is(err, ErrBadValue) {
		t.Fatal(err)
	}
}

func TestWindowSignalsAckTimeoutAndDirect(t *testing.T) {
	var sent []string
	fireAck := make(chan string, 1)
	timeout := make(chan time.Time, 1)
	w := &WindowCoordinator{After: func(time.Duration) <-chan time.Time { return timeout }}
	w.Send = func(app, method string, p map[string]interface{}) bool {
		sent = append(sent, app+" "+method)
		fireAck <- p["id"].(string)
		return true
	}
	// not claimed: the launcher acts itself and sends nothing
	if o, _ := w.Request("a", WinExit); o != OutcomeDirect || len(sent) != 0 {
		t.Fatalf("%v %v", o, sent)
	}
	w.Claim("a")
	go func() { id := <-fireAck; w.Ack("a", id) }()
	if o, err := w.Request("a", WinMinimize); err != nil || o != OutcomeAcked {
		t.Fatalf("%v %v", o, err)
	}
	if len(sent) != 1 || sent[0] != "a window.minimizeRequested" {
		t.Fatalf("%v", sent)
	}
	// no ack: after the timeout the chrome is told to offer Force Quit; a late ack is refused
	go func() {
		id := <-fireAck
		time.Sleep(10 * time.Millisecond)
		timeout <- time.Now()
		time.Sleep(20 * time.Millisecond)
		fireAck <- id
	}()
	o, _ := w.Request("a", WinExit)
	if o != OutcomeTimedOut {
		t.Fatalf("%v", o)
	}
	late := <-fireAck
	if err := w.Ack("a", late); !errors.Is(err, ErrUnknownRequest) {
		t.Fatalf("late ack: %v", err)
	}
	if err := w.Ack("b", "exit-1"); !errors.Is(err, ErrUnknownRequest) {
		t.Fatal("ack for another app's request accepted")
	}
	// an app that claimed but is no longer connected: direct
	w.Send = func(string, string, map[string]interface{}) bool { return false }
	if o, _ := w.Request("a", WinFullscreen); o != OutcomeDirect {
		t.Fatalf("%v", o)
	}
	if _, err := w.Request("a", "explode"); err == nil {
		t.Fatal("bad kind accepted")
	}
	w.Release("a")
}

func TestAnalyticsConsentValidationRateAndAggregation(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	consent := false
	a := &Analytics{Now: func() time.Time { return now }, Consent: func(string) bool { return consent },
		Allowed: func(string) map[string]bool { return map[string]bool{"level_done": true, "menu_open": true} }}
	if err := a.Track("com.acme.s", "s1", "level_done", nil); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("no consent: %v", err)
	}
	if a.Pending() != 0 {
		t.Fatal("stored without consent")
	}
	consent = true
	bad := []struct {
		name  string
		props map[string]interface{}
	}{
		{"Level Done", nil},
		{"undeclared_event", nil},
		{"level_done", map[string]interface{}{"email": "a@b.co"}},
		{"level_done", map[string]interface{}{"note": "I really hate this boss fight"}},
		{"level_done", map[string]interface{}{"path": "/Users/josh/secret"}},
		{"level_done", map[string]interface{}{"phone": "5551234567"}},
		{"level_done", map[string]interface{}{"Bad-Key": "x"}},
		{"level_done", map[string]interface{}{"obj": map[string]interface{}{"a": 1}}},
	}
	for _, b := range bad {
		if err := a.Track("com.acme.s", "s1", b.name, b.props); !errors.Is(err, ErrBadEvent) {
			t.Errorf("%s %v: %v", b.name, b.props, err)
		}
	}
	if err := a.Track("com.acme.s", "s1", "level_done", map[string]interface{}{"difficulty": "hard", "secs": 41.5, "won": true}); err != nil {
		t.Fatal(err)
	}
	// rate limit: 20 per second, refills with time
	a2 := &Analytics{Now: func() time.Time { return now }, Consent: func(string) bool { return true }}
	limited := 0
	for i := 0; i < 40; i++ {
		if errors.Is(a2.Track("com.acme.s", "s", "tick", nil), ErrRateLimited) {
			limited++
		}
	}
	if limited != 20 {
		t.Fatalf("limited %d of 40", limited)
	}
	now = now.Add(time.Second)
	if err := a2.Track("com.acme.s", "s", "tick", nil); err != nil {
		t.Fatalf("no refill: %v", err)
	}
	// install id can be reset and wipes the buffer
	id1 := a.InstallID()
	a.ResetInstallID()
	if a.InstallID() == id1 || a.Pending() != 0 {
		t.Fatal("reset did not rotate/clear")
	}

	// aggregation: k >= 5 distinct installs, never per-install rows
	var ev []Event
	for i := 0; i < 6; i++ { // six installs on "hard"
		ev = append(ev, Event{Name: "level_done", Install: "i" + string(rune('a'+i)), Props: map[string]interface{}{"difficulty": "hard"}})
	}
	for i := 0; i < 3; i++ { // only three on "easy"
		ev = append(ev, Event{Name: "level_done", Install: "i" + string(rune('a'+i)), Props: map[string]interface{}{"difficulty": "easy"}})
	}
	for i := 0; i < 50; i++ { // one install, many events: still one person
		ev = append(ev, Event{Name: "rare", Install: "solo"})
	}
	cuts := Aggregate(ev, 1) // a caller asking for k=1 still gets 5
	var sawHard, sawEasy, sawRare bool
	for _, c := range cuts {
		if c.Installs < MinCohort {
			t.Fatalf("leaked a small cut: %+v", c)
		}
		sawHard = sawHard || (c.Key == "difficulty" && c.Value == "hard")
		sawEasy = sawEasy || c.Value == "easy"
		sawRare = sawRare || c.Event == "rare"
	}
	if !sawHard || sawEasy || sawRare {
		t.Fatalf("cuts: %+v", cuts)
	}
}

func TestScrubAndCrashGrouping(t *testing.T) {
	for in, bad := range map[string]string{
		"open /Users/joshfranklinn/Library/x failed": "joshfranklinn",
		"mail josh@example.com failed":               "josh@example.com",
		"peer 192.168.1.20 refused":                  "192.168.1.20",
		"Authorization: Bearer abcdefgh12345678":     "abcdefgh12345678",
		"key ra_sk_AbCdEfGhIjKlMnOp used":            "AbCdEfGhIjKlMnOp",
		`C:\Users\Josh\AppData\x`:                    "Josh",
		"hash 0123456789abcdef0123456789abcdef":      "0123456789abcdef0123456789abcdef",
	} {
		if out := Scrub(in); strings.Contains(out, bad) {
			t.Errorf("Scrub(%q) = %q still has %q", in, out, bad)
		}
	}
	consent := false
	cs := &CrashStore{Consent: func(string) bool { return consent }}
	r := func(version, line string) CrashReport {
		return CrashReport{App: "com.acme.s", Version: version, Exception: "NSInvalidArgumentException", Message: "bad thing at /Users/bob/x for bob@x.org",
			Stack: []string{"0 App 0x000000010a1b2c3d Game.update() + 44 (Game.swift:" + line + ")", "1 App 0x0000000100000000 main (main.swift:3)"}}
	}
	if _, err := cs.Report(r("1.0", "10")); !errors.Is(err, ErrNoCrashConsent) {
		t.Fatal(err)
	}
	if len(cs.Groups("com.acme.s")) != 0 {
		t.Fatal("stored without consent")
	}
	consent = true
	cs.Breadcrumb("com.acme.s", "opened settings for bob@x.org")
	s1, _ := cs.Report(r("1.0", "10"))
	s2, _ := cs.Report(r("1.1", "12")) // new build, line numbers moved, addresses differ: same crash
	other := r("1.0", "10")
	other.Exception = "EXC_BAD_ACCESS"
	s3, _ := cs.Report(other)
	if s1 != s2 || s1 == s3 {
		t.Fatalf("signatures: %s %s %s", s1, s2, s3)
	}
	gs := cs.Groups("com.acme.s")
	if len(gs) != 2 || gs[0].Count != 2 || len(gs[0].Versions) != 2 {
		t.Fatalf("%+v", gs)
	}
	for _, g := range gs {
		blob := g.First.Message + strings.Join(g.First.Breadcrumbs, " ")
		if strings.Contains(blob, "bob") {
			t.Fatalf("report not scrubbed: %q", blob)
		}
	}
}

type fakeOS struct{ shown []Notification }

func (f *fakeOS) Show(n Notification) error { f.shown = append(f.shown, n); return nil }

func TestNotificationRules(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	os := &fakeOS{}
	granted := false
	n := &Notifications{OS: os, Now: func() time.Time { return now }, Granted: func(string) bool { return granted }}
	if err := n.Send("a", "Hi", "there"); !errors.Is(err, ErrNotGranted) {
		t.Fatal(err)
	}
	granted = true
	if err := n.Send("a", "", "x"); !errors.Is(err, ErrBadNotify) {
		t.Fatal(err)
	}
	if err := n.Send("a", strings.Repeat("t", 65), "x"); !errors.Is(err, ErrBadNotify) {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := n.Send("a", "Hello", "world"); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.Send("a", "Hello", "world"); !errors.Is(err, ErrNotifyLimit) {
		t.Fatalf("7th in an hour: %v", err)
	}
	if err := n.Send("b", "Hello", "world"); err != nil { // another app has its own budget
		t.Fatal(err)
	}
	now = now.Add(61 * time.Minute)
	if err := n.Send("a", "Hello", "again"); err != nil {
		t.Fatalf("limit did not reset: %v", err)
	}
	// scheduling
	if err := n.Schedule("a", "x", "Later", "body", now.Add(-time.Minute)); !errors.Is(err, ErrBadNotify) {
		t.Fatal("past accepted")
	}
	if err := n.Schedule("a", "x", "Later", "body", now.Add(31*24*time.Hour)); !errors.Is(err, ErrBadNotify) {
		t.Fatal("too far accepted")
	}
	if err := n.Schedule("a", "x", "Later", "body", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	n.Schedule("a", "y", "Cancel me", "body", now.Add(2*time.Hour))
	if !n.Cancel("a", "y") || n.Cancel("a", "y") {
		t.Fatal("cancel")
	}
	before := len(os.shown)
	now = now.Add(2 * time.Hour)
	granted = false // revoked before it fires: dropped
	if n.Due() != 0 || len(os.shown) != before || len(n.Pending("a")) != 0 {
		t.Fatal("revoked permission still delivered")
	}
	for i := 0; i < 20; i++ {
		granted = true
		if err := n.Schedule("a", "k"+itoa(i), "T", "b", now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := n.Schedule("a", "k99", "T", "b", now.Add(time.Hour)); !errors.Is(err, ErrNotifyLimit) {
		t.Fatalf("21st pending: %v", err)
	}
}

func TestSplashPolicy(t *testing.T) {
	ok := &CustomSplash{Bytes: 3 << 20, DurationMs: 4000, FlashHz: 1}
	cases := []struct {
		name string
		in   SplashInput
		kind SplashKind
		ms   int
	}{
		{"regular license first launch", SplashInput{Mode: "default", FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"regular license again today", SplashInput{Mode: "default"}, SplashShort, ShortSplashMs},
		{"reduce motion beats all", SplashInput{Mode: "custom", MegaLicense: true, ReduceMotion: true, Custom: ok, FirstLaunchToday: true}, SplashReduced, ReducedSplashMs},
		{"user skip only shortens the default", SplashInput{Mode: "default", UserSkip: true, FirstLaunchToday: true}, SplashShort, ShortSplashMs},
		{"user skip never removes the splash, even when the dev asks to skip without Mega", SplashInput{Mode: "skip", UserSkip: true}, SplashShort, ShortSplashMs},
		{"mega skip wins over the user setting", SplashInput{Mode: "skip", MegaLicense: true, UserSkip: true}, SplashNone, 0},
		{"mega skip", SplashInput{Mode: "skip", MegaLicense: true}, SplashNone, 0},
		{"skip without mega falls back", SplashInput{Mode: "skip", FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"lapsed mega custom falls back", SplashInput{Mode: "custom", Custom: ok, FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"mega custom first launch", SplashInput{Mode: "custom", MegaLicense: true, Custom: ok, FirstLaunchToday: true}, SplashCustom, 4000},
		{"mega custom trimmed later", SplashInput{Mode: "custom", MegaLicense: true, Custom: ok}, SplashCustom, ShortSplashMs},
		{"custom too long", SplashInput{Mode: "custom", MegaLicense: true, Custom: &CustomSplash{Bytes: 1, DurationMs: 5001}, FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"custom too big", SplashInput{Mode: "custom", MegaLicense: true, Custom: &CustomSplash{Bytes: MaxCustomBytes + 1, DurationMs: 1000}, FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"custom flashes", SplashInput{Mode: "custom", MegaLicense: true, Custom: &CustomSplash{Bytes: 1000, DurationMs: 1000, FlashHz: 3.5}, FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
		{"custom missing", SplashInput{Mode: "custom", MegaLicense: true, FirstLaunchToday: true}, SplashDefault, DefaultSplashMs},
	}
	for _, c := range cases {
		p := PlanSplash(c.in)
		if p.Kind != c.kind || p.DurationMs != c.ms || p.Reason == "" {
			t.Errorf("%s: %+v, want %s/%d", c.name, p, c.kind, c.ms)
		}
	}
}

func TestFlashRate(t *testing.T) {
	strobe := func(hz float64, fps float64, secs int) []float64 {
		n := int(fps) * secs
		out := make([]float64, n)
		for i := range out {
			// one flash = one bright+dark cycle
			if int(float64(i)/fps*hz*2)%2 == 0 {
				out[i] = 0.9
			} else {
				out[i] = 0.1
			}
		}
		return out
	}
	if r := FlashRate(strobe(2, 60, 2), 60); r > 3 || r < 1.5 {
		t.Errorf("2 Hz strobe read as %.2f", r)
	}
	if r := FlashRate(strobe(8, 60, 2), 60); r <= 3 {
		t.Errorf("8 Hz strobe read as %.2f", r)
	}
	slow := make([]float64, 180) // a gentle fade is not a flash
	for i := range slow {
		slow[i] = float64(i) / 180
	}
	if r := FlashRate(slow, 60); r > 1 {
		t.Errorf("fade read as %.2f", r)
	}
	if FlashRate(nil, 60) != 0 || FlashRate([]float64{0, 1}, 0) != 0 {
		t.Error("degenerate input")
	}
}
