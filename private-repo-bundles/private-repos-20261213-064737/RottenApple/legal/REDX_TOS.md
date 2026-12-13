# RedX Terms of Service

**DRAFT - have a lawyer review before publishing**

**Effective date:** [TBD by Josh]
**Publisher:** GrimVirus ("GrimVirus", "we", "us", "our")
**Legal entity name and registered address:** [TBD by Josh]

These Terms of Service ("Terms") govern your use of RedX, a database platform that you can self-host for free or use as a hosted service operated by GrimVirus, together with its websites, dashboards, APIs, and related services (the "Service"). By downloading, installing, creating an account, or using RedX, you agree to these Terms. If you are using RedX on behalf of an organization, you confirm that you are authorized to accept these Terms for it.

---

## 1. Definitions

- **Self-hosted RedX:** RedX software you install and run on your own hardware or servers.
- **Hosted RedX:** RedX instances, databases, and services run by GrimVirus on its infrastructure.
- **Customer Data:** the data, schemas, files, queries, and other content you or your users store in or process through RedX.
- **Connected Backend:** any external database or storage service you connect to RedX, including Gendragoon or databases run by other providers.
- **Owner:** GrimVirus and the people it authorizes to operate and administer the Service.

## 2. Eligibility and age rules

1. You must be at least [TBD by Josh] years old (or the minimum age required in your country, if higher) to create a RedX account, and at least 18 (or the age of majority where you live) to purchase a hosted plan.
2. If you are under the age of majority, you may use the Service only with the permission and involvement of a parent or legal guardian, who agrees to these Terms on your behalf.
3. You may not use the Service if you have been permanently banned from it, or if you are prohibited from receiving it under applicable law.

## 3. Accounts and security

1. Provide accurate registration and billing information and keep it up to date.
2. You are responsible for all activity on your account, including activity by team members, applications, and API keys you authorize.
3. Keep passwords, API keys, database credentials, and connection strings secure. Use strong, unique credentials and enable any additional security features we offer. Rotate any credential you believe has been exposed.
4. You are responsible for configuring access controls, network rules, and permissions on your databases. Tell us immediately at support@infected-nation.com if you suspect unauthorized access.
5. You may not sell, transfer, or share your account except as part of a team feature we provide.

## 4. Acceptable use and prohibited conduct

You agree not to, and not to help anyone else to:

1. Store, process, or distribute content or data that is illegal, or that you do not have the right to store or process.
2. Store or distribute child sexual abuse material or any content that exploits or endangers children. We report such content to the appropriate authorities.
3. Use the Service to host or distribute malware, run phishing operations, operate networks of compromised devices or command-and-control servers, or conduct attacks on any system or network.
4. Store stolen data, leaked credentials, or personal data collected without a lawful basis.
5. Send spam or support spam operations.
6. Run workloads that degrade the Service for others, such as cryptocurrency mining, unreasonable resource use, or deliberately exceeding your plan's limits.
7. Probe, scan, or test the vulnerability of the Service or other customers' instances, or bypass security or isolation controls, without our written permission.
8. Reverse engineer, resell, or sublicense hosted RedX except as permitted by these Terms or by law.
9. Harass, threaten, or abuse other users or our staff, including in support and community channels.
10. Evade a ban, strike, or other enforcement action, including by creating new accounts or changing IP addresses or devices.

Use of self-hosted RedX is also subject to the RedX software license, which is [TBD by Josh].

## 5. Automatic moderation

For hosted RedX and our websites, we use automated systems to detect abuse, including unusual traffic, resource abuse, attack patterns, spam, known malicious files, and suspicious logins. Automated systems may throttle or pause workloads, block traffic, restrict features, issue a strike, or flag activity for manual review by the Owner. Automated systems do not run on self-hosted RedX instances. If you believe an automated decision was wrong, you can appeal it (see Section 8).

## 6. Strikes

