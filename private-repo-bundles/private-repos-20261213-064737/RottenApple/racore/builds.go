package racore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"rottenapple/rarxai"
	"rottenapple/services"
)

// Chunked, resumable build upload (SPEC §11.3 / §19):
//
//	init   → POST   /v1/uploads                     {size, sha256}
//	chunk  → PUT    /v1/uploads/{id}/chunks/{n}     body = chunk, X-Chunk-SHA256 header
//	status → GET    /v1/uploads/{id}
//	commit → POST   /v1/uploads/{id}/commit
//
// Chunks land in a staging directory with one marker file per received chunk, so a client can
// resume after any interruption (and after an ra-core restart) by asking which chunks exist.
// Commit re-hashes the whole file, runs the same verifier the launcher runs, checks the services
// against the key and the team, stores the build in a RedX pack, and only then writes the Build
// record. Nothing becomes visible as a Build until the pack is stored.

const uploadTTL = 24 * 60 * 60 // seconds

var tokenOK = func(s string) bool {
	if len(s) != 22 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func (s *Service) uploadLock(token string) *sync.RWMutex {
	l, _ := s.ulocks.LoadOrStore(token, &sync.RWMutex{})
	return l.(*sync.RWMutex)
}

func (s *Service) stagingPath(token string) (string, error) {
	if s.cfg.StagingDir == "" {
		return "", errors.New("racore: StagingDir is not configured")
	}
	if !tokenOK(token) {
		return "", errNotFound
	}
	return filepath.Join(s.cfg.StagingDir, token), nil
}

// UploadInfo is what init and status return.
type UploadInfo struct {
	ID        string  `json:"id"`
	Size      int64   `json:"size"`
	ChunkSize int64   `json:"chunkSize"`
	Chunks    int64   `json:"chunks"`
	Received  []int64 `json:"received"`
	State     string  `json:"state"`
	BuildID   int64   `json:"buildId,omitempty"`
}

func chunkCount(size, chunk int64) int64 { return (size + chunk - 1) / chunk }

// InitUpload starts an upload for the key's team.
func (s *Service) InitUpload(ctx context.Context, a *KeyAuth, size int64, sha string) (*UploadInfo, error) {
	return s.InitDeviceUpload(ctx, a, size, sha, nil)
}

// InitDeviceUpload is InitUpload with the registered device's signature over a fresh challenge (devices.go).
func (s *Service) InitDeviceUpload(ctx context.Context, a *KeyAuth, size int64, sha string, proof *DeviceProof) (*UploadInfo, error) {
	if err := s.paused(ctx, KillUploads); err != nil {
		return nil, err
	}
	sha = strings.ToLower(sha)
	if size <= 0 || size > s.cfg.MaxUploadBytes {
		return nil, aerr(413, "bad_size", "size must be between 1 and %d bytes", s.cfg.MaxUploadBytes)
	}
	if len(sha) != 64 {
		return nil, aerr(400, "bad_sha256", "sha256 must be 64 hex characters")
	}
	if _, err := hex.DecodeString(sha); err != nil {
		return nil, aerr(400, "bad_sha256", "sha256 must be 64 hex characters")
	}
	device, err := s.checkDeviceProof(ctx, a, size, sha, proof)
	if err != nil {
		return nil, err
	}
	s.auditKeyUse(ctx, a, "upload.start", fmt.Sprintf("device:%d size:%d", device, size))
	// open-upload limit per team (volatile records expire by themselves)
	recs, err := s.st.List(ctx, fSessions, "Upload")
	if err != nil {
		return nil, err
	}
	open := 0
	for _, r := range recs {
		var u Upload
		if err := DecodeRecord(r.ID, r.Body, &u); err != nil {
			return nil, err
		}
		if u.Team == a.Team.ID && u.State == "open" {
			open++
		}
	}
	if open >= s.cfg.MaxOpenUploads {
		return nil, aerr(429, "too_many_uploads", "this team already has %d open uploads", open)
	}
	tok, err := RandBase62(22)
	if err != nil {
		return nil, err
	}
	dir, err := s.stagingPath(tok)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "data"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	err = f.Truncate(size) // sparse
	f.Close()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	u := &Upload{ID: hid(tok), Token: tok, Team: a.Team.ID, Account: a.Account.ID, Key: a.Key.ID, Size: size, SHA256: sha, Device: device,
		ChunkSize: s.cfg.UploadChunk, State: "open", CreatedMs: s.nowMs()}
	if err := s.put(ctx, fSessions, "Upload", u.ID, u, &TTL{Seconds: uploadTTL}); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &UploadInfo{ID: tok, Size: size, ChunkSize: u.ChunkSize, Chunks: chunkCount(size, u.ChunkSize), Received: []int64{}, State: "open"}, nil
}

// loadUpload returns the upload if it belongs to the key's team; otherwise it looks missing.
func (s *Service) loadUpload(ctx context.Context, a *KeyAuth, token string) (*Upload, error) {
	if !tokenOK(token) {
		return nil, errNotFound
	}
	var u Upload
	ok, err := s.getKeyed(ctx, fSessions, "Upload", token, &u, func() string { return u.Token })
	if err != nil {
		return nil, err
	}
	if !ok || u.Team != a.Team.ID || (u.Key != 0 && u.Key != authKeyID(a)) { // an upload belongs to the key that started it (QA B4)
		return nil, errNotFound
	}
	return &u, nil
}

func (s *Service) receivedChunks(token string) ([]int64, error) {
	dir, err := s.stagingPath(token)
	if err != nil {
		return nil, err
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []int64{}
	for _, e := range ents {
		if n, ok := strings.CutSuffix(e.Name(), ".ok"); ok {
			if i, err := strconv.ParseInt(n, 10, 64); err == nil {
				out = append(out, i)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// UploadStatus reports which chunks are present.
func (s *Service) UploadStatus(ctx context.Context, a *KeyAuth, token string) (*UploadInfo, error) {
	u, err := s.loadUpload(ctx, a, token)
	if err != nil {
		return nil, err
	}
	info := &UploadInfo{ID: token, Size: u.Size, ChunkSize: u.ChunkSize, Chunks: chunkCount(u.Size, u.ChunkSize), State: u.State, BuildID: u.BuildID}
	if u.State == "committed" {
		info.Received = []int64{}
		return info, nil
	}
	info.Received, err = s.receivedChunks(token)
	return info, err
}

// PutChunk stores chunk n. The sha256 of the body must be supplied and match. Re-sending a chunk
// that is already stored is fine (it overwrites with identical verified bytes).
func (s *Service) PutChunk(ctx context.Context, a *KeyAuth, token string, n int64, sha string, body io.Reader) error {
	u, err := s.loadUpload(ctx, a, token)
	if err != nil {
		return err
	}
	if u.State != "open" {
		return aerr(409, "upload_closed", "this upload is %s", u.State)
	}
	chunks := chunkCount(u.Size, u.ChunkSize)
	if n < 0 || n >= chunks {
		return aerr(400, "bad_chunk", "chunk must be between 0 and %d", chunks-1)
	}
	want := u.ChunkSize
	if n == chunks-1 {
		want = u.Size - n*u.ChunkSize
	}
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) != 64 {
		return aerr(400, "bad_sha256", "the X-Chunk-SHA256 header is required")
	}
	buf := make([]byte, want)
	if _, err := io.ReadFull(body, buf); err != nil {
		return aerr(400, "short_chunk", "chunk %d must be exactly %d bytes", n, want)
	}
	var extra [1]byte
	if k, _ := body.Read(extra[:]); k > 0 {
		return aerr(400, "long_chunk", "chunk %d must be exactly %d bytes", n, want)
	}
	sum := sha256.Sum256(buf)
	if hex.EncodeToString(sum[:]) != sha {
		return aerr(422, "chunk_hash_mismatch", "chunk %d does not match its sha256", n)
	}
	l := s.uploadLock(token)
	l.RLock()
	defer l.RUnlock()
	dir, err := s.stagingPath(token)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "data"), os.O_WRONLY, 0)
	if err != nil {
		return aerr(409, "upload_closed", "this upload is no longer accepting chunks")
	}
	defer f.Close()
	if _, err := f.WriteAt(buf, n*u.ChunkSize); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	marker := filepath.Join(dir, strconv.FormatInt(n, 10)+".ok")
	return os.WriteFile(marker, []byte(sha), 0o600)
}

// AbortUpload deletes an open upload.
func (s *Service) AbortUpload(ctx context.Context, a *KeyAuth, token string) error {
	u, err := s.loadUpload(ctx, a, token)
	if err != nil {
		return err
	}
	if u.State == "committed" {
		return aerr(409, "upload_closed", "this upload is committed")
	}
	l := s.uploadLock(token)
	l.Lock()
	defer l.Unlock()
	if err := s.st.Delete(ctx, fSessions, "Upload", u.ID); err != nil {
		return err
	}
	dir, err := s.stagingPath(token)
	if err == nil {
		os.RemoveAll(dir)
	}
	s.ulocks.Delete(token)
	return nil
}

// SweepStaging removes staging directories whose upload record has expired.
func (s *Service) SweepStaging(ctx context.Context) (int, error) {
	if s.cfg.StagingDir == "" {
		return 0, nil
	}
	ents, err := os.ReadDir(s.cfg.StagingDir)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, e := range ents {
		if !e.IsDir() || !tokenOK(e.Name()) {
			continue
		}
		var u Upload
		ok, err := s.getKeyed(ctx, fSessions, "Upload", e.Name(), &u, func() string { return u.Token })
		if err != nil {
			return removed, err
		}
		if !ok {
			os.RemoveAll(filepath.Join(s.cfg.StagingDir, e.Name()))
			removed++
		}
	}
	return removed, nil
}

// CommitResult is returned by CommitUpload.
type CommitResult struct {
	Build    *Build
	Existing bool // the upload had already been committed; this is the same build
}

func mapVerifyError(err error) error {
	var und *services.UndeclaredError
	switch {
	case errors.As(err, &und):
		ids := map[string]bool{}
		for _, f := range und.Findings {
			ids[f.Service] = true
		}
		var l []string
		for id := range ids {
			l = append(l, id)
		}
		sort.Strings(l)
		return aerr(422, "undeclared_services", "the build uses services it did not declare: %s", strings.Join(l, ", "))
	case errors.Is(err, rarxai.ErrSignature):
		return aerr(422, "bad_signature", "the package signature is not valid")
	case errors.Is(err, rarxai.ErrChain):
		return aerr(422, "bad_certificate", "the signing certificate is not accepted: %v", err)
	case errors.Is(err, rarxai.ErrManifest), errors.Is(err, rarxai.ErrArchive), errors.Is(err, rarxai.ErrFormat):
		return aerr(422, "bad_package", "the package is not valid: %v", err)
	}
	return aerr(422, "bad_package", "the package is not valid: %v", err)
}

// CommitUpload assembles, verifies and stores the build. It is idempotent: committing twice
// returns the same build.
func (s *Service) CommitUpload(ctx context.Context, a *KeyAuth, token string) (*CommitResult, error) {
	u, err := s.loadUpload(ctx, a, token)
	if err != nil {
		return nil, err
	}
	l := s.uploadLock(token)
	l.Lock()
	defer l.Unlock()

	buildID := hid("build:" + token)
	if existing, err := s.getBuild(ctx, buildID); err != nil {
		return nil, err
	} else if existing != nil { // an earlier commit got as far as writing the Build
		if err := s.finishCommit(ctx, u, existing); err != nil {
			return nil, err
		}
		return &CommitResult{Build: existing, Existing: true}, nil
	}
	if u.State != "open" && u.State != "committing" {
		return nil, aerr(409, "upload_closed", "this upload is %s", u.State)
	}
	res, err := s.commitLocked(ctx, a, u, token, buildID)
	if err != nil {
		// A refusal is final for this upload: close it so the client starts a fresh one and the
		// team's open-upload slot is freed. "Incomplete" is the only retryable refusal.
		if ae, ok := err.(*APIError); ok && ae.Code != "incomplete_upload" && ae.Status/100 == 4 {
			u.State = "failed"
			if perr := s.put(ctx, fSessions, "Upload", u.ID, u, &TTL{Seconds: uploadTTL}); perr != nil {
				s.cfg.Logf("close failed upload: %v", perr)
			}
			if dir, derr := s.stagingPath(token); derr == nil {
				os.RemoveAll(dir)
			}
		}
		return nil, err
	}
	return res, nil
}

func (s *Service) commitLocked(ctx context.Context, a *KeyAuth, u *Upload, token string, buildID int64) (*CommitResult, error) {

	dir, err := s.stagingPath(token)
	if err != nil {
		return nil, err
	}
	got, err := s.receivedChunks(token)
	if err != nil {
		return nil, aerr(409, "upload_closed", "the upload data is gone; start again")
	}
	chunks := chunkCount(u.Size, u.ChunkSize)
	if int64(len(got)) != chunks {
		return nil, aerr(409, "incomplete_upload", "%d of %d chunks received", len(got), chunks)
	}
	path := filepath.Join(dir, "data")
	fileSHA, err := hashFile(path)
	if err != nil {
		return nil, err
	}
	if fileSHA != u.SHA256 {
		return nil, aerr(422, "sha_mismatch", "the assembled file does not match the sha256 given at init")
	}

	// verify exactly as the launcher will
	ver, err := rarxai.VerifyFile(path, rarxai.VerifyOptions{Chain: rarxai.ChainPolicy{Roots: s.cfg.Roots, Production: s.cfg.Production, Now: s.now(), Revoked: s.revoked}})
	if err != nil {
		return nil, mapVerifyError(err)
	}
	m := ver.Manifest
	team, err := s.Team(ctx, a.Team.ID)
	if err != nil {
		return nil, err
	}
	if team.CertTeamID == "" || ver.Leaf.Subject.TeamID != team.CertTeamID { // rxalink.go
		return nil, aerr(422, "wrong_team", "the signing certificate belongs to a different team")
	}
	if err := s.checkDevHubUpload(ctx, a, team, ver.Leaf, m, u.Device); err != nil {
		return nil, err
	}
	res := services.Check(m.ServiceIDs(), team.Unlocked(), a.Key.KeyServices())
	if !res.OK() {
		var parts []string
		for _, r := range res.Rejected {
			parts = append(parts, r.ID+" ("+r.Reason+")")
		}
		return nil, aerr(422, "service_not_permitted", "services refused: %s", strings.Join(parts, ", "))
	}

	// The splash is the store's: only a team holding the Mega developer license may ship a custom splash or
	// skip it (SPEC §14.2). The launcher enforces the same rule again at launch from the status ticket.
	if mode := m.Launcher.Splash.Mode; mode == "custom" || mode == "skip" {
		ok, err := s.TeamHasEntitlement(ctx, team.ID, EntDevMega)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, aerr(403, "mega_required", "a %s splash needs the Mega developer license; without it the Rotten Apple splash always plays (set launcher.splash.mode to \"default\")", mode)
		}
	}

	// app ownership and build number (checked again under the lock below)
	if err := s.checkApp(ctx, team.ID, m.AppID, m.Build); err != nil {
		return nil, err
	}
	u.State = "committing"
	if err := s.put(ctx, fSessions, "Upload", u.ID, u, &TTL{Seconds: uploadTTL}); err != nil {
		return nil, err
	}

	// store the pack first; the Build record is what makes it visible
	packName := fmt.Sprintf("t%d-%s", team.ID, token)
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	err = s.st.PackPut(ctx, packBuilds, packName, f, u.Size, fileSHA)
	f.Close()
	if err != nil {
		return nil, fmt.Errorf("store build: %w", err)
	}
	b := &Build{ID: buildID, Team: team.ID, Account: a.Account.ID, AppID: m.AppID, Version: m.Version, BuildNum: m.Build, Channel: m.Channel,
		State: "uploaded", PayloadRoot: ver.Root, FileSHA256: fileSHA, Size: u.Size, Declared: m.ServiceIDs(), Allowed: nonNil(res.Allowed),
		Pending: nonNil(res.Pending), PackName: packName, CertFingerprint: ver.Leaf.Fingerprint(), CreatedMs: s.nowMs(),
		AgeRating: m.Age.Rating, ContentFlags: nonNil(m.Age.ContentFlags), DataJSON: dataJSON(m), Platforms: nonNil(m.PlatformKeys()),
		HubFormat: hubPackage(ver.Leaf, m)}
	s.mu.Lock()
	err = s.recordBuild(ctx, b)
	s.mu.Unlock()
	if err != nil {
		if _, ok := err.(*APIError); ok { // lost a race on the build number: nothing was recorded
			if derr := s.st.PackDelete(ctx, packBuilds, packName); derr != nil {
				s.cfg.Logf("pack cleanup failed: %v", derr)
			}
		}
		return nil, err
	}
	if err := s.finishCommit(ctx, u, b); err != nil {
		return nil, err
	}
	s.auditKeyUse(ctx, a, "upload.commit", fmt.Sprintf("%s %s #%d", b.AppID, b.Version, b.BuildNum))
	return &CommitResult{Build: b}, nil
}

func nonNil(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func (s *Service) getBuild(ctx context.Context, id int64) (*Build, error) {
	var b Build
	ok, err := s.get(ctx, fBuilds, "Build", id, &b)
	if err != nil || !ok {
		return nil, err
	}
	return &b, nil
}

// checkApp refuses an upload for an app id another team owns, or a build number that is not newer.
func (s *Service) checkApp(ctx context.Context, team int64, appID string, build int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkAppLocked(ctx, team, appID, build)
}

func (s *Service) checkAppLocked(ctx context.Context, team int64, appID string, build int) error {
	// the catalog is the other claim on an app id (first claim wins)
	if owner, err := s.catalogOwnerLocked(ctx, appID); err != nil {
		return err
	} else if owner != 0 && owner != team {
		return aerr(409, "app_owned_by_other_team", "app id %q belongs to another team", appID)
	}
	var app App
	ok, err := s.getKeyed(ctx, fBuilds, "App", appID, &app, func() string { return app.AppID })
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}
	if app.Team != team {
		return aerr(409, "app_owned_by_other_team", "app id %q belongs to another team", appID)
	}
	if build <= app.LatestBuild {
		return aerr(409, "build_not_newer", "build %d is not newer than the latest uploaded build %d", build, app.LatestBuild)
	}
	return nil
}

// recordBuild writes the Build then updates the app record. Callers hold s.mu.
func (s *Service) recordBuild(ctx context.Context, b *Build) error {
	if err := s.checkAppLocked(ctx, b.Team, b.AppID, b.BuildNum); err != nil {
		return err
	}
	if err := s.put(ctx, fBuilds, "Build", b.ID, b, nil); err != nil {
		return err
	}
	return s.bumpApp(ctx, b)
}

func (s *Service) bumpApp(ctx context.Context, b *Build) error {
	var app App
	ok, err := s.getKeyed(ctx, fBuilds, "App", b.AppID, &app, func() string { return app.AppID })
	if err != nil {
		return err
	}
	if !ok {
		app = App{ID: hid(b.AppID), AppID: b.AppID, Team: b.Team, CreatedMs: s.nowMs()}
	}
	if app.Team != b.Team || b.BuildNum <= app.LatestBuild {
		return nil
	}
	app.LatestBuild = b.BuildNum
	return s.put(ctx, fBuilds, "App", app.ID, &app, nil)
}

// finishCommit marks the upload committed, repairs the app record if a crash skipped it, and
// removes the staging data.
func (s *Service) finishCommit(ctx context.Context, u *Upload, b *Build) error {
	s.mu.Lock()
	err := s.bumpApp(ctx, b)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	u.State, u.BuildID = "committed", b.ID
	if err := s.put(ctx, fSessions, "Upload", u.ID, u, &TTL{Seconds: uploadTTL}); err != nil {
		return err
	}
	if dir, err := s.stagingPath(u.Token); err == nil {
		os.RemoveAll(dir)
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ListBuilds returns a team's builds, newest first. The caller must already be known to belong to the team.
func (s *Service) ListBuilds(ctx context.Context, team int64) ([]Build, error) {
	recs, err := s.st.List(ctx, fBuilds, "Build")
	if err != nil {
		return nil, err
	}
	var out []Build
	for _, r := range recs {
		var b Build
		if err := DecodeRecord(r.ID, r.Body, &b); err != nil {
			return nil, err
		}
		if b.Team == team {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedMs > out[j].CreatedMs })
	return out, nil
}

// OpenBuildPack streams a stored build.
func (s *Service) OpenBuildPack(ctx context.Context, team, buildID int64) (io.ReadCloser, *Build, error) {
	b, err := s.getBuild(ctx, buildID)
	if err != nil {
		return nil, nil, err
	}
	if b == nil || b.Team != team {
		return nil, nil, errNotFound
	}
	rc, err := s.st.PackGet(ctx, packBuilds, b.PackName)
	return rc, b, err
}
