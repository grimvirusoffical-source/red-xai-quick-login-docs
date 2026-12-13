package racore

import (
	"context"
	"net/http/httptest"
	"testing"

	"rottenapple/sdk/go/radev"
)

// The Go developer SDK against ra-core's real handler with a Full Account token.
func TestGoDeveloperSDK(t *testing.T) {
	c := newCatEnv(t)
	srv := httptest.NewServer(c.svc.Handler())
	defer srv.Close()
	full, _ := c.newToken(c.lead, c.sess, "store", ScopeFull)
	ctx := context.Background()
	d, err := radev.New(srv.URL, full)
	c.must(err)
	me, err := d.WhoAmI(ctx)
	c.must(err)
	if !me.FullAccess() || me.Account != c.lead.ID {
		t.Fatalf("%+v", me)
	}
	apps, err := d.Apps(ctx)
	c.must(err)
	if len(apps) != 1 || apps[0].AppID != "com.acme.drift" {
		t.Fatalf("%+v", apps)
	}
	tag := "Drift through the stars, fast."
	a, err := d.UpdateListing(ctx, apps[0].ID, radev.ListingUpdate{Tagline: &tag})
	c.must(err)
	if a.Tagline != tag || a.PendingChange != 0 { // draft: applies at once
		t.Fatalf("%+v", a)
	}
	bad := "18+-ish"
	if _, err := d.UpdateListing(ctx, apps[0].ID, radev.ListingUpdate{AgeRating: &bad}); err == nil {
		t.Fatal("bad rating accepted")
	}
	p, err := d.SetProduct(ctx, apps[0].ID, radev.Product{Key: "coins.100", Name: "100 coins", Kind: "consumable", PriceCents: 199, Active: true})
	c.must(err)
	if p.Key != "coins.100" {
		t.Fatalf("%+v", p)
	}
	ps, err := d.Products(ctx, apps[0].ID)
	c.must(err)
	if len(ps) != 1 || ps[0].PriceCents != 199 {
		t.Fatalf("%+v", ps)
	}
	b := c.commit(1)
	if e, err := d.ReviewEligibility(ctx, b); err != nil || e == nil {
		t.Fatalf("%v %v", e, err)
	}
	// a read-only token cannot write the listing
	ro, _ := c.newToken(c.lead, c.sess, "store", "store.read")
	r, err := radev.New(srv.URL, ro)
	c.must(err)
	if _, err := r.UpdateListing(ctx, apps[0].ID, radev.ListingUpdate{Tagline: &tag}); err == nil {
		t.Fatal("read-only token wrote the listing")
	}
	if _, err := radev.New(srv.URL, ""); err == nil {
		t.Fatal("empty token")
	}
}