1. When you violate these Terms, we may issue a strike against your account, automatically or manually.
2. Strikes may lead to escalating consequences, such as feature restrictions, suspended instances, or a permanent ban. The number of strikes that triggers each consequence is [TBD by Josh], and strikes expire after [TBD by Josh] unless the violation was severe.
3. We may take immediate action, including suspension or termination, for severe violations such as illegal content, attacks on other systems, or activity that threatens the security or stability of the Service.
4. We will tell you when a strike is issued and the reason for it, unless doing so would be unlawful or would compromise safety or an investigation.

## 7. Manual enforcement actions

The Owner may take any of the following actions, for a fixed period (timed) or permanently, based on the severity of the violation:

- **Kick:** ending active sessions or disconnecting clients from the Service.
- **IP ban:** blocking access from one or more IP addresses or ranges.
- **Device ban:** blocking access from one or more devices, identified using the device information described in Section 9.
- **Full ban:** blocking your account, associated accounts, IP addresses, and devices.
- **Account termination:** permanently closing your account and hosted instances.

We may also suspend specific databases or instances, revoke API keys, or block connections to a Connected Backend. Where practical and lawful, we will give you notice and an opportunity to export your data before deleting it (see Section 17).

## 8. Appeals

1. You can appeal any strike, automated decision, or manual action by emailing **support@infected-nation.com** within [TBD by Josh] days of the action. Include your account name, the action, and why you believe it was wrong.
2. The Owner reviews each appeal and will either **accept** it (reversing or reducing the action) or **decline** it (keeping the action in place). We aim to respond within [TBD by Josh] days.
3. The Owner's decision on an appeal is final within the Service, but it does not limit any rights you have under applicable law.

## 9. Logging of IP addresses and devices

For hosted RedX, our websites, and account services, we log:

- IP addresses that access accounts, dashboards, APIs, and hosted databases;
- device and client information, such as operating system, browser or client type and version, and device identifiers;
- login times, sessions, API key usage, and security events; and
- operational metrics, such as query volume, resource usage, and errors.

We use these logs for security, abuse prevention, enforcing bans and strikes, billing, troubleshooting, and capacity planning. Self-hosted RedX does not send these logs to us unless you enable optional reporting features ([TBD by Josh: confirm whether self-hosted RedX sends any telemetry, update checks, or license checks]).

## 10. Owner access to data

**Hosted RedX.** Please read this section carefully. The Owner has **technical and administrative access to all data stored in hosted RedX**, including Customer Data. We access Customer Data only where needed to operate, maintain, back up, secure, and support the Service, to investigate suspected violations of these Terms, to respond to your requests, or to comply with law.

- **Every access to the content of Customer Data by the Owner is recorded in an audit log**, including who accessed it, when, what was accessed, and why.
- **Every such access is disclosed to the affected account holder.** Disclosure is made through [TBD by Josh: e.g., dashboard audit log, email notice, or both] within [TBD by Josh]. Where the law prohibits disclosure (for example, under a court order), we will disclose the access as soon as we are legally permitted to.
- Automated system processes that do not involve a person viewing your content (such as backups, replication, and storage maintenance) are [TBD by Josh: confirm whether these are logged and disclosed in the same way].

**Self-hosted RedX.** GrimVirus has no access to data in self-hosted RedX instances you run on your own infrastructure.

**Connected Backends.** If you connect a Connected Backend to hosted RedX, the Owner may be able to access data that passes through or is cached by hosted RedX, and access to that data is logged and disclosed in the same way. Data held inside a Connected Backend is governed by that provider's terms.

**Infrastructure.** Hosted RedX runs on devices owned and operated by GrimVirus and on virtual private servers (VPSs) rented from third-party providers. Those providers may have physical or administrative access to the underlying hardware under their own terms. The providers and the locations of our servers are [TBD by Josh].

## 11. Plans, subscriptions, billing, cancellation, and refunds

