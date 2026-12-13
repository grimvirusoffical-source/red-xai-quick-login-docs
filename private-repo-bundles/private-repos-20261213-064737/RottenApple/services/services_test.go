package services

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCatalogIsConsistent(t *testing.T) {
	if len(Catalog) != 24 {
		t.Fatalf("catalog has %d services: SPEC §9.1 lists 20, plus the redx and gendragoon connection services and data.redx and data.storage (docs/CONNECT.md)", len(Catalog))
	}
	ids := map[string]bool{}
	methods := map[string]string{}
	for _, d := range Catalog {
		if ids[d.ID] {
			t.Errorf("duplicate id %s", d.ID)
		}
		ids[d.ID] = true
		if len(d.Methods) == 0 {
			t.Errorf("%s has no methods, so the static scan can never see it", d.ID)
		}
		for _, m := range d.Methods {
			if other, dup := methods[m]; dup {
				t.Errorf("method %q belongs to both %s and %s", m, other, d.ID)
			}
			methods[m] = d.ID
		}
		want := map[Risk]int{RiskLow: 1, RiskMedium: 2, RiskHigh: 3, RiskRestricted: 4}[d.Risk]
		if d.Level != want {
			t.Errorf("%s: risk %s should unlock at level %d, has %d", d.ID, d.Risk, want, d.Level)
		}
		if !Valid(d.ID) {
			t.Errorf("%s is not Valid()", d.ID)
		}
		got, ok := Lookup(d.ID)
		if !ok || got.ID != d.ID {
			t.Errorf("lookup %s", d.ID)
		}
	}
	if Valid("") || Valid("nope") || Valid("Crash") {
		t.Error("Valid accepts junk (ids are case sensitive)")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("Lookup accepts junk")
	}
}

func TestForLevel(t *testing.T) {
	counts := map[int]int{0: 0, 1: 6, 2: 15, 3: 21, 4: 21}
	for lvl, want := range counts {
		got := ForLevel(lvl)
		if len(got) != want {
			t.Errorf("level %d: %d services, want %d (%v)", lvl, len(got), want, got.Sorted())
		}
		for id := range got {
			if d, _ := Lookup(id); d.Level == 4 {
				t.Errorf("level %d grants restricted service %s by rule", lvl, id)
			}
		}
	}
	if ForLevel(-1).Has("crash") {
		t.Error("negative level grants services")
	}
	if !ForLevel(2).Has("analytics") || ForLevel(1).Has("analytics") || ForLevel(2).Has("corepay") {
		t.Error("level boundaries")
	}
}

func TestCheck(t *testing.T) {
	team := ForLevel(2)
	cases := []struct {
		name     string
		declared []string
		key      Set
		allowed  []string
		pending  []string
		rejected []string
	}{
		{"all allowed", []string{"crash", "analytics"}, nil, []string{"analytics", "crash"}, nil, nil},
		{"above level is pending", []string{"crash", "corepay"}, nil, []string{"crash"}, []string{"corepay"}, nil},
		{"restricted is pending until approved", []string{"realmoney"}, nil, nil, []string{"realmoney"}, nil},
		{"unknown is rejected", []string{"crash", "made.up"}, nil, []string{"crash"}, nil, []string{"made.up"}},
		{"key excludes", []string{"crash", "analytics"}, NewSet("crash"), []string{"crash"}, nil, []string{"analytics"}},
		{"key rejection beats pending", []string{"corepay"}, NewSet("crash"), nil, nil, []string{"corepay"}},
		{"empty key set excludes everything", []string{"crash"}, NewSet(), nil, nil, []string{"crash"}},
		{"duplicates collapse", []string{"crash", "crash"}, nil, []string{"crash"}, nil, nil},
		{"nothing declared", nil, nil, nil, nil, nil},
	}
	for _, c := range cases {
		r := Check(c.declared, team, c.key)
		var rej []string
		for _, x := range r.Rejected {
			rej = append(rej, x.ID)
		}
		if strings.Join(r.Allowed, ",") != strings.Join(c.allowed, ",") || strings.Join(r.Pending, ",") != strings.Join(c.pending, ",") || strings.Join(rej, ",") != strings.Join(c.rejected, ",") {
			t.Errorf("%s: allowed=%v pending=%v rejected=%v", c.name, r.Allowed, r.Pending, rej)
		}
		if r.OK() != (len(c.rejected) == 0) {
			t.Errorf("%s: OK()=%v", c.name, r.OK())
		}
	}
	r := Check([]string{"made.up"}, team, nil)
	if r.Rejected[0].Reason != "unknown_service" {
		t.Error(r.Rejected[0].Reason)
	}
	r = Check([]string{"corepay"}, team, NewSet())
	if r.Rejected[0].Reason != "not_permitted_by_key" {
		t.Error(r.Rejected[0].Reason)
	}
}

