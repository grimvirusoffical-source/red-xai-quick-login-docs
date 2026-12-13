# App Store notes

Nothing here has been created or submitted. No App Store Connect app exists for `com.redxai.cloud` yet.

## 1. Listing basics (draft)
- **Name** Red-XAI Cloud · **Subtitle** Manage your Red-XAI cloud · **Category** Developer Tools (secondary: Utilities) · **Age rating** 4+ (no objectionable content).
- **Price: paid app at $9.99.** JF asked for $10; Apple's standard US price point is $9.99. (Confirm if $10.00 is wanted; ASC offers many custom price points, check what is available.)
- **Platforms** iPhone and iPad, iOS 17+. Team `NZPU8H843J`. SKU suggestion `redxai-cloud-ios-001`.
- **Description** states what the app does for a Red-XAI Cloud account: status, sites, logs, databases, keys, compute, billing. It must not mention other platforms' pricing. Keep to JF's public-wording rule in the listing, screenshots, review notes and the app (the brand name "Red-XAI" is fine).
- **URLs required**: Privacy Policy (must exist before submission), Support URL, Marketing URL (optional). Terms of Service: the RedX accounts ToS (`host/acct/tos.txt`, version `2026-10-21 (draft for review)`) needs legal review before it is linked as the app's EULA, or use Apple's standard EULA.
- **Screenshots**: final store images come from the iOS Simulator (6.9" iPhone `1320×2868`, 13" iPad `2064×2752`). The PNGs in `Design/mockups/` are design mockups at `1179×2556` and are not store assets.

## 2. Two prices: the $9.99 app and the hosting plans
1. **Buying the app ($9.99)** is a normal paid-app purchase. It needs the **Paid Apps Agreement** signed in App Store Connect, plus banking and tax set up. (The Free Apps Agreement is already active; the Paid Apps Agreement was still unsigned when this was written. It blocks both the paid price and any in-app subscription.)
2. **Paying for hosting** (Basic–Emerald, today $20–$100 per month on the web through Stripe) is a separate digital service. The $9.99 does not include hosting unless JF decides it should (open question).

## 3. Apple's rules for hosting plans bought in the app
Short version: **a digital service sold in the app must use In-App Purchase.** Do not use Stripe, a web checkout, license keys, QR codes or crypto as the way to unlock features inside the app.

| Guideline | What it means here |
|---|---|
| **3.1.1 In-App Purchase** | Subscriptions and access to premium functionality unlocked in the app must use IAP. The plan tiers are therefore sold as **auto-renewable subscriptions** in the app. |
| **3.1.2 Subscriptions** | Needs a subscription group, clear title / duration / price in the purchase UI, a visible **Restore Purchases**, Terms and Privacy links in the app and in the metadata, and an easy way to reach Apple's manage-subscription page. The Billing screen has all of these. Auto-renewing periods of 7 days or more only (monthly is fine). |
| **3.1.3(b) Multiplatform services** | People who already subscribed on the web (Stripe) may sign in and use what they bought **provided the same plans are also available as IAP in the app.** So: show their plan read-only; do not make them re-buy. This is why the app offers IAP *and* honours web subscribers. |
| **3.1.1(a) / US storefront** | As of Apple's guidelines updated 16 Oct 2026, apps on the **US storefront** may include buttons and links to buy on the developer's website without an entitlement or commission. Outside the US that is still prohibited (entitlements exist in some regions). A court case about Apple's right to charge a commission on US link-outs is pending at the Supreme Court, so this can change. Do **not** build the product around it. |
| **3.1.3(e) Goods and services outside the app** | Not relied on. Hosted sites are consumed outside the app, but the plan is a digital service being unlocked in a management app, which App Review is likely to treat as IAP territory. |
| **4.2 Minimum functionality** | The app is native SwiftUI with real functionality, not a web wrapper. |
| **5.1.1(v) Account deletion** | Required if the app lets people **create** an account. v1 sends sign-up to the web, so it does not create accounts. If in-app sign-up is added later, add in-app account deletion (needs a server route; none exists today). |
| **2.1 App completeness / demo account** | App Review needs a working login. The account requires 2FA, so provide a dedicated reviewer account with an active plan and give the TOTP seed (or a standing code mechanism) in the review notes. This is a normal account, never a code backdoor. |
| **5.1.1 / 5.1.2 Privacy** | Privacy policy URL; nutrition label below; no tracking. |
| **1.2 User-generated content** | The app manages infrastructure and does not display users' site content. Hosting terms (acceptable use) belong in the ToS in case a reviewer asks. |