1. **Self-hosted RedX** is free to use under the RedX software license.
2. **Hosted plans.** Hosted RedX is offered on the following monthly plans:

   | Plan | Monthly price (USD) | Annual price | Included resources |
   |---|---|---|---|
   | Basic | $20 / month | [TBD by Josh] | [TBD by Josh] |
   | Bronze | $45 / month | [TBD by Josh] | [TBD by Josh] |
   | Silver | $60 / month | [TBD by Josh] | [TBD by Josh] |
   | Gold | $80 / month | [TBD by Josh] | [TBD by Josh] |
   | Platinum | $90 / month | [TBD by Josh] | [TBD by Josh] |
   | Emerald | $100 / month | [TBD by Josh] | [TBD by Josh] |

   Annual billing options are available for each plan. Prices exclude applicable taxes, which are [TBD by Josh]. Currency is [TBD by Josh: confirm USD].
3. **Payment processing.** Payments are handled by a third-party payment processor, which is [TBD by Josh]. Its terms may also apply.
4. **Automatic renewal.** Plans renew automatically at the end of each monthly or annual billing period until cancelled. We will charge the payment method on file at each renewal.
5. **Cancellation.** You can cancel at any time by [TBD by Josh: cancellation method] or by emailing support@infected-nation.com. Cancellation takes effect at the end of the current billing period, and your hosted service continues until then.
6. **Refunds.** Our refund policy, including for annual plans and partial periods, is [TBD by Josh]. Nothing in these Terms limits any refund rights you have under applicable consumer law.
7. **Upgrades, downgrades, and overages.** How plan changes are prorated and how usage above plan limits is handled is [TBD by Josh].
8. **Non-payment.** If payment fails, we may suspend hosted instances after [TBD by Josh] days' notice and delete data after a further [TBD by Josh] days.
9. **Price changes.** We will give at least [TBD by Josh] days' notice of price changes, which take effect at your next renewal.

## 12. User content and licenses

1. **Your data.** You keep all rights to your Customer Data. You are responsible for it, including having the right to store it, its accuracy, and compliance with laws that apply to it (such as data protection laws for personal data you store).
2. **License to us.** You grant GrimVirus a limited, non-exclusive license to host, store, copy, transmit, back up, and process Customer Data only as needed to provide, secure, and support the Service and as described in Section 10. We do not sell Customer Data or use it for advertising.
3. **Feedback.** If you send us suggestions or feedback, we may use them without obligation to you.
4. **Software.** RedX software, including self-hosted RedX, is licensed, not sold, under the RedX software license ([TBD by Josh]). GrimVirus keeps all rights not expressly granted.
5. **Data processing terms.** If you store personal data of others in hosted RedX, a data processing agreement may be required. [TBD by Josh: whether to offer a data processing agreement.]

## 13. Third-party databases and Connected Backends

1. You may connect other databases and storage services to RedX as backends, including Gendragoon and databases run by other providers.
2. Connected Backends are provided by their own operators under their own terms. GrimVirus does not control them and is not responsible for their availability, security, performance, data loss, costs, or privacy practices.
3. You are responsible for having the right to connect each Connected Backend, for the credentials you provide, and for any charges from its provider.
4. Credentials you provide for Connected Backends are stored by hosted RedX [TBD by Josh: describe how credentials are stored, e.g., encrypted at rest].
5. **Gendragoon as a backend.** When you use Gendragoon as a storage provider for RedX, the Gendragoon Terms of Service also apply to that data. Data encrypted in a Gendragoon vault remains unreadable to GrimVirus; however, data that hosted RedX reads, decrypts, or caches in order to work with it is subject to Section 10 of these Terms.

## 14. Backups, availability, and no warranty

1. You are responsible for keeping your own backups of Customer Data. Any backups we keep are for our operational use and are not a guarantee that data can be restored. Backup frequency and retention are [TBD by Josh].
2. Hosted RedX runs on owner-operated devices and rented VPSs and may experience downtime, maintenance, hardware failure, or data loss. Any service level commitment is [TBD by Josh]; unless one is published, no uptime is guaranteed.
3. The Service, including self-hosted RedX, is provided **"as is" and "as available"**. To the fullest extent permitted by law, we disclaim all warranties, express or implied, including warranties of merchantability, fitness for a particular purpose, title, non-infringement, and that the Service will be uninterrupted, secure, or error-free, or that data will not be lost or corrupted.
4. We may change, suspend, or discontinue any part of the Service. If we discontinue hosted RedX, we will give at least [TBD by Josh] days' notice so you can export your data.

