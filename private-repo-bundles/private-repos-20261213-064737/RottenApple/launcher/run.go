package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Process is a started app.
type Process interface {
	PID() int
	Wait() error
	Kill() error
}

// Runner starts an installed app's entry with the launcher's environment.
type Runner interface {
	Start(entry string, env []string, dataDir string) (Process, error)
}

// ExecRunner starts the entry directly. On macOS an entry that is a .app bundle is opened through
// LaunchServices with `open -n -W`; THAT PATH IS WRITTEN BUT HAS NOT BEEN RUN (this machine is Linux), and
// because `open` is the parent, the socket's peer-pid check is skipped for such launches (the token still
// applies). Anything else is exec'd as a file.
type ExecRunner struct{}

type execProc struct{ cmd *exec.Cmd }

func (p *execProc) PID() int    { return p.cmd.Process.Pid }
func (p *execProc) Wait() error { return p.cmd.Wait() }
func (p *execProc) Kill() error { return p.cmd.Process.Kill() }

// IsBundle reports whether entry is a macOS .app directory.
func IsBundle(entry string) bool {
	st, err := os.Stat(entry)
	return err == nil && st.IsDir() && filepath.Ext(entry) == ".app"
}

func (ExecRunner) Start(entry string, env []string, dataDir string) (Process, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, err
	}
	if IsWebEntry(entry) { // an HTML project: the web runtime (webruntime.go)
		return StartWeb(entry, dataDir)
	}
	var cmd *exec.Cmd
	if IsBundle(entry) && runtime.GOOS != "darwin" {
		// Not a Mac: development and tests only. Run the bundle's main executable directly.
		exe, err := bundleExecutable(entry)
		if err != nil {
			return nil, err
		}
		entry = exe
	}
	if IsBundle(entry) {
		args := []string{"-n", "-W"}
		for _, e := range env {
			args = append(args, "--env", e)
		}
		cmd = exec.Command("/usr/bin/open", append(args, entry)...)
	} else {
		cmd = exec.Command(entry)
		cmd.Env = append([]string{"HOME=" + dataDir, "PATH=/usr/bin:/bin"}, env...)
	}
	cmd.Dir = dataDir
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &execProc{cmd}, nil
}

// Run is one pending or running launch.
type Run struct {
	ID      string        `json:"id"`
	App     string        `json:"app"`
	Plan    SplashPlan    `json:"plan"`
	Style   string        `json:"style"`
	Session *AppSession   `json:"-"`
	Proc    Process       `json:"-"`
	Started bool          `json:"started"`
	Done    chan struct{} `json:"-"`
	// Test records test hours when this is a tester build (C17); TestNote says how that went.
	Test *testRecording `json:"-"`
}

// TestNote says whether test hours are being recorded for this run ("" = not a tester build).
func (r *Run) TestNote() string { return r.Test.Note() }

// Launcher-side state for launches: which apps have played a splash today, and who is running.
type Launches struct {
	L        *Launcher
	Host     *Host
	Settings *SettingsStore
	Runner   Runner
	// MegaLicense says whether the app's developer team currently holds the Mega license. nil = read it
	// from the store's signed status ticket (Launcher.MegaFromStatus); a lapsed or unknown license reverts
	// to the Rotten Apple splash. Setting it is for tests and the dev-only --mega flag.
	MegaLicense func(appID string) bool
	// DataGate refuses to start an app that requires RedX without a live link (nil = no check).
	DataGate func(in *Installed) DataCheck
	// MaxRating returns the highest age rating the signed-in account may start ("" = no limit, only for a
	// development launcher with no store). Signed out it is "everyone" (QA B12). An installed app rated
	// above it does not start (a child signed in, or signed out, on a shared computer).
	MaxRating func() string
	// SignedIn reports whether an account is signed in (only used to word the refusal; QA B12: signed out
	// means MaxRating answers "everyone").
	SignedIn func() bool
	// Tests records test sessions for tester builds (C17); nil = do not record (no store signed in).
	Tests func() TestRecorder
	// ListenerEnv adds extra environment (none by default).
	Now func() time.Time

	mu   sync.Mutex
	runs map[string]*Run
}

func (ls *Launches) now() time.Time {
	if ls.Now != nil {
		return ls.Now()
	}
	return time.Now()
}

func (ls *Launches) firstToday(appID string) bool {
	p := filepath.Join(ls.L.Dir, "launches.json")
	m := map[string]string{}
	if b, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	today := ls.now().Format("2006-01-02")
	first := m[appID] != today
	if first {
		m[appID] = today
		b, _ := json.Marshal(m)
		_ = writeFileAtomic(p, b, 0o600)
	}
	return first
}