**Recommended approach (A):** IAP subscriptions for each tier in the app, web subscribers honoured read-only, no external purchase links in v1. Optional later: a US-storefront-only "buy on the web" link, behind a remote flag so it can be switched off if the rules change.

**Money.** Apple keeps 30% (15% under the Small Business Program for under $1M proceeds, and 15% after a subscriber's first year). Stripe web prices are $20–$100. Either price the IAP tiers a little higher than web, or accept the lower margin. Apple does not require price parity.

**Server side of IAP (needed before launch).** Create a subscription group "Red-XAI Cloud Hosting" with six monthly products (IDs in `PurchaseService.productIDs`). The app sends the signed transaction to the host (`POST /v1/billing/apple/transaction`, assumed). The host verifies it with the App Store Server API, writes the plan row (same row Stripe writes today, source = `apple`), and listens for App Store Server Notifications V2 for renewals, grace, expiry and refunds. An account must have one subscription source at a time: a second purchase from the other source answers like Stripe's `409 manage_in_portal`.

## 4. App privacy answers (draft)
- **Tracking**: none. No SDKs, no IDFA.
- **Data linked to the user, for App Functionality only**: Email Address, User ID (account), Purchase History (App Store transaction used to grant the plan). Contact Info (name) only if the account has one and the app displays it.
- Diagnostics: none collected unless crash reporting is added (then Crash Data, not linked).
- The app's `PrivacyInfo.xcprivacy` declares email and user ID collection, no tracking, and the `UserDefaults` required-reason API (`CA92.1`, app-only settings like the lock toggle).

## 5. Export compliance
The app uses HTTPS and the system Keychain only: "standard encryption algorithms" (exempt). Answer it **per build in the App Store Connect web UI**, same as the Red-SecretsXAI app (standard encryption, France: No). **Do not add `ITSAppUsesNonExemptEncryption`** to the Info.plist: it caused upload error 90592 on the messenger app, and CI guards against it. Re-read the answer if rsx is ever linked into this app.

## 6. Capabilities and entitlements (to add when publishing, not in the scaffold)
In-App Purchase, Push Notifications (`aps-environment`). No App Group, no Sign in with Apple (the app uses the RedX account, not a third-party login, so Guideline 4.8 does not apply).

## 7. Review notes (draft, no secrets here)
"Red-XAI Cloud is the companion app for the Red-XAI Cloud hosting service. Sign in with the reviewer account in the Notes field (username, password, and the 6-digit code generator seed). The account has an active Silver plan so every screen is populated. Hosting plans are sold as auto-renewable subscriptions through In-App Purchase; customers who subscribed on our website can sign in and use their plan."
The credentials go in App Store Connect's review fields only, never in this repo.

## 8. Publishing checklist (later)
1. Sign the Paid Apps Agreement; set banking and tax.
2. Create the App Store Connect app (`com.redxai.cloud`), the subscription group and six products, and the app price.
3. Server: account linking + Server Notifications V2, device registration, alert feed.
4. Production host fixed; ATS review; privacy policy and support pages live.
5. Add IAP and push entitlements; add a TestFlight upload job to the workflow (copy the messenger's `ios.yml` archive/export steps and secrets setup; they need the `ASC_*` repo secrets).
6. Real screenshots; TestFlight; export-compliance answer per build; submit.
