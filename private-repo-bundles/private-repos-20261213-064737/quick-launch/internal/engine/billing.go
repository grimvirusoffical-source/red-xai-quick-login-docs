package engine

import (
	"context"

	"quicklaunch/internal/storeapi"
)

// Purchases made from QuickLaunch (docs/CHECKOUT.md): the Rotten Apple Mega licence and the $10 paid
// review. QuickLaunch never sees card data and holds no Stripe key. The store creates the Stripe
// Checkout Session (the same Stripe prices the store website sells) and returns its client secret; the
// themed page in QuickLaunch renders Stripe's Payment Element with it; the store grants access only
// from Stripe's signed webhook.

// QuickLaunchOffers are what QuickLaunch sells today (store plan and product keys).
var QuickLaunchOffers = []string{"license_mega", "review"}

// QuickPostPlans are the store's Quick Post plans; QuickLaunch only shows their prices (bought on the store).
var QuickPostPlans = []string{"qp_silver", "qp_gold"}

// BillingOffers is GET /v1/billing/plans (public), as the store reports it.
func (e *Engine) BillingOffers(ctx context.Context) (map[string]interface{}, error) {
	u, ins, err := e.storeURL()
	if err != nil {
		return nil, err
	}
	c, err := storeapi.New(u, "", ins)
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	return out, c.Do(ctx, "GET", "/v1/billing/plans", nil, &out)
}

// BillingCheckout opens a store checkout for one offer with the signed-in session; Stripe returns the
// buyer to this QuickLaunch (127.0.0.1:port) when done.
func (e *Engine) BillingCheckout(ctx context.Context, item, idem string, port int) (map[string]interface{}, error) {
	c, err := e.SessionClient()
	if err != nil {
		return nil, err
	}
	body := map[string]interface{}{"idempotencyKey": idem, "returnTo": "quicklaunch", "returnPort": port}
	path := "/v1/billing/checkout"
	if item == "review" {
		path, body["product"] = "/v1/billing/product-checkout", item
	} else {
		body["plan"] = item
	}
	var out map[string]interface{}
	return out, c.Do(ctx, "POST", path, body, &out)
}

// BillingStatus reads one checkout back (the return page polls it).
func (e *Engine) BillingStatus(ctx context.Context, session string) (map[string]interface{}, error) {
	c, err := e.SessionClient()
	if err != nil {
		return nil, err
	}
	var out map[string]interface{}
	return out, c.Do(ctx, "GET", "/v1/billing/checkout/"+session, nil, &out)
}

// OffersFrom picks what QuickLaunch may sell out of the store's GET /v1/billing/plans answer: only
// QuickLaunchOffers, only items the store has on sale (available is true), and only well-formed items
// (string key, positive whole-cent amount). Anything malformed is skipped, never a panic.
func OffersFrom(cfg map[string]interface{}) []map[string]interface{} {
	return PickOffers(cfg, QuickLaunchOffers)
}

// OnSale reports whether item is one QuickLaunch sells and the store has it on sale right now; POST
// /api/billing/checkout refuses anything else even if a page asks for it.
func OnSale(cfg map[string]interface{}, item string) bool {
	for _, m := range OffersFrom(cfg) {
		if m["key"] == item {
			return true
		}
	}
	return false
}

// PickOffers is OffersFrom for any list of store keys (same rules: on sale and well formed only).
func PickOffers(cfg map[string]interface{}, keys []string) []map[string]interface{} {
	keep := map[string]bool{}
	for _, k := range keys {
		keep[k] = true
	}
	items := []map[string]interface{}{}
	seen := map[string]bool{}
	for _, list := range []string{"plans", "products"} {
		l, _ := cfg[list].([]interface{})
		for _, x := range l {
			m, ok := x.(map[string]interface{})
			if !ok {
				continue
			}
			key, _ := m["key"].(string)
			avail, _ := m["available"].(bool)
			cents, _ := m["amountCents"].(float64)
			if !keep[key] || seen[key] || !avail || cents <= 0 || cents != float64(int64(cents)) {
				continue
			}
			seen[key] = true
			items = append(items, m)
		}
	}
	return items
}
