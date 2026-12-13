package webui_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"rottenapple/mediacheck/mediatest"
	"rottenapple/racore"
	"rottenapple/webui"
)

// The browser smoke test drives the real UI in headless Chrome against a real in-process server
// with the demo world (FAKE money, FAKE identity vendor). It follows what each role does and
// fails on any script error or CSP violation. It skips when no Chrome is installed.

type site struct {
	b    *browser
	w    *racore.DemoWorld
	url  string
	used map[string]bool
}

func newSite(t *testing.T) *site {
	t.Helper()
	b := launch(t)
	w, err := racore.NewDemo(t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	srv := httptest.NewServer(webui.Mount(w.Svc.Handler()))
	t.Cleanup(srv.Close)
	return &site{b: b, w: w, url: srv.URL, used: map[string]bool{}}
}

func (s *site) open(hash string) {
	if s.b.truthy(`!!document.querySelector('header.top')`) {
		// already on the app: change the hash (or, if it is the same, redraw) like a click on a link
		s.b.eval(fmt.Sprintf(`(() => { const h = %q; if (location.hash === h) window.dispatchEvent(new HashChangeEvent('hashchange')); else location.hash = h; })()`, hash))
		time.Sleep(30 * time.Millisecond)
		return
	}
	s.b.navigate(s.url + "/" + hash)
	s.b.waitFor("app boot", `!!document.querySelector('header.top')`)
}

func (s *site) login(email string) {
	b := s.b
	s.open("#/signin")
	b.fill(`form[data-testid=signin]`, map[string]string{"email": email, "password": s.w.Password}, true)
	if s.w.Secret(email) != "" {
		b.waitFor("totp form", `!!document.querySelector('form[data-testid=totp]')`)
		if s.used[email] { // an authenticator code works once per 30-second step
			s.w.Clock.Advance(31 * time.Second)
		}
		s.used[email] = true
		b.fill(`form[data-testid=totp]`, map[string]string{"code": s.w.Code(email)}, true)
	}
	b.waitFor("signed in", `!!document.querySelector('[data-testid=who]')`)
}

func (s *site) logout() {
	s.b.click(`button[data-action=signout]`)
	s.b.waitFor("signed out", `!document.querySelector('[data-testid=who]')`)
}

func (s *site) noErrors(ignore ...string) {
	s.b.t.Helper()
	if e := s.b.takeErrors(ignore...); len(e) > 0 {
		s.b.t.Fatalf("page errors:\n%s", strings.Join(e, "\n"))
	}
}

func TestSmokeStoreAndCustomer(t *testing.T) {
	s := newSite(t)
	b := s.b
	s.open("#/store")
	b.waitFor("app list", `document.querySelector('[data-testid=app-list]') && document.querySelector('[data-testid=app-list]').innerText.includes('Star Drift')`)
	if !b.truthy(`!!document.querySelector('[data-testid=fake-money]')`) {
		t.Fatal("the fake-money banner must show with the stub provider")
	}
	if b.truthy(`document.body.innerText.includes('Rot Pit')`) {
		t.Fatal("an app still in review must not be listed")
	}
	b.shot("store-dark")

	// theme: dark by default, light on request, and it sticks across a reload
	if got := b.str(`document.documentElement.dataset.theme`); got != "dark" {
		t.Fatalf("default theme %q", got)
	}
	b.eval(`(() => { const s = document.querySelector('select.theme'); s.value = 'light'; s.dispatchEvent(new Event('change', {bubbles: true})); })()`)
	b.waitFor("light theme", `document.documentElement.dataset.theme === 'light'`)
	b.shot("store-light")
	s.open("#/store")
	b.waitFor("theme kept", `document.documentElement.dataset.theme === 'light'`)
	b.eval(`(() => { const s = document.querySelector('select.theme'); s.value = 'dark'; s.dispatchEvent(new Event('change', {bubbles: true})); })()`)

	// guests can look but not buy
	b.click(`a.app-card`)
	b.waitFor("app page", `!!document.querySelector('[data-testid=signin-to-buy]')`)

	// protected pages bounce a guest to sign-in
	s.open("#/owner")
	b.waitFor("sign-in", `!!document.querySelector('form[data-testid=signin]')`)

	// a customer signs in, buys Star Drift with a test card, and gets the install link
	s.login(s.w.Emails.User)
	s.open("#/store")
	b.waitText("Star Drift")
	b.eval(`[...document.querySelectorAll('a.app-card')].find(a => a.innerText.includes('Star Drift')).click()`)
	b.waitFor("buy form", `!!document.querySelector('form[data-testid=buy-form]')`)
	if !b.truthy(`document.querySelector('[data-testid=pay-cents]').innerText.includes('9.99')`) {
		t.Fatalf("price: %s", b.str(`document.querySelector('form[data-testid=buy-form]').innerText`))
	}
	b.shot("app-page")
	b.fill(`form[data-testid=buy-form]`, map[string]string{"method": "tok_declined"}, true)
	b.waitFor("declined toast", `!!document.querySelector('#toast .toast.error') && document.querySelector('#toast').innerText.includes('declined')`)
	b.waitFor("form idle", `!document.querySelector('form[data-testid=buy-form]').dataset.busy`)
	b.fill(`form[data-testid=buy-form]`, map[string]string{"method": "tok_ok"}, true)
	b.waitFor("install link", `!!document.querySelector('[data-testid=install-link]')`)
	link := b.str(`document.querySelector('[data-testid=install-link]').getAttribute('href')`)
	if !strings.HasPrefix(link, "rottenapple://install?app=") || !strings.Contains(link, "store=http%3A%2F%2F127.0.0.1") {
		t.Fatalf("install link %q", link)
	}

	// the customer is not staff: staff pages say so
	s.open("#/admin")
	b.waitFor("forbidden", `!!document.querySelector('[data-testid=forbidden]')`)
	// the account page shows the order
	s.open("#/account")
	b.waitText("Orders")
	b.waitText("paid")
	s.logout()
	s.noErrors("Failed to load resource") // refused requests (402, 401, 403) are logged by Chrome by design
}

func TestSmokeAccountAndMusic(t *testing.T) {
	s := newSite(t)
	b := s.b
	s.login(s.w.Emails.User)

	// subscribe, see it, cancel at the end of the period, keep it
	s.open("#/account")
	b.waitFor("plans", `!!document.querySelector('[data-testid=plan-spore]')`)
	b.fill(`[data-testid=plan-spore] form`, map[string]string{"method": "tok_ok"}, true)
	b.waitFor("subscribed", `document.querySelector('[data-testid=plan-spore]').innerText.includes('You have this')`)
	b.waitText("Spore (tier 1)")
	b.click(`button[data-action=subCancel]`)
	b.waitText("ends then")
	b.click(`button[data-action=subResume]`)
	b.waitFor("resumed", `!document.body.innerText.includes('ends then')`)
	b.shot("account")

	// music: search, play, like
	s.open("#/music")
	b.waitText("no licensed catalogue")
	b.fill(`form[data-action=musicSearch]`, map[string]string{"q": "spore"}, true)
	b.waitFor("results", `document.querySelectorAll('.track-row').length >= 1 && document.body.innerText.includes('Morning Spore')`)
	b.click(`[data-testid^=track-] button[data-action=like]`)
	b.waitFor("liked", `document.querySelector('[data-testid^=track-] button[data-action=unlike]')`)
	b.click(`[data-testid^=track-] button[data-action=playTrack]`)
	b.waitFor("track playing in the browser", `document.querySelector('[data-testid=player]').innerText.includes('playing')`)
	b.shot("music")
	// rooms: start one and see the code
	b.click(`[data-testid=tab-rooms]`)
	b.click(`button[data-action=roomCreate]`)
	b.waitFor("room open", `!!document.querySelector('[data-testid=room-code]') && document.querySelector('[data-testid=room-code]').innerText.length >= 6`)
	b.waitText("you are the host")
	b.click(`button[data-action=roomLeave]`)
	s.noErrors("Failed to load resource")
}

func TestSmokeStaffFlows(t *testing.T) {
	s := newSite(t)
	b := s.b

	// the applicant sees their request; an admin approves it
	s.login(s.w.Emails.Applicant)
	s.open("#/dev")
	b.waitFor("cert status", `!!document.querySelector('[data-testid=become-dev]')`)
	b.waitText("Pat Applicant")
	s.logout()

	s.login(s.w.Emails.Admin)
	s.open("#/admin")
	b.waitFor("cert queue", `document.body.innerText.includes('applicant@demo.test')`)
	b.shot("admin-certs")
	b.eval(`document.querySelector('form[data-action=certDecide]').requestSubmit()`)
	b.waitFor("approved toast", `document.querySelector('#toast').innerText.includes('Approved')`)
	// the admin cannot see owner pages
	s.open("#/owner")
	b.waitFor("forbidden", `!!document.querySelector('[data-testid=forbidden]')`)
	s.logout()

	// the owner: admins, pricing with a changed price, approvals mode
	s.login(s.w.Emails.Owner)
	s.open("#/owner")
	b.waitText("admin@demo.test")
	b.shot("owner-admins")
	s.open("#/owner?tab=pricing")
	b.waitFor("pricing form", `!!document.querySelector('form[data-testid=pricing-form]')`)
	b.shot("owner-pricing")
	b.fill(`form[data-testid=pricing-form]`, map[string]string{"p:sub.spore": "6.50"}, true)
	b.waitFor("saved", `document.querySelector('#toast').innerText.includes('Saved 1 price')`)
	s.open("#/owner?tab=pricing")
	b.waitFor("persisted", `document.querySelector('[data-testid=price-sub\\.spore]').value === '6.50'`)
	// a bad price is refused before it leaves the page
	b.fill(`form[data-testid=pricing-form]`, map[string]string{"p:sub.spore": "six"}, true)
	b.waitFor("bad price toast", `document.querySelector('#toast').innerText.includes('not a price')`)
	s.open("#/owner?tab=discounts")
	b.waitText("Quiet Notes")
	s.open("#/owner?tab=approvals")
	b.waitFor("approvals form", `!!document.querySelector('form[data-testid=approvals-form]')`)
	b.fill(`form[data-testid=approvals-form]`, map[string]string{"mode": "all"}, true)
	b.waitFor("approvals saved", `document.querySelector('#toast').innerText.includes('Approvals settings saved')`)
	s.noErrors("Failed to load resource")
}

func TestSmokeAdsAndDeveloper(t *testing.T) {
	s := newSite(t)
	b := s.b
	png := filepath.Join(t.TempDir(), "ad.png")
	if err := os.WriteFile(png, mediatest.PNG(1200, 900), 0o644); err != nil {
		t.Fatal(err)
	}

	// a customer buys an ad: the card is held, not charged, until a reviewer approves
	s.login(s.w.Emails.User)
	s.open("#/ads")
	b.waitFor("ad form", `!!document.querySelector('form[data-testid=ad-form]')`)
	b.setFile(`form[data-testid=ad-form] input[type=file]`, png)
	b.fill(`form[data-testid=ad-form]`, map[string]string{"placement": "side", "title": "Try Quiet Notes", "about": "Notes without noise.", "link": "https://example.com/quiet", "method": "tok_ok"}, true)
	b.waitFor("submitted", `document.body.innerText.includes('In review')`)
	b.shot("ads")
	s.logout()

	s.login(s.w.Emails.Admin)
	s.open("#/admin?tab=ads")
	b.waitFor("ad in the queue", `!!document.querySelector('[data-testid^=ad-] img.ad-media')`)
	// the protected media loads through the session token, as a blob
	b.waitFor("ad media loaded", `document.querySelector('[data-testid^=ad-] img.ad-media').src.startsWith('blob:') && document.querySelector('[data-testid^=ad-] img.ad-media').naturalWidth > 0`)
	b.shot("admin-ads")
	b.eval(`document.querySelector('form[data-action=adDecide]').requestSubmit(document.querySelector('form[data-action=adDecide] button[value=approve]'))`)
	b.waitFor("approved", `document.querySelector('#toast').innerText.includes('Approved and charged')`)
	s.logout()

	s.login(s.w.Emails.User)
	s.open("#/ads")
	b.waitFor("running", `document.body.innerText.includes('days left')`)
	s.logout()

	// the developer: team, a one-time API key, a scoped token, a listing edit
	s.login(s.w.Emails.Dev)
	s.open("#/dev")
	b.waitText("Acme Games")
	s.open("#/dev?tab=keys")
	b.fill(`form[data-action=keyCreate]`, map[string]string{"name": "ci", "expiresDays": "30"}, true)
	b.waitFor("one-time key", `!!document.querySelector('[data-testid=new-secret]') && document.querySelector('[data-testid=new-secret]').innerText.includes('ra_sk_')`)
	s.open("#/dev?tab=keys") // gone after a reload: it is shown once
	b.waitText("ci")
	if b.truthy(`document.body.innerText.includes('ra_sk_')`) {
		t.Fatal("a key secret was shown again")
	}
	s.open("#/dev?tab=tokens")
	b.waitFor("token form", `!!document.querySelector('form[data-testid=token-form]')`)
	b.fill(`form[data-testid=token-form]`, map[string]string{"name": "reader", "scope:store.read": "on"}, true)
	b.waitFor("one-time token", `!!document.querySelector('[data-testid=new-secret]') && document.querySelector('[data-testid=new-secret]').innerText.includes('ra_pat_')`)
	s.open("#/dev?tab=apps")
	b.waitText("Star Drift")
	b.eval(`[...document.querySelectorAll('a.btn')].find(a => a.href.includes('app=')).click()`)
	b.waitFor("listing form", `!!document.querySelector('form[data-testid=listing-form]')`)
	b.shot("dev-listing")
	b.fill(`form[data-testid=listing-form]`, map[string]string{"tagline": "Drift, slowly"}, true)
	b.waitFor("listing saved", `document.querySelector('#toast').innerText.includes('Listing saved')`)
	s.noErrors("Failed to load resource")
}

func TestSmokeApprovalsQueue(t *testing.T) {
	s := newSite(t)
	b := s.b
	// the owner turns approvals on for every admin
	s.login(s.w.Emails.Owner)
	s.open("#/owner?tab=approvals")
	b.fill(`form[data-testid=approvals-form]`, map[string]string{"mode": "all"}, true)
	b.waitFor("saved", `document.querySelector('#toast').innerText.includes('Approvals settings saved')`)
	s.open("#/owner?tab=moderation")
	b.waitFor("directory", `document.body.innerText.includes('user@demo.test')`)
	id := b.str(`[...document.querySelectorAll('tr')].find(r => r.innerText.includes('user@demo.test')).cells[0].innerText.trim()`)
	s.logout()

	// an admin's warning waits for the owner
	s.login(s.w.Emails.Admin)
	s.open("#/admin?tab=moderation")
	b.fill(`form[data-testid=mod-form]`, map[string]string{"command": "warn", "account": id, "reasonCode": "other", "reason": "smoke test warning"}, true)
	b.waitFor("queued", `document.querySelector('#toast').innerText.includes('Queued')`)
	s.logout()

	s.login(s.w.Emails.Owner)
	s.open("#/owner?tab=approvals")
	b.waitFor("pending action", `document.body.innerText.includes('smoke test warning')`)
	b.shot("owner-approvals")
	b.eval(`document.querySelector('form[data-action=modDecide]').requestSubmit(document.querySelector('form[data-action=modDecide] button[value=approve]'))`)
	b.waitFor("approved", `document.querySelector('#toast').innerText.includes('Approved')`)
	b.waitFor("nothing left", `!document.querySelector('form[data-action=modDecide]')`)
	s.noErrors("Failed to load resource")
}

func TestSmokeStepUpDialog(t *testing.T) {
	s := newSite(t)
	b := s.b
	s.login(s.w.Emails.Owner)
	s.open("#/owner?tab=pricing")
	b.waitFor("pricing form", `!!document.querySelector('form[data-testid=pricing-form]')`)
	// six minutes later the fresh-code window (5 minutes) has closed: saving must ask again
	s.w.Clock.Advance(6 * time.Minute)
	b.fill(`form[data-testid=pricing-form]`, map[string]string{"p:sub.blight": "21.00"}, true)
	b.waitFor("step-up dialog", `!!document.querySelector('form[data-modal=stepup]')`)
	b.shot("stepup")
	// a wrong code is refused and the dialog stays
	b.fill(`form[data-modal=stepup]`, map[string]string{"code": "000000"}, true)
	b.waitFor("error shown", `!document.querySelector('#stepup-error').classList.contains('hidden')`)
	b.fill(`form[data-modal=stepup]`, map[string]string{"code": s.w.Code(s.w.Emails.Owner)}, true)
	b.waitFor("saved after confirming", `document.querySelector('#toast').innerText.includes('Saved 1 price')`)
	if b.truthy(`!!document.querySelector('form[data-modal=stepup]')`) {
		t.Fatal("the dialog should close")
	}
	// cancelling leaves the action undone
	s.w.Clock.Advance(6 * time.Minute)
	b.fill(`form[data-testid=pricing-form]`, map[string]string{"p:sub.blight": "22.00"}, true)
	b.waitFor("dialog again", `!!document.querySelector('form[data-modal=stepup]')`)
	b.click(`[data-modal-cancel]`)
	b.waitFor("closed", `!document.querySelector('form[data-modal=stepup]')`)
	s.noErrors("Failed to load resource")
}

func TestSmokeFreeAppAndInAppPurchase(t *testing.T) {
	s := newSite(t)
	b := s.b
	ctx := context.Background()
	dev, err := s.w.Svc.AccountByEmail(ctx, s.w.Emails.Dev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.w.Svc.SetProduct(ctx, dev, s.w.Apps["Quiet Notes"], racore.ProductInput{Key: "pro.unlock", Name: "Pro unlock", Kind: racore.ProdNonConsumable, PriceCents: 299, Active: true}); err != nil {
		t.Fatal(err)
	}
	s.login(s.w.Emails.User)
	s.open("#/store")
	b.waitText("Quiet Notes")
	b.eval(`[...document.querySelectorAll('a.app-card')].find(a => a.innerText.includes('Quiet Notes')).click()`)
	// not owned yet: the product says so and offers no purchase
	b.waitFor("claim button", `!!document.querySelector('[data-testid=claim]')`)
	b.waitText("Get the app first")
	b.click(`[data-testid=claim]`)
	b.waitFor("owned", `!!document.querySelector('[data-testid=install-link]')`)
	// the in-app purchase: a declined card shows an error and can be retried with a fresh key
	b.waitFor("iap form", `!!document.querySelector('form[data-action=buyProduct]')`)
	b.fill(`form[data-action=buyProduct]`, map[string]string{"method": "tok_declined"}, true)
	b.waitFor("declined toast", `!!document.querySelector('#toast .toast.error') && document.querySelector('#toast').innerText.includes('declined')`)
	b.waitFor("form idle", `!document.querySelector('form[data-action=buyProduct]').dataset.busy`)
	b.fill(`form[data-action=buyProduct]`, map[string]string{"method": "tok_ok"}, true)
	b.waitFor("purchased toast", `!!document.querySelector('#toast .toast.ok') && document.querySelector('#toast').innerText.includes('Purchased')`)
	// the order is listed on the account page
	s.open("#/account")
	b.waitText("Orders")
	b.waitText("iap")
	s.noErrors("Failed to load resource")
}
