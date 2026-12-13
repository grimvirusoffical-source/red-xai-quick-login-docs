package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRecorder struct {
	mu                  sync.Mutex
	starts, beats, ends int
	build               int64
	refuse              bool
}

func (f *fakeRecorder) StartTestSession(_ context.Context, b int64) (*TestSessionRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	f.build = b
	if f.refuse {
		return nil, errors.New("not_tester: you are not an accepted tester")
	}
	return &TestSessionRef{ID: 42, Ticket: "t", Every: 20 * time.Millisecond}, nil
}

func (f *fakeRecorder) TestHeartbeat(context.Context, *TestSessionRef) error {
	f.mu.Lock()
	f.beats++
	f.mu.Unlock()
	return nil
}

func (f *fakeRecorder) EndTestSession(context.Context, *TestSessionRef) error {
	f.mu.Lock()
	f.ends++
	f.mu.Unlock()
	return nil
}

// C17: a tester build records a test session (start, heartbeats, end) for as long as it runs; a reviewed
// build records nothing; a refusal never stops the app.
func TestLauncherRecordsTestSessionsForTesterBuilds(t *testing.T) {
	if _, err := exec.LookPath("sleep"); err != nil {
		t.Skip()
	}
	p := newPKI(t)
	l := newLauncher(t, p)
	const id = "com.acme.tested"
	if _, err := l.InstallFile(p.packFiles(t, id, 1, map[string]string{"App.app/Contents/MacOS/App": "#!/bin/sh\nsleep 0.3\n"}, nil), InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	st := &SettingsStore{Dir: l.Dir + "/settings"}
	rec := &fakeRecorder{}
	ls := &Launches{L: l, Host: NewHost(l, st), Settings: st, Tests: func() TestRecorder { return rec }}
	run1 := func() *Run {
		t.Helper()
		r, err := ls.Prepare(id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ls.Go(r.ID); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := r.WaitDone(ctx); err != nil {
			t.Fatal(err)
		}
		return r
	}
	// reviewed (not a tester build): nothing recorded
	if r := run1(); rec.starts != 0 || r.TestNote() != "" {
		t.Fatalf("%+v %q", rec, r.TestNote())
	}
	// mark it as a tester build (what a signed tester receipt sets at install)
	in, err := l.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	in.TesterBuild = 777
	if err := l.writeState(in); err != nil {
		t.Fatal(err)
	}
	r := run1()
	rec.mu.Lock()
	if rec.starts != 1 || rec.build != 777 || rec.beats < 2 || rec.ends != 1 {
		t.Fatalf("%+v", rec)
	}
	rec.refuse = true
	rec.mu.Unlock()
	if !strings.Contains(r.TestNote(), "test session 42 recorded") {
		t.Fatal(r.TestNote())
	}
	r = run1() // a refusal: the app still ran and ended normally
	if !strings.Contains(r.TestNote(), "not recorded: not_tester") {
		t.Fatal(r.TestNote())
	}
}

// The StoreClient side of C17 speaks docs/QUICKLAUNCH_API.md's test-session contract.
func TestStoreClientTestSessionCalls(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		got = append(got, r.Method+" "+r.URL.Path+" dev="+r.Header.Get("X-RA-Device")+" auth="+strconv.FormatBool(r.Header.Get("Authorization") == "Bearer tok"))
		switch r.URL.Path {
		case "/v1/test-sessions":
			if body["buildId"] != float64(777) || body["heartbeats"] != true {
				t.Errorf("start body %v", body)
			}
			w.WriteHeader(201)
			w.Write([]byte(`{"session":{"id":9},"ticket":"tk","heartbeatMs":300000}`))
		default:
			if body["ticket"] != "tk" {
				t.Errorf("ticket %v", body)
			}
			w.Write([]byte(`{}`))
		}
	}))
	defer srv.Close()
	c := &StoreClient{Base: srv.URL, CacheDir: t.TempDir(), Token: "tok", DeviceID: "dev-1234"}
	ctx := context.Background()
	ref, err := c.StartTestSession(ctx, 777)
	if err != nil || ref.ID != 9 || ref.HeartbeatMs != 300000 {
		t.Fatalf("%+v %v", ref, err)
	}
	if err := c.TestHeartbeat(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := c.EndTestSession(ctx, ref); err != nil {
		t.Fatal(err)
	}
	want := "POST /v1/test-sessions dev=dev-1234 auth=true|POST /v1/test-sessions/9/heartbeat dev=dev-1234 auth=true|POST /v1/test-sessions/9/end dev=dev-1234 auth=true"
	if strings.Join(got, "|") != want {
		t.Fatal(strings.Join(got, "|"))
	}
}