// Prepare decides the splash and opens the service socket. The process is not started until Go: the
// window plays the splash first.
func (ls *Launches) Prepare(appID string) (*Run, error) {
	in, err := ls.L.Get(appID)
	if err != nil {
		return nil, err
	}
	if err := ls.L.CheckStart(context.Background(), in); err != nil { // QA B6: fresh status on every launch
		return nil, err
	}
	if err := ls.L.CheckLicense(context.Background(), in.AppID); err != nil { // paid installs
		return nil, err
	}
	// QA B11: gate on the store-confirmed rating (receipt, fresh ticket), not only the manifest's
	if r := ls.L.EffectiveRating(in); ls.MaxRating != nil && r != "" {
		if max := ls.MaxRating(); !RatingAllowed(r, max) {
			if ls.SignedIn != nil && !ls.SignedIn() {
				return nil, fmt.Errorf("%w (app %s): signed out, only All-Ages apps start; sign in with an account allowed to start it", ErrAgeRating, r)
			}
			return nil, fmt.Errorf("%w (app %s)", ErrAgeRating, r)
		}
	}
	if why := ls.L.RevokedReason(in); why != "" {
		return nil, fmt.Errorf("%w: %s; you can remove it from the library", ErrRevoked, why)
	}
	if ls.DataGate != nil {
		if c := ls.DataGate(in); !c.OK {
			return nil, &DataNeededError{Check: c}
		}
	}
	vals := ls.Settings.List(in)
	custom, why := CustomSplashFor(in, buildDirOf(ls.L.appDir(appID), in.Entry))
	plan := PlanSplash(SplashInput{
		Mode:             in.SplashMode,
		MegaLicense:      ls.mega(appID),
		UserSkip:         vals["launcher.skipSplash"] == "true",
		ReduceMotion:     vals["launcher.reduceMotion"] == "true",
		FirstLaunchToday: ls.firstToday(appID),
		Custom:           custom,
	})
	if why != "" && plan.Kind != SplashReduced && plan.Kind != SplashNone {
		plan.Reason += "; " + why
	}
	sess, err := ls.Host.Start(appID)
	if err != nil {
		return nil, err
	}
	r := &Run{ID: randHex(8), App: appID, Plan: plan, Style: ls.Settings.EffectiveStyle(in), Session: sess, Done: make(chan struct{})}
	ls.mu.Lock()
	if ls.runs == nil {
		ls.runs = map[string]*Run{}
	}
	ls.runs[r.ID] = r
	ls.mu.Unlock()
	return r, nil
}

// Go starts the process for a prepared run and cleans up when it exits.
func (ls *Launches) Go(runID string) (*Run, error) {
	ls.mu.Lock()
	r := ls.runs[runID]
	if r == nil || r.Started {
		ls.mu.Unlock()
		return nil, errors.New("no such pending launch")
	}
	r.Started = true
	ls.mu.Unlock()
	in, err := ls.L.Get(r.App)
	if err != nil {
		ls.finish(r)
		return nil, err
	}
	runner := ls.Runner
	if runner == nil {
		runner = ExecRunner{}
	}
	entry := ls.L.EntryPath(in)
	p, err := runner.Start(entry, r.Session.Env(), ls.L.DataDir(r.App))
	if err != nil {
		ls.finish(r)
		return nil, fmt.Errorf("could not start %s: %w", in.Name, err)
	}
	r.Proc = p
	if in.TesterBuild != 0 && ls.Tests != nil {
		if rec := ls.Tests(); rec != nil {
			r.Test = startTestRecording(rec, in.TesterBuild)
		}
	}
	go func() {
		_ = p.Wait()
		ls.finish(r)
	}()
	return r, nil
}

func (ls *Launches) finish(r *Run) {
	r.Session.Close()
	r.Test.end()
	ls.mu.Lock()
	delete(ls.runs, r.ID)
	ls.mu.Unlock()
	select {
	case <-r.Done:
	default:
		close(r.Done)
	}
}

// Cancel abandons a prepared run (the window was closed during the splash).
func (ls *Launches) Cancel(runID string) {
	ls.mu.Lock()
	r := ls.runs[runID]
	ls.mu.Unlock()
	if r != nil && !r.Started {
		ls.finish(r)
	}
}

// RunFor returns the active run of an app, if any.
func (ls *Launches) RunFor(appID string) *Run {
	ls.mu.Lock()
	defer ls.mu.Unlock()
	for _, r := range ls.runs {
		if r.App == appID {
			return r
		}
	}
	return nil
}

// Force kills the app's process: the "Force Quit" offered after a window signal times out.
func (ls *Launches) Force(appID string) error {
	r := ls.RunFor(appID)
	if r == nil || r.Proc == nil {
		return errors.New("not running")
	}
	return r.Proc.Kill()
}

// Wait blocks until the run ends or ctx is done.
func (r *Run) WaitDone(ctx context.Context) error {
	select {
	case <-r.Done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// bundleExecutable finds Contents/MacOS/<the one executable> in a bundle.
func bundleExecutable(bundle string) (string, error) {
	ents, err := os.ReadDir(filepath.Join(bundle, "Contents", "MacOS"))
	if err != nil {
		return "", errors.New("this bundle has no Contents/MacOS to run")
	}
	var found string
	for _, e := range ents {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			if found != "" {
				return "", errors.New("this bundle has more than one executable")
			}
			found = filepath.Join(bundle, "Contents", "MacOS", e.Name())
		}
	}
	if found == "" {
		return "", errors.New("this bundle has no executable")
	}
	return found, nil
}

func (ls *Launches) mega(appID string) bool {
	if ls.MegaLicense != nil {
		return ls.MegaLicense(appID)
	}
	return ls.L.MegaFromStatus(appID)
}

// MaxRatingFrom asks the store, at each launch, which age ratings the signed-in account of sc may start
// (QA B7: the CLI does what the window does). The store not answering means all-ages only (fail closed).
func MaxRatingFrom(sc *StoreClient) func() string {
	return func() string {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		m, err := sc.Me(c)
		if err != nil || m.MaxRating == "" {
			return "everyone"
		}
		return m.MaxRating
	}
}