## 15. Limitation of liability

To the fullest extent permitted by law:

1. GrimVirus will not be liable for any indirect, incidental, special, consequential, or punitive damages, or for loss of data, profits, revenue, business, or goodwill, arising from or related to the Service, a Connected Backend, or self-hosted RedX.
2. GrimVirus's total liability for any claim related to the Service is limited to the amount you paid for hosted RedX in the [TBD by Josh] months before the claim arose, or [TBD by Josh] if you have not paid anything.
3. Some jurisdictions do not allow certain limitations, so some of these limits may not apply to you.

## 16. Indemnity

You agree to defend and indemnify GrimVirus against claims, losses, and expenses (including reasonable legal fees) arising from your Customer Data, your use of Connected Backends, your breach of these Terms, or your violation of law or anyone's rights.

## 17. Termination

1. You may cancel your plan and delete your account at any time.
2. We may suspend or terminate your account or instances as described in Sections 6, 7, and 11, or if we discontinue the Service.
3. After termination for any reason other than a severe violation or legal requirement, you will have [TBD by Josh] days to export your Customer Data. After that, we may permanently delete it, including from backups within [TBD by Josh].
4. Sections that by their nature should survive termination (including disclaimers, limitation of liability, indemnity, and governing law) will survive.

## 18. Changes to these Terms

We may update these Terms from time to time. If a change is material, we will give notice through the dashboard or by email at least [TBD by Josh] days before it takes effect, unless the change is required by law or for security. Continuing to use the Service after changes take effect means you accept them. If you do not accept a material change, you may cancel before it takes effect and request a refund of any prepaid, unused period as described in [TBD by Josh].

## 19. Governing law and disputes

These Terms are governed by the laws of [TBD by Josh], without regard to conflict-of-law rules. Disputes will be resolved in the courts of [TBD by Josh], unless applicable law gives you the right to bring claims elsewhere. [TBD by Josh: whether to include arbitration or a class-action waiver.]

## 20. Support and community

- **Support email:** support@infected-nation.com - for appeals, bug reports, and any other issues with the Service.
- **Discord:** https://discord.gg/8ESRPHcu2 - our support server, which is also the community Discord for RedX and other GrimVirus products.

Discord is a third-party service with its own terms. Do not post credentials, connection strings, or sensitive data in Discord. Formal appeals should be sent by email so they can be tracked.

## 21. Contact

GrimVirus
Email: support@infected-nation.com
Mailing address: [TBD by Josh]

---

## 22. Privacy Notice (RedX)

This notice summarizes how GrimVirus handles personal data for RedX. [TBD by Josh: confirm whether a separate full privacy policy will be published.]

**What we collect**
- Account data: name or username, email address, password (stored in hashed form), team members, and settings.
- Billing data: plan, billing history, and limited payment details from the payment processor ([TBD by Josh]); we do not store full card numbers.
- Technical data: IP addresses, device and client information, logs, API key usage, and security events (see Section 9).
- Customer Data in hosted RedX, which we handle as described in Sections 10 and 12.
- Support and appeal correspondence.

**Why we use it**
To provide, secure, bill, and support the Service, prevent abuse, enforce these Terms, and meet legal obligations.

**Owner access**
The Owner can access all data in hosted RedX. Every access to the content of Customer Data is audit-logged and disclosed to the account holder, as described in Section 10. We have no access to self-hosted RedX data.

**Who we share it with**
Service providers that help us run the Service (such as VPS hosting and payment providers), Connected Backend providers you choose to connect, and authorities when required by law or to protect safety. We do not sell personal data.

**Retention**
We keep account data for as long as your account is active and for [TBD by Josh] afterwards, keep logs for [TBD by Josh], and keep audit logs of Owner access for [TBD by Josh], unless a longer period is required for legal, security, or enforcement reasons.

**Your choices and rights**
You can access, correct, export, or delete your account data and Customer Data, and you may have additional rights under the laws where you live. Contact support@infected-nation.com to make a request.

**Children**
We do not knowingly collect personal data from children below the minimum age in Section 2 without appropriate parental involvement.
