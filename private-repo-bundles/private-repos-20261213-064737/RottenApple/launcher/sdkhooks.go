package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

// PurchaseResult is what pay.purchase answers to the app: no payment detail, no account data.
type PurchaseResult struct {
	Product string `json:"product"`
	Status  string `json:"status"` // paid | owned
	Order   int64  `json:"order,omitempty"`
}

// CorePlayer is what coreplayers.profile gives an app: the public handle and avatar only (never the
// account id or email).
type CorePlayer struct {
	Handle    string `json:"handle"`
	Avatar    string `json:"avatar"`
	Available bool   `json:"available"` // false for under-13 accounts (Core Players is off for them)
}

// ErrNoPurchaseSheet is returned when the launcher has no way to ask the person to confirm a purchase.
var ErrNoPurchaseSheet = errors.New("this launcher cannot show a purchase confirmation, so no purchase is made")

// ProductPurchase buys an in-app product of a listing for the signed-in account.
func (c *StoreClient) ProductPurchase(ctx context.Context, listingID int64, key, method string) (map[string]interface{}, error) {
	if c.Token == "" {
		return nil, errors.New("sign in first")
	}
	var k [10]byte
	_, _ = rand.Read(k[:])
	var out map[string]interface{}
	err := c.post(ctx, fmt.Sprintf("/v1/catalog/apps/%d/products/%s/purchase", listingID, url.PathEscape(key)),
		map[string]string{"method": method, "idem": "launcher-" + hex.EncodeToString(k[:])}, &out)
	return out, err
}

// RestoreProducts lists what the signed-in account owns for a listing (non-consumables, subscriptions).
func (c *StoreClient) RestoreProducts(ctx context.Context, listingID int64) (map[string]interface{}, error) {
	if c.Token == "" {
		return nil, errors.New("sign in first")
	}
	var out map[string]interface{}
	err := c.post(ctx, fmt.Sprintf("/v1/catalog/apps/%d/restore", listingID), map[string]string{}, &out)
	return out, err
}

// CoreProfile reads the signed-in account's Core Players profile.
func (c *StoreClient) CoreProfile(ctx context.Context) (*CorePlayer, error) {
	var raw struct {
		Profile *struct {
			Handle string `json:"Handle"`
			Avatar string `json:"Avatar"`
		} `json:"profile"`
		Available bool `json:"available"`
	}
	if err := c.getJSON(ctx, "/v1/coreplayers/profile", &raw); err != nil {
		return nil, err
	}
	out := &CorePlayer{Available: raw.Available}
	if raw.Profile != nil {
		out.Handle, out.Avatar = raw.Profile.Handle, raw.Profile.Avatar
	}
	return out, nil
}

// SDKHooks wires the store-backed in-app services (listing.get, license.check, updates.status,
// pay.purchase/restore, coreplayers.profile) to the signed-in store. store returns the current client
// (nil = not signed in). confirm is the purchase sheet: it shows the product and price and returns the
// payment method the person chose, or ok=false; nil = no sheet, purchases are refused.
func SDKHooks(h *Host, f *Flow, store func() *StoreClient, confirm func(appID, product string) (method string, ok bool)) {
	sc := func() (*StoreClient, error) {
		c := store()
		if c == nil {
			return nil, errors.New("not signed in to a store")
		}
		return c, nil
	}
	listingID := func(ctx context.Context, c *StoreClient, appID string) (int64, error) {
		l, _, err := c.Listing(ctx, appID)
		if err != nil {
			return 0, err
		}
		return l.ID, nil
	}
	h.Listing = func(ctx context.Context, appID string) (*Listing, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		l, _, err := c.Listing(ctx, appID)
		return l, err
	}
	h.License = func(ctx context.Context, appID string) (bool, error) {
		c, err := sc()
		if err != nil {
			return false, err
		}
		id, err := listingID(ctx, c, appID)
		if err != nil {
			return false, err
		}
		q, err := c.Quote(ctx, id)
		if err != nil {
			return false, err
		}
		return q.Owned || q.Free, nil
	}
	h.Updates = func(ctx context.Context, appID string) (*UpdateInfo, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		if f == nil {
			return nil, errors.New("updates are not set up")
		}
		return f.CheckUpdate(ctx, c.Base, appID)
	}
	h.Purchase = func(ctx context.Context, appID, product string) (*PurchaseResult, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		if confirm == nil {
			return nil, ErrNoPurchaseSheet
		}
		method, ok := confirm(appID, product)
		if !ok {
			return nil, errors.New("the person cancelled the purchase")
		}
		id, err := listingID(ctx, c, appID)
		if err != nil {
			return nil, err
		}
		o, err := c.ProductPurchase(ctx, id, product, method)
		if err != nil {
			return nil, err
		}
		res := &PurchaseResult{Product: product, Status: "paid"}
		if v, ok := o["id"].(float64); ok {
			res.Order = int64(v)
		}
		return res, nil
	}
	h.Restore = func(ctx context.Context, appID string) (interface{}, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		id, err := listingID(ctx, c, appID)
		if err != nil {
			return nil, err
		}
		return c.RestoreProducts(ctx, id)
	}
	h.CorePlayer = func(ctx context.Context) (*CorePlayer, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		return c.CoreProfile(ctx)
	}
	h.Game = func(ctx context.Context, appID, method string, params json.RawMessage) (interface{}, error) {
		c, err := sc()
		if err != nil {
			return nil, err
		}
		return c.CoreGameCall(ctx, appID, method, params)
	}
}
