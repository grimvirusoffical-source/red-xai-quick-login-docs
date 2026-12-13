# Custom domains (design, not built yet)

Status: **design for Josh**. Build order: after QA B5–B10 (done) and the SDK items. Depends on the web
runtime (docs/PLATFORMS.md) and on hosting for websites. Real registrar writes stay behind **fake
providers** until Josh gives registrar accounts and OAuth apps.

## What the developer sees

1. Developer → app → **Domains** (or the QuickLaunch project page): type `play.example.com`, choose
   what it points at: **App** (store page + `rottenapple://` deep links), **Website** (the app's web
   build, hosted), or **Both** (`example.com` website, `app.example.com` store page, or one host with
   `/app`). Click **Connect**.
2. The store detects the DNS provider (below) and shows "We found **Cloudflare**". If it cannot tell,
   it offers the provider list plus **Manual** (copy the records).
3. **Sign in to Cloudflare**: a popup to the provider's own login (OAuth where it exists). Rotten Apple
   never sees the password.
4. **Preview**: the exact records, as a diff against what is there now:

   | Action | Type | Name | Value | TTL |
   |---|---|---|---|---|
   | add | `TXT` | `_rottenapple-verify.play.example.com` | `ra-verify=7f3c…` | 300 |
   | add | `CNAME` | `play.example.com` | `apps.rottenapple-hosting.net` (placeholder) | 300 |
   | **replace** | `A` | `play.example.com` | `192.0.2.10` → removed (conflicts with the CNAME) | |

   Records that would be removed or replaced are red and need an extra tick ("I understand this
   replaces my existing record"). Mail records (MX, SPF/DKIM/DMARC TXT) are never touched.
5. **Accept**: the store writes exactly the previewed records through the provider's API, re-reads
   them, closes the popup and shows **Verifying… → Issuing certificate… → Live**. **Cancel** changes
   nothing.

Manual mode shows the same table to copy, then polls.

## Detection

1. Look up the zone apex (walk up the name until an SOA answers) and its **NS** records.
2. Match NS against known patterns: `*.ns.cloudflare.com` → Cloudflare; `ns*.domaincontrol.com` →
   GoDaddy; `dns*.registrar-servers.com` → Namecheap; Base44's nameservers (to be confirmed with Base44)
   → Base44. RDAP (registrar of the domain) is a fallback hint: the DNS host matters, not the registrar.
3. Unknown → Manual.

## Providers (adapter interface)

```go
type DNSProvider interface {
    ID() string                                    // cloudflare | godaddy | namecheap | base44 | fake
    AuthURL(state, redirect string) (string, error) // OAuth start ("" = API-key form instead)
    Exchange(ctx, code string) (Grant, error)       // token, sealed at rest, scoped to DNS edit
    Zones(ctx, g Grant) ([]Zone, error)
    Records(ctx, g Grant, zone string) ([]Record, error)
    Apply(ctx, g Grant, zone string, plan Plan) error // exactly the plan; fails if the zone changed since the preview
    Revoke(ctx, g Grant) error
}
```

| Provider | Auth | Notes |
|---|---|---|
| Cloudflare | OAuth (or API token with `Zone.DNS:Edit` on one zone) | Can also proxy; we keep records DNS-only so our TLS works |
| GoDaddy | API key + secret (no public OAuth for DNS) | Production API needs an account in good standing; shown as a key form |
| Namecheap | API user + key, **IP allow-list** | Calls must come from a fixed egress IP: a store-side worker with a static IP (Josh) |
| Base44 | to confirm with Base44 (API or "connect domain" link) | Until confirmed: Manual |
| Fake | none | Used in dev and tests; keeps records in memory; every screen labels it FAKE |

Grants are sealed (AES-GCM, server key), kept only until the domain is live (then revoked unless the
developer chooses "keep connected for renewals"), and every write is in the owner audit log.

## Safety rules

- The plan is computed server-side from the domain, the target and the current records; the client
  cannot add records. Apply checks the zone's records still match the preview (else: new preview).
- Only names at or under the domain the developer typed; never the apex's NS/SOA, never MX or mail TXT.
- Ownership is proven by the `_rottenapple-verify` TXT before anything is served; a domain verified
  for one team cannot be claimed by another until it is released or re-verified.
- Rate limits: 10 connects per team per day; Apply at most once per minute per domain.
- Removing the domain offers to delete exactly the records we added (preview again).

## Verification and TLS

- DNS verification: poll authoritative nameservers (not a cache) for the TXT, every 30 s for 1 h, then
  every 10 min for 48 h; the UI shows the last check.
- TLS: ACME (Let's Encrypt) HTTP-01 on the hosting edge, or DNS-01 through the same grant when the
  name is proxied or a wildcard is asked for. Certificates renew at 30 days left; failures email the
  team (mailer) and show in the owner panel.
- Serving: the hosting edge maps `Host:` → app/website; the web runtime's build is the website
  content (static, same CSP as docs/PLATFORMS.md). Apps get a store page + deep-link landing.

## Store model and API (proposal)

`Domain {id, team, app, name, target: app|website|both, provider, state: pending|verifying|issuing|live|error|removed, verifyToken, records[], certNotAfter, lastCheckMs}`

- `POST /v1/dev/apps/{id}/domains {name, target}` → detection + `authUrl`
- `GET /v1/dev/domains/{id}/plan` → the preview table
- `POST /v1/dev/domains/{id}/apply {planHash}` → writes, then verification
- `GET /v1/dev/domains/{id}`, `DELETE /v1/dev/domains/{id}` (with a removal preview)
- `GET /v1/owner/panel/domains`: every domain, state, provider, certificate expiry

## Needs Josh

Registrar/DNS accounts and OAuth apps (Cloudflare app, GoDaddy and Namecheap API keys, Base44
contact), a static egress IP for Namecheap, the hosting edge (where websites are served, its CNAME
target and IPs), and the ACME account email.
