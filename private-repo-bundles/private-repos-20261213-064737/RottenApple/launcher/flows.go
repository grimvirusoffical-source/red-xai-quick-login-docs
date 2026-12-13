package launcher

import (
	"net/http"

	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"rottenapple/datalink"
)

// StoreFor returns a client for a store origin, carrying that store's session token if the user is
// signed in there. Never returns a client for an origin that fails ValidStoreOrigin.
type StoreFor func(origin string) (*StoreClient, error)

// ConfirmRequest is what the launcher's own window shows before anything is installed. A web page
// that fired a deep link cannot answer it; only the person at the launcher can.
type ConfirmRequest struct {
	Link         DeepLink
	Listing      Listing
	KnownStore   bool   // the origin is one the user has already added
	Installed    string // version already installed, if any
	NeedsPayment bool   // the user does not own it yet and it is not free
	PayCents     int64
	// Needs is what the live build asks of this machine (RedX, optional storage), from the store's record of
	// its signed manifest. NeedsKnown is false when the store could not say; the downloaded package is
	// checked against the sheet either way.
	Needs      datalink.Needs
	NeedsKnown bool
	// RedX is what was found on this machine for an app that needs it.
	RedX *RedXFound
}

// RedXFound reports a RedX host seen while preparing the sheet.
type RedXFound struct {
	Host    string `json:"host"`
	Running bool   `json:"running"`
	Version string `json:"version,omitempty"`
	TooOld  bool   `json:"tooOld"`
}

// Flow runs the user-visible procedures.
type Flow struct {
	L           *Launcher
	Stores      StoreFor
	KnownStores []string
	// Confirm must return true for an install to proceed.
	Confirm func(ConfirmRequest) bool
	// Pay is called when the app is not owned and costs money; it returns a provider token, or "" to
	// cancel. The launcher never sees card numbers.
	Pay func(ConfirmRequest) string
	// RedXHost is where RedX is looked for (default datalink.DefaultHost). HTTP is used for that probe.
	RedXHost string
	HTTP     *http.Client
}

// ErrDeclined means the person said no (or there was no way to ask).
var ErrDeclined = errors.New("declined")

// ErrNeedsSignIn means the store refused because nobody is signed in there.
var ErrNeedsSignIn = errors.New("sign in to the store first")

func (f *Flow) known(origin string) bool {
	for _, k := range f.KnownStores {
		if k == origin {
			return true
		}
	}
	return false
}

// Prepare resolves a link into the confirmation sheet without changing anything.
func (f *Flow) Prepare(ctx context.Context, link string) (*ConfirmRequest, *StoreClient, error) {
	d, err := ParseDeepLink(link)
	if err != nil {
		return nil, nil, err
	}
	if d.Action != "install" {
		return nil, nil, errors.New("not an install link")
	}
	sc, err := f.Stores(d.Store)
	if err != nil {
		return nil, nil, err
	}
	li, _, err := sc.Listing(ctx, d.App)
	if err != nil {
		return nil, nil, err
	}
	if err := f.L.CompatibleListing(li); err != nil {
		return nil, nil, err // before any sheet, and long before any money
	}
	cr := &ConfirmRequest{Link: *d, Listing: *li, KnownStore: f.known(d.Store)}
	if cur, err := f.L.Get(d.App); err == nil {
		cr.Installed = cur.Version
	}
	// The quote also asks the store whether this device, network or account may get apps at all. A refusal
	// (a ban) stops the install here, before any sheet and long before any money. Any other quote error is
	// not a reason to stop: the listing price is shown instead.
	q, qerr := sc.Quote(ctx, li.ID)
	if IsRefused(qerr) {
		return nil, nil, qerr
	}
	if rq, err := sc.Requirements(ctx, li.ID); err == nil {
		cr.Needs, cr.NeedsKnown = datalink.NeedsOf(rq.Data), true
		if cr.Needs.RedX && cr.Needs.Mode != "app" {
			host := f.RedXHost
			if host == "" {
				host = datalink.DefaultHost
			}
			found := &RedXFound{Host: host}
			if h, err := datalink.Probe(ctx, f.HTTP, host); err == nil {
				found.Running, found.Version, found.TooOld = true, h.Version, !datalink.AtLeast(h.Version, cr.Needs.MinRedx)
			}
			cr.RedX = found
		}
	} else {
		cr.Needs = datalink.NeedsOf(nil)
	}
	if sc.Token != "" && qerr == nil {
		cr.PayCents = q.PayCents
		cr.NeedsPayment = !q.Owned && !q.Free
	} else {
		cr.PayCents, cr.NeedsPayment = li.PriceCents, li.PriceCents > 0
	}
	return cr, sc, nil
}

// InstallFromLink: parse, show the sheet, (buy or claim), download, verify, install.
func (f *Flow) InstallFromLink(ctx context.Context, link string) (*Installed, error) {
	cr, sc, err := f.Prepare(ctx, link)
	if err != nil {
		return nil, err
	}
	if f.Confirm == nil || !f.Confirm(*cr) {
		return nil, ErrDeclined
	}
	return f.installListing(ctx, sc, cr)
}

