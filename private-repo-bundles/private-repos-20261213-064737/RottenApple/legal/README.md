# GrimVirus Legal Drafts

**DRAFT - have a lawyer review before publishing.** Nothing here has been published or committed.

| File | Product |
|---|---|
| `ROTTEN_APPLE_TOS.md` | Rotten Apple - app store and launcher (Terms + Privacy Notice, Section 22) |
| `REDX_TOS.md` | RedX - database platform, self-host and hosted (Terms + Privacy Notice, Section 22) |
| `GENDRAGOON_TOS.md` | Gendragoon - encrypted cloud storage/vault (Terms + Privacy Notice, Section 22) |

All three share the same section numbering (1-22) and the same support details: support@infected-nation.com and the support/community Discord https://discord.gg/8ESRPHcu2.

## [TBD by Josh] items

### Shared by all three documents
- Effective date
- Legal entity name and registered address (header) and mailing address (Contact, Section 21)
- Minimum account age (Section 2)
- Number of strikes that triggers each consequence, and strike expiry period (Section 6)
- Appeal filing window (days) and target response time (days) (Section 8)
- Payment processor (Section 11 and Privacy Notice)
- Refund policy (Section 11)
- Cancellation method (Section 11; for Rotten Apple, subscription terms)
- Tax handling (Section 11)
- Liability cap: look-back period in months and minimum fixed amount (Section 15)
- Notice period for material Terms changes (Section 18)
- Governing law, court venue, and whether to include arbitration / class-action waiver (Section 19)
- Whether a separate full privacy policy will be published (Section 22)
- Data retention period after account closure, and log retention period (Section 22)

### Rotten Apple only
- Age verification method and any third-party verification provider (Section 2; also data handled by that provider, Section 22)
- Whether minors may hold developer accounts (Section 2)
- Developer guidelines to publish (Section 4)
- Developer account fee; revenue share, payout schedule, minimums, and methods (Section 11)
- Subscription billing frequency, renewal, and cancellation terms (Section 11)
- Formal copyright complaint process (Section 12)
- Account deletion method (Section 17)
- How developer payouts are handled on termination (Section 17)

### RedX only
- RedX software license for self-hosted use (Sections 4, 11, 12)
- Whether self-hosted RedX sends any telemetry, update checks, or license checks (Section 9)
- How Owner access to hosted data is disclosed (dashboard audit log, email, or both) and within what time (Section 10)
- Whether automated processes (backups, replication, maintenance) are logged and disclosed like human access (Section 10)
- VPS providers and server locations (Section 10)
- Annual price and included resources for each plan: Basic $20, Bronze $45, Silver $60, Gold $80, Platinum $90, Emerald $100 per month (Section 11)
- Confirm currency is USD (Section 11)
- Proration for upgrades/downgrades and overage handling (Section 11)
- Non-payment: days before suspension and days before deletion (Section 11)
- Price change notice period (Section 11)
- Whether to offer a data processing agreement (Section 12)
- How Connected Backend credentials are stored (Section 13)
- Backup frequency and retention (Section 14)
- Service level / uptime commitment, if any (Section 14)
- Notice period before discontinuing hosted RedX (Section 14)
- Data export window after termination, and backup purge period (Section 17)
- Refund mechanism if a user rejects a material Terms change (Section 18)
- Retention period for Owner-access audit logs (Section 22)

### Gendragoon only
- Account recovery options, if any (Section 3)
- Whether file and folder names are encrypted or stored as readable metadata (Section 10) - important for the zero-knowledge claim
- Free and paid plans, storage limits, and prices (Section 11)
- Billing periods offered (Section 11)
- What happens to data over the limit after a downgrade, and after how long (Section 11)
- Price change notice period (Section 11)
- Server/infrastructure providers (Section 13)
- Service level / uptime commitment, if any (Section 14)
- Notice period before discontinuing the service (Section 14)
- Deletion delay after account deletion; download window after termination; backup purge period (Section 17)

## Points worth raising with the lawyer
- RedX: "every content access is disclosed" includes an exception for legally prohibited disclosure (delayed until permitted). Confirm this wording works for you.
- Gendragoon: zero-knowledge claims must match the actual implementation exactly (keys, filenames, sharing links, recovery).
- Rotten Apple: 18+ age verification and handling of minors' data may trigger specific legal requirements depending on where users live (e.g., children's privacy and age-verification laws).
- Consumer-law requirements for automatic renewal, cancellation, and refunds vary by jurisdiction.
