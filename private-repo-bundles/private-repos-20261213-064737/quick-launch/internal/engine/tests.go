package engine

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"quicklaunch/internal/secrets"
	"quicklaunch/internal/storeapi"
	"quicklaunch/internal/testhours"
)

// Test hours. The store counts server-timed sessions (ra-core POST /v1/test-sessions and
// /v1/test-sessions/{id}/end, tickets minted by the store). QuickLaunch opens a session when the tester
// starts the build and ends it when the build exits, and keeps a signed local record of each session
// (evidence for reviewers and an offline preview; the store does not count local records).

const ticketPrefix = "testsession."

func (e *Engine) log() testhours.Queue {
	return testhours.Queue{Dir: filepath.Join(e.Home, "testdata")}
}

// DeviceKey returns this computer's test-session signing key, creating it once.
func (e *Engine) DeviceKey() (ed25519.PrivateKey, error) {
	h, err := e.secret(SecDeviceKey)
	if err != nil {
		return nil, err
	}
	if h != "" {
		k, err := hex.DecodeString(h)
		if err == nil && len(k) == ed25519.PrivateKeySize {
			return k, nil
		}
		return nil, errors.New("the device key in the secret store is damaged")
	}
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	return k, e.setSecret(SecDeviceKey, hex.EncodeToString(k), "QuickLaunch")
}

// DeviceID is this computer's test device id (sent as X-RA-Device; the store keeps a keyed hash).
func (e *Engine) DeviceID() (string, error) {
	k, err := e.DeviceKey()
	if err != nil {
		return "", err
	}
	return "ql-" + testhours.DeviceID(k.Public().(ed25519.PublicKey)), nil
}

// OpenTest is a running test session.
type OpenTest struct {
	StoreSession int64     `json:"storeSession"` // 0 = offline (the store has no test-session route)
	BuildID      int64     `json:"buildId"`
	AppID        string    `json:"appId"`
	PayloadRoot  string    `json:"payloadRoot"`
	Account      int64     `json:"account"`
	Started      time.Time `json:"started"`
	CapMs        int64     `json:"capMs"`
	Note         string    `json:"note,omitempty"`
}

// TestResult is a finished session.
type TestResult struct {
	Record   testhours.Signed    `json:"record"`
	Progress *testhours.Progress `json:"progress"`
	Counted  bool                `json:"countedByStore"`
	Notes    []string            `json:"notes,omitempty"`
}

func (e *Engine) testAccount(ctx context.Context) (int64, error) {
	if a := e.Config().Store.Account; a != 0 {
		return a, nil
	}
	if id, err := e.Identity(ctx); err == nil && id.Account != 0 {
		return id.Account, nil
	}
	return 0, errors.New("sign in to the store with a profile token first (test time is counted per Red-XAI Account)")
}

// StartTest opens a test session for a build. The ticket stays in the secret store until the end.
func (e *Engine) StartTest(ctx context.Context, buildID int64, appID, payloadRoot string) (*OpenTest, error) {
	if buildID <= 0 {
		return nil, errors.New("give the build id")
	}
	if u, ok := e.FindUpload(buildID); ok {
		appID, payloadRoot = firstOf(appID, u.AppID), firstOf(payloadRoot, u.PayloadRoot)
	}
	acct, err := e.testAccount(ctx)
	if err != nil {
		return nil, err
	}
	dev, err := e.DeviceID()
	if err != nil {
		return nil, err
	}
	c, err := e.TokenClient()
	if err != nil {
		return nil, err
	}
	o := &OpenTest{BuildID: buildID, AppID: appID, PayloadRoot: payloadRoot, Account: acct, Started: e.Now()}
	st, err := c.StartTestSession(ctx, buildID, dev)
	switch {
	case storeapi.IsNotFound(err):
		o.Note = "offline: this store has no test-session route (or does not know this build); the session is kept as a local record only and does not count"
		if appID == "" {
			return nil, errors.New("give the app id (this computer did not upload that build)")
		}
		return o, nil
	case err != nil:
		return nil, err
	}
	o.StoreSession, o.CapMs = st.Session.ID, st.CapMs
	o.Started = time.UnixMilli(st.Session.StartMs)
	o.AppID = firstOf(o.AppID, st.Session.AppID)
	if err := e.Secrets.Set(ticketPrefix+strconv.FormatInt(st.Session.ID, 10), []byte(st.Ticket),
		secrets.SetOptions{Category: "QuickLaunch", Note: fmt.Sprintf("open test session for build %d (%s)", buildID, o.AppID)}); err != nil {
		return nil, err
	}
	every := e.HeartbeatEvery
	if every <= 0 {
		every = DefaultHeartbeatEvery
		if st.HeartbeatMs > 0 && time.Duration(st.HeartbeatMs)*time.Millisecond < every {
			every = time.Duration(st.HeartbeatMs) * time.Millisecond
		}
	}
	e.startHeartbeat(o.StoreSession, every)
	return o, nil
}

