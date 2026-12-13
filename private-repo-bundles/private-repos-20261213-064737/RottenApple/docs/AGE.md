# Ages: who sees and installs what

Josh's rule (2026-10-19): **Red-XAI Accounts are 13+.** There are no under-13 accounts on Rotten Apple, and
no parental-consent flow. Apps are rated **All-Ages** (`everyone`), **13+** or **18+**; 18+ needs a
verified adult (Didit). Red-XAI Accounts (the central account service being built) will enforce the same
minimum age centrally. This file describes what the code does (racore/agebands.go, launcher/library.go).

## Age groups

| Group | How it is set | Sees / installs | Money, ads, sharing |
|---|---|---|---|
| no account / anonymous | — | All-Ages (signed-out launchers start only All-Ages apps) | — |
| `13to17` | date of birth at sign-up (only the group is kept) | All-Ages, 13+ | purchases allowed; no 18+ |
| `18plus` not verified | same | All-Ages, 13+ | — |
| `18plus` verified | Didit ID check sets `age_verified` | everything incl. 18+ | 18+ music, ads |
| `under13` (legacy only) | can no longer be set | **locked**: cannot sign in (`403 under13_locked`), sessions and tokens void, installs nothing | nothing |

* Sign-up with an under-13 date of birth (any age 0 to 12 years 364 days) or `ageBand: under13` answers
  **403 `under13_closed`** and makes no account. Age-group updates (`POST /v1/account/age`, `DeclareAge`)
  refuse `under13` and under-13 birth dates the same way. This is the default and the only behaviour. There is no switch to reopen it (`Config.CloseUnder13` and the
  parental-consent seam were removed; `ra-core --demo-parent-consent` now refuses to start).
* **Existing under-13 accounts** (test and demo data from before the rule; decided 2026-10-19 after the
  e0a86b8 QA re-test) are **locked**: sign-in answers `403 under13_locked` (only after a correct password, so
  it reveals nothing about other addresses), any open session or API token of the account stops working,
  and claim, buy and download answer `403 under13_closed` as a second line. Owners see them in
  **`GET /v1/owner/under13`** (id, email, created, scheduled deletion) and delete one with
  **`POST /v1/owner/under13/{id}/delete`** (fresh 2FA; logged in the owner audit; runs at the next
  housekeeping sweep like a self-deletion: personal data removed, orders and ledger kept without a name).
  A parent or guardian who asks support gets the account deleted the same way. They are not deleted
  automatically, so an owner can check first (Josh: say if you want automatic deletion after N days).
  The demo world no longer creates `kid@demo.test`.
* A group can be raised, never lowered.

## Where it is enforced (server)

`visibleTo` (racore/catalog.go) hides an app above the viewer's group everywhere: catalog list, search,
`GET /v1/catalog/apps/{id}`, `lookup?appId=`, quote, claim, purchase, requirements and download (404, as if it
did not exist). An app without a rating counts as 18+. `GET /v1/me` returns `maxRating`
(`everyone|13+|18+`) and `under13Closed`.

## Where it is enforced (launcher)

* Before installing from a store, the launcher asks `/v1/me` for `maxRating` and refuses a package whose
  signed manifest is rated above it (`ErrAgeRating`), even if a store served it.
* Each install records the rating; with an account signed in, an app rated above the account's group does
  not start (`Launches.MaxRating`, wired in the UI server; fails closed to All-Ages if the store does not
  answer).
* Restricted listings are never served from the cache without a sign-in.

## 18+

Only an account whose band is `18plus` **and** that the ID/age vendor marked `age_verified` sees 18+ apps,
18+ music and ads. Production uses the Didit adapter (`ra-core --didit`, needs `DIDIT_WORKFLOW_ID`); the demo vendor is fake.

## Tests

`TestUnder13IsClosedOverHTTP`, `TestSignupNeedsAnAgeAndRecordsOnlyTheBand` (under-13 refused),
`TestUnder13CannotPayOrShare` and `TestAgeBandsFilterTheCatalog` (legacy accounts), launcher
`TestLauncherEnforcesTheAccountAgeRating`, `TestRestrictedListingsAreNotServedFromCacheWithoutSignIn`, web
`age group notes` (node).
