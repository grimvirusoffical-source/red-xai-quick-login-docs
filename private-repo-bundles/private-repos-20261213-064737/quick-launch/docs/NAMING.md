# Naming

## Red-XAI Accounts

A person's account on the platform (the account used to sign in to the Rotten Apple store, own a
team, test builds and pay for a review) is a **Red-XAI Account**. It is never called a "Core Account".
QuickLaunch uses the name wherever it shows that account:

- the desktop app and web UI: the header ("Red-XAI Account 123 · store URL"), Settings → **Red-XAI
  Account (store sign-in)**, the session sign-in and the test-hour counts ("tester Red-XAI
  Account(s)");
- the extension popup: the sign-in line and the tester counts;
- the CLI: `login`, `whoami` ("Red-XAI Account N"), `review status`, `test records`, the dev store's
  "throwaway Red-XAI Accounts", and the engine's error messages ("not offered to this Red-XAI Account",
  "this Red-XAI Account needs a two-factor code");
- docs (README, STATUS, STORE_CONTRACT).

The store's wire names are unchanged (for example the `accounts` count in `review-eligibility`, and
`account` in a profile token), because they belong to Rotten Apple's API.

## Saved logins in Accounts, Secrets & Variables

The **Accounts, Secrets & Variables** feature keeps its name. There, an "account" is a **saved login
for another service** (username, URL, password, for example GitHub), not a Red-XAI Account. To keep the
two apart:

- the UI labels that kind **saved login**, says on the page that the Red-XAI Account is under Settings,
  and names the fields "Username (saved logins)" and "URL (saved logins)";
- the CLI keeps `--kind account` (scripts and the MCP/REST `kind` value stay compatible), and the
  help text says that it means a saved login, not the Red-XAI Account;
- the API, MCP tools and stored data are unchanged (`kind: "account"`).

Decided on 2026-10-19 after Josh asked that platform user accounts be called "Red-XAI Accounts" and
said saved third-party logins may stay "accounts" or "saved logins".

## Publisher

QuickLaunch is published by **Red-XAI LLC**: the desktop app's copyright (`appCopyright`, the macOS
About panel), Windows `CompanyName` (set when rcedit runs, on the windows-latest CI job; the Linux
cross-build cannot run rcedit), `desktop/package.json` `author`, and the extension's `author`. The
About text is in `engine.AboutText`, the web/desktop About page, the popup's About tab and
`quicklaunch about`.