// DefaultHeartbeatEvery is how often an open test session tells the store it is still running. ra-core
// counts a session only up to its last heartbeat once it has been silent for 15 minutes, so without
// heartbeats a session longer than that counts 0 (QA B13).
const DefaultHeartbeatEvery = 60 * time.Second

type heartbeat struct {
	stop chan struct{}
	done chan struct{}
	n    int
	err  error // the error that stopped it, if any
}

// startHeartbeat runs one goroutine per open store session until EndTest stops it (or the store says the
// session is over). It is detached from the caller's context: the session outlives the start request.
func (e *Engine) startHeartbeat(id int64, every time.Duration) {
	h := &heartbeat{stop: make(chan struct{}), done: make(chan struct{})}
	e.mu.Lock()
	if e.beats == nil {
		e.beats = map[int64]*heartbeat{}
	}
	if old := e.beats[id]; old != nil {
		e.mu.Unlock()
		return
	}
	e.beats[id] = h
	e.mu.Unlock()
	go func() {
		defer close(h.done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-h.stop:
				return
			case <-t.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err := e.Heartbeat(ctx, id)
			cancel()
			e.mu.Lock()
			if err == nil {
				h.n++
			} else {
				h.err = err
			}
			e.mu.Unlock()
			var se *storeapi.Error
			if errors.As(err, &se) && se.Status >= 400 && se.Status < 500 && se.Status != 429 {
				return // session_ended, session_abandoned, bad_ticket: retrying cannot help
			}
		}
	}()
}

// stopHeartbeat stops a session's heartbeat and waits for it.
func (e *Engine) stopHeartbeat(id int64) {
	e.mu.Lock()
	h := e.beats[id]
	delete(e.beats, id)
	e.mu.Unlock()
	if h != nil {
		close(h.stop)
		<-h.done
	}
}

// Heartbeats reports how many heartbeats an open session has sent and the last error (tests, status).
func (e *Engine) Heartbeats(id int64) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if h := e.beats[id]; h != nil {
		return h.n, h.err
	}
	return 0, nil
}

// Heartbeat sends one heartbeat for an open store session now.
func (e *Engine) Heartbeat(ctx context.Context, id int64) error {
	t, err := e.Secrets.Get(ticketPrefix + strconv.FormatInt(id, 10))
	if err != nil {
		return fmt.Errorf("the ticket for test session %d is missing: %w", id, err)
	}
	defer secrets.Wipe(t)
	c, err := e.TokenClient()
	if err != nil {
		return err
	}
	return c.HeartbeatTestSession(ctx, id, string(t))
}

// EndTest closes a session (store clock) and writes the signed local record.
func (e *Engine) EndTest(ctx context.Context, o *OpenTest, exitCode int, crashed bool) (*TestResult, error) {
	k, err := e.DeviceKey()
	if err != nil {
		return nil, err
	}
	res := &TestResult{}
	if o.StoreSession != 0 {
		e.stopHeartbeat(o.StoreSession)
	}
	start, end := o.Started, e.Now()
	if o.StoreSession != 0 {
		name := ticketPrefix + strconv.FormatInt(o.StoreSession, 10)
		t, err := e.Secrets.Get(name)
		if err != nil {
			return nil, fmt.Errorf("the ticket for test session %d is missing: %w", o.StoreSession, err)
		}
		c, err := e.TokenClient()
		if err != nil {
			return nil, err
		}
		var ended *storeapi.EndedSession
		for i := 0; i < 3; i++ {
			if ended, err = c.EndTestSession(ctx, o.StoreSession, string(t)); err == nil {
				break
			}
			var se *storeapi.Error
			if errors.As(err, &se) && se.Status < 500 {
				break
			}
			time.Sleep(time.Duration(i+1) * time.Second)
		}
		secrets.Wipe(t)
		if err != nil {
			var se *storeapi.Error
			if errors.As(err, &se) && se.Code == "session_ended" {
				e.Secrets.Delete(name)
			}
			return nil, fmt.Errorf("could not end test session %d (run `quicklaunch test sync` to retry; the store caps an unended session at 4 hours): %w", o.StoreSession, err)
		}
		e.Secrets.Delete(name)
		start, end = time.UnixMilli(ended.Session.StartMs), time.UnixMilli(ended.Session.EndMs)
		p := ended.Progress.Progress()
		res.Progress, res.Counted = &p, true
	} else {
		res.Notes = append(res.Notes, o.Note)
	}
	if !end.After(start) {
		end = start.Add(time.Second)
	}
	s := testhours.Session{AppID: o.AppID, BuildID: o.BuildID, PayloadRoot: o.PayloadRoot, Account: o.Account, Key: k}
	rec := testhours.Manual(s, start.Truncate(time.Second), end.Truncate(time.Second), exitCode, crashed)
	if o.StoreSession != 0 {
		rec.Record.StoreSession = o.StoreSession
		rec = testhours.Sign(rec.Record, k)
	}
	if err := e.log().Put(rec); err != nil {
		return nil, err
	}
	res.Record = rec
	if res.Progress == nil {
		res.Progress, _ = e.TestProgress(ctx, o.BuildID)
	}
	return res, nil
}