func (f *Flow) installListing(ctx context.Context, sc *StoreClient, cr *ConfirmRequest) (*Installed, error) {
	if sc.Token == "" {
		return nil, ErrNeedsSignIn
	}
	li := cr.Listing
	if err := f.L.CompatibleListing(&li); err != nil {
		return nil, err
	}
	q, err := sc.Quote(ctx, li.ID)
	if err != nil {
		return nil, err
	}
	if !q.Owned {
		if q.Free {
			if err := sc.Claim(ctx, li.ID); err != nil {
				return nil, err
			}
		} else {
			if f.Pay == nil {
				return nil, ErrDeclined
			}
			cr2 := *cr
			cr2.NeedsPayment, cr2.PayCents = true, q.PayCents
			tok := f.Pay(cr2)
			if tok == "" {
				return nil, ErrDeclined
			}
			if err := sc.Buy(ctx, li.ID, tok); err != nil {
				return nil, err
			}
		}
	}
	in, err := f.fetchAndInstall(ctx, sc, li, InstallOptions{})
	if err != nil {
		return nil, err
	}
	// The sheet promised what the package would ask for. A package that asks for RedX when the sheet did
	// not say so is removed again: the person agreed to something else.
	if got := datalink.NeedsOf(in.Data); got.RedX && (!cr.NeedsKnown || !cr.Needs.RedX) {
		_ = f.L.Uninstall(in.AppID, false)
		return nil, errors.New("the package asks for a RedX database, which the install sheet did not show; nothing was installed")
	}
	if got := datalink.NeedsOf(in.Data); got.External != "" && (!cr.NeedsKnown || got.External != cr.Needs.External || got.Host != cr.Needs.Host || got.Mode != cr.Needs.Mode) {
		_ = f.L.Uninstall(in.AppID, false)
		return nil, errors.New("the package keeps its data somewhere the install sheet did not show; nothing was installed")
	}
	return in, nil
}

func (f *Flow) fetchAndInstall(ctx context.Context, sc *StoreClient, li Listing, o InstallOptions) (*Installed, error) {
	tmp := filepath.Join(f.L.Dir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return nil, err
	}
	pkg := filepath.Join(tmp, fmt.Sprintf("dl-%s.rarxai", randHex(4)))
	defer os.Remove(pkg)
	defer os.Remove(pkg + ".part")
	if len(f.L.StoreKeys) > 0 {
		// refresh the revocation list first; offline, the cached ticket still decides
		if s, err := sc.Status(ctx); err == nil {
			if _, err := f.L.SetStatus(s); err != nil {
				return nil, fmt.Errorf("the store's status ticket does not verify: %w", err)
			}
		}
	}
	if sc.Token != "" {
		me, err := sc.Me(ctx)
		if err != nil {
			return nil, err
		}
		if me.MaxRating == "" {
			me.MaxRating = "everyone"
		}
		o.MaxRating = me.MaxRating
		if len(f.L.StoreKeys) > 0 {
			// a purchase just now makes any cached license stale: fetch the account's ticket before installing
			if lt, err := sc.Licenses(ctx); err == nil {
				if _, err := f.L.SetLicense(lt); err != nil {
					return nil, fmt.Errorf("the store's license ticket does not verify: %w", err)
				}
			}
		}
	}
	receipt, err := sc.DownloadWithReceipt(ctx, li.AppID, li.ID, pkg, MaxDownloadBytes)
	if err != nil {
		return nil, err
	}
	o.Receipt = receipt
	in, err := f.L.InstallFile(pkg, o)
	if err != nil {
		return nil, err
	}
	if in.AppID != li.AppID { // the store served a different app than it listed
		_ = f.L.Uninstall(in.AppID, false)
		return nil, errors.New("the package is for a different app than the listing")
	}
	return in, nil
}

// UpdateInfo is the answer to "is there something newer?".
type UpdateInfo struct {
	AppID      string `json:"appId"`
	Installed  string `json:"installed"`
	Build      int    `json:"build"`
	Available  string `json:"available"`
	AvailBuild int    `json:"availableBuild"`
	Newer      bool   `json:"newer"`
	Stale      bool   `json:"stale"` // listing came from cache because the store could not be reached
}

// CheckUpdate compares the installed build to the store's live build.
func (f *Flow) CheckUpdate(ctx context.Context, store, appID string) (*UpdateInfo, error) {
	cur, err := f.L.Get(appID)
	if err != nil {
		return nil, err
	}
	sc, err := f.Stores(store)
	if err != nil {
		return nil, err
	}
	li, stale, err := sc.Listing(ctx, appID)
	if err != nil {
		return nil, err
	}
	return &UpdateInfo{AppID: appID, Installed: cur.Version, Build: cur.Build, Available: li.Version, AvailBuild: li.Build, Stale: stale,
		Newer: li.Build > cur.Build}, nil
}

// Update installs the live build if it is newer. The running app is not touched; on any failure the
// installed build stays exactly as it was.
func (f *Flow) Update(ctx context.Context, store, appID string) (*Installed, error) {
	if len(f.L.StoreKeys) > 0 { // QA B6: an update check also refreshes the revocation list
		if sc, err := f.Stores(store); err == nil {
			if s, err := sc.Status(ctx); err == nil {
				if _, err := f.L.SetStatus(s); err != nil {
					return nil, fmt.Errorf("the store's status ticket does not verify: %w", err)
				}
			}
		}
	}
	ui, err := f.CheckUpdate(ctx, store, appID)
	if err != nil {
		return nil, err
	}
	if !ui.Newer {
		cur, err := f.L.Get(appID)
		if err != nil {
			return nil, err
		}
		if why := f.L.RevokedReason(cur); why != "" {
			return nil, fmt.Errorf("%w: %s; you can remove it from the library", ErrRevoked, why)
		}
		return cur, nil
	}
	sc, _ := f.Stores(store)
	if sc.Token == "" {
		return nil, ErrNeedsSignIn
	}
	li, _, err := sc.Listing(ctx, appID)
	if err != nil {
		return nil, err
	}
	return f.fetchAndInstall(ctx, sc, *li, InstallOptions{})
}
