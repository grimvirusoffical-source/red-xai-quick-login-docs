# Portal (rs.red-xai.com)

Full Red Secrets web portal plus the app's universal-link landing pages. Hosted on
Cloudflare Pages, project `red-secrets-portal` (custom domain `rs.red-xai.com`).

## Layout
- `Portal/` – hand-written pages and config: `landing.html` (Install button + `/m`, `/pair`, `/qr`),
  `tools.html`, `privacy.html`, `support.html`, `_headers`, `_redirects`,
  `.well-known/apple-app-site-association`, `rsx/rsx-api.js`, `rsx/redx.js`.
- `Portal-build/` – build scripts. `build-site.sh` produces `Portal-public/` (git-ignored build output):
  - `build-rsx-wasm.sh` – emscripten build of the unmodified `Vendor/rsx-core` -> `rsx/rsx.wasm` + `rsx/rsx.js`.
  - `build-py-assets.mjs` – Pyodide runtime + numpy/Pillow wheels + JF's `redsecretsxai` package as
    bytecode only (`py/rsxpkg.zip`, no `.py` source).
  - `make-portal.py` – turns the beta portal HTML (`Portal-source/`, private, never deployed) into
    `index.html` with every crypto/encode/split layer routed through rsx.
- All encryption in the browser is rsx (WASM) and the red-X image encoder is JF's Python package (Pyodide).
  QR reading of plain RXAI2 tokens uses jsQR, vendored locally (`vendor/jsQR.js`).

## Deploy
    bash Portal-build/build-site.sh
    CLOUDFLARE_API_TOKEN=$CF_API_TOKEN CLOUDFLARE_ACCOUNT_ID=<account> \
      npx wrangler pages deploy Portal-public --project-name red-secrets-portal --branch main

DNS: exactly one record, `rs` CNAME -> `red-secrets-portal.pages.dev` (proxied). Never change the apex MX.
The AASA is served as `application/json` with no redirect (see `_headers`).

## Ads and /advertise (Red-SecretsXAI 1.1+)
- `Portal/advertise.html` → https://rs.red-xai.com/advertise: tiers (from $50/mo, weight = monthly amount) and a request
  form that opens a pre-filled email to grimvirusoffical@gmail.com. No payment processor yet: once JF picks Stripe or
  Cash App, swap the form's submit for a checkout link (Stripe Payment Link per tier, or a $cashtag link with the amount).
- `Ads/ads.json` (source of truth, private) → `Portal/ads/feed.json` (Ed25519-signed, served at /ads/feed.json) + `Portal/ads/img/`.
- Manage ads with `Scripts/ads.py` (`list`, `add`, `extend`, `remove`, `deploy`); every change re-signs and redeploys.
  Signing key: `.secrets/ads-feed-ed25519.pem` (backup in the bot store). The app embeds only the public key.
- House banners: `Scripts/make-house-ads.py` (Vortex, Red Secrets Portal, InfectedNation, Infected Frequency).
- The app reads the feed with no SDKs, cookies, identifiers or reporting, and only loads images from rs.red-xai.com/ads/,
  so App Privacy stays "Data Not Collected". Anything that adds impression/click counting, third-party image hosts or an
  ad network would change that answer.
