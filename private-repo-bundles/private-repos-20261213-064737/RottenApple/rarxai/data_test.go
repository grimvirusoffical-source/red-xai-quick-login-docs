package rarxai

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func fillManifest(m Manifest) Manifest {
	m.Integrity = Integrity{PayloadRoot: "sha256:" + strings.Repeat("0", 64)}
	m.Signer = Signer{CertFingerprint: "sha256:" + strings.Repeat("1", 64), Tool: "test"}
	m.CreatedAt = "2026-10-19T00:00:00Z"
	return m
}

func withData(d *Data, links []Link, svcs ...string) Manifest {
	m := baseManifest("tm_1", svcs...)
	m.Data, m.Links = d, links
	return fillManifest(m)
}

func goodData() *Data {
	return &Data{
		Database: DataDatabase{Kind: "redx", Required: true, MinRedx: "0.4.0", Mode: "user", Scope: "write", Prefix: "saves", Engines: []string{"cold", "qs"}, Reason: "saves, settings and library"},
		Storage:  &DataStorage{Kind: "gendragoon", Required: false, Purpose: []string{"cloudsave", "media"}, EstimatedBytes: 2000000000, Reason: "optional cloud copy"},
	}
}

func TestManifestWithoutDataKeepsItsBytes(t *testing.T) {
	m := fillManifest(baseManifest("tm_1", "crash"))
	b, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(`"data"`)) || bytes.Contains(b, []byte(`"links"`)) {
		t.Fatalf("an app that declares no data changed its canonical bytes: %s", b)
	}
	if _, err := ParseManifest(b); err != nil {
		t.Fatal(err)
	}
}

