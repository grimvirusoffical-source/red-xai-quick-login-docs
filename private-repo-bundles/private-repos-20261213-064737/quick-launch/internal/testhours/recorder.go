package testhours

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"time"
)

// Session describes what to record.
type Session struct {
	AppID       string
	BuildID     int64
	PayloadRoot string
	Account     int64
	Key         ed25519.PrivateKey
	Source      string // default quicklaunch-recorder
}

// RunAndRecord starts cmd, waits for it to exit, and returns a signed record of the session.
// Active time is the process's wall-clock lifetime (QuickLaunch does not watch input); a process
// killed by a signal or exiting non-zero is marked crashed.
func RunAndRecord(ctx context.Context, s Session, cmd *exec.Cmd, now func() time.Time) (Signed, error) {
	if now == nil {
		now = time.Now
	}
	if s.Key == nil || s.BuildID <= 0 || s.Account <= 0 || s.AppID == "" {
		return Signed{}, errors.New("recording needs a device key, appId, buildId and a store account")
	}
	start := now().UTC().Truncate(time.Second)
	err := cmd.Start()
	if err != nil {
		return Signed{}, err
	}
	err = cmd.Wait()
	end := now().UTC().Truncate(time.Second)
	if !end.After(start) {
		end = start.Add(time.Second)
	}
	exit, crashed := 0, false
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		exit = ee.ExitCode()
		crashed = true
	} else if err != nil {
		return Signed{}, err
	}
	if d := end.Sub(start); d > MaxSessionSeconds*time.Second {
		start = end.Add(-MaxSessionSeconds * time.Second)
	}
	return Manual(s, start, end, exit, crashed), nil
}

// Manual signs a record for a known interval (used by RunAndRecord and by the launcher hook).
func Manual(s Session, start, end time.Time, exit int, crashed bool) Signed {
	src := s.Source
	if src == "" {
		src = "quicklaunch-recorder"
	}
	r := Record{SessionID: NewSessionID(), AppID: s.AppID, BuildID: s.BuildID, PayloadRoot: s.PayloadRoot, Account: s.Account,
		StartedAt: start.UTC().Format(time.RFC3339), EndedAt: end.UTC().Format(time.RFC3339), ActiveSeconds: int64(end.Sub(start) / time.Second),
		ExitCode: exit, Crashed: crashed, Platform: runtime.GOOS + "/" + runtime.GOARCH, Source: src}
	return Sign(r, s.Key)
}

// Queue keeps signed records on disk until the store accepted them.
type Queue struct{ Dir string }

func (q Queue) Put(s Signed) error {
	if err := os.MkdirAll(q.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := filepath.Join(q.Dir, ".tmp-"+s.Record.SessionID)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(q.Dir, s.Record.SessionID+".json"))
}

// All returns queued (pending) records, oldest first.
func (q Queue) All() ([]Signed, error) {
	ents, err := os.ReadDir(q.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Signed
	for _, e := range ents {
		if filepath.Ext(e.Name()) != ".json" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(q.Dir, e.Name()))
		if err != nil {
			continue
		}
		var s Signed
		if json.Unmarshal(b, &s) == nil {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Record.StartedAt < out[j].Record.StartedAt })
	return out, nil
}

// Done moves a record to the sent folder (kept for the local preview).
func (q Queue) Done(id string) error {
	sent := filepath.Join(q.Dir, "sent")
	if err := os.MkdirAll(sent, 0o700); err != nil {
		return err
	}
	return os.Rename(filepath.Join(q.Dir, id+".json"), filepath.Join(sent, id+".json"))
}

// Sent returns records already accepted by the store.
func (q Queue) Sent() ([]Signed, error) { return Queue{Dir: filepath.Join(q.Dir, "sent")}.All() }
