> **Template. Have an attorney review this before relying on it.**

# Red-SecretsXAI End-User Agreement

**Effective date:** [EFFECTIVE DATE]
**Between:** Red-XAI LLC ("**Red-XAI**", "**we**") and you, the individual or entity installing or using Red-SecretsXAI ("**you**").
**Contact:** support@infected-nation.com

This User Agreement covers your use of Red-SecretsXAI applications, command-line tools, SDKs, and packages (the "**Software**"). It works together with the [Terms of Service](TERMS-OF-SERVICE.md). The source code is licensed under the [Apache License 2.0](LICENSE), and nothing here limits the rights that License grants you in the code. By installing, running, or integrating the Software, you agree to this Agreement.

## 1. What you're getting

The Software encrypts data with the librsx cryptographic core and can render ciphertext as red-X images. It is **pre-audit**: it has not been independently security-audited. Community testing is welcome, but you must decide for yourself whether it fits your needs.

## 2. Acknowledgements you make

By using the Software, you acknowledge and agree that:

1. **You hold the only keys.** Your password, keymap (`.red-xai-port`), and 256-bit recovery key are generated and kept on your side. Red-XAI never receives them.
2. **Lost keys = unrecoverable data.** If you lose your password *and* your recovery key, or your keymap is destroyed without a recovery key, your encrypted data is **permanently lost**. There is no backdoor, reset or recovery service, and Red-XAI cannot help.
3. **You will back up.** You will keep the recovery key and the `.red-xai-port` folder in safe, separate places, and you will keep independent backups of important data.
4. **The tripwire can erase.** If you enable the tripwire, repeated failed unlocks will permanently erase the password keymap. You enable it at your own risk.
5. **Images are fragile and not secret by themselves.** Red-X PNGs must be kept lossless. Compression, resizing, screenshots or printing can make them undecodable. The image layer is obfuscation on top of encryption; it does not hide that data exists.
6. **Security depends on you, too.** Weak passwords, compromised devices, malware, or leaving sessions open can defeat any encryption.

## 3. Your obligations

You agree to:

- use the Software only for lawful purposes and in compliance with all applicable laws, including privacy, data-protection, export-control, and sanctions laws;
- not use the Software to create, distribute or operate ransomware, malware, or any tool that encrypts or locks data you don't have authority over;
- not use the Software to conceal evidence of a crime or to obstruct lawful process where that is unlawful;
- comply with the export-control and sanctions provisions in Section 5 of the Terms of Service. The Software includes encryption and may be regulated as such;
- keep all copyright, license, and trademark notices intact when redistributing (see [NOTICE](NOTICE)).

## 4. Developers integrating the SDKs

If you build products on the Software:

- You are responsible for your product, your users, your security review, and your compliance (including any export classification of your product).
- You must not represent your product as made, endorsed or certified by Red-XAI, or use the Red-SecretsXAI / Red-XAI names or red-X logo as your branding, without written permission.
- You must clearly tell your users that lost keys mean unrecoverable data.

## 5. No warranty

THE SOFTWARE IS PROVIDED **"AS IS," WITH ALL FAULTS, AND WITHOUT WARRANTY OF ANY KIND**, express, implied or statutory, including merchantability, fitness for a particular purpose, title, non-infringement, security, and data integrity. Red-XAI does not warrant that the Software is free of vulnerabilities, that it will resist any particular attack, or that encrypted data or images will always be recoverable.

## 6. Limitation of liability

TO THE MAXIMUM EXTENT PERMITTED BY LAW, RED-XAI AND ITS MEMBERS, MANAGERS, EMPLOYEES, CONTRIBUTORS, AND LICENSORS WILL NOT BE LIABLE FOR ANY INDIRECT, INCIDENTAL, SPECIAL, CONSEQUENTIAL, EXEMPLARY, OR PUNITIVE DAMAGES, OR FOR ANY LOSS OF DATA, LOSS OF KEYS OR PASSWORDS, INABILITY TO DECRYPT, SECURITY INCIDENT, OR LOST PROFITS, ARISING FROM OR RELATED TO THE SOFTWARE, UNDER ANY THEORY OF LIABILITY, EVEN IF ADVISED OF THE POSSIBILITY. TOTAL LIABILITY WILL NOT EXCEED THE GREATER OF THE AMOUNT YOU PAID FOR THE SOFTWARE IN THE PRIOR 12 MONTHS OR US $[AMOUNT, e.g. 50].

## 7. Indemnification

You will defend, indemnify, and hold harmless Red-XAI and its members, managers, employees, contributors, and licensors from any claims, damages, losses, and expenses (including reasonable attorneys' fees) arising from:

- your use of the Software;
- your products built on it;
- your breach of this Agreement or the Terms of Service;
- your violation of any law or third-party right.

## 8. Privacy

The Software runs locally and does not send your keys, passwords or plaintext to Red-XAI. [Owner: describe any telemetry, update checks, or online services, such as the optional RSX2 server-key feature, or state "none".] If you contact support, we will use the information you send only to respond.

## 9. Term and termination

This Agreement lasts while you use the Software. It ends automatically if you materially breach it, except that the rights you hold in the source code under the Apache License 2.0 are governed by that License. Sections 2 and 5 through 11 survive.

## 10. Governing law

This Agreement is governed by the laws of the State of **[STATE]**, United States, without regard to conflict-of-laws rules. Exclusive venue lies in the state and federal courts of **[COUNTY], [STATE]**.

## 11. Changes and entire agreement

We may update this Agreement by posting a new version with a new effective date. This Agreement, the Terms of Service, and the License are the entire agreement on this subject. If any part is unenforceable, the rest remains in effect.

## 12. Contact

Red-XAI LLC · [MAILING ADDRESS] · **support@infected-nation.com**