func TestDataBlockRoundTripsAndIsCanonical(t *testing.T) {
	links := []Link{{AppID: "com.redxai.redx", Cap: "db", Role: "uses", Required: true}, {AppID: "com.gendragoon.app", Cap: "storage", Role: "uses"}}
	m := withData(goodData(), links, "data.redx", "data.storage")
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseManifest(b)
	if err != nil {
		t.Fatal(err)
	}
	b2, _ := back.Canonical()
	if !bytes.Equal(b, b2) {
		t.Fatal("not stable")
	}
	// the same content with different whitespace or an empty "links":[] is not the canonical encoding
	if _, err := ParseManifest(bytes.Replace(b, []byte(`"links":[`), []byte(`"links": [`), 1)); err == nil {
		t.Fatal("non-canonical spacing accepted")
	}
	// kind none is a valid, explicit "no database"
	none := withData(&Data{Database: DataDatabase{Kind: "none"}}, nil)
	if err := none.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDataRules(t *testing.T) {
	type mut func(*Data)
	cases := []struct {
		name string
		mod  mut
		svcs []string
		want string
	}{
		{"postgres keeps redx settings", func(d *Data) { d.Database.Kind = "postgres" }, []string{"data.redx", "data.storage"}, "RedX settings"},
		{"sqlite", func(d *Data) { d.Database.Kind = "sqlite" }, nil, "RedX settings"},
		{"empty kind", func(d *Data) { d.Database.Kind = "" }, nil, "must be redx, none, postgres"},
		{"firebase", func(d *Data) { d.Database.Kind = "firebase" }, nil, "must be redx, none, postgres"},
		{"host on redx", func(d *Data) { d.Database.Host = "db.acme.com" }, []string{"data.redx", "data.storage"}, "only for an external"},
		{"redx not required", func(d *Data) { d.Database.Required = false }, []string{"data.redx", "data.storage"}, "required must be true"},
		{"admin scope", func(d *Data) { d.Database.Scope = "admin" }, []string{"data.redx", "data.storage"}, "never admin"},
		{"no scope", func(d *Data) { d.Database.Scope = "" }, []string{"data.redx", "data.storage"}, "read or write"},
		{"bad mode", func(d *Data) { d.Database.Mode = "shared" }, []string{"data.redx", "data.storage"}, "mode must be user or app"},
		{"app mode needs hosts", func(d *Data) { d.Database.Mode = "app" }, []string{"data.redx", "data.storage"}, "declaredHosts"},
		{"bad minRedx", func(d *Data) { d.Database.MinRedx = "v0.4" }, []string{"data.redx", "data.storage"}, "minRedx"},
		{"prefix dotdot", func(d *Data) { d.Database.Prefix = "a/../b" }, []string{"data.redx", "data.storage"}, "prefix"},
		{"prefix absolute", func(d *Data) { d.Database.Prefix = "/etc" }, []string{"data.redx", "data.storage"}, "prefix"},
		{"prefix backslash", func(d *Data) { d.Database.Prefix = `a\b` }, []string{"data.redx", "data.storage"}, "prefix"},
		{"engine unknown", func(d *Data) { d.Database.Engines = []string{"sql"} }, []string{"data.redx", "data.storage"}, "unknown entry"},
		{"engine twice", func(d *Data) { d.Database.Engines = []string{"cold", "cold"} }, []string{"data.redx", "data.storage"}, "twice"},
		{"no reason", func(d *Data) { d.Database.Reason = " " }, []string{"data.redx", "data.storage"}, "reason is required"},
		{"long reason", func(d *Data) { d.Database.Reason = strings.Repeat("x", 201) }, []string{"data.redx", "data.storage"}, "longer than"},
		{"service missing", func(d *Data) {}, []string{"data.storage"}, "needs the data.redx service"},
		{"storage service missing", func(d *Data) {}, []string{"data.redx"}, "needs the data.storage service"},
		{"storage required", func(d *Data) { d.Storage.Required = true }, []string{"data.redx", "data.storage"}, "must be false"},
		{"storage kind", func(d *Data) { d.Storage.Kind = "dropbox" }, []string{"data.redx", "data.storage"}, "none, gendragoon or custom"},
		{"storage purpose", func(d *Data) { d.Storage.Purpose = []string{"mining"} }, []string{"data.redx", "data.storage"}, "unknown entry"},
		{"storage no purpose", func(d *Data) { d.Storage.Purpose = nil }, []string{"data.redx", "data.storage"}, "purpose must say"},
		{"storage size", func(d *Data) { d.Storage.EstimatedBytes = -1 }, []string{"data.redx", "data.storage"}, "estimatedBytes"},
		{"storage none with extras", func(d *Data) { d.Storage = &DataStorage{Kind: "none", Purpose: []string{"media"}} }, []string{"data.redx"}, "takes no other settings"},
		{"storage none but service", func(d *Data) { d.Storage = &DataStorage{Kind: "none"} }, []string{"data.redx", "data.storage"}, "other than none"},
		{"none with settings", func(d *Data) { d.Database = DataDatabase{Kind: "none", Scope: "write"}; d.Storage = nil }, nil, "takes no other settings"},
		{"none with storage", func(d *Data) { d.Database = DataDatabase{Kind: "none"} }, nil, "no database cannot declare storage"},
		{"none with service", func(d *Data) { d.Database = DataDatabase{Kind: "none"}; d.Storage = nil }, []string{"data.redx"}, "need data.database.kind redx"},
	}
	for _, c := range cases {
		d := goodData()
		c.mod(d)
		m := withData(d, nil, c.svcs...)
		err := m.Validate()
		if err == nil || !errors.Is(err, ErrManifest) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error containing %q", c.name, err, c.want)
		}
	}
	// services without any data block
	m := withData(nil, nil, "data.redx")
	if err := m.Validate(); err == nil {
		t.Error("data.redx without a data block was accepted")
	}
}