func TestEffective(t *testing.T) {
	team := ForLevel(1)
	if got := Effective(team, nil); len(got) != len(team) {
		t.Error("nil key set must not narrow")
	}
	got := Effective(team, NewSet("crash", "analytics", "nope"))
	if len(got) != 1 || !got.Has("crash") {
		t.Errorf("intersection wrong: %v", got.Sorted())
	}
	if len(Effective(team, NewSet())) != 0 {
		t.Error("empty key set must give nothing")
	}
}

func TestScanner(t *testing.T) {
	s := NewScanner()
	s.ScanBytes("a.js", []byte(`rpc("analytics.event", {}) // and ra.svc.crash`))
	s.ScanBytes("b.js", []byte(`nothing here`))
	used := s.Used()
	if len(used) != 2 || used[0].Service != "analytics" || used[1].Service != "crash" {
		t.Fatalf("%+v", used)
	}
	if used[0].File != "a.js" || used[0].Marker != `"analytics.event"` {
		t.Fatalf("%+v", used[0])
	}
	if un := s.Undeclared([]string{"analytics"}); len(un) != 1 || un[0].Service != "crash" {
		t.Fatalf("%+v", un)
	}
	if un := s.Undeclared([]string{"analytics", "crash", "ads"}); len(un) != 0 {
		t.Fatalf("%+v", un)
	}
	var ue *UndeclaredError
	err := error(&UndeclaredError{Findings: s.Undeclared(nil)})
	if !errors.As(err, &ue) || !strings.Contains(err.Error(), "analytics") {
		t.Fatal(err)
	}
	// an unquoted method name is not a marker (documented evasion/limit); the ra.svc form is
	s2 := NewScanner()
	s2.ScanBytes("c", []byte(`analytics.event`))
	if len(s2.Used()) != 0 {
		t.Fatal("unquoted method matched")
	}
}

func TestScannerSplitAcrossBlocks(t *testing.T) {
	marker := `"analytics.event"`
	for _, off := range []int{0, 1, (1 << 20) - len(marker) - 3, (1 << 20) - 5, (1 << 20) - 1, 1 << 20, (1 << 20) + 7, 3<<20 - 2} {
		data := bytes.Repeat([]byte{'x'}, 3<<20+100)
		copy(data[off:], marker)
		for name, r := range map[string]io.Reader{
			"plain":  bytes.NewReader(data),
			"halves": iotest.HalfReader(bytes.NewReader(data)),
		} {
			s := NewScanner()
			if err := s.ScanReader("f", r, 0); err != nil {
				t.Fatal(err)
			}
			if len(s.Used()) != 1 {
				t.Errorf("marker at %d via %s reader not found", off, name)
			}
		}
	}
	// tiny reads (marker assembled from single bytes)
	s1 := NewScanner()
	if err := s1.ScanReader("f", iotest.OneByteReader(strings.NewReader("zz"+marker+"zz")), 0); err != nil || len(s1.Used()) != 1 {
		t.Error("one-byte reads lose the marker", err)
	}
	// limit stops reading
	s := NewScanner()
	data := append(bytes.Repeat([]byte{'x'}, 2<<20), []byte(marker)...)
	if err := s.ScanReader("f", bytes.NewReader(data), 1<<20); err != nil {
		t.Fatal(err)
	}
	if len(s.Used()) != 0 {
		t.Error("scanned past the limit")
	}
	// read errors are reported
	s = NewScanner()
	if err := s.ScanReader("f", iotest.ErrReader(errors.New("boom")), 0); err == nil {
		t.Error("read error swallowed")
	}
}
