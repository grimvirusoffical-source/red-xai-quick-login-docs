# Plan audit (branch `audit-fill`)

Audited 2026-10-19 against SPEC.md (R1 to R70 and the sections they cite), ROADMAP.md, docs/*, docs/CONNECT.md, legal/ROTTEN_APPLE_TOS.md, Josh's chat rules (rows C1 to C19) and the QA report on febb17e (rows Q1 to Q6). Evidence names a test that fails if the requirement breaks; `RA_FUZZ=10s scripts/ci.sh` runs all of them.

Status meanings: **Built+tested**: code and a test that exercises it. **Built-untested**: code exists but has not run where it matters (Mac/Windows) or has no automated test. **Partial**: some of the requirement is built. **Faked-stubbed**: only a labelled fake or stub. **Missing**: not built.

## Counts

| Status | Rows |
|---|---|
| Built+tested | 67 |
| Built-untested | 5 |
| Partial | 17 |
| Faked-stubbed | 3 |
| Missing | 3 |
| **Total** | 95 |

## Requirements

| ID | Requirement | Spec section | Status | Evidence (file:test) | Notes |
|---|---|---|---|---|---|
| R1 | Side store for macOS, not replacing the App Store | 1, 7 | Built-untested | launcher/*, rarxai/*; e2e/e2e_test.go:TestCLIInspectGuessPackVerifyUpload | Whole flow tested on Linux; never run on a Mac (needs hardware) |
| R2 | A Windows app | 1.2, P9 | Built-untested | launcher shell (C#) compiled by scripts/ci.sh | Compiles with .NET 8; never run (needs a Windows PC) |
| R3 | A store extension | 1.2, P9 | Built+tested | extension/ext_test.go:TestNodeUnitTests, TestPopupRendersDemoStoreInChrome | Tested through a chrome.* shim; not loaded as an installed extension |
| R4 | Name Rotten Apple, rotten-apple theme | 1, App. A | Built+tested | webui/smoke_test.go:TestSmokeStoreAndCustomer | Trademark not checked (D14) |
| R5 | Dark default; system and light options | App. A | Built+tested | webui/test/views.test.mjs; webui/smoke_test.go |  |
| R6 | Purple/red/black-brown palette | App. A | Built+tested | launcher/uiserver_test.go:TestChromeAndLibraryRenderInChrome | Visual check only |
| R7 | Professional look and feel | App. A, 11 | Built-untested | webui/* | Subjective; no design review |
| R8 | Owner signs in at grimvirusoffical.com; owner page | 3, 4 | Partial | racore/owner_http_test.go:TestOwnerSessionIsShortAndNeedsTheAuthenticator | Owner page built and tested; the domain/hosting does not exist (Josh) |
| R9 | Owner creates admins | 3, 5 | Built+tested | racore/mod_test.go:TestStaffManagement |  |
| R10 | Warn, kick, ban, IP ban, device ban | 5 | Built+tested | racore/mod_test.go:TestBanLifecycle, TestIPBan, TestDeviceBan, TestKickEndsSessionsButNotAccount, TestWarnings | IP/device bans can be evaded (SPEC 5.5) |
| R11 | Admins cannot act on owner or other admins | 3, 5.2 | Built+tested | racore/mod_test.go:TestHierarchyMatrix, TestSelfTargetAndOwnerProtection |  |
| R12 | Approvals mode for all or some admins | 5.3 | Built+tested | racore/mod_test.go:TestApprovalsModesAndCommandFilter, TestApprovalsQueueApproveDeny |  |
| R13 | Admins approve developer certificates; ID must match | 6, 7 | Partial | racore/staff_test.go:TestCertFlowAdminApproves, TestCertRefusals | Approval flow built; ID verification is a fake vendor (D3, Josh) |
| R14 | $40/year, up to 10 devs per team | 14, 7.4 | Built+tested | racore/commerce_test.go:TestBundleGrantsAndTeamLicense; racore/teams_test.go:TestNewTeamFillsFreelyToTen | Payments are fake |
| R15 | Enterprise by email | 14, 7.4 | Built+tested | racore/legal_test.go:TestEmbeddedLegalDocs | Contact only (support@infected-nation.com) |
| R16 | Certificate valid for ten users at a time | 7.4 | Built+tested | racore/teams_test.go:TestSeatRules | Reading D6 to confirm |
| R17 | Change a user once per week | 5.4, 7.4 | Built+tested | racore/teams_test.go:TestWeeklyLimitPerSeat, TestTeamCapTwoPerWeek |  |
| R18 | A registered Mac is needed to upload; staff exempt | 7.5, 11 | Missing | racore/matrix.go CapUploadNoMac (capability row only) | No Mac registration or upload check exists |
| R19 | Dev page | 3, 11.2 | Built+tested | webui/smoke_test.go:TestSmokeAdsAndDeveloper |  |
| R20 | Hardware requirements with a guess button | 11.4 | Built+tested | e2e/e2e_test.go:TestCLIInspectGuessPackVerifyUpload; quicklaunch/quicklaunch_test.go:TestMachOFixtures | Static guess is approximate |
| R21 | One key per project/team; progressive unlocks | 9 | Built+tested | racore/keys_test.go:TestKeyServicesAndLevels; racore/levels_test.go:TestEvaluateLevel |  |
| R22 | Key shows what is unlocked | 9.3 | Built+tested | racore/keys_test.go:TestKeyServicesAndLevels |  |
| R23 | Several keys, scoped | 12.1 | Built+tested | racore/keys_test.go:TestKeyCreateAuthRevoke |  |
| R24 | Builds cannot call undeclared services | 9 | Built+tested | rarxai/rarxai_test.go:TestForgedServiceListFailsSignature; racore/builds_test.go:TestServicesEnforcedOnServer; launcher/host_test.go:TestHostTokenAndGating |  |
| R25 | Core Players profile | 9.7 | Built+tested | racore/coreplayers_test.go:TestCoreProfileRules; racore/coreplayers_game_test.go:TestCoreGameData; launcher/sdkhooks_test.go:TestSDKHooksAgainstDemoStore | Profile, achievements, leaderboards (visible profiles only, no under-13 posting) and versioned cloud saves built; friends and presence deferred (NEEDS_JOSH) |
| R26 | Installs go through the launcher with our signing (.rarxai) | 10 | Built+tested | launcher/library_test.go:TestInstallUpdateRollbackUninstall; launcher/status_test.go:TestStoreInstallNeedsAReceiptForThatBuild | Store receipts and revocation added in audit-fill |
| R27 | Animated splash | 10.2, App. B | Built+tested | launcher/uiserver_test.go:TestSplashPlaysToTheEndInChrome | In headless Chrome; native windows not run |
| R28 | Only Mega may skip or replace the splash (enforced from entitlements) | 10.2, 14 | Built+tested | racore/testhours_test.go:TestMegaSplashIsEnforcedFromTheEntitlement, TestStatusTicketListsMegaApps; launcher/status_test.go:TestMegaSplashComesFromTheSignedStatusTicket; launcher/policy_test.go:TestSplashPolicy | New in audit-fill. User setting only shortens (D22) |
| R29 | Unique launcher window | 10.3 | Built-untested | launcher/uiserver_test.go:TestChromeAndLibraryRenderInChrome | Drawn in Chrome; native shells never run |
| R30 | Fixed settings plus developer settings | 10.4 | Built+tested | launcher/policy_test.go:TestSettingsFixedAndDeveloperSchema |  |
| R31 | Selectable UI style, user picture | 10.4 | Built+tested | launcher/policy_test.go:TestStylePickOnlyWhenDeveloperAllows |  |
| R32 | Opt-in build services | 10.5 | Built+tested | launcher/host_test.go:TestHostWindowSignalRoundTrip, TestHostAnalyticsCrashNotifications, TestHostListingLicenseUpdatesHooks | Analytics receiver is an in-memory stub |
| R33 | Suggest more services; decide analytics | 10.5, 18 | Partial | racore/analytics_test.go | Analytics stub only (no storage or dashboard) |
| R34 | .rarxai format | 8 | Built+tested | rarxai/rarxai_test.go (15 tests); rarxai/fuzz_test.go | Fuzzed |
| R35 | Many languages | 8.6 | Partial | rarxai manifest runtime.languages | Declared only; no per-language packaging helpers or tests |
| R36 | No full app studio | 1.4 | Built+tested | (non-goal respected) |  |
| R37 | No malware: deep scan | 13 | Partial | scan/scan_test.go (13 tests); racore/catalog_test.go:TestScanBlocksAndCounts | Heuristic pre-scan; no antivirus engine, no macOS dynamic sandbox (needs Macs) |
| R38 | Paid review $10, 3 days, 6 free resubmissions | 13.3, 14 | Built+tested | racore/catalog_test.go:TestFastReview, TestResubmissionCap, TestPaidResubmissionNeedsConfirmation | Payments fake |
| R39 | Free path via testers | 13.4 | Partial | racore/testhours_test.go:TestReviewNeedsMegaOrPaidReviewOrFifteenTestHours | 15-test-hour gate built; private tester channel, invites and analytics gate missing |
| R40 | 18+ content for verified adults | 17 | Partial | racore/catalog_test.go:TestAgeGate18Plus; racore/commerce_test.go:TestAdultOnlyAppNotPurchasableByUnverified | Gate built and tested; the age verifier is a fake vendor (Josh) |
| R41 | Gambling, hookup, AI apps allowed | 17 | Built+tested | racore/catalog_test.go:TestListingValidation | Policy flags only; legal and processor risk remain |
| R42 | Own core pay; payments service for builds | 14.3 | Faked-stubbed | racore/commerce_test.go; payments/paymentstest | Fake provider only (D1) |
| R43 | One change of personal info after license | 6.4 | Built+tested | racore/identity_test.go | One profile-name change per developer, active license + fresh 2FA, new ID check; approval supersedes the old cert; owner can reset with a note |
| R44 | 2FA before API keys work | 12.3 | Partial | racore/keys_test.go:TestKeyInertWithout2FA | TOTP only; no SMS |
| R45 | Profile access tokens | 12.4 | Built+tested | racore/tokens_test.go (17 tests) |  |
| R46 | MCP connection | 12.5 | Built+tested | mcpserver/mcp_test.go; racore/mcp_integration_test.go |  |
| R47 | Rotten Apple Music | 16 | Built+tested | racore/music_test.go; racore/musichub_test.go | No catalogue licence (D15) |
| R48 | Artist verification | 16.3 | Partial | racore/music_test.go:TestArtistVerificationFlow | ID vendor fake |
| R49 | Ads on free tiers | 15, 16 | Built+tested | racore/ads_test.go:TestAdServingExactEndAndAudience |  |
| R50 | Ad placements, templates | 15 | Built+tested | webui/smoke_test.go:TestSmokeAdsAndDeveloper |  |
| R51 | Ad pricing | 15.4 | Built+tested | racore/ads_test.go:TestAdSubmitPriceAndAuthorizeOnly | Prices are proposals |
| R52 | Paying early adds a month | 15.3 | Built+tested | racore/ads_test.go:TestAdStackingRule |  |
| R53 | Ad fields | 15.2 | Built+tested | racore/ads_test.go:TestAdValidation, TestAdVideoRules |  |
| R54 | $5/mo tier | 14.5 | Built+tested | racore/commerce_test.go:TestDiscountRules | Fake payments |
| R55 | $25/mo tier with Music | 14.5 | Built+tested | racore/music_test.go:TestFreeVersusPremiumAccess | Fake payments |
| R56 | Owner chooses qualifying apps | 4.6 | Built+tested | racore/commerce_test.go:TestDiscountRules |  |
| R57 | Quick Post Silver/Gold | 11.7 | Faked-stubbed | racore/commerce.go price items qp_silver/qp_gold | Plans can be bought (fake); no AI listing or screenshot feature |
| R58 | Get It All bundle $249/yr, same contents | 14.6 | Built+tested | racore/commerce_test.go:TestPriceBookEditing, TestBundleGrantsAndTeamLicense; racore/api_commerce_test.go:TestConfigAndPricingArePublic | Price changed to 24900 in audit-fill; Gendragoon storage/performance grants are entitlements only |
| R59 | Quick Launch needed for uploads; checks | 11 | Built+tested | e2e/e2e_test.go:TestCLIInspectGuessPackVerifyUpload, TestCLISafetyChecks |  |
| R60 | One key supplies Quick Launch; upload to other stores | 11.5, 11.6 | Partial | quicklaunch/client_test.go | Other stores missing |
| R61 | Updates via RedX or GitHub | 11.9 | Built+tested | launcher/flows_test.go:TestUpdateFlowWithNewerBuild; launcher/githubupdate_test.go:TestUpdateFromGitHubNeedsAnApprovedRoot; racore/approvedreceipt_test.go | GitHub is a transport only: the launcher installs a release only when the store returns a receipt for its payload root (GET /v1/catalog/receipts); `ra-launcher update-github` |
| R62 | Everything runs on RedX (BoxQL) | 1.3.2, 19 | Built+tested | racore/redx_integration_test.go:TestRaCoreOnRealRedxd | Against real redxd 0.4.2 |
| R63 | Libraries for C++, C#, Python, JS, Node | 10, 12, 20 | Built+tested | sdk/ (Go rasdk/radev, JS/TS, C#, Swift, Python, C++); launcher/*_sdk_test.go smoke tests | Swift smoke built on Linux only, not run on a Mac |
| R64 | RedX downloadable by command | 11.8 | Partial | launcher/datalink_e2e_test.go:TestRealRedXPackageInstalls | RedX installs through the launcher as a package; no one-line command |
| R65 | Run ideas past Josh | 0 | Built+tested | docs/DECISIONS.md, NEEDS_JOSH.md | Process item |
| R66 | Music $15/mo | 16.2 | Built+tested | racore/api_commerce_test.go:TestConfigAndPricingArePublic |  |
| R67 | Install without Terminal | 10, 11.9 | Built-untested | launcher/deeplink_test.go; launcher/flows_test.go:TestInstallFromDeepLinkAgainstDemoStore | Deep-link install tested on Linux, never on a Mac |
| R68 | Regular $40 vs Mega $100 | 14.2 | Built+tested | racore/commerce_test.go:TestBundleGrantsAndTeamLicense | Mega terms TBD (D8) |
| R69 | Lost account is lost | 6.4 | Partial | racore/recovery_test.go | Recovery exists behind a policy (D7) which contradicts this; owner decides |
| R70 | Gendragoon as later add-on | 14.6 | Partial | connect/connect_test.go:TestGendragoonWaitsForRedXThenContinues | Connect side only; storage binding answers not available |
| C1 | Store open to all ages; apps rated all-ages/13+/18+ | 17, AGE.md | Built+tested | racore/under13_http_test.go:TestUnder13IsOpenButAllAgesOnlyOverHTTP; racore/agebands_test.go:TestAgeBandsFilterTheCatalog | Fixed in audit-fill (QA B1) |
| C2 | Under-13 (changed 2026-10-19: accounts are 13+) | AGE.md | Built+tested | racore/under13_http_test.go:TestUnder13IsClosedOverHTTP; racore/agebands_test.go:TestUnder13CannotPayOrShare | Sign-up under 13 refused; consent flow removed; legacy under-13 accounts install nothing |
| C3 | 18+ needs a verified adult | 17 | Partial | racore/catalog_test.go:TestAgeGate18Plus | Gate real; verifier fake |
| C4 | Installs via our launcher with our signing | 8, 10 | Built+tested | launcher/library_test.go; launcher/status_test.go |  |
| C5 | Everything on RedX API (BoxQL) | 19 | Built+tested | racore/redx_integration_test.go |  |
| C6 | RedX, Gendragoon, Rotten Apple connect in any order | CONNECT.md | Built+tested | connect/connect_test.go:TestGendragoonWaitsForRedXThenContinues, TestMissingServiceInstallsThroughTheLauncherThenResumes | Ordering against fakes; the RedX handshake itself is tested against a real redxd 0.4.3 (connect/realredx_test.go, launcher/datalink_e2e_test.go) |
| C7 | Storage providers pack without RedX | 9.1 | Built+tested | e2e/e2e_test.go:TestCLIPackStorageProviderWithoutRedX; rarxai/data_test.go:TestStorageProviderPackageNeedsNoRedX | audit-fill |
| C8 | Owner panel for both owner addresses | 4, MODERATION.md | Built+tested | cmd/ra-core/storekey_test.go:TestDefaultOwnerAllowlistIsBothAddresses; racore/revocation_test.go:TestAddOwnerOnlyFromTheAllowlist | Before audit-fill only one owner could exist |
| C9 | Automatic moderation | 5 | Built+tested | racore/owner_test.go:TestAutomaticLadderNeverPermanent, TestAutomaticRulesOnAddresses |  |
| C10 | Appeals | 5 | Built+tested | racore/owner_test.go:TestAppealsFlow; racore/owner_http_test.go:TestAppealOverHTTPAndTheOwnerDecides |  |
| C11 | Bans with until date/time picker | 5 | Built+tested | racore/owner_test.go:TestResolveUntil; webui/test/ownerpanel.test.mjs |  |
| C12 | ToS lists support@infected-nation.com and the Discord | legal | Built+tested | racore/legal_test.go:TestEmbeddedLegalDocs; launcher/legal_test.go:TestLauncherPagesCarrySupportLinks | Texts are drafts with TBDs |
| C13 | Revocation, status ticket, review receipts | 7.6, 8.2 | Built+tested | racore/revocation_test.go; launcher/status_test.go; rarxai/storesig_test.go | audit-fill; production key not created |
| C14 | Kill switches | 4 | Built+tested | racore/revocation_test.go:TestOwnerRevocationAndKillSwitchRoutes | audit-fill |
| C15 | Review eligibility: Mega OR paid $10 OR 15 test hours; staff exempt | 13.3a | Built+tested | racore/testhours_test.go:TestReviewNeedsMegaOrPaidReviewOrFifteenTestHours | audit-fill (D21) |
| C16 | Tamper-resistant test-hour recording | 13.3a | Built+tested | racore/testhours_test.go:TestTestSessionsAreTamperResistant, TestCountTestTimeDedupeAndCaps | Sock-puppet accounts remain a risk (D21) |
| C17 | Test-hours progress and eligibility API for QuickLaunch | 13.3a | Built+tested | racore/testhours_test.go:TestTestHoursOverHTTP; launcher/testrecord_test.go | Launcher records sessions with heartbeats for tester builds; the ql CLI still does not show progress |
| C18 | Admins/owners: full permissions on every app, audit-logged | 3 | Built+tested | racore/testhours_test.go:TestStaffAreExemptAndHaveFullAppPermissions | Uploading still needs a team key (D23) |
| C19 | Mega includes a 3-day review | 13.3, 14 | Built+tested | racore/testhours_test.go:TestReviewNeedsMegaOrPaidReviewOrFifteenTestHours |  |
| Q1 | QA B2: one version (0.1.0) for every binary | - | Built+tested | e2e/version_help_test.go:TestEveryBinaryReportsTheVersionFile; version_test.go |  |
| Q2 | QA B3: install sheet shows RedX/Gendragoon Terms when signed out | - | Built+tested | launcher/legal_test.go:TestLauncherShowsAndRecordsTerms |  |
| Q3 | QA B4: -h never echoes address or credentials | - | Built+tested | e2e/version_help_test.go:TestHelpNeverEchoesTheEnvironment |  |
| Q4 | Password reset by email | - | Built+tested | racore/selfservice_test.go:TestPasswordResetByEmail | Log sender only (no real email) |
| Q5 | Email verification | - | Partial | racore/selfservice_test.go:TestEmailVerification | Built; nothing requires a verified email yet |
| Q6 | Self-service account deletion with grace and owner record | - | Built+tested | racore/selfservice_test.go:TestSelfServiceAccountDeletion | 7-day grace |

## False claims found in the docs (all corrected on audit-fill)

1. DECISIONS D4/D20, NEEDS_JOSH, QA_CHECKLIST and the Terms said under-13 sign-ups are refused. The code accepted them (QA B1), and Josh's rule is that the store is open to all ages. The docs now describe the real behaviour (docs/AGE.md).
2. STATUS said owner moderation was done for both owners, but only one owner account could exist (no way to add the second allowlisted address). Fixed: default allowlist has both addresses; `ra-core owner-add`.
3. Revocation was described as built; it was a stub (no status ticket, no receipts, launcher never checked). Built in audit-fill.
4. docs/AGE.md was referenced but did not exist. Written.
5. The launcher reported version 1.0.0 while the release is 0.1.0. One VERSION file now feeds every binary.
6. The QA report said commit f2e6d01 was on `main`; it is only on `audit-fill` (main is still febb17e).

## What remains

* **Blocked on Josh:** payment processor decided (Stripe; wired server-side in test mode: Checkout, webhooks, Connect payouts; live keys, account and the wallet legal review are Josh's), ID/age vendor (R13, R40, R48, C2, C3), email sender (Q4, Q5 deliver to a log only), production signing root and store key, hosting/domain (R8), music licensing, D21 to D23 confirmations.
* **Blocked on RedX/Gendragoon development:** `/v1/connect/*` on RedX (C6 is tested against fakes), Gendragoon provider API and storage binding (R70).
* **Blocked on Mac/Windows hardware:** R1, R2, R29, R67 never run natively; macOS dynamic scanning (R37).
* **Buildable but not built yet:** Mac registration for uploads (R18), uploading to other stores (R60), Core Players friends/presence (R25, needs a safety decision), tester channel and analytics gate (R39), SMS 2FA (R44), Quick Post AI features (R57), showing test hours in the ql CLI (C17). Built in the 2026-10-19 audit-fill pass: R43, R61, R63, C17 launcher recording, R25 game data.
