# Rotten Apple — Product Specification

*A side store for macOS with its own launcher, its own developer upload tool (Quick Launch), and a music service, all running on RedX.*
Version 0.1 (draft for Josh) · 2026-10-18 · Local planning document. Nothing described here has been published, purchased or signed up for.

**How to read the tags in this document**

| Tag | Meaning |
|---|---|
| **[REQ Rn]** | Traces back to one of Josh's requirements (full list in §2). |
| **[RISK]** | Realistic but has a legal, safety, cost or technical trap. Suggestion included. |
| **[UNREALISTIC → SUGGESTION]** | Cannot work as literally stated. The requirement is kept; the suggestion is how to get the intent. |
| **[PROPOSAL]** | A number or rule Josh did not specify. My suggestion; Josh decides. |
| **[ASSUMPTION]** | My reading of an ambiguous sentence. Needs confirming. |
| **[D#]** | A decision that needs Josh (collected in §21). |

---

## 0. Ideas I'd add — for Josh to approve (nothing below is built in unless you say yes)

1. **Launcher-pinned trust, not a system-installed CA.** The launcher carries the Rotten Apple root key inside itself. Users never add a certificate to their Keychain. (Safer for them, and it is the only model that works. See §7.)
2. **Updates through GitHub are a transport only.** A GitHub release is accepted only if its hash equals the build we already reviewed. Otherwise "update via GitHub" becomes a way to skip review. (§13, §11.)
3. **Real screenshots, AI polish.** Quick Post captures real screenshots/video of the app in a VM, then AI frames, captions and resizes them for each device type. Fully AI-invented screenshots get apps rejected by every store and mislead buyers. (§11.)
4. **A kill switch.** Signed "status tickets" with a short life let us revoke a cert or a build within hours, and the launcher refuses to start a revoked build. (§7.)
5. **Auto-safety net for the approvals mode.** Even when approvals are off, mass actions (for example more than 20 bans in an hour by one admin) pause and ask the owner. Protects you if an admin account is hijacked. (§5.)
6. **Passkeys first, SMS last.** Offer passkeys (Touch ID) and authenticator apps as the main 2FA; keep SMS as the optional fallback you asked for, but never as the only factor on the owner account. (§12.)
7. **Recovery codes plus a slow ID-based recovery.** "Lose it and you're out" will turn into chargebacks and complaints. Ten recovery codes at enrollment and a manual, owner-approved ID recovery path cost little. (§12, D7.)
8. **Age bands instead of a whole-store 18+ gate (D4, resolved).** Gambling, hookup, unfiltered AI and adult apps are 18+ and shown only to accounts verified as 18+; the rest of the store is for **13 and older** (Red-XAI Accounts are 13+, Josh 2026-10-19): under-13 sign-ups and age changes are refused server-side, and legacy under-13 accounts are locked and listed for owners to delete. (§17, D4, docs/AGE.md.)
9. **Use an ID-verification vendor instead of admins holding ID photos.** Admins see "match / no match" plus name and country; the ID image lives with the vendor. A breach of ID images would be your worst day. (§6.)
10. **Test-only "RA Dev CA" and a local mock payment/ID provider** so the whole system can be built and tested before any account, payment or publication. (ROADMAP, "local-first" column.)
11. **Public transparency page** (rules, how reviews work, what analytics we collect). Cheap trust win for a store that is open about allowing gambling and adult content.
12. **First-party starter apps** (the "official app by Josh" for the bundle) double as our integration tests for every service.

---

## 1. Overview

### 1.1 What Rotten Apple is
**Rotten Apple** is an alternative distribution channel for macOS apps (a "side store"). It does **not** replace or modify the Mac App Store. Users install the **Rotten Apple launcher/store app** once; from then on every app they get from the store is downloaded, verified, installed and updated by that launcher, with no Terminal commands. Developers use **Quick Launch** (the uploader, evolved from Josh's existing repo) to package apps as `.rarxai` builds, sign them with a Rotten Apple developer certificate, and upload them for review.

Theme: **dark by default**, with *system* and *light* options. Palette: **poison purple**, **apple red**, **black with brown "rot spots"**. It must look and feel professional (see Appendix A for the design tokens).

### 1.2 Product components

| Component | What it is | Platforms | Runs on |
|---|---|---|---|
| **Rotten Apple Store + Launcher** (one app) | Browse, buy, install, update, launch; animated splash; service host for apps | macOS first; Windows app later [REQ R2] | local app + RedX |
| **Quick Launch** | Developer uploader/packager/signer; Quick Post (listing and screenshot generator) | macOS, Windows, CLI | local app + RedX |
| **ra-core** (backend) | Accounts, teams, certificates, keys, moderation, review, commerce, ads, music metadata | server | on top of RedX host and DB |
| **Owner/Admin console** | Web app at `grimvirusoffical.com` (owner) with admin views | browser | ra-core |
| **Dev portal** | Extra "Dev" page for developer-permission users | browser + inside the store app | ra-core |
| **Store extension** | [ASSUMPTION] a browser extension (Safari + Chromium) that adds "Get on Rotten Apple" buttons and `rottenapple://` deep links on websites, and lets devs one-click "list on Rotten Apple" | browsers | extension + ra-core |
| **Rotten Apple Music** | Streaming service inside the store app | macOS (+ web later) | ra-core + RedX media |
| **Ads** | Self-serve ads (side or top bar) with a templates page | store app, web | ra-core |
| **RedX host (`redxd`) and DB (`redx`)** | The platform everything runs on | macOS, Windows, Linux, Pi | Josh's machines |
| **SDK libraries** | C++, C#, Python, JS, Node (plus Java, Ruby proposed) for launcher services, RedX and the store API | n/a | libraries |

### 1.3 Build on what exists

#### 1.3.1 Quick Launch repository summary (inspected read-only)
Repository: `grimvirusoffical-source/quick-launch` — **private** (a plain public WebFetch returns 404; it was read through the GitHub connector, read-only). Description: "Base44 App: Quick Launch". Default branch `main`, 20 commits, 2026-10-14 → 2026-10-17, commits made through Base44 with Josh as co-author, no releases, no tags, no tests, no CI, no license file.

| Area | What is in it |
|---|---|
| **Stack** | A **Base44** app: React 18 + Vite + Tailwind + shadcn/Radix UI, TanStack Query, framer-motion, three.js, recharts, Stripe JS; Base44 SDK for auth, entities and serverless functions (Deno). `AGENTS.md`/`CLAUDE.md` describe the Base44 CLI workflow (`base44 dev`, `base44 link`). |
| **Pages** (`src/pages`) | Home (dashboard), Apps, AppDetail, QuickApiKeys, ProjectAndAiHub ("connections"), DownloadApp, Login/Register/Forgot/Reset, OAuthConsent. |
| **Data entities** (`base44/entities`) | `App` (name, tagline, description, ai_description, category, accent, google_play_package, enabled_stores, custom_stores, cloud_links); `Submission` (app, platform, status not_started/in_review/approved/rejected, listing, screenshots, source_mode, build_version, build_file_uri/name, build_ready); `ApiKeyVault` (var_name, value, env_type secret/variable, category, note); `User`. Row-level security: creator or role admin. |
| **Functions** (`base44/functions`) | `generateListing` (LLM-written store listing), `generateScreenshot`, `publishToGooglePlay` (Google Play Publisher API upload, admin only), `aiModelBridge` (calls OpenAI or xAI chat APIs, else the platform LLM), `crossProjectVaultBridge` (token-gated endpoint so other Base44 projects, ChatGPT actions or Grok tools can pull shared vault entries), `createDragoonCheckout` (Stripe checkout for GenDragoon products; a catalog of live price IDs is hard-coded), `googleDriveFiles`. |
| **Multi-store model** (`src/lib/storesCatalog.js`) | A catalog of ~25 target stores (Apple App Store, Mac App Store, Google Play, Microsoft Store, Steam, Epic, itch.io, GOG, Amazon, Samsung, Huawei, Quest, consoles, Chrome/Firefox/Edge add-ons, F-Droid, Snap, Flathub, Roku) with accepted file extensions, artifact type, console login and signup URLs, plus user-defined custom stores. |
| **UI components** | AddAppDialog, AiDescriptionCard, BuildWorkflowSection, BuildVersionTracker, BulkStoreManager, MultiStoreListingModal, PlatformCard, ProgressAnalytics, GooglePlayPublish, GoogleDriveBrowserModal, CloudAndInfraBar, ChatGptGrokConsole, TempDragoonZipUploader, Base44CrossProjectBridge. |
| **Desktop "app"** (`src/lib/desktopZipBuilder.js`, DownloadApp page) | Builds a macOS installer zip and a Windows zip **in the browser**. The Mac app is a thin wrapper: a shell launcher that opens the hosted Base44 URL with Chrome/Brave/Edge `--app=`, or an optional Swift `WKWebView` window compiled on the user's Mac with `swiftc`. The Mac installer one-liner runs `xattr -cr` and ad-hoc `codesign --sign -` to get past Gatekeeper. |
| **Recent history** | Initial app → dashboard and AI store tools → AI listing generation → multi-store management → Stripe + GenDragoon Cloud SSD checkout → ZIP uploader → macOS installer fixes → Google Drive → "Base44 and ChatGPT/Grok connection hub". |

**What this means for Rotten Apple**

* It is a **web dashboard plus listing/AI tooling**, not yet an uploader. There is no local code that inspects a build, no signing, no `.rarxai`, no Mac registration, no RedX use. It is a good UI and workflow seed (stores catalog, listing generator, submissions, build versions, API-key page) and should be **kept as the Quick Launch front end**.
* **Backend lives on Base44** (entities, auth, functions, LLM, file URLs). The roadmap's first job is to put a thin adapter between the UI and the backend (`src/api/base44Client.js` is a 267-byte seam) and swap Base44 entities for RedX.
* **[RISK] `ApiKeyVault` stores secret values as plain text** in an entity (protected only by row-level rules). That model must not carry over: Rotten Apple never stores developers' third-party credentials server-side in clear text. Quick Launch should keep them in the macOS Keychain on the dev's machine (see §11.6). The cross-project bridge token and the Google Play service-account flow have the same issue.
* **[RISK] The current Mac "installer" teaches users to strip quarantine and self-sign.** That is exactly the pattern the real launcher must replace with a notarized launcher (§7).
* Live Stripe price IDs for GenDragoon are in source. They are not secrets, but they are business configuration and belong in the commerce database, not code.
* Existing "Quick Post"-like pieces: `generateListing`, `generateScreenshot`, `AiDescriptionCard`, `MultiStoreListingModal`. Quick Post builds on these.

#### 1.3.2 RedX foundation (from `/workspace/redx/docs`, version 0.2.0)
Rotten Apple runs on the RedX host (`redxd`) and database. Relevant facts, and gaps the design has to work around.

| RedX capability (documented) | How Rotten Apple uses it |
|---|---|
| Three table engines: cold durable `.red-xai.db` (WAL + checkpoint, serializable per file), volatile `.red-xai-db-qs` (RAM, TTL), hot persistent `.red-xai-db-qs-ls` (RAM + journal, coalesced `(N)*` writes) | Cold: accounts, teams, certs, commerce, moderation. qs: sessions, 2FA challenges, upload tickets. qs-ls: presence, listening rooms, rate counters, ad impression counters |
| Box grammar with `ID` keys, TTLs `(N)` / `(~N)` (sliding), absolute `(N@ms)` | Sessions use sliding TTL; challenges and tickets fixed TTL |
| Links `@>`, cascade `@!>` (`.red-xai-db-link`) | Team → seats → certificates; delete cascades |
| Pulse rules `.red-xai-db-pulse` (leader only, timers in memory) | Reactions to data changes (build scan finished → review queue). **Timers are lost on restart/failover**, so deadlines (ad end, subscription end, ban expiry) are stored as absolute timestamps and re-checked by a sweep rule, never by a bare timer |
| Indexes `.red-xai-db-idx` (exact, prefix, range, text; no fuzzy) | Store search, admin lists. Aggregates (`Count/Sum/Avg/Min/Max` with `Group`) are done in BoxQL queries, not in the indexes |
| Packs `.red-xai-pack` (1 MiB content-addressed chunks, SHA-256, HTTP Range, streamed uploads, ETag) | `.rarxai` build storage, screenshots, ad creatives. **Pack contents are leader-local and not replicated** (see risks) |
| Media libraries `.red-xai-media` (ranged reads, content sniffing, no transcoding) | Music tracks, preview videos |
| Access policy `.red-xai-sec` (default deny, roles/scopes/rules, AES-256-GCM pack encryption, master key file) | Role matrix enforcement at the data layer; encrypted ID documents |
| Sandboxed scripts `.red-xai-code` (no I/O unless granted) | Small rule logic (pricing, state machines); not the scanners |
| **BoxQL** (RedX's own query language, written in Box grammar; RedX has no SQL): `POST /v1/bx` and `POST /v1/db/{db}/bx` with `$name` parameters, filters, projections, `@>` link follows, `Sort/Limit/Offset/Group`, aggregates, `Tx`, `Watch` | Admin queries and reports; the per-app data proxy (`datalink/`) |
| API keys (argon2id, show-once, scopes read/write/admin, per-db, path-prefix ACL, expiry, rotate, revoke, rate limits, audit) | Direct service keys for ingest paths (analytics, crash) and for infrastructure; Rotten Apple's *own* developer keys are built on the same patterns (§12) |
| WebSocket subscribe | Live admin dashboards, live listening rooms, moderation queue |
| Cluster: leader + followers, async replication, manual failover | Read scaling and a warm standby |
| Installers and cross-compiled binaries for mac/win/linux/pi | The "download the host/DB by command" requirement (§11.8) |
| JS and Python SDKs (tested against a live `redxd`) | Base for the Node/Python store SDKs |

**RedX gaps that shape the design (all from RedX's own docs)**

1. **No user-account system.** RedX has API keys and roles, not people, passwords, passkeys or 2FA. Rotten Apple therefore needs its own service, **ra-core**, in front of RedX (same language, Go). It holds a RedX key; end users never talk to RedX directly except through narrowly prefixed keys.
2. **Pack contents are not replicated, and failover is manual and can lose acknowledged writes.** Builds are the product. A dedicated backup job (`redx backup`, plus object-storage copies of packs) is mandatory before any public use.
3. **Transactions span one file.** Money, entitlements and licenses are therefore kept in **one** file (`commerce.red-xai.db`) with idempotency keys, never split across files.
4. **Timers are in memory.** Everything time-based uses absolute timestamps plus a sweep.
5. **Windows/macOS service installs and the macOS/Windows binaries were cross-compiled but not executed on those systems** when this plan was written. The first real macOS run is a roadmap task.
6. **Binaries are unsigned.** Josh's Mac users hit Gatekeeper on `redxd`/`redx` today (`xattr -d com.apple.quarantine`). Rotten Apple installs RedX and Gendragoon through its own launcher and signing chain (§7); notarization is an optional extra for Gatekeeper only (D2).
7. **No gRPC (stub), no automatic election.** BoxQL has aggregates with `Group` but no `Having` (RedX docs/BOXQL.md §17).
8. **Benchmarks are embedded-API numbers.** The 500k–2M ops/s goal is met for RAM paths in-process; durable single-writer is ~13.7k/s and network/TLS are not included. Store traffic is far below these limits, so none of this blocks v1; it just must not be promised to investors/users as an end-to-end figure.

---

## 2. Requirements traceability (every requirement, where it lands)

Every statement in the brief is listed. "Flag" marks the ones I consider unrealistic or risky; the suggestion is in the cited section.

| ID | Requirement (Josh) | Section | Flag |
|---|---|---|---|
| R1 | Side store for macOS; not replacing the App Store | 1, 7 | Gatekeeper reality in §7 |
| R2 | A Windows app (launcher/uploader) | 1.2, ROADMAP P9 | [ASSUMPTION] which app(s) — D12 |
| R3 | A store extension | 1.2, ROADMAP P9 | [ASSUMPTION] browser extension — D12 |
| R4 | Name Rotten Apple; rotten-apple theme | 1, App. A | [RISK] trademark (§21) |
| R5 | Dark default; system and light options | App. A | — |
| R6 | Purple = poison, red = apple, black/brown = rot spots | App. A | — |
| R7 | Professional look and feel | App. A, §11 | — |
| R8 | Owner signs in at grimvirusoffical.com; owner page | 3, 4.1, 4.3 | — |
| R9 | Owner creates admins | 3, 5 | — |
| R10 | Owner/admins: warn, kick, ban, IP ban, device ban (all associated IPs/devices) | 5 | [RISK] device/IP bans (§5.5) |
| R11 | Admins cannot use commands on owner or other admins | 3, 5.2 | — |
| R12 | Approvals mode, for all admins or specific ones; commands go to the owner | 5.3 | — |
| R13 | Admins approve developer certificates like Apple; ID must match profile | 6, 7 | [RISK] ID handling |
| R14 | $40/year; up to 10 devs per team; individual or team | 14, 7.4 | — |
| R15 | Enterprise by emailing support@infected-nation.com | 14, 7.4 | — |
| R16 | A certificate validates for ten users at a time | 7.4 | [ASSUMPTION] "users" = developer seats (D6) |
| R17 | Removing or changing a user only once per week | 5.4, 7.4 | [ASSUMPTION] per seat vs per team (D6) |
| R18 | A Mac must be registered to upload; admins/owner exempt | 7.5, 11 | — |
| R19 | Extra Dev page for dev-permission users | 3, 11.2 | — |
| R20 | Min hardware requirements; "guess" button | 11.4 | Static guess is approximate |
| R21 | One API key per project/team; services unlock progressively | 9 | — |
| R22 | Key reflects what is unlocked; the builder is told | 9.3 | — |
| R23 | More than one key can be generated; each is scoped to team/store | 12.1 | — |
| R24 | Builds can't call services they didn't include (signing key + manifest) | 9 | [UNREALISTIC → SUGGESTION] server-side enforcement (§9.5) |
| R25 | "Core Players" game profile | 9.7 | — |
| R26 | The launcher is used for installs | 10 | — |
| R27 | Animated red-X scythes → R falls → Red-XAI → fade | 10.2, App. B | — |
| R28 | Mega license can skip/customize splash | 10.2, 14 | [ASSUMPTION] mega = $100 license (D8) |
| R29 | Unique launcher window; close integrated left, then minimize/maximize/settings stacked | 10.3 | Native-window limits (§10.3) |
| R30 | Fixed basic settings; devs add/remove buttons and functions | 10.4 | — |
| R31 | Selectable UI style; user picture option | 10.4 | — |
| R32 | Opt-in build services: settings, exit/min/fullscreen signals, analytics, crash API, notifications via service, store listing | 10.5 | — |
| R33 | Suggest more services; decide analytics | 10.5, 18 | — |
| R34 | Build format `.rarxai` | 8 | — |
| R35 | Languages: C#, C++, Python, JS/Node, Java, Ruby/Rails, HTML/CSS, mixes | 8.6 | Runtime bundling burden |
| R36 | No full app studio | 1.4 | — |
| R37 | No malware; deep scan multiple ways | 13 | [RISK] no scanner is complete (§13.6) |
| R38 | Paid review $10, 3 days, by an agent; resubmissions free up to 6 | 13.3, 14 | [ASSUMPTION] "agent" = human reviewer/admin |
| R39 | Free path: upload → private tester community → analytics → listed | 13.4 | [RISK] tester path must still be scanned |
| R40 | NSFW allowed, not gore/murder; 18+; age-verified users | 17 | [RISK] legal varies |
| R41 | Gambling, hookup, unfiltered AI, other legal apps allowed | 17 | [RISK] payments/legal |
| R42 | Own "core pay"; easy payments service for builds | 14.3 | [RISK] money transmission |
| R43 | One chance to change personal signup info after buying a license | 6.4 | — |
| R44 | 2FA (authenticator, SMS, or both in sequence) before API keys work | 12.3 | SMS weakness |
| R45 | Profile access tokens: full owner access to a whole app; permissions, expiry or never | 12.4 | [RISK] "never" |
| R46 | MCP/plugin connection so any AI can connect | 12.5 | [RISK] prompt injection |
| R47 | Rotten Apple Music (playlists, sharing, listen live) | 16 | [RISK] licensing |
| R48 | Artist profiles: ID verify, proof of distributor access, selfie | 16.3, 6 | — |
| R49 | Ads on free tiers | 15, 16 | — |
| R50 | Ad placements: side or top bar, unobtrusive; templates page | 15 | — |
| R51 | Ad pricing near Google-ads levels | 15.4 | [PROPOSAL] numbers |
| R52 | Paying early adds a month to the end date | 15.3 | — |
| R53 | Ad fields: optional title, optional about, required image or 30 s video, required link | 15.2 | — |
| R54 | $5/mo: no ads + 5% off qualifying apps | 14.5 | Who funds the discount (D9) |
| R55 | $25/mo: 10% off qualifying + free Rotten Apple Music | 14.5 | — |
| R56 | Owner menu decides which apps qualify for which tier | 4.6, 14.5 | — |
| R57 | Quick Post Silver $20/mo, Gold $30/mo (adds video) | 11.7, 14.5 | [RISK] AI screenshots honesty |
| R58 | $249/yr master bundle (Josh 2026-10; was $100) (GenDragoon 100 GB storage, mid-tier performance, biggest store sub, all Quick Launch, 2×$5 or 1×$10 official-app sub) | 14.6 | [RISK] price vs value |
| R59 | Quick Launch required for uploads; OS-level file-type check; service check; then upload | 11 | — |
| R60 | One API key supplies all Quick Launch info; generate/accept listing; upload to other stores too | 11.5, 11.6 | Credentials stay local |
| R61 | Updates via "red-can" (RedX) host or GitHub or both | 11.9 | [ASSUMPTION] "red-can" = RedX; [RISK] review bypass |
| R62 | Everything runs on the RedX host and DB | 1.3.2, 19 | RedX gaps listed |
| R63 | Useful API tokens + AI connection for all apps; libraries for C++, C#, Python, JS, Node | 10, 12, 20 | — |
| R64 | RedX host/DB downloadable by command; Quick Launch set up first | 11.8, ROADMAP P1 | Signing needed |
| R65 | Add good ideas but run them past Josh | §0 | — |
| R66 | Rotten Apple Music $15/mo normally; ads cost more on music | 16.2, 15.4 | [PROPOSAL] ad prices |
| R67 | Install by the store without a Terminal command; updates handled by us | 10, 11.9 | — |
| R68 | Regular license $40 vs bigger license $100 | 14.2 | [ASSUMPTION] D8 |
| R69 | One-time change of personal info, then never; lost account is lost | 6.4 | [RISK] D7 |
| R70 | GenDragoon as a later add-on (how to use unclear) | 14.6, §0 | Part of the brief was cut off in relay; see Appendix C |

**Note.** The brief I received was condensed and part of Josh's original message was truncated in the relay (about 1,300 characters in the middle). Appendix C lists what I assumed. Nothing from the summary has been dropped.

### 1.4 Explicit non-goals
* **No full app studio.** Quick Launch packages, inspects, signs and uploads. It does not compile code or edit app source (R36). The existing "build workflow" UI stays as guidance and tracking only.
* **No iOS/iPadOS.** macOS only at launch (Windows later). Alternative iOS distribution is a different legal problem.
* **No replacing Gatekeeper, no kernel extensions, no code injection into other apps.**
* **No custom CA in the user's system Keychain** (§7).

---

## 3. Roles and permissions matrix

### 3.1 Roles

| Role | Who | How obtained |
|---|---|---|
| **Owner** | Josh. Exactly one at launch (more only by Josh's explicit action). Signs in at `grimvirusoffical.com`. | Created offline on the host (like RedX's `redx key create --offline`): needs filesystem access to the data dir, so only the machine's owner can make it |
| **Admin** | Staff Josh appoints | Owner creates; each admin has per-capability flags and may be under "approvals" (§5.3) |
| **Dev** (developer) | Has a paid, ID-verified license and an approved certificate | Self-serve flow §6–§7 |
| **Team member** (inside a dev team) | Up to 10 seats per team; sub-roles *Team admin*, *Developer*, *Viewer* | Team admin invites |
| **User** | Any store customer; 18+ verified (§17) | Sign-up |
| **Artist** | A user with an ID-verified artist profile (Rotten Apple Music) | Flow §16.3 |
| **Tester** | A user invited into a private tester group for an unlisted build | Dev invites; user accepts |

Roles stack where noted (a Dev is also a User; an Artist is also a User).

### 3.2 Matrix
✔ = allowed · ✖ = not allowed · ◐ = limited (see note) · **A** = goes through the owner's approval queue when approvals mode covers that admin

| Capability | Owner | Admin | Dev | Team member | User | Artist |
|---|---|---|---|---|---|---|
| Owner page (settings, pricing, tiers, admins, approvals, audit of everything) | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Create / suspend / delete admins | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Toggle approvals mode, choose admins covered | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Approve/deny queued admin commands | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Set which apps qualify for subscription discount tiers (§4.6) | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Warn / kick a **user, dev, artist** | ✔ | ✔ **A** | ✖ | ✖ | ✖ | ✖ |
| Ban / IP ban / device ban a **user, dev, artist** | ✔ | ✔ **A** | ✖ | ✖ | ✖ | ✖ |
| Any moderation command on **owner** | ✖ (self) | ✖ | ✖ | ✖ | ✖ | ✖ |
| Any moderation command on **another admin** | ✔ | ✖ | ✖ | ✖ | ✖ | ✖ |
| Unban / reduce a ban | ✔ | ◐ own actions only, **A** | ✖ | ✖ | ✖ | ✖ |
| Review ID verification (dev, artist) | ✔ | ✔ | ✖ | ✖ | ✖ | ✖ |
| Approve developer certificate | ✔ | ✔ **A** | ✖ | ✖ | ✖ | ✖ |
| Revoke developer certificate | ✔ | ◐ propose; owner confirms | ✖ | ✖ | ✖ | ✖ |
| Review builds (approve/reject/request changes) | ✔ | ✔ | ✖ | ✖ | ✖ | ✖ |
| Take down a listed app | ✔ | ✔ **A** | ✖ | ✖ | ✖ | ✖ |
| Upload builds without a registered Mac | ✔ | ✔ | ✖ | ✖ | ✖ | ✖ |
| Upload builds (registered Mac required) | n/a | n/a | ✔ | ◐ if team role allows | ✖ | ✖ |
| See the Dev page | ✔ | ✔ | ✔ | ✔ | ✖ | ✖ |
| Create/rotate API keys, profile access tokens | ✔ | ✔ own | ✔ (needs 2FA) | ◐ per team policy | ◐ profile tokens only | ◐ profile tokens only |
| Manage team seats (add/remove/change) | ✔ | ✖ | ✔ team admin; **1 change/week** (§5.4) | ✖ | ✖ | ✖ |
| Buy / manage license, review and ad purchases | ✔ | ✖ | ✔ | ◐ | ✖ | ✖ |
| Submit ads | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ |
| Approve ads | ✔ | ✔ | ✖ | ✖ | ✖ | ✖ |
| Buy/install apps, subscribe | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ |
| Rotten Apple Music: listen, playlists, share, listen live | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ |
| Upload music, see artist analytics, payouts | ✖ | ✖ | ✖ | ✖ | ✖ | ✔ |
| View audit log | ✔ all | ◐ own actions | ✖ | ✖ | ✖ | ✖ |
| Change personal signup info after license purchase | n/a | n/a | **once, ever** (§6.4) | ✖ | ◐ | ◐ |

**Enforcement.** Roles and scopes are written in a `.red-xai-sec` policy (default deny; deny beats allow at equal specificity) so the data layer refuses a forbidden write even if an ra-core bug allowed the call. The hierarchy rule "admin cannot act on owner/admin" is a **deny rule on the target's role**, evaluated server-side, never only in the UI.

---

## 4. Owner and admin tools

### 4.1 Owner console (web, `grimvirusoffical.com`)
* **Dashboard:** live queues (ID verifications, certificates, builds, reports, ads, approval requests) over RedX WebSocket subscribe.
* **People:** admins (create, capability flags, approvals coverage, suspend), devs, users, artists; search by name/email/ID/device ID/IP.
* **Approvals:** pending admin commands; approve/deny with a note; history.
* **Moderation:** all §5 commands with evidence attachments; ban list with expiry; appeals.
* **Money:** revenue, payouts, refunds, license/subscription counts, ad revenue (read-only until Phase 6).
* **Policy and pricing:** every price in §14 is data, not code (editable by owner only, versioned, with effective dates). Subscription discount tiers (§4.6). Service unlock rules (§9).
* **System:** RedX health (`/v1/stats`), backups, key list, feature flags, kill switches (disable uploads, sign-ups, payments, ads, music, with one click).
* **Audit:** immutable log of every privileged action.

### 4.2 Admin console
Same shell as the owner console with owner-only sections hidden *and* server-denied. Admins get: queues, user/dev lookup, the moderation commands they are allowed (subject to approvals), ID review, certificate approval, build review, ad approval, takedowns (**A**). They do not see revenue, pricing, other admins' private notes, or the approvals configuration.

### 4.3 Sign-in security for privileged accounts
Owner and admins: **passkey (WebAuthn) + authenticator app** minimum; SMS not accepted for these roles. Sessions: sliding TTL (`(~N)` in a `.red-xai-db-qs` file), device-bound, re-auth (step-up) for destructive owner actions (create admin, change pricing, disable approvals). Owner page is served on its own hostname (`owner.` subdomain of `grimvirusoffical.com`) so cookies and CSP are isolated; optional IP allow-list.

### 4.4 Notifications to the owner
Approval requests and critical alerts go to: in-app badge, email (to an address Josh chooses), and optional push through the Rotten Apple app. Content never includes IDs or personal documents, just a link.

### 4.5 Admin lifecycle
Create (owner, step-up), assign capability set, optional approvals coverage, expiry date (optional), suspend (instant, kills sessions), delete (keeps audit). Every admin has a distinct account; no shared logins.

### 4.6 Owner menu: discount tiers (R56)
The owner marks each **listed app** as eligible for: *none*, *Tier A (5% off, $5 plan)*, *Tier B (10% off, $25 plan)*. Tier B includes everything in Tier A ("with more being available for discount" — the $25 plan covers a wider set). Data: `AppDiscount` records (app, tier, effective-from, funded-by). **[D9]** who pays for the discount (store-funded recommended, so a dev's payout isn't reduced without consent; or dev opt-in with the owner's list as the "eligible" pool).

---

## 5. Moderation system

### 5.1 Commands

| Command | Effect | Reversible | Notes |
|---|---|---|---|
| **Warn** | Record + message to the account; counts toward strikes | Yes (expire) | Shown in the account's notice center |
| **Kick** | Revokes all sessions, tokens and live listening/presence now; the user can sign in again | n/a | For "stop what you're doing now" |
| **Ban (account)** | Account disabled; sign-in refused; API keys/profile tokens frozen; paid items remain owned; refund rules in §14.8 | Yes (unban) | Timed or permanent; reason required |
| **IP ban** | Blocks sign-up/sign-in/download from an address or range for a set time | Yes | Default 30 days; not permanent without owner |
| **Device ban** | Blocks the registered Mac(s) and any account/IP *associated* with it (§5.5) | Yes (owner only) | Strongest action; "really bad" cases |

Every command records: actor, target, reason code, free-text reason, evidence links (stored in an encrypted pack), expiry, and the outcome. Reasons are enumerated (malware, fraud, illegal content, harassment, chargeback abuse, ban evasion, other).

### 5.2 Hierarchy (R11)
* Owner can act on anyone except self.
* Admin can act on users/devs/artists only. **Admins cannot run any command on the owner or on another admin**, including warn. If an admin account is compromised, it can't be used to lock out other staff.
* Only the owner can suspend/ban an admin.
* Self-protection: no actor can ban themselves; the last owner cannot be demoted.

### 5.3 Approvals mode (R12)
Setting (owner only): **Off · All admins · Selected admins**, optionally *by command type* (for example only ban/IP ban/device ban need approval; warn/kick are immediate). Stored in `moderation.red-xai.db` and cached in `.red-xai-db-qs`.

Workflow, when it applies to the acting admin:

1. Admin issues the command in the console. ra-core validates the target and hierarchy (§5.2). **Nothing is executed.**
2. A `ModAction` record is written with state `pending`, plus a *snapshot* of the evidence and the target's current state.
3. The owner is notified (§4.4) and sees: who, whom, which command, reason, evidence, history of the target, an "affected scope" preview (for a device ban: the list of accounts/IPs it would hit).
4. Owner chooses **Approve**, **Deny** (with note), or **Modify** (for example downgrade a device ban to a plain ban or shorten the expiry).
5. On Approve ra-core executes the command **atomically in one file transaction** (account state + ban record + session revocation list + audit entry) and marks the action `executed`. On Deny the admin is told. If the owner does nothing, the action expires after 24 h **[PROPOSAL]** with state `expired` (never auto-approves).
6. The audit entry links the request, the decision and the execution.

Edge rules: an action is invalidated if the target's state has changed in a conflicting way (already banned, now an admin); an admin can cancel their own pending action; the owner's own commands never need approval; approvals can't be approved by the requesting admin even if promoted mid-flow.
**Urgent bypass [PROPOSAL]:** the owner may mark one reason code (illegal content / CSAM suspicion) as "act first, review after": it kicks and quarantines the content immediately, then queues for the owner. Legal reporting duties are in §21.

### 5.4 Weekly-change limit (R17)
Applies to **seats on a certificate/team** (§7.4):
* A seat (member slot) can be **removed or reassigned once per rolling 7 days**. The timestamp is stored per seat (`ChangedAtMs`).
* **[PROPOSAL / D6]** plus a team-wide cap of **2 seat changes per rolling 7 days** so a team can't rotate ten slots. Brief says "once per week … so you can't spam"; per-seat is the literal reading, the team cap closes the loophole.
* New seats added into *empty* slots are not "changes" (a new team fills up freely to the cap of 10).
* The limit is enforced in the same transaction as the seat update (one cold file) so two simultaneous requests can't both pass.
* Owner can override (support case), logged.
* Related one-time limit: personal signup info (§6.4).

### 5.5 IP and device bans: what is realistic
* **IP bans are blunt.** Shared networks (universities, mobile carriers, VPNs) cause collateral damage; attackers rotate IPs. Default 30-day expiry, per-address (not per range) unless the owner approves a range. Store only what is needed; raw IPs are kept 90 days **[PROPOSAL]**, afterwards only salted hashes for ban matching.
* **Device identity.** A Mac is identified by a **device ID = salted hash of the hardware UUID (IOPlatformUUID) plus a per-install Secure Enclave key** created when the Mac is registered (§7.5). It is not the serial number, and it is never sent to developers. It can be spoofed on a jailbroken/VM setup and changes if the logic board is replaced; it deters casual evasion, not a determined attacker.
* **"Associated"** is defined, not implied: accounts that signed in from the device, IPs seen with that device in the last 90 days, payment fingerprints (hash from the payment processor) and verified-ID hash. A device ban applies to the device ID itself and **flags** (not auto-bans) associated accounts above a threshold (for example ≥ 2 independent links) for admin confirmation, so one shared family Mac doesn't take down innocent accounts. **[RISK]** automatic guilt-by-association wrongly bans; the "approvals mode" preview (§5.3 step 3) is where this is checked.
* **Privacy/legal.** Device and IP identifiers are personal data in the EU/UK/California. The privacy policy has to say we use them for fraud and ban enforcement; retention and deletion rules in §18.
* **Appeals.** Every ban has an appeal path (email form; owner decides). Chargeback-related bans have a standard resolution.

### 5.6 Warnings and strikes
Three warnings in 180 days → admin is prompted to consider a timed ban **[PROPOSAL]**. Warnings expire. Strikes on **apps** (policy violations) are tracked separately and feed the service unlock levels (§9.2).

### 5.7 Safety nets (idea, needs approval)
Rate limits on admin actions (for example more than 20 bans per hour per admin triggers an owner approval even if approvals mode is off); all admin sessions require a registered device; all actions are exportable. This is the "compromised admin" protection.

---

## 6. Identity verification flow

### 6.1 Developer flow (like Apple's enrollment) (R13)

```
Create account → verify email → set personal profile (legal name, DOB, country, address)
   → choose Individual or Team → ID verification (vendor) → admin review
   → [approved] → pay license ($40/yr or $100) → register a Mac → generate key + CSR
   → certificate issued → 2FA enrollment → API keys unlocked
```

1. **ID verification** by a vendor (document + selfie liveness). Admin sees the vendor's *result*, extracted name/DOB/country, document type/expiry and the match score, not the document image (§6.5).
2. **Match rules (R13: "ID must match the profile").** Legal first/last name on the ID must match the profile name (case/accent/hyphen-insensitive, nicknames not accepted; transliteration allowed with admin note). DOB gives 18+. Country on the ID must equal profile country, or the admin records a reason. Document must be unexpired.
3. **Admin decision:** Approve / Reject (with reason) / Ask for more. One admin decides; the owner can review. With approvals mode on, the **certificate approval** (step after payment) goes to the owner if the admin is covered.
4. **Team accounts:** the team *owner* is verified like an individual. For a business name, a business-registration document is added (admin review). Members don't need full ID verification **[PROPOSAL]** unless they upload builds under the team cert (then they do).
5. **Charge after approval** (recommended order) so rejected applicants aren't charged. **[PROPOSAL / D5]** (Apple charges earlier; refunding rejections costs fees.)
6. **Failure handling:** attempts limited (3 per 30 days); sanctions/blocked-country check on country and name via the vendor or a list; repeated mismatches create a fraud flag.

### 6.2 Artist verification (R48)
User → *Become an artist* → ID verification (as above) → **selfie verification** (the vendor's liveness check is the selfie step; for stricter proof, a second live selfie holding a one-time code) → **proof of distributor access** (screenshots of the distributor dashboard such as DistroKid/TuneCore/CD Baby showing the artist name and the releases, with the account name matching the verified ID) → admin review → artist profile enabled. Evidence stored encrypted; retention §6.5. **[RISK]** screenshots are easy to fake; add a check that the same release exists on a major streaming service under that artist (cross-link) and a short human review. Music licensing is a separate big problem (§16, §21).

### 6.3 Age verification for users (R40)
There is no whole-store 18+ gate **[D4, resolved]**. Verification method for the 18+ band: card-based adult check or ID vendor "age over 18" result (no document kept). Required before the user can see 18+ apps or receive 18+ ads. Spec keeps a `AgeVerified` fact: (method, vendor, date), not the DOB.

### 6.4 One-time personal info change (R43, R69)
After a license is bought (regular or mega), the dev has **one** chance to change personal signup info (name, DOB, country, address, email on file for identity). Implementation: `Profile.IdentityChangesUsed` (0 or 1). On change, the ID verification is **redone** (otherwise "ID must match the profile" breaks), the certificate is reissued (it carries the verified name), and the counter becomes 1. A second request is refused; only the owner can override, with a note, in the case of legal name change with documents. Contact info that isn't identity (marketing email, avatar, display name) is not covered.
**[RISK / D7]** "If you lose your account you're out" is not acceptable for money-bearing accounts (paid licenses, subscriptions, payouts) in many jurisdictions and invites chargebacks. Suggest: 10 recovery codes at 2FA setup + a manual, owner-approved identity-based recovery that re-uses the stored verification result (no new payment), with a 7-day waiting period and notifications to the old email/devices.

### 6.5 Handling ID documents
* **Prefer vendor-hosted documents.** We store: vendor reference, result, extracted name/DOB/country/doc type/expiry, timestamp. Not the image.
* If Josh insists on admins viewing images: encrypted pack (`.red-xai-sec` `Encrypt` rule, AES-256-GCM, master key in a key file, not on the same disk as backups), view-only watermark with the admin's name, every view audited, **auto-delete 30 days after the final decision** **[PROPOSAL]**, owner-held master key. RedX's master key provisioning (env/key file/passphrase) and backup is an open question in RedX's docs and must be decided first (D3).
* Never log document contents; never include them in notifications or analytics; exclude from general backups.
* Data subject deletion on request except what law requires (fraud/tax records).

---

## 7. Certificate and signing model — what is technically true on macOS

### 7.1 How Gatekeeper actually works (short, honest version)
* macOS Gatekeeper decides whether to let a **quarantined** app run. Files downloaded by a browser, AirDrop, Mail and most apps carry the `com.apple.quarantine` extended attribute. On first launch macOS checks the code signature chain and **notarization**.
* For an app to open normally it must be signed with an **Apple-issued Developer ID Application certificate** (chain to Apple's root with Apple's specific Developer ID certificate extensions) and **notarized** by Apple (a ticket stapled or fetched online), or come from the Mac App Store.
* If it isn't, the user gets "can't be opened / unidentified developer". On recent macOS (Sequoia and later) the old "right-click → Open" shortcut is not the way; the user must go to **System Settings → Privacy & Security → Open Anyway** and authenticate. This is the experience of any unsigned app today (and what Josh's `redxd` binaries show now).
* **Apple silicon** additionally refuses to execute any arm64 code that has no signature at all; an **ad-hoc** signature (`codesign -s -`) is enough to run, but it does not make Gatekeeper trust it.
* Hardened runtime, entitlements and TCC privacy permissions (camera, microphone, files, accessibility…) are per-app and unaffected by who distributes the app.
* Details move between macOS releases. Verify against Apple's current documentation before building, and keep a compatibility test matrix (ROADMAP P4).

### 7.2 What a Rotten Apple "certificate authority" can and cannot do
| Question | Answer |
|---|---|
| Can our CA make Gatekeeper accept a dev's app? | **No.** Gatekeeper trusts Apple's roots/Developer ID chain, not an arbitrary CA. Adding our root to the user's Keychain changes certificate trust for things like TLS and S/MIME and for `codesign` evaluation in some contexts, but it does not make `spctl`/Gatekeeper treat the app as a notarized Developer ID app. Relying on it would break on the next OS update. |
| Can we make users install our root into the system Keychain anyway? | We could (Josh's `xattr`/self-sign installers do similar things), but **we should not**. It teaches users to trust arbitrary roots, widens the attack surface of every Mac that does it, and Apple may ship protections against it. |
| Can an MDM (enterprise management) change this? | Yes, for managed fleets: configuration profiles can set trust and Gatekeeper policy. This is a valid **Enterprise** path (R15) but not for consumers. |
| Can Rotten Apple still verify who built an app? | **Yes, inside our own launcher.** Our CA signs *developer* certificates; the launcher has the root public key built in (pinned) and verifies the signature on the `.rarxai` manifest before installing. This is our own trust system, enforced by our software at install time. |
| What does our certificate prove? | That the developer is an ID-verified, licensed Rotten Apple member in good standing, the build came from their registered key, and the build bytes are exactly what was reviewed. Not that the app is safe, and not anything to Apple. |

### 7.3 The launcher-based trust model (recommended)
The model that works and has precedent (Steam on macOS, game launchers, Homebrew installs without quarantine):

1. **The launcher itself** is the only thing users must get past Gatekeeper for. Rotten Apple uses **its own launcher and its own signing chain** (pinned Rotten Apple root, §7) for everything the launcher installs, including RedX and Gendragoon. Apple notarization of the launcher binary is **optional** (D2): with it, the first launch passes Gatekeeper without a prompt; without it, the person approves the launcher once in System Settings.
2. **The launcher downloads apps itself.** Files written by a program using its own HTTP client are **not quarantined unless that program asks for quarantine**, so Gatekeeper's first-launch check doesn't fire for them. (The launcher must therefore be a normal, **non-sandboxed** Developer ID app: macOS automatically quarantines files created by *sandboxed* processes.) The launcher verifies instead: manifest signature chain to the pinned Rotten Apple root, status ticket not revoked, SHA-256 chunk hashes of every file, and the review decision.
3. **Apps must still be code-signed at least ad-hoc** to run on Apple silicon. Quick Launch applies an ad-hoc (or the dev's own Developer ID, if they have one) signature at packaging time, and the manifest hashes cover the final signed bytes. The launcher never re-signs.
4. **Launch through LaunchServices** (`NSWorkspace`/`open`), not by spawning the binary directly, so macOS treats the app as its own "responsible process" for privacy permissions instead of attributing them to the launcher.
5. **Optional Apple notarization by the dev.** Quick Launch can check for a stapled notarization ticket and show it as a *badge* ("Also notarized by Apple"). Apps with it also run if the user ever copies them out of the store. Not required (it needs the dev to pay Apple $99/yr), but it's a strong trust signal.
6. **Direct downloads outside the launcher** (a user grabbing the `.rarxai` from the web) are not supported to launch without our launcher; a `.rarxai` is not an `.app`.

**[RISK]** This depends on Apple not changing quarantine behavior for non-browser downloaders. The fallback (Developer ID + notarization of each app, funded by the dev or by Rotten Apple as a service) must be designed into the format from day 1; it is, because the package is a standard signed bundle inside the container (§8).
**[RISK]** Apple's developer agreements and any App Store trademark/IP position (§21): we need a lawyer's one-hour review before launch.
**[RISK]** Whatever protects users here is *our* review process and the revocation system. A bad app that passed review still runs with the user's privileges. Mitigations in §13 (post-release monitoring, rescans, kill switch).

### 7.4 Certificates, teams and seats (R14–R17)
* **PKI:** *Rotten Apple Root CA* (offline; key on an air-gapped machine or hardware token controlled by Josh; signs only intermediates) → *RA Developer CA* (online, key in an HSM-like protected store) → **developer certificate** (X.509, ECDSA P-256 or Ed25519, 1-year validity matching the license, tied to the team) and **service tokens** signed by the same intermediate. For tests, a separate *RA Test Root* is used (§ROADMAP): no test key can ever validate in production builds because production launchers only pin the production root.
* **Certificate contents:** subject = verified legal name + team ID + dev ID; extensions: license tier, "seat set ID", not-before/after. **Services are *not* baked into the certificate** (they change over time): they come from signed, short-lived **entitlement tickets** (§9.4).
* **Private keys are created on the dev's Mac** (Secure Enclave where available, otherwise Keychain; the CSR is sent, the private key never leaves). So the certificate is bound to a registered Mac (§7.5).
* **Teams:** *Individual* = a team of 1. *Team* = up to **10 member seats** on the $40 license. More → **Enterprise** by emailing `support@infected-nation.com` (a manual sales flow; no automated purchase; owner creates the entitlement).
* **"Ten users at a time" (R16):** [ASSUMPTION] the certificate validates builds for at most **10 active signing seats at once**; each seat is a verified person with a registered Mac. The cap is checked by ra-core at signing/upload time and by the status ticket (seats appear in the ticket). This overlaps with "10 devs per team" (R14); **[D6]** confirm they are the same limit. If instead you meant "10 end-user installs per certificate", that would make the store unusable and I recommend against it.
* **Seat changes once per week** (R17): §5.4.

### 7.5 Registering a Mac to upload (R18)
* **Why it's smart** (Josh's words): Apple ties signing to registered machines. Here it ties uploads to a device key and a verified person.
* **How:** Quick Launch on the Mac → "Register this Mac" → creates a Secure Enclave key, reads hardware UUID/model/OS, sends `(device pubkey, hashed UUID, model, OS)` with the dev's session → ra-core stores `Device` linked to the dev and team. The device key signs a challenge on every upload ("this upload came from the registered Mac").
* **Limits [PROPOSAL]:** up to 3 registered Macs per dev seat, 30 per team; removing a Mac counts as a seat change? No: devices are separate from seats but each device removal/add also limited to once per week.
* **Exceptions:** **admins and the owner may upload without a registered Mac** (R18); the upload is flagged `exempt:admin`, which is audited.
* **CI/cloud build machines [IDEA]:** a scoped *CI token* (upload-only, one team, expiry, IP-pinned) for Mega/Enterprise so teams that build in CI can still upload without a physical Mac. Needs Josh's OK (it weakens the "registered Mac" rule, deliberately).
* **[RISK]** Hardware attestation on macOS is weaker than on iOS; a registered Mac is a strong deterrent, not proof. Don't describe it to devs as hardware-proof.

### 7.6 Certificate lifecycle
Issue (after approval + payment + CSR) → renew at license renewal (30-day grace) → **revoke** on ban, ID problem, malware finding, chargeback loss or owner decision. Revocation is effective within the **status ticket TTL** (default 6 h **[PROPOSAL]**): the launcher refreshes tickets whenever online and **refuses to *start* an app whose cert/build is revoked**, and offers to remove it. Offline grace: 7 days **[PROPOSAL]**, after which apps from any cert with an expired ticket ask the user to reconnect (paid-license apps only; free apps keep running).

### 7.7 Revocation and kill switch (idea)
Per-cert, per-build, per-app and "global stop-the-world for build X". Because tickets are short-lived and signed, we do **not** need a heavy online check per launch. Revoking a team that shipped malware also flags the app in every installed launcher within hours.

### 7.8 What the launcher needs (summary)
Apple Developer Program membership (Josh) for signing/notarizing the launcher and (optionally) later our own first-party apps · hardened-runtime entitlements limited to network client + keychain access groups · a pinned root key · an update channel for the launcher itself (Sparkle-style or our own, signed with a separate Ed25519 update key) · no auto-installed privileged helper except the optional notification service (§10.5), installed through SMAppService with user consent.

---

## 8. The `.rarxai` package format and manifest

### 8.1 Goals
One file that is **signed, verifiable offline, streamable, delta-friendly** and safe to parse. It carries a standard macOS app (or a web/HTML app, or a bundled-runtime app in any listed language) plus a manifest that declares everything the launcher and the store need to know.

### 8.2 Container (custom, not ZIP)
ZIP parsers disagree with each other (duplicate entries, overlapping records, path tricks), which is a known source of signature bypasses. `.rarxai` is a small purpose-built container with a strict parser that has fuzz tests and refuses anything unexpected.

```
offset 0   : magic "RARXAI\0\1"   (8 bytes; last two = format major/minor)
           : header (fixed 64 bytes): flags, manifestLen, treeLen, payloadLen, sigLen, reserved=0
           : manifest   — canonical JSON (RFC 8785), UTF-8, ≤ 256 KiB
           : chunk tree — SHA-256 Merkle tree over 1 MiB chunks of the payload (same chunking as RedX packs)
           : payload    — one deterministic archive of the bundle (tar-like), zstd-compressed per 1 MiB chunk
           : signature block — COSE_Sign1 over SHA-256(manifest) ‖ merkleRoot ‖ payloadLen;
                               certificate chain (dev cert, RA Developer CA); optional notarization ticket
```
* **Chunking = RedX pack chunking.** The store stores a build as chunks in a `.red-xai-pack`, so identical chunks across versions are stored once, and **updates download only changed chunks** (a delta for free). Ranged download resumes with HTTP `Range`.
* **Review receipt (separate, not inside the file):** after approval RA signs `(appId, version, build, payloadRoot, services, channel, reviewedAt)`. The launcher requires **both** the developer signature and a valid receipt for that exact root. Anything signed by a dev but not approved (or modified after approval) doesn't run, except in an explicit *tester* channel (§13.4).
* **Parser rules:** no absolute paths, no `..`, no duplicate normalized paths, no symlink leaving the bundle (each link is resolved through any other links in the archive, as macOS frameworks need, e.g. `Foo.framework/Foo -> Versions/Current/Foo` with `Versions/Current -> A`; every step must stay inside, at most 40 hops, no loops; nothing is ever written through a link), no hardlinks, no device files, no setuid/setgid, no files over the per-file limit, bounded file count and decompressed size ratio (zip-bomb guard), Unicode-normalized names, case-insensitive-collision check (APFS). No `.kext`, no `.pkg` inside (installer scripts are arbitrary code with root).
* **Size [PROPOSAL]:** 4 GiB max (RedX default upload limit is 1 GiB and is configurable); larger needs owner exception.

### 8.3 Manifest (illustrative)
```json
{
  "format": 1,
  "appId": "com.acme.stardrift",
  "name": "Stardrift",
  "version": "1.4.2",
  "build": 57,
  "channel": "production",
  "team": "tm_01H...",
  "platforms": [{ "os": "macos", "arch": ["arm64", "x86_64"], "minOS": "13.0" }],
  "entry": { "type": "app-bundle", "path": "Payload/Stardrift.app", "bundleId": "com.acme.stardrift" },
  "runtime": { "kind": "native", "languages": ["swift", "c++"], "bundled": true },
  "hardware": { "minRamMB": 8192, "minDiskMB": 2500, "gpu": "metal", "neuralEngine": false, "source": "guessed" },
  "services": [
    { "id": "launcher.settings", "v": 1 },
    { "id": "launcher.window",   "v": 1 },
    { "id": "analytics",         "v": 1, "reason": "crash-free rate and session length" },
    { "id": "coreplayers",       "v": 1 }
  ],
  "network": { "declaredHosts": ["api.stardrift.example"] },
  "privacy": { "tcc": ["microphone"], "dataCollected": ["gameplay-events"], "policyUrl": "https://stardrift.example/privacy" },
  "age": { "rating": "13+", "contentFlags": [] },
  "launcher": {
    "splash": { "mode": "default" },
    "style":  { "default": "poison", "userPick": true },
    "profilePicture": true,
    "settings": [{ "id": "quality", "type": "select", "label": "Graphics", "options": ["low","med","high"], "default": "med" }]
  },
  "update": { "sources": [{ "kind": "redx" }, { "kind": "github", "repo": "acme/stardrift" }], "minLauncher": "1.0.0" },
  "integrity": { "payloadRoot": "sha256:…", "payloadBytes": 912345678, "fileCount": 4123 },
  "sbom": "sha256:…",
  "signer": { "certFingerprint": "sha256:…", "tool": "quicklaunch/0.3.0" },
  "createdAt": "2026-10-18T15:00:00Z"
}
```
* Unknown top-level keys are rejected (a typo must not widen access), the same philosophy as RedX's `.red-xai-sec` parser.
* `hardware.source` ∈ `declared | guessed | measured` (§11.4).
* `services` is the **request**. The effective set at runtime is the intersection with what the team has unlocked and what review approved (§9.5).
* `age.rating`: `everyone | 13+ | 18+`; any `contentFlags` (gambling, adult, hookup, ai-unfiltered, user-generated) force `18+` and a stricter review.

### 8.4 Inputs Quick Launch accepts
A built `.app` bundle (folder or zipped), a read-only mounted `.dmg` (contents extracted; the dmg itself is not shipped), or a web/HTML project folder (packaged with the Rotten Apple web runtime). Not accepted at v1: `.pkg` installers, scripts-only bundles, kernel extensions, privileged helper installers, anything requiring `sudo` at install.

### 8.5 Verification at install (launcher)
1. Strict container parse. 2. Signature chain to pinned root, certificate not expired and not in the status ticket's revocation list. 3. Manifest signature + review receipt for `payloadRoot`. 4. Per-chunk SHA-256 while streaming. 5. Extract into a staging directory with the parser rules. 6. Check Mach-O architecture vs this Mac, min OS, hardware requirements (warn or block). 7. Ad-hoc signature present and valid (`codesign --verify`). 8. Move into place atomically. 9. Write an install record (and uninstall list).

### 8.6 Languages and "mixes" (R35)
`.rarxai` is language-agnostic: it ships **a macOS app bundle**. Support differs in practice:

| Language/stack | How it ships | Difficulty / note |
|---|---|---|
| Swift/Obj-C, C++, C# (.NET, MAUI, Avalonia, Unity), Rust, Go | Native `.app` | Easy |
| JS/Node | Electron/Tauri/Node-based `.app`, or the RA web runtime (WKWebView) | Easy–medium; bundled Node must be pinned |
| HTML/CSS | RA web runtime (a signed shell that loads the app's own files only) | Easy; runtime is reviewed once |
| Python | PyInstaller/py2app/Briefcase bundle | Medium; the bundle must include the interpreter |
| Java | `jpackage` app with embedded JRE | Medium; big |
| Ruby/Rails | Bundled Ruby + Rails server in an `.app` shell, or Rails as a hosted backend with a thin client | **[UNREALISTIC → SUGGESTION]** a full Rails stack as a desktop download is heavy and slow to start; recommend "thin client + hosted backend" or Tebako/Traveling-Ruby packaging, treated as advanced |
| Mixed | Any combination inside one bundle | The scanner must understand all of them (§13) |

Rule: **an app may not require anything not in the bundle** (no "install Python/Java first"). The launcher does not install runtimes system-wide. (A later feature could provide shared, store-managed runtime packs.)

---

## 9. Services, unlock levels and enforcement

### 9.1 Service catalog
Services are Rotten Apple capabilities an app can use, each **opt-in** and declared in the manifest. Risk classes drive when a team may use them.

| Service id | What the app gets | Risk class | Unlock level |
|---|---|---|---|
| `launcher.settings` | Settings management (dev-defined sections, values stored per user/app, change events) | Low | L1 |
| `launcher.window` | Exit / minimize / fullscreen **signals**: launcher buttons fire an event to the app; app acknowledges | Low | L1 |
| `store.listing` | Fetch own store-listing data dynamically (title, description, version, release notes, rating summary, promo text, entitlement state) | Low | L1 |
| `data.redx` | The app's own RedX workspace through the launcher (`data.info/get/put/delete/query`); the launcher holds the key, the app never sees it. Declared together with the manifest `data` block (docs/CONNECT.md) | Low | L1 |
| `crash` | Crash report API: upload crash/exception reports (symbolication with uploaded dSYMs) | Low | L1 |
| `notifications` | Local/remote notifications. **Must be installed via the notification service** (§10.5) | Medium | L2 |
| `analytics` | Event/session analytics (§18) | Medium | L2 |
| `updates` | Update channel info, "update available" prompts, staged rollout, delta updates | Medium | L2 |
| `license` | Entitlement check (did this user buy it, subscription discount tier, offline grace) | Medium | L2 |
| `coreplayers` | Game profile, achievements, leaderboards, friends, cloud-save slot (§9.7) | Medium | L2 |
| `remoteconfig` *(suggested)* | Feature flags/config values, owner-visible in Dev page | Medium | L2 |
| `cloudsave` *(suggested)* | Per-user save data in RedX pack or GenDragoon storage | Medium | L2 |
| `data.storage` | Bind a storage provider (Gendragoon or the developer's own) for the app's files, declared in the manifest `data.storage` block. An ordinary app declares it behind its RedX workspace (`data.database.kind redx`). A **storage provider package** (Gendragoon), which declares a `links` entry with `cap: storage, role: provides`, may declare `data.storage` with `data.database.kind none`: it is the storage and needs no RedX itself (`ql pack --storage … --link <app>:storage:provides`). The binding itself is **not built yet** (`data.storageBind` answers "not available") | Medium | L2 |
| `corepay` | In-app purchases, subscriptions, tips via **core pay** (§14.3) | High | L3 |
| `profile.read` | Read user's display name/avatar/age-verified flag (never legal name, email, or DOB) | High | L3 |
| `background` | Background agent / login item through the launcher's service | High | L3 |
| `music.api` | Use Rotten Apple Music playback/catalog APIs in the app | High | L3 |
| `ai.gateway` *(suggested)* | Call AI models through a store-metered gateway (cost + safety rules) | High | L3 |
| `ads` *(suggested)* | Show store ads inside the app and share revenue | High | L3 |
| `realmoney` | Real-money gambling/gaming flows (geo-gated, licensing proof) | Restricted | L4 (manual) |
| `ai.unfiltered` | Apps that ship unfiltered generative AI features | Restricted | L4 (manual) |
| `hookup.data` | Apps that handle matching/location of users | Restricted | L4 (manual) |

### 9.2 Unlock levels (R21) — [PROPOSAL]
Josh: "services unlock progressively, risky ones after some apps, analytics and time as a dev".

| Level | Name | Requirement | Services |
|---|---|---|---|
| L0 | Applicant | Account only | none (can browse, can't upload) |
| L1 | Starter | Verified, licensed, certificate issued, Mac registered | Low-risk services |
| L2 | Established | ≥ 1 app approved **and** ≥ 30 days as a dev **and** no open policy strikes **and** the first app's analytics show a crash-free session rate ≥ 98% | Medium services |
| L3 | Trusted | ≥ 3 approved apps **and** ≥ 90 days **and** ≥ 1,000 installs across apps **and** no strikes in 180 days **and** payout (tax/KYC) setup completed for `corepay` | High services |
| L4 | Restricted-by-approval | Manual admin approval per service with documents (license for gambling, safety attestation for unfiltered AI) | Restricted services |

Numbers are proposals; owner edits them in the owner console. An admin can fast-track (A, approvals) and the owner can demote on a strike. Downgrade disables the service immediately in the next entitlement ticket.

### 9.3 The key reflects what is unlocked (R22)
Each API key record stores `services` (what **this key** may use, subset of the team's unlocked set). `GET /v1/context` with the key returns `{team, store, project, level, services, limits, flags}`. **Quick Launch calls this on start and on every upload.** It greys out services the dev may not use, rewrites the manifest builder, and tells the packaging tool "this dev can use `analytics` now". When the owner/admin/automatic rules unlock a service, ra-core updates the team's unlocked set; the next `context` call and the next entitlement ticket include it. No new key is required.

### 9.4 Entitlement tickets
A short-lived (default 6 h) signed ticket (COSE, signed by the RA Developer CA's ticket key): `{team, seatIds, level, services[], revoked[], issuedAt, expiresAt}`. Tickets are what the launcher and services check. Offline apps carry the last ticket and honor its expiry (§7.6).

### 9.5 Enforcement: what is possible (R24)
**[UNREALISTIC → SUGGESTION]** "Builds can't touch a service they didn't include" cannot be guaranteed **inside** arbitrary native code (an app can open any socket). It **can** be guaranteed for *Rotten Apple's own services*, by checking at every layer where we control the other end:

| Layer | Check |
|---|---|
| 1. Build time (Quick Launch) | Static scan of the bundle for RA SDK modules, service endpoint strings and IPC method names; every service found must be in `manifest.services`. Missing declarations block packaging; extra declarations produce a warning |
| 2. Upload (ra-core) | `manifest.services ⊆ team.unlocked ∩ key.services` or rejected. Signature must match the registered cert; manifest signed |
| 3. Review | Scanner re-derives the used-services set (static + sandbox run) and compares |
| 4. Receipt | The review receipt lists the **approved service set**; later changes require resubmission |
| 5. Install/launch | Launcher issues a **per-launch app token** bound to `(appId, installId, payloadRoot, services)`; the launcher's IPC and every RA service endpoint reject calls outside that set |
| 6. Runtime monitoring | Calls to undeclared services (even if they fail) are logged; a threshold → automatic hold on the app and an admin alert |

Limits to state plainly: an app can still talk to third parties; a malicious app could try to forge calls but it has no token for undeclared services; tokens are per launch and expire. A dev who ships code that downloads new code after review defeats review — policy bans it and §13 includes drift detection (hash drift of installed files, network behaviors in sandbox).

### 9.6 Amendments
A build may declare a service the team hasn't unlocked yet: upload is accepted but the service is marked `pending` and **does nothing** until unlocked (no rebuild needed). A service *not declared* needs a new build and a new review.

### 9.7 Core Players (R25)
A cross-app **game profile**, like Game Center.
* **Who gets it:** apps whose genre is *Games* get it **offered by default** in Quick Launch (the dev can opt out); any other app can opt in (`coreplayers` in the manifest).
* **Features (v1):** player ID + handle + avatar (separate from account identity), friends, achievements, leaderboards (global + friends), cloud-save slots, presence ("playing X"), invites. Later: matchmaking/lobbies, voice.
* **Privacy:** a player can hide presence, restrict friend requests, delete the profile; handles are moderated; no real name is shown; children aren't in scope (store is 18+).
* **Data:** `coreplayers.red-xai.db` (profiles, friends, achievements), `leaderboards.red-xai-db-qs-ls` (hot sorted sets: RedX indexes have no sort, so top-N is maintained by a script/rule into a bounded list), `presence.red-xai-db-qs` (TTL `(~60)` heartbeat keys: a sliding TTL gives presence for free).

---

## 10. The Rotten Apple launcher

### 10.1 Shape and responsibilities
One native macOS app (Swift/AppKit/SwiftUI; Windows version later) that is the **store client, library, installer and runtime service host**:
* Browse/search/buy/install/update/uninstall without Terminal.
* Verify and install `.rarxai` (§8.5), keep install records, manage updates (§11.9).
* Launch apps through LaunchServices; play the splash (§10.2) first; host the launcher service API for apps (§10.6).
* Sign-in (account, 2FA), age gate, entitlement tickets, subscriptions, Music (§16), Core Players.
* Self-update (separate update key). Notarized and signed (§7.3).

### 10.2 Splash (R27, R28)
**Sequence (≈3.2 s, see Appendix B for storyboard):** two scythes sweep in and cross, forming a red **X** with an impact flash → the X settles to the left → an **R** falls from nowhere → the remaining letters fall in with a stagger and a bounce → the wordmark **Red-XAI** holds (the crossed scythes are the "X") → fade → the app starts.
* **Style:** anime-inspired, hand-drawn look: smear frames on the swing, speed lines, brush texture, red glow. Black/brown background with purple edge light to match the brand.
* **Tech:** vector animation (Rive or Lottie) for crispness and small size, with an optional pre-rendered HEVC-with-alpha fallback. Skippable for accessibility: **Reduce Motion** replaces it with a 0.6 s static fade.
* **Rule (Josh, 2026-10):** the launcher **always** plays the Rotten Apple splash before opening an app, unless the app's developer team holds the **Mega license** ($100/yr), which may replace it with a custom splash or skip it. Enforced from the entitlement, not the manifest: (1) the store refuses an upload whose manifest asks for `custom`/`skip` unless the team holds Mega (403 `mega_required`); (2) the signed status ticket lists the live apps whose team holds Mega now (`megaApps`), and the launcher reads Mega only from a fresh or in-grace ticket signed by the pinned store key, so a lapsed license drops off the next ticket and the default splash is back. A user's own setting can only **shorten** the splash, never remove it.
* **Who sees what:** Regular license: the default splash plays at each app launch (**[PROPOSAL]** ≤ 3.2 s; shorter after the first launch of that app in a day). **Mega license:** may **skip** it or provide a **custom splash** (Rive/Lottie/video, ≤ 5 s, ≤ 15 MB, reviewed; no flashing > 3 Hz; must pass the same malware/content review). Custom splash is part of the manifest (`launcher.splash.mode = default | custom | skip`) and enforced by the launcher *and* the license in the status ticket (a lapsed Mega license reverts to default).
* **[RISK]** An unskippable splash on every launch annoys users; the "shorter after first launch" tweak and a global "I know, skip" setting for *users* (not devs) are low-cost fixes. Decision D8.

### 10.3 Window design (R29)
The signature element is a **left rail built into the window's silhouette**: the close control sits in the top-left, not as a floating button but as the *corner of the window*, shaped like the pommel of a scythe blade; below it, stacked vertically, **minimize**, then **maximize/fullscreen**, then **settings**. The rail's outline flows into the window frame (a notched, curved corner), so the corner reads as one carved shape.
* **Implementation (AppKit):** borderless `NSWindow` with full-size content view; a `CAShapeLayer` mask draws the silhouette; rail buttons are real accessible controls; the content area has a poison-purple edge light and a subtle "rot spot" noise texture (brown) at low opacity.
* **Keep the Mac behaviors people rely on:** drag region, edge resize, ⌘W, ⌘M, ⌃⌘F full screen, Mission Control/Stage Manager, window snapping/tiling, VoiceOver labels and focus order, ≥ 28 pt hit targets, high-contrast mode.
* **Which windows?** The launcher's own windows (store, library, settings, splash) always use this design. **Native apps keep their own windows** (we don't restyle other apps' windows; injecting into them is what malware does). Apps built on the **Rotten Apple web runtime** (HTML/CSS/JS) run inside launcher-owned windows with the full chrome.
* **Companion rail [IDEA, optional]:** a slim borderless panel docked next to a native app's window so the same Close/Minimize/Fullscreen/Settings controls can message the app (`window.*` signals) without touching its window. Needs testing; may need permissions (window-position reading), so keep it opt-in.
* **Fullscreen/min/exit "endpoints that fire a signal when clicked"** (R32): pressing a rail button sends a `window.exitRequested | minimizeRequested | fullscreenRequested` event to the app (if it opted into `launcher.window`) and waits for the ack; no ack within 5 s → the launcher offers Force Quit/Minimize anyway.

### 10.4 Settings and styles (R30, R31)
[ASSUMPTION] about the intent: *the dev chooses the launcher UI style for the app; if the dev enables user choice (and a default), users can change the style in Settings; otherwise that control is greyed out.*

* **Fixed basic settings (cannot be removed by devs):** Appearance (System/Dark/Light), Accessibility (reduce motion, large text), Privacy & analytics consent (§18), Account & profile, Updates, Storage & uninstall, Parental/age info (read-only), About & licenses, Report a problem.
* **Dev-defined settings:** a JSON schema in the manifest renders as native controls (toggle, select, slider, text, button, section). Devs can **add or remove their own buttons and functionality** here; each control maps to `settings.get/set/onChange` and can trigger an app signal.
* **Built-in UI styles (all unique, all on-brand) [PROPOSAL]:** *Poison* (purple/black), *Core* (red/black), *Rot* (brown/ochre with purple accents), *Bruise* (purple/brown), *Spore* (light theme with muted purple and red accents). A dev picks the default per app; the launcher's own chrome follows it.
* **User picture:** if the dev turns on `profilePicture`, a user avatar appears in the rail/header; the user picks it in Settings. Otherwise the slot isn't shown.

### 10.5 Build services (opt-in, R32/R33)
Each one is a manifest entry (§9.1) the dev must include explicitly.

| Service | Detail |
|---|---|
| **Settings management** | Dev schema → native UI; values stored per user+app; events to the app |
| **Exit/minimize/fullscreen endpoints** | Signals + ack, as in §10.3 |
| **Analytics** | The reason we have our own launcher. SDK + launcher-collected session data. Full list and privacy treatment in §18 |
| **Crash report API** | App can submit reports; the launcher also detects abnormal exits and, **with user consent**, attaches system crash logs for that process; dSYM upload for symbolication; grouped by signature in the Dev page |
| **Notifications** | Delivered **via the Rotten Apple Notification Service**, a small background helper installed by the launcher (with user approval through the macOS login-items mechanism). It holds a WebSocket to RedX (works without Apple's push service) and posts local notifications on behalf of apps that declared `notifications`. Apple Push Notification service integration is possible later, but it needs an Apple developer account and the launcher as the registered app |
| **Store listing data** | Dynamic fetch of the app's own listing (so an app can show "what's new", ratings, promo, discount tier) |
| **License/entitlement** *(suggested)* | Did this user buy it? subscription discount tier, offline grace |
| **Updates** *(suggested)* | "Update available", release notes, staged rollout state, "update on quit" |
| **Cloud save** *(suggested)* | Slots stored in the user's RedX pack/GenDragoon space |
| **Remote config / feature flags** *(suggested)* | Dev flips features without a rebuild |
| **Feedback/ratings prompt** *(suggested)* | Rate-limited, store-owned prompt; no dark patterns |
| **Deep links** *(suggested)* | `rottenapple://app/<id>/…` into the app; share links |
| **Core Players** | §9.7 |
| **Core pay** | IAP/subscriptions (§14.3) |
| **Age/content flag** *(suggested)* | Lets an app know the user is age-verified and which content classes are allowed |
| **Locale/accessibility prefs** *(suggested)* | Language, reduced motion, text size |
| **Diagnostics upload** *(suggested)* | User-triggered log bundle, redacted |

### 10.6 Launcher service API (what an app sees)
* **Transport:** a Unix-domain socket in the app's private run directory, path in `RA_LAUNCHER_SOCK`; a **per-launch token** in `RA_LAUNCH_TOKEN`. The launcher verifies the peer PID/audit token matches the process it started. JSON-RPC 2.0 with `ra.hello` version negotiation.
* **Methods (v1):** `ra.hello`, `settings.schema|get|set|list`, `settings.onChange` (event), `window.claim|ack`, events `window.exitRequested|minimizeRequested|fullscreenRequested`, `analytics.event|screen|setUserProperty|flush`, `crash.report|breadcrumb`, `notifications.request|schedule|cancel`, `listing.get`, `license.check`, `updates.status`, `coreplayers.*`, `pay.purchase|restore`, `config.get`, `locale.get`.
* **Libraries:** C++ (header + small runtime), C# (.NET), Python, JS, Node, plus Java and Ruby proposed. All generated from one machine-readable spec (OpenRPC) with a conformance test suite. They are libraries, not "SDK frameworks" an app must adopt wholesale.
* **Security:** every method checks the app token's service set; arguments size-limited; rate-limited; no way to read other apps' data; a local-only socket (no TCP).

---

## 11. Quick Launch (the developer uploader)

### 11.1 What it is
Quick Launch (QL) is Josh's existing project grown into the **required** tool for packaging, checking, signing and uploading builds. It remains the place for the dashboard, multi-store tracking and AI listing tools already built, and gains a **local engine** (CLI + desktop app) that does what a browser cannot: OS-level file inspection, Secure Enclave keys, Keychain access, signing.

* **Architecture:** `quicklaunch` core engine in **Go** (single static binary on macOS/Windows/Linux; shares code and test style with RedX) exposed as a CLI and as a local service; the existing React UI is retained as the front end inside a Wails/Tauri shell on macOS and Windows (replacing today's "Chrome `--app=` wrapper"). A Swift helper does Secure Enclave and Keychain operations on macOS.
* **Required for uploads:** ra-core only accepts uploads carrying a QL-produced, device-signed envelope (§7.5). That is a speed bump for casual bypass, not a security boundary on its own: the real boundary is the server-side checks.

### 11.2 Dev page (R19) — the "extra page" for dev-permission users
Overview (level, unlocked services, upcoming unlocks and what's missing) · Team and seats (change counter, weekly-limit countdown) · Certificates and registered Macs · API keys and profile tokens · Projects/apps · Builds (versions, scan results, review status, resubmission counter "n of 6 free") · Tester community · Analytics (aggregated, §18) · Crash reports · Listing editor (Quick Post) · Ads (buy/manage) · Billing and license · Payouts · Policy strikes · Docs/SDKs. Simpler than Apple's: one page, one team concept.

### 11.3 Upload pipeline (R59)
```
Select build → OS-level type check → build inspection → service check against key context
   → hardware requirements (declared or "Guess") → package .rarxai → sign with dev key (Secure Enclave)
   → device-registered check → upload chunks to RedX pack (resumable, hashed)
   → server scans/queues → status in Dev page
```
**OS-level file-type check (R59: "down to the OS level").** Not just the extension: magic bytes and structure (Mach-O headers / fat headers parsed directly, `Info.plist` validity, bundle layout, `lipo -archs`, `codesign -dv`/`--verify`, UTI via `mdls`/Uniform Type Identifiers, `file`), reject mislabeled files (a script renamed `.app`, a `.exe` in a mac package), reject setuid, `.kext`, `.pkg`. On Windows (future) the equivalent is PE header checks.

### 11.4 Hardware requirements and the Guess button (R20)
Devs can type minimum requirements or press **Guess**. Guess runs on the *uploaded build*:
* **Static:** Mach-O `LC_BUILD_VERSION`/`minos` → minimum macOS; fat header → CPU architectures (Apple-silicon only if no x86_64 slice); `Info.plist` `LSMinimumSystemVersion`, `LSRequiresNativeExecution`; linked frameworks (Metal/MetalKit → GPU required; CoreML/ANE hints; AVFoundation; ARKit not on Mac) ; bundle size and bundled runtime → disk estimate; entitlement hints.
* **Measured (optional, Phase 5):** the review sandbox VM runs the app for 60–120 s on reference Macs and records peak resident memory, CPU, launch time → RAM recommendation. Labeled `measured`.
* **Output** always carries the `source` (`declared | guessed | measured`) so the listing page says "Estimated". Static guessing of RAM is approximate; the UI says so.
* The launcher warns (or blocks, dev's choice per field) when a Mac doesn't meet requirements.

### 11.5 One API key supplies everything (R60)
`quicklaunch login --key <ra_sk_…>` (key from env/Keychain, never typed into URLs). With only that key QL loads: team, store, project list, unlocked services, upload target, listing defaults, Quick Post tier, rate limits. It can **generate** listing text/screenshots (Quick Post) or **accept** a dev's own listing (Markdown/JSON) and validate it (length limits, required fields, rating/flags, prohibited claims).

### 11.6 "Upload to other stores too" (R60) and credentials
The existing store catalog (~25 stores) and Google Play publisher are the seed. Connectors are added per store (Mac App Store via Apple's own tooling, Microsoft Store, Steam, itch.io, etc.), each in its own module.
* **Credentials never leave the dev's machine:** stored in the **macOS Keychain** (or Windows Credential Manager), not in a server vault, not in RedX. The existing `ApiKeyVault` entity (plain-text values) is **retired**.
* Per-store accounts, fees and review rules are the dev's responsibility; QL prepares and uploads, it doesn't pay or sign up on the dev's behalf.
* Each connector is optional, tested against that store's sandbox/test track where one exists, and labeled "community" until verified.

### 11.7 Quick Post (listing/screenshots), Silver and Gold (R57)
Builds on `generateListing`/`generateScreenshot`. **Free:** manual listing + templates. **Silver ($20/mo):** AI-written title, subtitle, description, keywords, what's new, translations; **screenshots for several device types**. **Gold ($30/mo):** everything in Silver **plus videos** (app preview clips).
* **[RISK → SUGGESTION]** "AI screenshots of the actual app" must be **real**. Pipeline: QL runs the build in the capture sandbox (VM), drives a short scripted tour (or the dev's recorded steps), captures **real** frames, then AI does framing, device mockups, captions, localization, backgrounds, and *labels any AI-composed art*. Pure AI-invented UI screenshots mislead buyers, get apps rejected on other stores, and are a consumer-protection issue.
* Model costs: usage-metered; the $20/$30 price must cover model cost per generation (see §21, D10). Provider keys come from the dev's own vault entries or the store's gateway, never hard-coded.
* Quick Post stays inside QL; the master bundle includes it (§14.6).

### 11.8 Installing RedX and QL "by command" and setup order (R64)
Josh: "send command to download Red-XAI host or DB… get Quick Launch fully set up and our DB and host first".
* **Order:** (1) RedX host + DB, (2) Quick Launch, (3) its first API key, (4) the rest of the store backend.
* **Proposed single bootstrap:** `ra-setup` (downloads, verifies and installs `redxd`, `redx` and `quicklaunch`, then creates the first admin key once, offline, like RedX's installer does today).
* **Command shapes [PROPOSAL; not published]:** `brew install <tap>/redx` and a notarized `.pkg`; and for Linux/Pi `curl -fsSL <your-domain>/install.sh | sh` where the script only downloads a **signed manifest** and verifies the SHA-256 and a detached signature before installing (never executes unverified content). Binaries are checksummed and signed.
* **Needs from Josh before this can work for other people:** a domain, hosting for the artifacts, and, optionally, an Apple Developer ID for macOS notarization of the launcher (D2). Locally it is testable today from `dist/` (RedX's installers already work from a local build directory).
* The RedX installer already prints the first admin key once; keep that, and add the QL first-run that stores keys in Keychain.

### 11.9 Updates (R61)
Update sources per app: **RedX host** (the store's own pack) or **GitHub releases** or **both** (the dev chooses; users may also choose in settings "update source").
* **GitHub is a transport only.** The release asset must be a signed `.rarxai` whose `payloadRoot` equals a build that ra-core has **already reviewed and approved**; ra-core publishes the approved hash list to the launcher in the update feed. A GitHub-only release that isn't approved is shown as "pending review", not installed.
* **Delta updates** via the 1 MiB chunk Merkle tree (download changed chunks only).
* **Staged rollout:** 1% → 10% → 100% with automatic halt on crash-rate spike (needs the `crash` service).
* **Launcher updates itself** with a separate key; apps are never updated silently without the user's per-app setting (default: automatic for patch releases, ask for major).
* "red-can host" in the brief is treated as the **RedX host** [ASSUMPTION, D12].

### 11.10 Migration plan from the existing repo (summary; ROADMAP P1)
1. Freeze the Base44 version as the *baseline* (tag it).
2. Introduce a `dataClient` seam (today `src/api/base44Client.js`) with the same method surface; implement a **RedX adapter** for `App`, `Submission`, `User`; stop using `ApiKeyVault` (replace by Keychain).
3. Move functions one by one to ra-core/QL engine; keep AI listing functions with provider keys from user's env/Keychain.
4. Replace the hosted-URL wrapper download with the real signed QL app.
5. Remove Base44 as a runtime dependency only when parity tests pass.

### 11.11 CLI (illustrative)
`quicklaunch login | whoami | context | check <path> | guess <path> | pack <path> | sign | upload | status | listing generate|validate | stores list|push | keys list|create | doctor`

---

## 12. API keys, tokens, 2FA and AI connections

### 12.1 Credential types

| Credential | Looks like | Who/what | Scope | Lifetime |
|---|---|---|---|---|
| **RA API key** (R21, R23) | `ra_sk_live_…` / `ra_sk_test_…` | Quick Launch, build tooling, CI, servers | one **team and store**, optionally one **project**; subset of unlocked services; environment | optional expiry; rotate with grace; revoke |
| **CI token** (idea) | `ra_ci_…` | Upload-only automation | one team; IP-pinned | short (≤ 90 d) |
| **Profile access token** (R45) | `ra_pat_…` | A person (or an AI acting for them) | **full owner access to one whole app** (store, QL, RedX DB console, RedX host console, each with its own token) | chosen date or "never" |
| **Launch token** | opaque | A running app instance | the app's service set | per launch |
| **RedX key** | `rx_live_…` | Infrastructure / direct DB paths | scope read/write/admin + db + path prefix | as RedX |

* **Properties (borrowed from RedX's key store):** random 32 bytes, shown once, stored only as a salted **argon2id** hash, 8-char non-secret lookup id, constant-time compare, per-key rate limits, last-used, IP allow-list, audit record, brute-force throttle (20 failures/min/IP), instant revoke.
* **"One key handles everything for that key's team and store"** (R23): the key encodes the scope; no separate IDs have to be passed. Different projects → different keys; a dev can mint more than one.

### 12.2 Generating keys
Dev page (or QL) → *New key* → name, team (fixed), store, project, services (default = all unlocked, can narrow), environment, expiry, IP allow-list → **2FA step-up** → key shown once. **Keys created before 2FA enrollment are inert** and return `403 2fa_required` until the owner of the account has finished enrollment (R44).

### 12.3 Two-factor authentication (R44)
* **Methods:** authenticator app (TOTP, RFC 6238), **SMS code**, or **both**. If both are enabled, the user is prompted **one after the other** (TOTP then SMS), as asked. **Passkeys (WebAuthn)** offered as the preferred third option **[idea]**.
* **Required** before any API key or profile token can be used, and for owner/admin accounts always (without SMS-only).
* **SMS cautions [RISK]:** SIM-swap attacks, SMS-pumping fraud (abused to rack up charges), per-message cost, number recycling, delivery gaps abroad; mitigate with per-number and per-IP rate limits, no SMS to VoIP/premium ranges, cooldowns, and never SMS as the *sole* factor for owner/admin/payout changes. Requires an SMS provider account (not created now).
* **Recovery:** 10 one-time recovery codes at enrollment (stored hashed). Slow identity-based recovery (§6.4, D7).
* **Step-up** (fresh 2FA within 5 minutes) for: creating keys/tokens, changing payout details, changing 2FA, seat changes, deleting things.
* **Per-app (R44 "for each app"):** one **Rotten Apple identity** (OIDC) with 2FA that the store, QL and the web consoles honor (so users don't enroll four times). **Self-hosted RedX host/DB consoles** have their own local TOTP for admin keys because a host may be offline from our identity service; the owner can choose "federated" or "local only".

### 12.4 Profile access tokens (R45)
* Different from API keys: they represent **a person's authority**, are for *interactive/AI delegation*, and carry **permissions chosen at creation** (checklist per app area: read-only, listings, builds, moderation (admins only), billing view, etc.) plus **expiry date or never**.
* "Full owner access" means everything the user can do in that app **except** actions that always need a fresh interactive 2FA step: changing 2FA/recovery, payout destination, deleting the account, minting other profile tokens, buying (amounts above a cap). This prevents a leaked token from taking over the account.
* **"Never expires" [RISK]:** allowed (as Josh wants) behind a typed confirmation, with a recommended maximum of 1 year, auto-expiry after 90 days **unused**, and a visible "dangerous token" badge. A leaked never-expiring owner-level token is the worst-case credential.
* Created only after 2FA; listed with last-used time/IP; revocable instantly; each use audited with `actor=profile-token:<id>`.

### 12.5 AI connections: MCP and plugins (R46, R63)
* Each app (RedX host, RedX DB, Quick Launch, the store/dev portal) exposes an **MCP server** (stdio for local tools; streamable HTTP with OAuth or a profile token for remote). A plugin manifest (for ChatGPT/other clients) wraps the same API.
* **Tool examples:** *Store:* search apps, list my builds, check review status, draft a listing, list ad campaigns. *QL:* check/guess/pack/upload. *RedX:* get/set/BoxQL query (key-scoped). *Admin* tools only exist for admin tokens.
* **Safety [RISK]:** an AI given a full-access token can be tricked by text in a listing, review, or file ("prompt injection"). Defaults: read-only; write tools need explicit permissions; destructive/financial tools return a **confirmation token** the human must approve in the app; tool output from user-generated content is marked untrusted and truncated; rate-limited; actions logged with `actor=ai:<client>`.
* The existing Quick Launch "ChatGPT/Grok connection hub" and cross-project bridge are the starting UI; they move to scoped tokens (no shared master token).

### 12.6 Libraries (R63)

| Language | RedX client | Store/Dev API client | Launcher service client | Status |
|---|---|---|---|---|
| JavaScript / Node | exists (`sdk/js`, dependency-free, tested) | to build | to build | RedX done |
| Python | exists (`sdk/python`) | to build | to build | RedX done |
| C# (.NET 8) | to build | to build | to build | — |
| C++ | to build (C++17, libcurl-optional) | to build | to build | — |
| Java, Ruby | proposed | proposed | proposed | — |

All generated from one OpenAPI (HTTP) + one OpenRPC (launcher IPC) spec, with shared conformance tests against a local `redxd` and a local ra-core. Not published until Josh approves.

---

## 13. Review pipeline

### 13.1 States
`draft → uploaded → scanning → {auto-rejected | needs-human | tester-track} → in-review → {approved | changes-requested | rejected} → listed → (rescan, takedown, revoked)`.
Every transition is a record with actor, time, reason; resubmissions link to the previous attempt and increment a counter.

### 13.2 Automated scanning: multiple independent ways (R37)
Run on **every** upload, *before* any human or any tester sees the build. A finding of severity *high* stops the pipeline. Realistic tools (all runnable locally except where marked):

| # | Stage | Realistic tooling | Catches | Does **not** catch |
|---|---|---|---|---|
| 1 | **Container and structure** | Our strict `.rarxai` parser; bundle layout rules; symlink/path/size/ratio checks; `codesign --verify`, `lipo`, `otool`, `plutil` (on a macOS runner) | Malformed or tricky packages, hidden files, mislabeled binaries, bad signatures, forbidden items (kext, pkg, setuid) | Anything well-formed |
| 2 | **Signature/antivirus** | **ClamAV** (open source) with official + community signature sets | Known malware families | New or custom malware (signature-based) |
| 3 | **Rule-based static analysis** | **YARA** rules (public macOS malware rule sets plus our own), string/entropy checks, packer detectors (e.g. Detect It Easy-style heuristics) | Known patterns: stealers, persistence installers, obfuscated payloads, crypto-miners | Novel code, careful obfuscation |
| 4 | **Capability analysis** | Mach-O/`nm`/`otool -L`/entitlements parsing; Objective-C/Swift class and API reference scan; script content scan for embedded `curl|sh`, `osascript`, `launchctl`, `sudo`/`AuthorizationExecuteWithPrivileges`, `CGEventTap`, accessibility/screen-recording APIs, keychain access, browser-profile paths, `DYLD_INSERT_LIBRARIES`, self-modifying/loader code | Behaviors that need justification | Intent (many legit apps use some of these) |
| 5 | **Dependencies/SBOM** | **Syft** (SBOM) + **Grype/OSV-Scanner** (known-vulnerable libs) for Node (`package-lock`), Python wheels, Java jars, Ruby gems, Swift packages; malicious-package feeds | Vulnerable and known-bad libraries | Zero-days; malicious first-party code |
| 6 | **Secrets and leaks** | **gitleaks/trufflehog**-style secret scanning of the bundle | Hard-coded keys (including *ours*), tokens | — |
| 7 | **Network/endpoint review** | Extract URLs/hosts/IPs from binaries/scripts; compare to `manifest.network.declaredHosts`; reputation check (hash lookups/URL lists) | Hidden C2/exfil endpoints, undeclared hosts | Dynamically built URLs |
| 8 | **Hash/reputation lookups** | **VirusTotal** *hash lookup* (not upload) via API; Apple's `spctl`/XProtect status where available | Files others have flagged | Unknown files. **[RISK]** uploading a dev's unreleased app to VirusTotal shares it with AV vendors (confidentiality); use hash lookups by default, uploads only with consent or a private plan |
| 9 | **Dynamic sandbox (Phase 5)** | Fresh **macOS VM** (Apple Virtualization framework) on Mac hardware; run the app 2–5 min with a scripted interaction; record file writes, new launch agents/daemons, process tree, network (via a logging proxy / `pf`), `eslogger`/Endpoint Security events; reset VM each run | Persistence installs, downloads of extra code, exfil attempts, behavior vs declaration, service-use vs manifest | Time-bombs, VM-aware malware, features gated on region or login |
| 10 | **Service-use check** | Compare observed/IPC/RA-endpoint calls to `manifest.services` (§9.5) | Undeclared RA service use | — |
| 11 | **Human review** | Reviewer checklist (§13.5); optional **AI-assisted triage** that *summarizes* findings and suggests focus (never an approval) | Judgment calls, policy fit, misleading listings | Everything an attacker hides well |

Notes on limits: macOS VMs only run on Apple hardware, and Apple's license allows two additional macOS VMs per Mac, so the sandbox needs a small Mac mini farm (or rented Mac cloud hosts). Until then, ship stages 1–8 and 11 and mark builds "not dynamically analyzed".

### 13.3 Paid review ($10, 3 days, "by an agent") (R38)
* **Price:** $10 per review, paid by the developer when requesting a review (authorize on request, capture on start, so a build that dies in automated scanning isn't charged **[PROPOSAL]**).
* **SLA:** a decision (approve / changes requested / reject) **within 3 days** of the start of review. If the SLA is missed, the fee is refunded or credited **[PROPOSAL]** (and the owner is alerted).
* **"Agent" [ASSUMPTION]:** a human reviewer (admin) who may be assisted by an AI agent for triage. The *approval itself is a human decision* for anything with content flags, `corepay`, `ads`, `background` or L3+ services. For low-risk updates (patch version, no new services, no new network hosts, identical capability fingerprint) a policy may auto-approve after scans pass — owner decides **[D13]**.
* **Resubmissions:** **free up to 6** per app *per review request series* (counter on the app; shown in the Dev page). After 6, a new paid review **[PROPOSAL: $10 again]**. Resubmitting after a *policy rejection* for malware doesn't reset the counter and may escalate to a strike.
* Review priority: Mega license **[PROPOSAL]** earns a priority queue (still within the SLA for everyone).

### 13.3a Who may enter review (Josh, 2026-10; DECISIONS D21)
A build may enter review when **any** of these holds: (1) the team holds the **Mega license**: review with a decision within 3 days is included, nothing is charged; (2) the developer buys the **paid $10 review** (decision within 3 days, 6 free resubmissions); (3) the build has **15 hours of recorded test time**; (4) the submitter is an **admin or owner** (exempt; admins and owners have full permissions on every app, every action audit-logged). Otherwise the submission is refused (403 `test_hours_needed`).
* **Test time** comes from QuickLaunch/launcher test sessions: `POST /v1/test-sessions` (server-signed ticket, server clock) and `POST /v1/test-sessions/{id}/end`. Tamper resistance: HMAC-signed tickets and records (an edited row counts 0); one session counts at most 4 h; a session that is never ended counts only up to its last heartbeat (`POST /v1/test-sessions/{id}/heartbeat`, every minute; silent for 15 min = abandoned; a client that starts with `heartbeats: true` and ends a session more than 15 min after its last sign of life gets credit only up to it, so zero heartbeats and a late end = 0); one account and one device count at most 5 h per build (so 15 h needs at least three accounts on three devices); overlapping time of the same account or device counts once; restricted accounts cannot record. Hours belong to the build.
* **Progress for QuickLaunch:** `GET /v1/dev/builds/{id}/review-eligibility` (hours, required, accounts, path, options) and the MCP tool `store_review_eligibility`.

### 13.4 Free path: tester community (R39)
**Built so far (2026-10):** the 15-test-hour gate of §13.3a. The private tester channel, invites and the analytics gate below are not built.
```
upload → full automated scans (§13.2) → private tester release → collect analytics → eligibility → human glance → listed
```
* **Tester community:** a private channel *not accessible to other Mac users*. Invite-only (dev invites by email/link; the user must be a verified Red-XAI Account and accept a "this is unreviewed software" notice). The listing page isn't searchable or visible.
* **Analytics gate [PROPOSAL]** ("gather decent analytics data to show it works"): ≥ 25 distinct tester devices, ≥ 14 days, ≥ 300 total sessions, crash-free sessions ≥ 98%, no high/medium unresolved scan findings, `analytics` and `crash` services enabled (these are L1/L2 services; the **tester path grants them at L1 for that app** so the free path is possible for new devs).
* **Then:** an admin does a human glance (policy, listing honesty, rating/flags). A passing app becomes **listed**. The analytics requirements are numbers the owner can change.
* **[RISK]** "Skip review if analytics look fine" would make the tester channel a malware route, since testers' Macs are the victims. Hence: scans first, consent notice, tester caps (≤ 100 testers per app, ≤ 2 tester apps per dev at L1), kill switch, and human glance before public listing.

### 13.5 Human reviewer checklist
Does the app do what the listing says? Are permissions justified (TCC, services)? Is the age rating and content-flag set right? Any hidden payment/ads/crypto features? Any download-and-run behavior? Any impersonation (names/icons of other apps, Apple trademarks)? Privacy label matches observed collection? For `corepay`: refund policy, pricing display. For flagged categories: regional restrictions set? Safety features (hookup apps), AI safeguards (unfiltered AI), licensing proof (gambling).

### 13.6 What "no malware allowed" can honestly mean
No scanner finds everything; malware authors test against scanners; code can be loaded after review. So the policy is a **layered promise**: strict upload checks, multi-engine scans, sandbox runs, human review for risky features, tamper-evident signing, post-release rescans (daily rescans with fresh signatures), hash-drift detection, crash/behavior telemetry, user reports, **fast revocation (§7.7)**, and developer identity (ID-verified, banned for violations, device bans). The store's marketing should say "reviewed and monitored", never "guaranteed safe".

### 13.7 Data
`builds.red-xai.db` (Build, ScanRun, Finding, Review, ReviewReceipt), packs for artifacts and reports (`reports.red-xai-pack`), pulse rule "ScanFinished → ReviewQueue".

---

## 14. Payments and subscriptions

### 14.1 Price table (all prices as stated by Josh unless marked)

| Item | Price | Source |
|---|---|---|
| Developer license — regular | **$40 / year**, up to **10 devs per team** (individual or team) | R14 |
| Developer license — "mega" (skip/custom launcher splash) | **$100 / year** | R28/R68 [ASSUMPTION D8] |
| Enterprise | by email to `support@infected-nation.com` | R15 |
| Paid app review | **$10** per review, decision within **3 days**; **6 free resubmissions**. For non-Mega developers it is the way to skip the 15 test hours (§13.3a); Mega includes the 3-day review | R38 |
| Store subscription — tier 1 (names are proposals: "Spore") | **$5 / month**: no ads + **5% off** qualifying apps | R54 |
| Store subscription — tier 2 ("Blight") | **$25 / month**: **10% off** qualifying apps + **free Rotten Apple Music** | R55 |
| Rotten Apple Music (standalone) | **$15 / month** | R66 |
| Quick Post — Silver | **$20 / month** | R57 |
| Quick Post — Gold (adds videos) | **$30 / month** | R57 |
| Master "Get It All" bundle | **$249 / year** (Josh, 2026-10; was $100). Owner-editable price-book item `bundle.all` | R58 |
| Official-app subscriptions by Josh (in bundle) | **2 × $5** or **1 × $10** | R58 |
| Ads | Josh: "Google ad prices" → **proposals in §15.4** | R51 |
| Ad-supported Music tier | listener **$0**; advertiser prices **proposed in §15.4/§16.2** | R66 |
| Store commission on paid apps/IAP | **not specified** → **[PROPOSAL] 15%** (Apple 15–30%, Steam 30%, Epic 12%) | D11 |
| Discounts | funded by the store by default | **[PROPOSAL] D9** |

All prices are **data in the owner console** with effective dates, not hard-coded.

### 14.2 License purchase flow
Verified + admin-approved (§6.1) → pay → license active for 365 days → certificate issued → renewals 30 days before expiry (auto-renew optional) → lapse = grace 30 days (existing listed apps stay up, no new uploads), then apps are delisted but **not deleted**; the cert is revoked at the end of grace.
Mega upgrade: pay the difference pro-rata. Enterprise: manual invoice and owner-created entitlement.

### 14.3 Core pay (R42)
"Our pay won't be Apple Pay but ours will be core pay."
* **What it is:** a Rotten Apple payments layer: checkout in the launcher, a ledger, entitlements, subscriptions, refunds, payouts. It is **a layer over one or more licensed payment processors, not a bank or custody**.
* **[RISK] money transmission.** Holding customer funds and paying third parties (developers, artists) can make Rotten Apple a regulated money transmitter in the US and many countries unless a regulated processor does it (marketplace payments products such as Stripe Connect, Adyen for Platforms, PayPal Commerce Platform, Paddle/Lemon Squeezy as merchant of record, or high-risk specialists). **Design rule: core pay never custodies funds; the processor does.** Needs a lawyer and a processor decision (D1).
* **[RISK] processor restrictions.** Mainstream processors prohibit or restrict gambling, adult content, hookup and some AI products (needs processor approval/high-risk accounts), which is what Josh's content policy allows. Realistic options: an adult-/high-risk-friendly processor for those categories, **geo-blocking real-money gambling**, or letting those apps use their own payment (outside core pay) with the store taking no payment role. Apple Pay as a *payment method* (Apple's wallet button on the web) is separate from the App Store IAP system and could be offered by a processor later.
* **Components:** `commerce.red-xai.db` (Order, LineItem, Subscription, Entitlement, LedgerEntry, Payout, TaxRecord, Refund, Dispute), idempotency keys on every write, a processor adapter interface (test/mock adapter first), webhooks verified by signature, reconciliation job, **double-entry ledger** (balanced entries in one transaction in one file, RedX's single-file serializable txn).
* **Taxes:** sales tax/VAT collection (marketplace-facilitator rules), payout tax forms (W-9/W-8), 1099 reporting; use the processor's tax product or a tax service; Josh needs an accountant.
* **Fraud:** device/IP signals, velocity limits, 3-D Secure, chargeback handling.

### 14.4 Payments service for builds (IAP/Pay API) (R42)
`corepay` service (L3): the app asks the launcher to `pay.purchase(productId)`; the launcher shows a **store-owned** purchase sheet; on success the entitlement is recorded and delivered to the app. Dev defines products (consumable, non-consumable, subscription) in the Dev page. Store commission **[PROPOSAL] 15%**; payouts monthly after a minimum; refunds per §14.8. "Easy to add" = one SDK call + a test mode with fake cards (no real money), local mock processor for development.

### 14.5 Subscriptions (R54–R56, R57)

| Plan | Price | Includes | Notes |
|---|---|---|---|
| **Free** | $0 | Browse, buy, install; sees **ads** | Ads shown only to age-verified adults |
| **Tier 1 "Spore"** | $5/mo | No ads · 5% off **qualifying** apps | Qualifying list set by the owner (§4.6) |
| **Tier 2 "Blight"** | $25/mo | No ads · 10% off all qualifying apps (wider list) · **full Rotten Apple Music free** (normally $15/mo) · everything Spotify-style without ads | |
| Quick Post Silver | $20/mo | AI listing, device screenshots | Dev tool |
| Quick Post Gold | $30/mo | Silver + AI-assisted real-capture videos | Dev tool |
| Music standalone | $15/mo | Premium Music | §16 |

* **Discount rules [PROPOSAL]:** the best single discount applies (no stacking of the two tiers); discount is applied to the app's list price at checkout, not to IAP unless the dev opts in; promo/sale price vs. discount: the lower price wins; minimum price floor to avoid negative margins. **Who funds it (D9):** store-funded by default; the owner chooses per app in the discount menu.
* Billing: monthly, cancel anytime, access until period end; upgrade = immediate with proration; downgrade at period end; failed payments → 7-day grace then downgrade. Subscription state is derived from `Entitlement` rows with absolute `endsAt` times (no in-memory timers).

### 14.6 The master "Get It All" bundle — $249/year (R58)
Josh's contents: **GenDragoon storage 100 GB**, **GenDragoon mid-tier performance**, **the store's biggest subscription** (Tier 2), **all Quick Launch functionality**, and **two $5 subscriptions or one $10 subscription** to an official app by Josh.
* **Price (Josh, 2026-10): $249/year**, up from $100. The contents are unchanged. The price is data (price-book item `bundle.all`, 24900 cents) that the owner edits in the console; existing subscribers keep their price until renewal.
* **[RISK] Still below list value.** At the listed prices the included items are worth at least: Tier 2 ($25×12 = **$300**), official-app subs (2×$5×12 = **$120**), Quick Post Silver ($20×12 = **$240**) or Gold ($360) if "all Quick Launch functionality" includes it, plus GenDragoon storage and a performance tier (prices live in Josh's Stripe catalog, not in code). **List value ≥ $660–$780 for $249** (it was for $100), before the real costs: music royalties (the biggest one), AI generation, storage, support.
* **Suggestions (D10; Josh chose $249):** the remaining gap is a marketing cost. Options if it hurts: (a) price at **$299–$399/year**; (b) keep **$100** but *narrow* the contents: Tier 1 not Tier 2, Music *ad-supported* not premium, Quick Post *credits* (for example 20 generations/month) instead of unlimited, storage capped as stated; (c) keep $100 as a **limited-time founder offer** capped at N buyers, which is a marketing cost you choose.
* **GenDragoon "mid-tier performance"** must be defined (the repo's GenDragoon catalog has Lite/Boost/Turbo/Ultra/Max performance tiers; "mid" = Turbo is my guess). GenDragoon as a store add-on "later" is parked; **ideas for use:** cloud saves and build archive storage; capture/scan sandbox capacity; AI generation for Quick Post.
* Technically a bundle is a single `Entitlement` with a list of child entitlements, each with its own funding/cost center in the ledger.

### 14.7 Payouts (developers and artists)
Monthly, minimum balance **[PROPOSAL] $50**, via the processor's payout rails; requires completed KYC/tax onboarding (L3 for `corepay`); holdback for refund window (**[PROPOSAL]** 14 days). Payout details changes require 2FA step-up and a 7-day cooling-off.

### 14.8 Refunds and chargebacks
* Digital purchases: consumer-friendly default (14 days if barely used) **[PROPOSAL]** — consumer-law rights differ by region (EU 14-day withdrawal, waived only with explicit consent for digital content at start of download).
* Chargebacks: evidence packet auto-assembled (login, device, download, usage logs); repeated chargebacks → warning → ban (§5).
* A **ban** doesn't void legitimately purchased apps already owned (unless fraud); subscription refunds on a pro-rata basis if the ban is the store's decision without the user's violation.
* Developer license: refundable until the certificate is issued; after that pro-rata only on store error.

---

## 15. Ads

### 15.1 Placements (R50)
* **Side ad:** a card in the store sidebar/browse rail (and a compact variant in Music). Image 4:3 or 1:1.
* **Top-bar ad:** a slim strip under the title area (≈ 40 pt high), horizontally laid out (thumbnail + title + about + button); **not in the way**: never covers controls, never overlays app windows, never autoplays sound, no pop-ups; one ad at a time per placement; the user can "Hide this ad" (we record the reason; they still see ads later unless subscribed).
* Shown to **Free** users only (subscribers don't see ads, R54) and only to **age-verified adults**. 18+-category ads additionally require a regional allow-list. No ads inside third-party apps in v1 (`ads` service later).

### 15.2 Creative fields (R53)
| Field | Rule |
|---|---|
| Title | **optional**, ≤ 40 characters |
| About | **optional** paragraph, ≤ 300 characters (side card shows ≤ 140) |
| Media | **required**: **one image** (PNG/JPEG/WebP; recommended 1200×900 and 1200×300; ≤ 2 MB) **or one video ≤ 30.0 s** (MP4/H.264 or HEVC; ≥ 720p; ≤ 25 MB; autoplays muted, tap to unmute) |
| Link | **required**: `https://` only; either a Rotten Apple store listing link or any website. Redirect resolution, reputation check, no `javascript:`/`data:`/direct executable download links, landing page screenshot taken at review |
| Ad type | side · top bar · both |
| Audience | optional targeting [PROPOSAL, minimal]: region, app category, language. No personal-data targeting |

Videos are checked server-side for length (cut at 30.000 s), codecs, and content. Everything is stored in `ads.red-xai-pack` and `ads.red-xai.db`.

### 15.3 Buying, time and stacking (R52)
* The advertiser pays for **30-day periods [PROPOSAL; Josh said "months"]** per placement.
* **Stacking rule:** if they buy another period **before the current one ends**, it is **added to the end date**: `newEnd = max(now, currentEnd) + 30 days`. If it lapsed, the new period starts at purchase (or at a chosen start date). Implemented as a single idempotent transaction on `AdCampaign` (`endsAt` absolute timestamp), so there is no timer to lose.
* **Review first:** ad creatives are approved (automated checks + an admin). Payment is authorized at submit and captured on approval; a rejected ad isn't charged. A running ad that is later pulled for policy gets a pro-rata refund unless the advertiser was at fault.
* Optional auto-renew (off by default). Invoices/receipts, tax lines.

### 15.4 Pricing — [PROPOSAL] (Josh left this open: "charge Google ad prices for something like this")
Google's own pricing is an auction (cost per click/impression) that only makes sense with a large audience; a new store has a small one, so charging "Google levels" on day one would produce no sales. Proposal: **audience-scaled, in two stages**.

| | Stage A: until the store has 10k monthly active users | Stage B: after 10k MAU (re-price from measured CTR/fill) |
|---|---|---|
| Side ad, 30 days | **$39** | CPM **$6** (flat price = expected 30-day impressions × CPM, rounded) |
| Top-bar ad, 30 days | **$59** | CPM **$9** |
| Both placements, 30 days | **$79** | bundle −15% |
| Music: banner/side in Music | **$49** | CPM **$12** |
| Music: audio spot (15–30 s) between songs on the free tier | **$99** min | CPM **$25**, minimum campaign **$200** |
| Self-promotion by devs (their own app listing) | same as above | same; 10% off for Mega |

* Music ads cost more because they're scarcer and hold attention longer (Josh: "ads cost a lot more"); audio CPMs of this order are commonly quoted in the industry, but **verify against current market rates before publishing prices**.
* Reporting from day one: impressions, clicks, CTR, unique reach estimate; **no pay-per-click at launch**, to avoid click fraud complexity.
* The owner can change every price in the console; price changes apply to new purchases only.

### 15.5 Templates page
A page in the Dev/Ads area to **download templates** (Figma, Photoshop, PNG with safe areas, a Keynote/Quick Launch preset): side card, top bar, music banner, audio-spot guide; Rotten-Apple-styled examples; do/don't rules; automatic preview in the ad uploader.

### 15.6 Ad policy
Follows §17: no malware/deceptive downloads; no gore/murder; adult/gambling ads only to verified adults in allowed regions; no impersonation; no health/financial claims that are misleading; no ads that imitate system dialogs or the store's UI; no flashing; trademark/ownership checks for brand ads; all ads reportable by users.

### 15.7 Privacy and fraud
Contextual + coarse targeting only; impression/click logs aggregated with salted IP hashes; no third-party pixels/tracking in v1; click de-duplication and bot filtering; frequency caps (≤ 3 impressions per ad per user per hour).

---

## 16. Rotten Apple Music

### 16.1 Product (R47, R67)
A Spotify-like service inside the store app (web later): catalog browse/search, **playlists** (create, collaborate, reorder), **sharing** (links, in-app), **listen live** (shared rooms: several people hear the same song in sync, a host controls play/pause/skip), queue, library, history, radio-style auto-play, offline downloads for premium (needs licenses and encrypted downloads), no ads on paid plans; free plan with ads.

### 16.2 Plans (R66)
| Plan | Price | Notes |
|---|---|---|
| Free (ad-supported) | $0 | Ads between songs and in the Music view (§15.4); limited skips **[PROPOSAL]**; shuffle-first or on-demand depends on licenses |
| Rotten Apple Music | **$15/mo** | No ads, offline, everything |
| Included in **Tier 2** ($25/mo store sub) | free with that sub | R55 |
| Included (in a limited form) in the master bundle | per D10 | R58 |

### 16.3 Artist profiles (R48)
Flow in §6.2. Artist features: profile page (bio, images), upload releases (audio, artwork, credits, ISRC/UPC), release scheduling, analytics (plays, listeners, countries, playlist adds), payout (KYC/tax like devs), takedown tools, "claim a profile" disputes. Fake-artist and impersonation reports go to admins.

### 16.4 Licensing — the hard part [RISK]
Streaming a mainstream catalog legally requires licenses from **labels (master rights)**, **publishers/collecting societies (composition rights)** and **performing-rights organizations**, plus per-play reporting and royalty payments; the industry norm is roughly two-thirds of revenue going to rights holders. A new platform can't get these deals at $15/month without scale and legal work; **do not launch with a promise of "everything Spotify can do" for major-label music**.
**Realistic path (suggested):**
1. **Phase 1: independent and artist-direct catalog only.** Verified artists upload their own music under a distribution agreement (they warrant they own the rights; takedown/counter-notice procedures; a registered DMCA agent). Rotten Apple pays a revenue share **[PROPOSAL: 70% of net music revenue pooled pro-rata by streams]**.
2. **Phase 2: Creative-Commons and royalty-free libraries** for background/gap-filler (license terms vary; keep attribution).
3. **Phase 3: wholesale licensing partners** or direct deals when revenue justifies.
Open decision: the **$25 tier and master bundle promising free Music** cost real royalties per user.

### 16.5 Technical design on RedX
* **Audio files:** `.red-xai-media` library with ranged HTTP reads (RedX: no transcoding, ever) → an **ingest worker** (ffmpeg) produces AAC/Opus at several bitrates and optional HLS segments, writes them into the library; RedX serves with `Range`, ETag, 304. Media libraries are **leader-local and not replicated** → put a CDN/object-storage origin in front before scale, and keep backups.
* **Live listening:** WebSocket room state in `rooms.red-xai-db-qs` (TTL `(~N)` keeps rooms alive while members heartbeat): `{track, positionMs, playing, serverTimeMs, hostId}`; clients correct drift (target ± 200 ms). Room size cap **[PROPOSAL]** 50.
* **Metadata/library/playlists:** `music.red-xai.db`; search via `.red-xai-db-idx` (prefix and word search; no fuzzy/typo-tolerance, no sort → ranking done in code).
* **Plays and royalties:** event log → monthly report job; counters in `.red-xai-db-qs-ls`.
* **Content protection:** be honest: no DRM at v1; downloads are encrypted at rest (`.red-xai-sec` primitives) but a determined user can capture audio. Licensors will usually require stronger.

---

## 17. Content and age policy

### 17.1 Rules (R40, R41)
| Category | Rule |
|---|---|
| **Always prohibited** | Malware, spyware/stalkerware, phishing/fraud · child sexual abuse material or sexual content involving minors in any form (zero tolerance, reported) · non-consensual intimate imagery and sexual deepfakes of real people · **realistic gore, snuff, depictions of real murder or mutilation, content that promotes real-world violence or terrorism** (Josh: "not any gore or murder") · human trafficking · hate-based harassment/incitement · doxxing · illegal goods/services · counterfeit/impersonation · copyright infringement · apps that download and run unreviewed code |
| **Allowed, 18+ only, age-verified users only** | NSFW/adult content (no gore, no murder; legal content only) · **gambling** (see below) · **hookup/dating apps** · **unfiltered generative AI** · other legal-but-edgy apps |
| **Allowed, additional controls** | *Real-money gambling:* L4 manual approval, proof of license in each served jurisdiction, geo-blocking, responsible-gaming tools. *Social casino/virtual currency* games: 18+ label. *Hookup:* in-app report/block, no minors, optional selfie verification inside the app, location fuzzing. *Unfiltered AI:* attestation + technical safeguards against illegal content (CSAM hash-matching or provider-level filters), report path, disclosure that outputs are unmoderated |
| **Everything else legal** | Allowed |

**Clarification needed (D4/D12):** "no gore or murder" is clear for realistic or real violence. **Games with fictional combat** (shooters, fighters) technically involve "murder"; I assume fictional/stylized violence is allowed under 13+/18+ ratings and only realistic gore/real violence is banned. Please confirm.

### 17.2 Ratings and labels
Every app has `age.rating` (`everyone | 13+ | 18+`) plus `contentFlags`. Flags drive filters, regional blocks and review depth. 18+ apps never appear to unverified users, in search, suggestions or ads.

### 17.3 Age verification of users
* **Decision [D4, resolved; changed 2026-10-19]:** there is **no whole-store 18+ gate**, and **Red-XAI Accounts are 13+**: under-13 sign-ups are refused and there is no parental-consent flow. Accounts carry an age band (`13-17`, `18+`, verified 18+); 18+ apps, 18+ ads and adult content are shown only to accounts verified as 18+ (Didit). Age-group updates cannot go under 13 either. Legacy under-13 accounts are locked (no sign-in, sessions void, nothing installs) and listed for owners at `GET /v1/owner/under13`, who delete them (docs/AGE.md).
* Method (§6.3): vendor "age over 18" check or card-based check; store only the fact and date. Re-verify on suspicious signals. Accounts that are not verified as 18+ cannot see or buy 18+ apps or receive 18+ ads.
* Because minors (13-17) can hold accounts, children's-privacy and minors' data rules apply (data minimisation, no targeted ads to minors); see the Terms (`legal/ROTTEN_APPLE_TOS.md`, still a draft).

### 17.4 Regional rules (candid, not legal advice)
Laws differ by country and, in the US, by state: gambling, adult-content age checks (many US states and the UK Online Safety Act require robust age verification), data protection (GDPR/UK GDPR/CCPA), consumer law, sanctions (OFAC) and export rules, platform liability (DSA in the EU; DMCA safe harbor in the US), the US adult-content record-keeping rules (18 U.S.C. §2257) for producers of explicit imagery, and anti-trafficking statutes (FOSTA-SESTA) that affect hookup-style platforms. **Design:** every app has an `availability` list (allow/deny countries; default-deny where we have no legal clearance for its flags), enforced at listing, purchase and download. A **lawyer review before launch is not optional** for adult, gambling and hookup content.

### 17.5 Reports, takedowns, appeals
In-product report button; DMCA/IP takedown form and registered agent; **mandatory reporting of apparent CSAM to NCMEC** (US providers must report once aware, 18 U.S.C. §2258A); transparency page with counts; appeals for devs (once per action, owner decides).

---

## 18. Analytics collection list and privacy

### 18.1 Principles
**Minimal, purpose-bound, aggregated, controllable.** No cross-app advertising profile, no selling data, no fingerprinting beyond the ban/fraud device ID. The consent and "what this app collects" label are visible to users before install.

### 18.2 What is collected

| Group | Data | Why | Default | User opt-out | Retention | Dev sees |
|---|---|---|---|---|---|---|
| **A. Security & fraud (required)** | Sign-in events; IP at sign-in (hashed after 90 d); device ID (salted hash of hardware UUID + device key); payment-fraud signals from the processor | Account security, ban enforcement, chargebacks | On | No (necessary to run the store); disclosed | 12 mo (IP 90 d raw) | Never |
| **B. Service operation (required, minimal)** | Install/update/launch success or failure; launcher + app version; macOS major version; CPU architecture; language/region setting; entitlement check results; install ID (random, resettable) | Make installs and updates work; detect broken releases and revoke | On | No per-event, but the install ID is resettable; no content data | 13 mo aggregate; 90 d raw | Aggregates only |
| **C. App usage analytics (the `analytics` service)** | Session start/end/length; screens/feature **event names** the dev defines (schema-checked, no free text/PII); crash-free session rate; launch time and coarse performance buckets (FPS bucket, memory bucket); hardware class (CPU family, RAM bucket, GPU class); country (from IP, IP not kept); retention cohorts (D1/D7/D30); install source (store/tester) | Show the dev the app works; free-path eligibility (§13.4); find bugs | **On for the dev's declared events once the user accepted the store privacy notice; opt-in in GDPR/UK/Brazil-type regions [PROPOSAL]** | **Yes: Settings → Privacy → per app or global** | 90 d raw, 13 mo aggregate | Aggregated; cohorts with ≥ 5 users |
| **D. Crash reports (the `crash` service)** | Stack trace, exception type, app/OS version, device class, breadcrumbs (scrubbed), no memory dump by default | Fix crashes | Prompt once per app ("Send crash reports?") | **Yes** | 90 d | Grouped reports |
| **E. Tester community extras** | Tester feedback text, session counts per tester device, build installed | Free-path validation | Testers consent on joining | Leave the community | Duration of test + 30 d | Aggregates + feedback they wrote |
| **F. Store/web** | Listing views, search queries (text kept 30 d), clicks, installs, conversion | Ranking, dev stats, spam detection | On | "Do Not Track"/cookie-less; no third-party trackers | 13 mo aggregate | Aggregates |
| **G. Ads** | Impressions, clicks (de-duplicated), coarse region, placement | Billing/reporting/anti-fraud | On for Free users | Subscribe to remove ads | 13 mo aggregate | Advertiser sees aggregates only |
| **H. Music** | Plays, completion, skips, playlist adds | Royalty reporting (required), recommendations | On | Recommendations personalization off; royalty counts can't be turned off (they're legal/accounting) | 7 years for royalty reports, 13 mo other | Artists see aggregate plays |

**Never collected:** keystrokes, screen/window contents, file names or contents, contacts, the list of other installed apps, browsing history, microphone/camera data, precise location, hardware serial number, MAC address, advertising ID, clipboard.

### 18.3 What developers can see
Aggregates and cohorts only (**k-anonymity: any cut with fewer than 5 users is hidden**). No raw per-user events, no IPs, no device IDs, no emails. Export is aggregated CSV/JSON. Crash reports show device class, not identity.

### 18.4 User controls
Settings → Privacy: toggles by group C, D, H-personalization, "Reset install ID", "Delete my analytics data" (removes install-ID-linked raw data; aggregates remain), "Download my data". Each app's listing shows a **privacy label** built from `manifest.privacy.dataCollected` and **checked against observed behavior** by the review pipeline.

### 18.5 Where it lives on RedX
Writes arrive through a **prefix-scoped RedX write key** (analytics path only), rate-limited per key and per install ID; raw events go to `.red-xai-db-qs-ls` with `(N)*` coalescing; rollup scripts/rules maintain per-app, per-day **counters** (counts are maintained at write time so dashboards do not re-scan raw events; BoxQL `Count()`/`Group` is used for ad-hoc checks); aggregated rows land in `analytics.red-xai.db` (cold). Dev dashboards read aggregates only. Throughput at store scale is far below RedX's measured capacity; the numbers to watch are leader-only writes and **no automatic failover**.

### 18.6 Legal
Privacy policy; lawful basis (legitimate interest for A/B/F/G, consent for C/D/E in strict regions); processor agreements with vendors (ID verification, SMS, payments); data-deletion and export processes; breach-response plan.

---

## 19. Architecture on RedX

```
 ┌────────────── clients ───────────────┐
 │ Launcher/Store (mac, later win)      │   Quick Launch (CLI+app)    Owner/Admin console, Dev portal (web)
 └──────────────┬───────────────────────┘                │                          │
                │ HTTPS (OIDC session / API key / PAT)    │                          │
                ▼                                         ▼                          ▼
        ┌───────────────────────────── ra-core (Go) ───────────────────────────────────┐
        │ auth+2FA · teams/seats · certs (CA client) · keys/tokens · services/unlock   │
        │ moderation+approvals · review state machine · commerce/core pay · ads · music│
        │ catalog/search · entitlement tickets · analytics ingest · MCP servers         │
        └───────┬───────────────┬─────────────────┬──────────────────┬──────────────────┘
                │ RedX keys     │ workers         │ vendors          │ CA/ticket signer
                ▼               ▼                 ▼                  ▼
   ┌───────── RedX host (redxd) ────────┐  scan workers (ClamAV, YARA, Syft/Grype,   ID-verify vendor, SMS,
   │ .red-xai.db  qs  qs-ls  idx  link  │  sandbox VMs on Mac minis)                payment processor(s)
   │ packs  media  sec  code  pulse     │  media ingest (ffmpeg) · notification svc  (all behind adapters;
   │ leader + followers (manual failover)│                                            mock adapters locally)
   └────────────────────────────────────┘
```

**Principles**
1. **ra-core is the only writer of business data.** End-user clients never hold broad RedX keys. Narrow, prefix-scoped RedX keys exist only for high-volume ingest (analytics, crash) and for direct pack download tickets.
2. **Everything external is an adapter** (ID verification, SMS, payments, tax, email, AI, scanners, CA signer). Each has a **mock/local implementation** used in tests and local development, which is what lets most of the roadmap run with no account, payment or publication.
3. **Time is data.** Every deadline is an absolute timestamp plus a sweep (RedX timers are volatile).
4. **Money in one file, one transaction.**
5. **Security policy twice.** ra-core checks; `.red-xai-sec` enforces again at the data layer (default deny).
6. **Keys:** root CA offline; intermediate and ticket-signing keys in a protected key store; RedX master key per RedX docs (D3); nobody's third-party credentials stored server-side.
7. **Environments:** *local* (single `redxd`, mock adapters, RA Test Root), *staging* (hosted, test-mode vendors), *production* (leader + 2 followers, backups, real vendors). Test certs cannot validate in production launchers.
8. **Backups & recovery:** `redx backup` nightly + off-box copies of **packs and media** (not replicated by RedX), restore drills, documented RPO/RTO. Manual failover runbook.
9. **Observability:** structured logs without secrets, RedX `/v1/stats`, audit log, alerting on approvals backlog and review SLA.

**Key HTTP surfaces (illustrative):** `/v1/auth/*`, `/v1/me`, `/v1/context`, `/v1/teams/*`, `/v1/certs/*`, `/v1/devices/*`, `/v1/keys/*`, `/v1/tokens/*`, `/v1/builds/*` (upload, status), `/v1/apps/*`, `/v1/catalog/*`, `/v1/tickets/*`, `/v1/mod/*`, `/v1/orders/*`, `/v1/subs/*`, `/v1/ads/*`, `/v1/music/*`, `/v1/analytics/ingest`, `/mcp`. OpenAPI generated; client libraries generated from it (§12.6).

---

## 20. Data model on RedX file types

> Schematic. Box text in this section has been parsed with the RedX box parser (`box.ParseDocument`) to check it is valid grammar; field lists are the intent, not final schemas.

### 20.1 Files

| File (per db `rotten-apple`) | Engine | Contents |
|---|---|---|
| `accounts.red-xai.db` | cold | Account, Profile, Identity (verification results), RecoveryCode (hashed), AgeVerification |
| `store.red-xai.db` | cold | Team, Seat, Certificate, Device, ApiKey (hash + metadata), ProfileToken, Project, App, AppVersion, Listing, UnlockState, Strike |
| `builds.red-xai.db` | cold | Build, ScanRun, Finding, Review, ReviewReceipt, TesterGroup, TesterMember |
| `moderation.red-xai.db` | cold | ModAction (with approval fields), Warning, Ban, IpBan, DeviceBan, Appeal, AuditEntry (append-only by policy) |
| `commerce.red-xai.db` | cold | Order, LineItem, Subscription, Entitlement, LedgerEntry, Payout, Refund, Dispute, PriceBook, AppDiscount — **all in one file** (single-file transactions) |
| `ads.red-xai.db` | cold | AdCampaign, AdCreative, AdTemplate, AdReport(rollups) |
| `music.red-xai.db` | cold | Artist, Release, Track, Playlist, PlaylistTrack, Follow, PlayRollup |
| `coreplayers.red-xai.db` | cold | PlayerProfile, Friend, Achievement, Unlock |
| `analytics.red-xai.db` | cold | Per-app daily aggregates (cohorts ≥ 5) |
| `sessions.red-xai-db-qs` | volatile, TTL | Web/app sessions `(~N)`, 2FA challenges `(N)`, upload tickets `(N)`, SMS cooldowns, approval nonces |
| `hot.red-xai-db-qs-ls` | hot persistent | Rate-limit counters, ad impression counters `(N)*`, event batches, leaderboards (bounded lists), install counters |
| `presence.red-xai-db-qs` | volatile, TTL | Core Players presence heartbeats `(~60)` |
| `rooms.red-xai-db-qs` | volatile, TTL | Listen-live rooms `(~N)` |
| `*.red-xai-db-link` | links | Team @> Seat, Seat @> Account, App @> Team, Build @> App, cascade `@!>` for deletes |
| `*.red-xai-db-idx` | indexes | Apps by name/category/tag (text), Accounts by email (exact, folded), Builds by state, Bans by target, Ads by end date (range) |
| `*.red-xai-db-pulse` | rules | `ScanFinished → ReviewQueue`; `ModActionApproved → Execute`; `AdEndsAt` sweeps; level-unlock checks |
| `*.red-xai-sec` | policy | Roles (owner, admin, dev, member, user, artist), scopes per file/box/field, Encrypt rules for ID-doc packs |
| `*.red-xai-code` | scripts | Price calculation, discount selection, state-machine guards (small, pure) |
| `builds.red-xai-pack` | pack | `.rarxai` build chunks (1 MiB, content-addressed), reports |
| `media.red-xai-media` | media | Screenshots, ad creatives, preview videos, music audio |
| `idvault.red-xai-pack` | encrypted pack | Only if Josh opts for self-held ID images (D3); otherwise unused |

### 20.2 Examples (Box grammar)

An account (cold):
```box
{Account[ID=1001] = [
  {Email} = "dev@example.com",
  {Roles} = ;["user","dev"]:,
  {Status} = "active",
  {AgeVerified} = TRUE,
  {IdentityChangesUsed} = 0,
  {Totp} = TRUE,
  {Sms} = FALSE,
  {CreatedMs} = 1760800000000
] }
```

A team with a seat and a weekly-change stamp (the limit check and update happen in one file transaction):
```box
{Team[ID=7] = [
  {Name} = "Acme Games",
  {Kind} = "team",
  {SeatsMax} = 10,
  {OwnerAccount} = "accounts.red-xai.db":Account[ID=1001],
  {Level} = 2,
  {Unlocked} = ;["launcher.settings","launcher.window","store.listing","crash","analytics"]:,
  {SeatChangesThisWeek} = 1,
  {WeekWindowStartMs} = 1760500000000,
  {Seat[ID=1]} = [ {Account} = "accounts.red-xai.db":Account[ID=1001], {ChangedAtMs} = 1760600000000, {Role} = "team-admin" ],
  {Seat[ID=2]} = [ {Account} = "accounts.red-xai.db":Account[ID=1002], {ChangedAtMs} = 0, {Role} = "developer" ]
] }
```

An API key record (never the secret itself; the hash is argon2id as in RedX's key store):
```box
{ApiKey[ID=88] = [
  {LookupId} = "k3Jx9aQw",
  {Hash} = "argon2id$v=19$m=19456,t=2,p=1$...",
  {Team} = "store.red-xai.db":Team[ID=7],
  {Project} = "store.red-xai.db":App[ID=12],
  {Services} = ;["launcher.settings","analytics"]:,
  {Env} = "live",
  {ExpiresMs} = 0,
  {Requires2FA} = TRUE,
  {Status} = "active"
] }
```

A moderation action in the approvals queue:
```box
{ModAction[ID=5001] = [
  {Actor} = "accounts.red-xai.db":Account[ID=2001],
  {Target} = "accounts.red-xai.db":Account[ID=1044],
  {Command} = "device-ban",
  {ReasonCode} = "malware",
  {State} = "pending",
  {RequestedMs} = 1760900000000,
  {ExpiresMs} = 1760986400000,
  {NeedsApproval} = TRUE
] }
```

An ad campaign whose end date is stacked by purchases (absolute time, no timers):
```box
{AdCampaign[ID=300] = [
  {Advertiser} = "accounts.red-xai.db":Account[ID=1001],
  {Placement} = "top-bar",
  {Title} = "Stardrift 1.4",
  {Link} = "https://stardrift.example",
  {MediaKind} = "video",
  {MediaSeconds} = 29.5,
  {StartsMs} = 1760800000000,
  {EndsMs} = 1763392000000,
  {State} = "approved"
] }
```

An entitlement (subscription tier), derived access from `EndsMs`:
```box
{Entitlement[ID=9100] = [
  {Account} = "accounts.red-xai.db":Account[ID=3001],
  {Kind} = "store-sub",
  {Tier} = "blight",
  {Includes} = ;["no-ads","discount-10","music-premium"]:,
  {StartsMs} = 1760800000000,
  {EndsMs} = 1763392000000,
  {Source} = "commerce.red-xai.db":Order[ID=7001]
] }
```

A session with sliding TTL (in `sessions.red-xai-db-qs`; the `(~1800)` means 30 minutes sliding):
```box
{Session[ID=1] = [ {Account} = 1001, {Step} = "totp", {DeviceId} = "dv_ab12" ] (~1800) }
```

A pulse rule: when scanning finishes, put the build in the review queue (rules run on leader; writes through the host):
```box
{BuildScanDone[ON="builds.red-xai.db:Build[ID=*].ScanState"]} = [
    {When[]}      = "== \"done\"",
    {SetTarget[]} = "Build.ReviewState = \"queued\"",
    {Emit[]}      = "build.scan.done"
]
```

Access policy sketch (default deny; the hierarchy rule is a deny on the target role):
```box
{Role[1]} = [ {Name[]} = "admin", {Scopes[]} = ;["mod.warn","mod.kick","review.read"]: ];
{Rule[1]} = [ {Effect[]} = "deny", {Who[]} = "role:admin", {Actions[]} = "*",
              {Resource[]} = "moderation.red-xai.db:ModAction.OwnerTarget", {Priority[]} = 100 ]
```

### 20.3 Indexes and queries
Text index on `App.Name/Tagline/Tags` for store search (word-based; no typo tolerance, which matters for a store: add a client-side "did you mean" using a small edit-distance dictionary built nightly); range index on `AdCampaign.EndsMs` for the sweep; exact (folded) on `Account.Email`. Admin reports use BoxQL `{Get[]}` with `$name` parameters; "bans per week" and similar use `Count()` with `Group`, or maintained counters for hot dashboards.

---

## 21. Risks, legal issues and decisions that need Josh

### 21.1 Decisions that need Josh (D#)

| ID | Decision | My recommendation |
|---|---|---|
| **D1** | **Payments**: processor(s), legal entity, tax setup; how core pay handles adult/gambling/hookup/AI apps (their processors may refuse) | Core pay as a layer over a licensed processor; never custody funds; adult/high-risk via a specialist processor; geo-block real-money gambling at launch; see a lawyer/accountant first |
| **D2** | Apple notarization of the launcher binary (optional; Rotten Apple signs and verifies packages with its own chain); domain and artifact hosting | Not required. Without notarization the person approves the launcher once in macOS System Settings |
| **D3** | **ID documents and the RedX master key**: vendor-hosted verification vs. self-held images; how the master key is provided (env/key file/passphrase) and who holds the backup | Vendor-hosted; if self-held, encrypted pack, owner-held key file, 30-day auto-delete |
| **D4** | Store age policy, and what "no gore or murder" means for fictional game violence | **Resolved:** no whole-store 18+ gate; age bands with 18+ content limited to verified adults; fictional/stylized violence allowed with ratings; realistic gore/real violence banned |
| **D5** | **Order of license purchase vs. ID approval** | Verify first, charge after approval |
| **D6** | What "certificate validates for ten users at a time" means and how the once-per-week change applies (per seat, per team) | Ten active signing seats (same as 10 devs per team); per seat once/week plus team cap of 2/week |
| **D7** | **Account loss policy**: "if you lose it you're out" vs. recovery codes + slow ID-based recovery | Recovery codes + owner-approved ID recovery (7-day wait) |
| **D8** | **Mega license** = $100/yr? What else does it include besides splash skip/custom? | Confirm $100; add priority review queue and CI token (proposal) |
| **D9** | **Who funds the 5%/10% discounts** (store or dev) | Store-funded by default; per-app owner choice |
| **D10** | **Master bundle** price and contents vs. cost (§14.6), and Quick Post AI cost coverage | Price $299–$399, or narrow contents, or cap as founder offer |
| **D11** | **Store commission** (not stated) and payout terms | 15%, monthly, $50 minimum, 14-day holdback |
| **D12** | **Ambiguities**: "store extension" (browser extension?), "Windows app" (launcher? Quick Launch? both?), "red-can host" (= RedX?), "the bigger license", how GenDragoon plugs in | Confirm each; defaults in §0 and App. C |
| **D13** | **Review policy**: human approval vs. auto-approve low-risk updates; SLA refund; what happens after 6 free resubmissions | Auto-approve only low-risk updates after scans; SLA refund; $10 again after 6 |
| **D14** | **Name and trademarks** ("Rotten Apple", "Rotten Apple Music", apple imagery, "Core Players" vs. Game Center) — legal check before any public use | Lawyer clearance; have a fallback name ready |
| **D15** | **Music scope**: indie/artist-direct first vs. major catalog; whether $25 tier and master bundle promise free music | Indie-first; clarify the promise; defer major-label catalog |
| **D16** | **Hosting**: where production runs (home machines vs. a data center/cloud), domain, CDN, Mac mini scan farm | Not on a home connection for public launch; start private beta |

### 21.2 Risks and legal issues (candid)

| # | Area | Issue | Mitigation |
|---|---|---|---|
| 1 | **macOS trust** | Apple controls Gatekeeper; the launcher model relies on current behavior of non-quarantined downloads and may break with a future macOS | Notarized launcher; per-app notarization option; compatibility test matrix per macOS release; keep the Apple-style path in the format |
| 2 | **Apple legal/IP** | Apple's trademarks and agreements. Name "Rotten Apple" with apple imagery and "Rotten Apple Music" invites confusion/dilution claims; Apple enforces trademarks; "Mac" is also theirs (descriptive use is usually fine) | Trademark search and opinion; alternate names; avoid Apple logo shapes close to Apple's mark; avoid "Apple Music"-like trade dress |
| 3 | **Payments/KYC** | Money transmission, processor bans on adult/gambling, taxes, sanctions, KYC/AML for payouts, chargebacks | D1; use a regulated processor and its KYC; no custody |
| 4 | **Age verification** | Many jurisdictions now require robust age checks for adult content; storing DOB/ID creates breach liability | D4 (resolved): age bands, 18+ content for verified adults only; vendor verification; store only the result |
| 5 | **ID documents** | A leak would be catastrophic; admins with image access is an insider risk | D3: vendor-hosted, encrypted, audited, auto-deleted |
| 6 | **Music licensing** | Unlicensed music = copyright liability; royalties per stream; PRO reporting | D15: indie-first; DMCA agent; takedown process; lawyer |
| 7 | **Adult content/gambling/hookup legality** | Varies by country/state; gambling licensing; FOSTA-SESTA risk; 2257 record-keeping; UK OSA/EU DSA duties | Region allow-lists; L4 manual approval; legal review; ability to remove content/regions quickly |
| 8 | **Unfiltered AI apps** | Can generate illegal content (CSAM, defamation); provider/platform liability | Required safeguards; attestation; report path; kill switch; L4 only |
| 9 | **CSAM** | Legal reporting duty (US NCMEC reporting once aware); severe criminal exposure | Hash-matching where possible; zero tolerance; documented escalation; counsel |
| 10 | **Device/IP bans** | Personal data; wrong bans of shared devices/IPs; evasion | Defined association rules; owner preview; appeals; retention limits; clear privacy notice |
| 11 | **Malware reaching users** | No scanner is complete; reputation damage and possible liability | Layered review; sandbox; signing/receipt; fast revocation; staged rollout; insurance/ToS; honest marketing |
| 12 | **Free path abuse** | Tester channel as malware route; fake analytics (bots) | Scans first; consent; tester caps; analytics anti-fraud; human glance |
| 13 | **Credential/identity** | SMS 2FA weaknesses; never-expiring owner-level tokens; AI with full-access tokens | Passkeys/TOTP first; token guardrails; confirmation tokens; audit |
| 14 | **RedX operational gaps** | Pack contents not replicated; manual failover can lose acked writes; no auto-election; unsigned binaries; Windows/macOS service installs untested; no gRPC | Backup + off-box packs; failover runbook; sign binaries; first macOS/Windows run in Phase 1; load tests with real network |
| 15 | **Scale of scope** | This is a company-sized plan (store + launcher + QL + payments + ads + music) | Phase gates; private beta; ship value early (QL + store core) before music/ads |
| 16 | **Security of the CA** | Root/intermediate key theft = full compromise | Offline root; protected intermediate; short-lived tickets; rotation plan; incident runbook |
| 17 | **Quick Post honesty** | AI screenshots that aren't the real app | Real capture + AI polish; label AI art |
| 18 | **Consumer law** | Refund rights, subscription cancellation, price display/taxes, auto-renewal laws | Clear terms; easy cancel; pre-renewal emails; refunds policy |
| 19 | **Platform liability and ToS** | Terms of Service, Developer Agreement, Privacy Policy, Content Policy, DMCA process must exist before launch | Lawyer-drafted; versioned; accepted in-app |
| 20 | **Existing repo hygiene** | Plain-text `ApiKeyVault`, hard-coded business IDs, wrapper download tells users to bypass Gatekeeper | §11.6, §11.10 |

**Not legal advice.** The legal items above are issues to bring to a qualified lawyer and accountant, not conclusions.

---

## Appendix A — Design tokens (dark default, system and light options)

| Token | Dark (default) | Light | Use |
|---|---|---|---|
| `bg/base` | `#0B0710` (near-black with purple cast) | `#FAF6F4` | App background |
| `bg/surface` | `#15101C` | `#FFFFFF` | Cards, panels |
| `bg/rot` | `#2A1E18` / `#3B2A20` (brown "rot spots") at 6–12% opacity as texture | `#EADFD6` | Subtle spots/noise, never behind text |
| `brand/poison` | `#8B3DFF` · hover `#A25CFF` · glow `#B26BFF` | `#6C2BD9` | Primary accent, focus rings, links |
| `brand/apple` | `#D7263D` · bright `#FF3B4E` | `#C21E34` | Buy/CTA, destructive confirm, red-X logo |
| `text/primary` | `#F2EAF7` | `#1B1220` | Body |
| `text/muted` | `#A394B3` | `#6B5C78` | Secondary |
| `state/ok` | `#4CD07D` | `#1E9E53` | Success |
| `state/warn` | `#E8B04A` | `#B97A12` | Warning |
| `state/error` | `#FF5C6C` | `#C21E34` | Error |

Contrast: all text/background pairs ≥ WCAG AA (4.5:1), checked with a script in Phase 4. Typography: a geometric sans for UI (SF Pro on macOS; fallback Inter), a heavier display face for the wordmark. Motion: ≤ 250 ms UI transitions, respects Reduce Motion. Iconography: sharp, slightly "bitten" shapes (apple-bite notch, scythe curves) used sparingly. "Professional" = consistent spacing scale (4 pt grid), real empty states, no jokey copy in errors, and the rot theme as texture and accents rather than a gross-out theme.

## Appendix B — Splash storyboard (R27)

| Time | Beat |
|---|---|
| 0.00–0.35 | Black with a purple edge light; two scythes streak in from opposite corners (smear frames, speed lines) |
| 0.35–0.75 | Blades cross: impact flash, red X locks in, small shockwave and ember sparks |
| 0.75–1.10 | X scales to the left; **R** falls from above with a heavy thud and tiny bounce |
| 1.10–2.00 | **e, d, -, X, A, I** drop in sequence at ~120 ms intervals (the X glyph is the crossed scythes) with a settle bounce each |
| 2.00–2.70 | Wordmark **Red-XAI** holds with a slow red glow pulse |
| 2.70–3.20 | Fade to the app (or to the launcher window) |
Audio: optional short whoosh/impact, off if the Mac is muted or **Reduce Motion** is on. Assets: vector animation (Rive/Lottie) authored once; a custom splash (Mega) must be ≤ 5 s, ≤ 15 MB, no flashing > 3 Hz.

## Appendix C — Assumptions made because the brief was condensed or ambiguous

1. Part of Josh's original message (about 1,300 characters near the middle) was cut off in the relay I received. Things said there (for example more about GenDragoon as a future add-on) may need merging in.
2. **Store extension** = browser extension (Safari + Chromium). Alternative: an extension point for Quick Launch/stores. (D12)
3. **Windows app** = launcher/store client plus Quick Launch for Windows, after the Mac versions. The store itself is a **Mac** store at launch. (D12)
4. **"red-can host"** = the RedX host. (D12)
5. **"The bigger license for $100"** = the "mega license" (splash skip/custom). (D8)
6. **"Ten users at a time"** = ten active signing seats; same as the 10-devs-per-team cap. (D6)
7. **"Agent" in paid review** = a human reviewer who may use AI assistance. (D13)
8. **"Months" for ads and subscriptions** = 30-day periods for ads; calendar month for subscriptions. (§15.3)
9. **Launcher styles/settings** wording interpreted in §10.4.
10. **"Quick Post"** = the AI listing/screenshot generator inside Quick Launch (matches the existing repo functions).
11. **Music ad-supported pricing** = what *advertisers* pay for ads on the free music tier. Listener price stays $0.
12. **"Official app by me"** = future first-party apps of Josh's; none defined yet.
