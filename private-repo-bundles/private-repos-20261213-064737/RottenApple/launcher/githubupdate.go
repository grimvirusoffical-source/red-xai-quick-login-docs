package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"rottenapple/rarxai"
)

// R61 / SPEC §11.9: updates from an app's GitHub releases. GitHub is a transport only: the launcher
// downloads the newest release's .rarxai, reads its payload root, and asks the store for the review
// receipt of exactly that root (GET /v1/catalog/receipts). Only a build the store approved installs,
// through the same InstallFile checks as a store download; anything else is reported as pending
// review and deleted.

// GitHubAPI is the GitHub REST base (tests point it at a fake).
var GitHubAPI = "https://api.github.com"

var repoRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}/[A-Za-z0-9_.-]{1,100}$`)

// GitHubUpdate is the outcome of one check.
type GitHubUpdate struct {
	AppID     string     `json:"appId"`
	Repo      string     `json:"repo"`
	Release   string     `json:"release,omitempty"`
	Build     int        `json:"build,omitempty"`
	State     string     `json:"state"` // none | up_to_date | pending_review | installed
	Installed *Installed `json:"-"`
}

// ApprovedReceipt asks the store for the receipt of an approved build with that payload root.
func (c *StoreClient) ApprovedReceipt(ctx context.Context, appID, root string) (*rarxai.Signed, error) {
	var out rarxai.Signed
	q := url.Values{"app": {appID}, "root": {root}}
	if err := c.getJSON(ctx, "/v1/catalog/receipts?"+q.Encode(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateFromGitHub checks the installed app's GitHub update source and installs a newer approved build.
func (f *Flow) UpdateFromGitHub(ctx context.Context, store, appID string) (*GitHubUpdate, error) {
	cur, err := f.L.Get(appID)
	if err != nil {
		return nil, err
	}
	repo := ""
	for _, s := range cur.UpdateSources {
		if s.Kind == "github" {
			repo = s.Repo
		}
	}
	out := &GitHubUpdate{AppID: appID, Repo: repo, State: "none"}
	if repo == "" {
		return out, nil
	}
	if !repoRe.MatchString(repo) || strings.Contains(repo, "..") {
		return nil, fmt.Errorf("bad GitHub repository %q", repo)
	}
	sc, err := f.Stores(store)
	if err != nil {
		return nil, err
	}
	hc := f.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	var rel struct {
		TagName string `json:"tag_name"`
		Assets  []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := getGitHubJSON(ctx, hc, GitHubAPI+"/repos/"+repo+"/releases/latest", &rel); err != nil {
		return nil, err
	}
	out.Release = rel.TagName
	asset := ""
	for _, a := range rel.Assets {
		if strings.HasSuffix(strings.ToLower(a.Name), ".rarxai") && a.Size > 0 && a.Size <= MaxDownloadBytes {
			asset = a.URL
			break
		}
	}
	if asset == "" {
		return out, nil
	}
	if u, err := url.Parse(asset); err != nil || (u.Scheme != "https" && !strings.HasPrefix(GitHubAPI, "http://127.0.0.1")) {
		return nil, errors.New("the release asset is not an https download")
	}
	tmp := filepath.Join(f.L.Dir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	pkg := filepath.Join(tmp, "gh-"+randHex(4)+".rarxai")
	defer os.Remove(pkg)
	if err := downloadTo(ctx, hc, asset, pkg, MaxDownloadBytes); err != nil {
		return nil, err
	}
	fh, err := os.Open(pkg)
	if err != nil {
		return nil, err
	}
	st, _ := fh.Stat()
	p, err := rarxai.Parse(fh, st.Size())
	fh.Close()
	if err != nil {
		return nil, fmt.Errorf("the release asset is not a valid package: %w", err)
	}
	m := p.Manifest
	if m.AppID != appID {
		return nil, errors.New("the release asset is for a different app")
	}
	out.Build = m.Build
	if m.Build <= cur.Build {
		out.State = "up_to_date"
		return out, nil
	}
	rc, err := sc.ApprovedReceipt(ctx, appID, m.Integrity.PayloadRoot)
	if err != nil {
		var se *StoreError
		if errors.As(err, &se) && (se.Code == "not_approved" || se.Status == 404) {
			out.State = "pending_review"
			return out, nil
		}
		return nil, err
	}
	in, err := f.L.InstallFile(pkg, InstallOptions{Receipt: rc})
	if err != nil {
		return nil, err
	}
	out.State, out.Installed = "installed", in
	return out, nil
}

func getGitHubJSON(ctx context.Context, hc *http.Client, u string, out interface{}) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "RottenAppleLauncher/1")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errors.New("the GitHub repository has no releases")
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("GitHub answered %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

func downloadTo(ctx context.Context, hc *http.Client, u, dst string, max int64) error {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "RottenAppleLauncher/1")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download answered %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, max+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > max {
		err = errors.New("package is larger than the limit")
	}
	return err
}