// RecordInput describes a test session to record by running the build.
type RecordInput struct {
	AppID       string   `json:"appId"`
	BuildID     int64    `json:"buildId"`
	PayloadRoot string   `json:"payloadRoot"`
	Command     []string `json:"command"`
}

// RecordSession starts a store session, runs the tester's copy of the build until it exits, and ends
// the session. A non-zero exit or a signal is recorded as a crash.
func (e *Engine) RecordSession(ctx context.Context, in RecordInput) (*TestResult, error) {
	if len(in.Command) == 0 {
		return nil, errors.New("give the command that starts the build")
	}
	o, err := e.StartTest(ctx, in.BuildID, in.AppID, in.PayloadRoot)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(in.Command[0], in.Command[1:]...)
	exit, crashed := 0, false
	runErr := cmd.Run()
	var ee *exec.ExitError
	if errors.As(runErr, &ee) {
		exit, crashed = ee.ExitCode(), true
	} else if runErr != nil {
		crashed = true
		exit = -1
	}
	// end even if the caller's context was cancelled (Ctrl-C ends the session, it does not abandon it)
	res, err := e.EndTest(context.WithoutCancel(ctx), o, exit, crashed)
	if err != nil {
		return nil, err
	}
	if runErr != nil && ee == nil {
		res.Notes = append(res.Notes, "the build could not start: "+runErr.Error())
	}
	return res, nil
}

// ImportRecords adds records made elsewhere to the local evidence log (they are not counted by the store).
func (e *Engine) ImportRecords(recs []testhours.Signed) (int, error) {
	n := 0
	for _, s := range recs {
		if err := s.Verify(e.Now()); err != nil {
			return n, fmt.Errorf("record %s: %w", s.Record.SessionID, err)
		}
		if err := e.log().Put(s); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// Records lists the local evidence log, for one build or all (buildID 0).
func (e *Engine) Records(buildID int64) ([]testhours.Signed, error) {
	all, err := e.log().All()
	if err != nil || buildID == 0 {
		return all, err
	}
	var out []testhours.Signed
	for _, s := range all {
		if s.Record.BuildID == buildID {
			out = append(out, s)
		}
	}
	return out, nil
}

// SyncResult reports leftover sessions ended now.
type SyncResult struct {
	Ended   []int64  `json:"ended"`
	Failed  []string `json:"failed,omitempty"`
	Records int      `json:"localRecords"`
}

// SyncSessions ends test sessions left open (QuickLaunch was killed, or the network was down). Ending
// late never adds time beyond what the store would count anyway (it caps an open session at 4 h).
func (e *Engine) SyncSessions(ctx context.Context) (*SyncResult, error) {
	out := &SyncResult{}
	l, err := e.Secrets.List()
	if err != nil {
		return nil, err
	}
	for _, inf := range l {
		if !strings.HasPrefix(inf.Name, ticketPrefix) {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(inf.Name, ticketPrefix), 10, 64)
		if err != nil {
			continue
		}
		var b int64
		fmt.Sscanf(inf.Note, "open test session for build %d", &b)
		acct, _ := e.testAccount(ctx)
		o := &OpenTest{StoreSession: id, BuildID: b, Account: acct}
		if u, ok := e.FindUpload(b); ok {
			o.AppID, o.PayloadRoot = u.AppID, u.PayloadRoot
		}
		if o.AppID == "" {
			o.AppID = "unknown"
		}
		if _, err := e.EndTest(ctx, o, 0, false); err != nil {
			out.Failed = append(out.Failed, fmt.Sprintf("%d: %v", id, err))
			continue
		}
		out.Ended = append(out.Ended, id)
	}
	recs, _ := e.log().All()
	out.Records = len(recs)
	return out, nil
}

// TestProgress is the store's count for a build, or a local preview of this computer's records.
func (e *Engine) TestProgress(ctx context.Context, buildID int64) (*testhours.Progress, error) {
	if c, err := e.TokenClient(); err == nil {
		el, err := c.ReviewEligibility(ctx, buildID)
		if err == nil {
			p := el.Progress()
			return &p, nil
		}
		if !storeapi.IsNotFound(err) {
			return nil, err
		}
	}
	recs, _ := e.Records(buildID)
	p := testhours.Count(recs, buildID)
	return &p, nil
}