func TestLinksRules(t *testing.T) {
	ok := func(l ...Link) error { m := withData(goodData(), l, "data.redx", "data.storage"); return m.Validate() }
	if err := ok(Link{AppID: "com.redxai.redx", Cap: "db", Role: "uses", Required: true}); err != nil {
		t.Fatal(err)
	}
	for name, l := range map[string][]Link{
		"self":        {{AppID: "com.acme.stardrift", Cap: "db", Role: "uses"}},
		"bad id":      {{AppID: "Not An Id", Cap: "db", Role: "uses"}},
		"bad cap":     {{AppID: "com.x.y", Cap: "files", Role: "uses"}},
		"bad role":    {{AppID: "com.x.y", Cap: "db", Role: "owns"}},
		"twice":       {{AppID: "com.x.y", Cap: "db", Role: "uses"}, {AppID: "com.x.y", Cap: "storage", Role: "uses"}},
		"too many":    {{AppID: "com.a.a", Cap: "db", Role: "uses"}, {AppID: "com.a.b", Cap: "db", Role: "uses"}, {AppID: "com.a.c", Cap: "db", Role: "uses"}, {AppID: "com.a.d", Cap: "db", Role: "uses"}, {AppID: "com.a.e", Cap: "db", Role: "uses"}},
		"provides+rq": {{AppID: "com.x.y", Cap: "storage", Role: "provides", Required: true}},
	} {
		if err := ok(l...); err == nil || !errors.Is(err, ErrManifest) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
	// a link that uses a database needs a redx data block
	none := withData(&Data{Database: DataDatabase{Kind: "none"}}, []Link{{AppID: "com.x.y", Cap: "db", Role: "uses"}})
	if err := none.Validate(); err == nil {
		t.Error("a db link with no database was accepted")
	}
	// a provider (like Gendragoon) needs no data block
	prov := withData(nil, []Link{{AppID: "com.x.y", Cap: "storage", Role: "provides"}})
	if err := prov.Validate(); err != nil {
		t.Errorf("provider link: %v", err)
	}
}

func FuzzDataManifest(f *testing.F) {
	m := withData(goodData(), []Link{{AppID: "com.redxai.redx", Cap: "db", Role: "uses", Required: true}}, "data.redx", "data.storage")
	b, _ := m.Canonical()
	f.Add(b)
	n := withData(&Data{Database: DataDatabase{Kind: "none"}}, nil)
	nb, _ := n.Canonical()
	f.Add(nb)
	f.Add(bytes.Replace(b, []byte(`"kind":"redx"`), []byte(`"kind":"sql"`), 1))
	f.Fuzz(func(t *testing.T, in []byte) {
		pm, err := ParseManifest(in)
		if err != nil {
			return
		}
		c, err := pm.Canonical()
		if err != nil || !bytes.Equal(c, in) {
			t.Fatalf("accepted manifest is not canonical: %v", err)
		}
		if pm.Data != nil && pm.Data.Database.Kind != "redx" && pm.Data.Database.Kind != "none" {
			t.Fatal("a database kind other than redx or none got through")
		}
	})
}

// A storage provider package (Gendragoon) may declare data.storage without a RedX database, but only when it
// says it provides storage. Ordinary apps keep "storage sits behind the RedX workspace".
func TestStorageProviderPackageNeedsNoRedX(t *testing.T) {
	prov := &Data{Database: DataDatabase{Kind: "none"}, Storage: &DataStorage{Kind: "gendragoon", Purpose: []string{"cloudsave", "media", "backups"}, Reason: "it is the storage"}}
	provides := []Link{{AppID: "com.redxai.redx", Cap: "storage", Role: "provides"}}
	m := withData(prov, provides, "data.storage")
	if err := m.Validate(); err != nil {
		t.Fatalf("provider package refused: %v", err)
	}
	if !ProvidesStorage(&m) {
		t.Fatal("ProvidesStorage false for a provider")
	}
	b, err := m.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseManifest(b)
	if err != nil || back.Data == nil || back.Data.Database.Kind != "none" || back.Data.Storage.Kind != "gendragoon" {
		t.Fatalf("provider manifest does not round-trip: %v", err)
	}
	// without the provides link it is an ordinary app again
	for name, c := range map[string]struct {
		links []Link
		svcs  []string
		want  string
	}{
		"no link":          {nil, []string{"data.storage"}, "no database cannot declare storage"},
		"uses not provide": {[]Link{{AppID: "com.redxai.redx", Cap: "storage", Role: "uses"}}, []string{"data.storage"}, "no database cannot declare storage"},
		"db provides":      {[]Link{{AppID: "com.redxai.redx", Cap: "db", Role: "provides"}}, []string{"data.storage"}, "no database cannot declare storage"},
		"service missing":  {provides, nil, "needs the data.storage service"},
		"asks for redx":    {provides, []string{"data.storage", "data.redx"}, "need data.database.kind redx"},
	} {
		mm := withData(&Data{Database: prov.Database, Storage: &DataStorage{Kind: "gendragoon", Purpose: []string{"media"}}}, c.links, c.svcs...)
		if err := mm.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
	// a provider with only the service and no storage block is still refused
	mm := withData(&Data{Database: DataDatabase{Kind: "none"}}, provides, "data.storage")
	if err := mm.Validate(); err == nil {
		t.Error("data.storage service without a storage block accepted")
	}
	// an ordinary RedX app still needs its database for storage, and still validates as before
	if app := withData(goodData(), nil, "data.redx", "data.storage"); app.Validate() != nil {
		t.Fatal("ordinary RedX app with storage refused")
	}
}

func TestExternalDatabases(t *testing.T) {
	ext := func(db DataDatabase, hosts []string, svcs ...string) error {
		m := withData(&Data{Database: db}, nil, svcs...)
		m.Network.DeclaredHosts = hosts
		return m.Validate()
	}
	ok := []struct {
		db    DataDatabase
		hosts []string
	}{
		{DataDatabase{Kind: "postgres", Required: true, Mode: "app", Host: "db.acme.com:5432", Reason: "leaderboards"}, []string{"db.acme.com"}},
		{DataDatabase{Kind: "mongodb", Mode: "user", Reason: "your own save server"}, nil},
		{DataDatabase{Kind: "sqlite", Required: true, Reason: "local saves"}, nil},
		{DataDatabase{Kind: "http", Mode: "app", Host: "api.acme.com", Reason: "cloud saves"}, []string{"api.acme.com"}},
		{DataDatabase{Kind: "mysql", Mode: "app", Host: "sql.acme.com:3306", Reason: "accounts"}, []string{"sql.acme.com:3306"}},
	}
	for _, c := range ok {
		if err := ext(c.db, c.hosts); err != nil {
			t.Fatalf("%+v: %v", c.db, err)
		}
	}
	bad := []struct {
		db    DataDatabase
		hosts []string
		svcs  []string
		want  string
	}{
		{DataDatabase{Kind: "postgres", Mode: "app", Host: "db.acme.com", Reason: "x"}, nil, nil, "network.declaredHosts"},
		{DataDatabase{Kind: "postgres", Mode: "app", Host: "DB.acme.com", Reason: "x"}, []string{"db.acme.com"}, nil, "lower-case"},
		{DataDatabase{Kind: "postgres", Mode: "app", Host: "postgres://db.acme.com", Reason: "x"}, []string{"db.acme.com"}, nil, "lower-case"},
		{DataDatabase{Kind: "postgres", Mode: "user", Host: "db.acme.com", Reason: "x"}, nil, nil, "no host"},
		{DataDatabase{Kind: "postgres", Reason: "x"}, nil, nil, "mode must be app"},
		{DataDatabase{Kind: "postgres", Mode: "user"}, nil, nil, "reason is required"},
		{DataDatabase{Kind: "sqlite", Mode: "user", Reason: "x"}, nil, nil, "local file"},
		{DataDatabase{Kind: "mysql", Mode: "user", Scope: "write", Reason: "x"}, nil, nil, "RedX settings"},
		{DataDatabase{Kind: "mysql", Mode: "user", Reason: "x"}, nil, []string{"data.redx"}, "need data.database.kind redx"},
	}
	for _, c := range bad {
		err := ext(c.db, c.hosts, c.svcs...)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%+v: %v (want %q)", c.db, err, c.want)
		}
	}
	m := withData(&Data{Database: DataDatabase{Kind: "postgres", Mode: "user", Reason: "x"}, Storage: &DataStorage{Kind: "gendragoon", Purpose: []string{"media"}}}, nil)
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "external database cannot declare") {
		t.Fatal(err)
	}
}
