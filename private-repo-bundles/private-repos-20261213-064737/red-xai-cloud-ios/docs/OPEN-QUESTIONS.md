# Open questions for JF

Ordered by how much they block.

## Must answer before building further
1. **Which hosting plans and prices does the app sell?** The code has six tiers on the web: Basic $20, Bronze $45, Silver $60, Gold $80, Platinum $90, Emerald $100 per month (annual = 10×), sold through Stripe. Does the iOS app sell all six, or a subset (for example Basic, Silver, Gold)? Monthly only or annual too? Should the in-app (Apple) price be higher than web to cover Apple's 15–30% cut? Is there a free tier or trial so a $9.99 buyer can try something before paying $20 a month?
2. **What does the $9.99 buy?** Only the app (a remote control for a service that costs extra), or also some included hosting? As designed, a buyer with no plan sees a plan-required state everywhere except Billing.
3. **Sign the Paid Apps Agreement** (and banking and tax). It was unsigned. Without it there is no $9.99 price and no subscriptions.
4. **Production API host and deployed version.** The design assumes `https://api.red-xai.com` serving `/v1/accounts`, `/v1/hosted`, `/v1/dbs`, `/v1/keys`, `/v1/billing`. Those routes are read from the local `redx-deploy` branch; the public GitHub default branch of RedX does not contain `host/acct` or `/v1/hosted`. Is that branch what runs in production?
5. **In-app sign-up or web only?** v1 sends sign-up to the web. Adding it in the app also requires in-app account deletion (Apple 5.1.1(v)) and a server route for it.

## Server work the app needs (all marked ASSUMED in API-MAP.md)
6. **Compute pool for customers.** Today the node fleet is in the Host panel (cookie-session oRPC). Is the pool something customers rent (Red-XAI's nodes, CPU and GPU, billed somehow), or do they bring their own PC/VPS nodes? Is there a node quota per plan? Which GPU fields should be shown (model, VRAM, utilisation)? The mobile app needs a token-authenticated REST surface (`/v1/compute/nodes…`).
7. **The two API key types.** "Per-database file key" maps to `/v1/keys`. What exactly is the "main hosting key" (account-level, scopes, what it can call)? No route exists for it.
8. **Multi-database attach.** A hosted app binds one database at create time. Should an app be able to attach several (and optionally a domain)? Needs `PUT /v1/hosted/apps/{id}/dbs`.
9. **Push alerts.** Needs (a) device registration `POST /v1/devices`, (b) an alert feed `GET /v1/alerts`, (c) a sender with an APNs auth key held on the server. Which events matter most? (Suggested: deploy finished/failed, site or node down, quota 80% and 100%, plan past due, new-device sign-in.)
10. **App Store purchase linking.** `POST /v1/billing/apple/transaction` plus App Store Server Notifications V2, with one subscription source per account.
11. **Dashboard data.** 7-day request series, per-database size / box count / key count.

## Product and brand
12. **Existing web (Stripe) subscribers**: honour them read-only in the app (recommended, Apple 3.1.3(b))?
13. **US web-checkout link** as an optional extra on the US storefront only (allowed today, rules may change), or IAP only?
14. **Customer-facing hostnames**: sites currently live at `<name>-<tenant>.host.rottenapplestore.org` (the `apps_host` default). Is that the domain customers should see, or should it be a red-xai.com host?
15. **Owner panel in the app** (kick / ban / terminate, audit): hide until v1.2, or leave out of the public app and keep it in the web panel?
16. **Legal pages**: privacy policy, support page and terms must exist at stable URLs. The RedX ToS text in the repo is marked "draft for review".
17. **App icon and fonts**: the icon is the existing RedX mark as a placeholder. Fonts are the system font (SF) in the scaffold; the web panel uses Chakra Petch and IBM Plex. Bundle those (both open licence) or stay native?
18. **Reviewer account**: a dedicated account with an active plan and a stable 2FA method for App Review.

## Housekeeping
19. This repo is private. The mockups use only fake data (`studio_nova7`, `example.com`).
20. The scaffold uses no Red-SecretsXAI code. Where rsx would be used (key bundle sealing, QR hand-off) is a v1.1 decision.
