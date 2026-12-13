# Paid install price and Core Purchases products (stub)

**Status: not built. Placeholder only.** QuickLaunch will support the Rotten Apple store's upcoming
**paid install price** and **Core Purchases** products as **optional listing fields**. The design waits
for Rotten Apple's own documentation of these features. This page records the intent, the
constraints and the open questions, so that the work can start as soon as those docs land.

## Intent

- **Paid install price**: an optional price on a listing. Leave it out and the app stays free (today's behaviour).
- **Core Purchases products**: an optional list of products an app sells through the store.
- Both are edited where the listing is edited today: `quicklaunch listing …`, the **Listing & Quick
  Post** page in the desktop app / web UI, and `quicklaunch.json` for `push`. Neither field is
  required, and a listing that sets neither field is sent exactly as it is today.
- QuickLaunch never sees card data or moves money. It only sends what the store's developer API
  accepts and shows what the store reports.

## Constraints that already apply

- Money must be clearly labelled while the store runs on fake payments. The dev store shows
  **FAKE MONEY** today, as the $10 paid review does (docs/STATUS.md).
- No price or product is invented on QuickLaunch's side. Field names, currencies, limits, tiers,
  review rules and tax handling come from the store's contract (docs/STORE_CONTRACT.md will list the
  routes once they exist).
- Changing a price or a product is an explicit developer action, and is never done as a side effect of
  `push`.

## Open questions (for the Rotten Apple docs)

1. The routes and payloads for setting an install price and managing Core Purchases products (and
   whether they are part of the listing or separate resources).
2. Currencies, minimum and maximum prices, price tiers, and regional prices.
3. Product types (one-time, consumable, subscription), identifiers and their naming rules.
4. Whether a price or product change needs review, and how it affects builds that are already approved.
5. Refunds, restore, and how the launcher or app checks an entitlement (what QuickLaunch has to show
   the developer).
6. Which account levels and plans may sell, and the store's share.

Rotten Apple's live tree has a payments seam with a fake provider and app-purchase / in-app product
bookkeeping (its `docs/COREPAY.md`; no real processor). QuickLaunch is built against the pinned
export 0f5b6e4 and will re-pin once the pricing docs are published.

## Not done

Nothing in the engine, CLI, UI or extension reads or sends these fields yet. There are no tests.
