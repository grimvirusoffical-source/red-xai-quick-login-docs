# Email (shared SMTP sender)

Package `rottenapple/mailer` is a small, standard-library-only SMTP sender. Rotten Apple uses it through
`racore.SMTPSender`; RedX, Gendragoon and QuickLaunch can import it as is (or copy the four files: it has no
dependencies outside the Go standard library).

## What it does

| Area | Rule |
|---|---|
| TLS | Always. `starttls` (port 587) refuses a server that does not offer STARTTLS; `tls` (port 465) is implicit TLS. Certificates verified against the host, TLS 1.2+. No plaintext mode exists. Credentials are only sent after TLS. |
| Password | Never a config field, flag or file. Read from the environment variable `SUPPORT_EMAIL_PASSWORD` (configurable name) at send time. Error text and log lines are scrubbed of it. |
| Injection | CR/LF in the recipient or subject, multiple recipients, or display-name forms are refused (`ErrBadMessage`). Bodies are quoted-printable, subjects RFC 2047. |
| Rate limits | 5 messages per recipient per hour and 60 per minute overall by default (`ErrRateLimited`). |
| Log | Every attempt is recorded to an `EventLog` (`FileLog` JSON lines mode 0600, or `MemLog`): `sent`, `bounced` (a permanent 5xx from the server, e.g. 550 unknown user), `error`, `rate_limited`, `refused`. Recipients are masked (`s******@infected-nation.com`) plus a short hash; no bodies. |
| Templates | `password_reset`, `email_verify`, `twofa_setup_link`, `moderation_notice`, `appeal_update`, `test`; products add or replace with `Templates.Add`. Missing fields are an error, never an empty link. |
| Development | `mailer.LogSender` (and `racore.LogSender`) write the message to the log and send nothing. This stays the development default; `ra-core serve` only sends real email with `--smtp-host`. |

Not built: reading asynchronous bounces (DSN messages that arrive in the support mailbox later). Those land
in the mailbox; a reader for them is future work.

## infected-nation.com

Looked up 2026-10-19 (DNS over HTTPS, dns.google):

- MX: `aspmx.l.google.com` (10), `alt1..alt4.aspmx.l.google.com`: the domain's mail is **Google Workspace**.
- SPF: `v=spf1 include:_spf.google.com ~all` (Google may send for the domain).
- No `autoconfig.` / `autodiscover.` hosts and no `_submission(s)._tcp` SRV records.
- No DKIM key at `google._domainkey` and no `_dmarc` record were found. **Josh:** turn on DKIM signing in the
  Google Admin console (Apps > Google Workspace > Gmail > Authenticate email) and add a DMARC record
  (start with `v=DMARC1; p=none; rua=mailto:support@infected-nation.com`), or store mail may land in spam.

So the submission server is Google's: **`smtp.gmail.com`, port 587 STARTTLS (or 465 TLS)**, user
`support@infected-nation.com`, and the password must be a Google **app password** for that mailbox (2-Step
Verification on), not the normal account password. `mailer.DefaultInfectedNation()` holds these settings.

## Running it

```
SUPPORT_EMAIL_PASSWORD=... ra-core serve ... --smtp-host smtp.gmail.com --smtp-log /var/log/ra/mail.jsonl
ra-core email-test --to support@infected-nation.com     # one test message
```

`--smtp-host` and `--dev-email-log` are mutually exclusive; `--smtp-host` without the environment variable
refuses to start.

## Test send (2026-10-19)

One test send from support@infected-nation.com to support@infected-nation.com was attempted from the build
box with `ra-core email-test`. It was **not delivered**: the box cannot open outbound SMTP connections
(`dial tcp …:587: i/o timeout`; ports 25, 465 and 587 are all blocked from this network). No message
reached the server; the password was never sent. Run the same command on a machine that allows outbound
587 to finish the check.
