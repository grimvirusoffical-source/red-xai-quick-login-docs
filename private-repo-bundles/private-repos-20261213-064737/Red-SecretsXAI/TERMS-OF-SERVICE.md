> **Template. Have an attorney review this before relying on it.**

# Red-SecretsXAI Terms of Service

**Effective date:** [EFFECTIVE DATE]
**Provider:** Red-XAI LLC ("**Red-XAI**", "**we**", "**us**")
**Contact:** support@infected-nation.com

These Terms of Service ("**Terms**") govern your access to and use of the Red-SecretsXAI software, including the librsx core, SDKs, command-line tools, file formats, packages published under the names `red-xai-encrypt` / `RedXAI.Encrypt` / `com.redxai:red-xai-encrypt`, documentation, websites, and any related support (together, the "**Software**"). By downloading, installing, or using the Software, you agree to these Terms. If you are using the Software on behalf of an organization, you represent that you have authority to bind that organization, and "you" includes it.

## 1. Relationship to the open-source license

The Software's source code is licensed under the **Apache License, Version 2.0** (the "**License**"). Nothing in these Terms restricts any right the License grants you in the source code. If these Terms conflict with the License regarding your rights in the code, the License controls. These Terms add rules about your conduct, responsibilities and our liability to the extent permitted by the License and by law, and they also govern any services, websites, binaries, or support that we provide.

## 2. Nature of the Software

- The Software is **pre-audit**. It has not been independently security-audited, and it may contain defects, including security vulnerabilities.
- The red-X image layer is a visual **obfuscation and transport** layer. Confidentiality depends on the underlying cryptography and on your passwords and keys. The image layer does not hide the existence of data.
- Features, formats and APIs may change between versions.

## 3. Your keys, passwords and data

1. **You alone are responsible** for creating, safeguarding and backing up your passwords, keymaps (`.red-xai-port` folders), recovery keys, and any other key material.
2. **Lost keys mean unrecoverable data.** The Software has no backdoor, master key, escrow or reset function. If you lose your password and your recovery key, or if a keymap is erased (for example by the optional tripwire feature) without a recovery key, **your encrypted data cannot be recovered by anyone, including Red-XAI**.
3. Red-XAI never receives your keys, passwords or plaintext through the Software. We cannot access, recover, decrypt, or reset them.
4. You are responsible for keeping independent backups of any data you care about. You must not rely on the Software as your only copy.
5. The optional tripwire may permanently erase a keymap after repeated failed unlock attempts. You enable it at your own risk.

## 4. Lawful use only

You will use the Software only in compliance with all applicable laws and regulations. You will not use it to:

- commit, facilitate, or conceal any crime, fraud, or violation of law;
- infringe or misappropriate the intellectual-property, privacy, or other rights of anyone;
- distribute malware, ransomware, or any code designed to encrypt, lock, or hold data without the owner's authorization;
- harass, threaten, exploit or harm any person, including minors;
- evade lawful sanctions, export controls, or legal process where doing so is itself unlawful.

We may refuse support or access to any service we operate for any use we reasonably believe violates this Section.

## 5. Export control and sanctions (encryption software)

The Software contains **encryption functionality** and may be subject to export-control and sanctions laws, including the U.S. Export Administration Regulations (EAR) and sanctions administered by the U.S. Office of Foreign Assets Control (OFAC), as well as the laws of other countries. You agree to comply with all such laws.

You represent that you are not located in, or a resident or national of, any country or region subject to comprehensive U.S. sanctions, and that you are not on any U.S. government restricted-party list. You will not export, re-export, or transfer the Software in violation of these laws or for prohibited end uses. Some countries restrict the import or use of encryption. Checking and following the laws where you are is your responsibility. [Owner: confirm export classification / any required notifications before publishing.]

## 6. Disclaimer of warranties

THE SOFTWARE IS PROVIDED **"AS IS" AND "AS AVAILABLE," WITH ALL FAULTS AND WITHOUT WARRANTY OF ANY KIND**. TO THE MAXIMUM EXTENT PERMITTED BY LAW, RED-XAI AND ITS MEMBERS, MANAGERS, EMPLOYEES, CONTRIBUTORS, AND LICENSORS DISCLAIM ALL WARRANTIES, EXPRESS, IMPLIED, OR STATUTORY. THIS INCLUDES ANY WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE, TITLE, NON-INFRINGEMENT, ACCURACY, SECURITY, AND ANY WARRANTIES ARISING FROM COURSE OF DEALING OR USAGE OF TRADE. WE DO NOT WARRANT THAT THE SOFTWARE WILL BE ERROR-FREE, SECURE, OR UNINTERRUPTED, THAT IT WILL PROTECT YOUR DATA AGAINST ANY PARTICULAR ATTACKER, THAT ENCRYPTED DATA OR IMAGES WILL REMAIN DECODABLE, OR THAT DEFECTS WILL BE CORRECTED. YOU ASSUME THE ENTIRE RISK OF USING THE SOFTWARE.

## 7. Limitation of liability

TO THE MAXIMUM EXTENT PERMITTED BY LAW, IN NO EVENT WILL RED-XAI OR ITS MEMBERS, MANAGERS, EMPLOYEES, CONTRIBUTORS, OR LICENSORS BE LIABLE FOR ANY INDIRECT, INCIDENTAL, SPECIAL, CONSEQUENTIAL, EXEMPLARY, OR PUNITIVE DAMAGES, OR FOR ANY LOSS OF DATA, LOSS OF ACCESS TO DATA, LOSS OF KEYS OR PASSWORDS, SECURITY BREACH, BUSINESS INTERRUPTION, LOST PROFITS, OR COST OF SUBSTITUTE GOODS, HOWEVER CAUSED AND UNDER ANY THEORY OF LIABILITY (CONTRACT, TORT INCLUDING NEGLIGENCE, STRICT LIABILITY, OR OTHERWISE), EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGES.

OUR TOTAL AGGREGATE LIABILITY FOR ALL CLAIMS RELATING TO THE SOFTWARE OR THESE TERMS WILL NOT EXCEED THE GREATER OF (A) THE AMOUNT YOU PAID US FOR THE SOFTWARE IN THE 12 MONTHS BEFORE THE CLAIM, OR (B) US $[AMOUNT, e.g. 50].

Some jurisdictions do not allow certain exclusions or limitations. In those jurisdictions, our liability is limited to the fullest extent the law permits.

## 8. Indemnification

You will defend, indemnify, and hold harmless Red-XAI and its members, managers, employees, contributors, and licensors from and against any claims, liabilities, damages, losses, and expenses (including reasonable attorneys' fees) arising out of or related to:

- your use or misuse of the Software;
- your violation of these Terms or of any law, including export-control and sanctions laws;
- your violation of any third-party right;
- any data you encrypt, store, transmit, or lose using the Software.

## 9. Third-party components

The Software may use third-party components (for example numpy, Pillow, Node.js, .NET, or the JDK), which are governed by their own licenses. We are not responsible for third-party software.

## 10. Feedback and contributions

Contributions are governed by [CONTRIBUTING.md](CONTRIBUTING.md) and the License (Section 5, Submission of Contributions). If you send us feedback, we may use it without obligation to you.

## 11. Trademarks

"Red-SecretsXAI", "Red-XAI", and the red-X logo are trademarks of Red-XAI LLC. These Terms grant no right to use them except as described in [NOTICE](NOTICE).

## 12. Termination

These Terms apply for as long as you use the Software. If you materially breach these Terms, we may terminate any services or support we provide to you. This does not revoke rights you hold under the License except as the License itself provides. Sections 3 and 5 through 14 survive termination.

## 13. Governing law and disputes

These Terms are governed by the laws of the State of **[STATE]**, United States, without regard to its conflict-of-laws rules. The state and federal courts located in **[COUNTY], [STATE]** have exclusive jurisdiction, and you consent to venue there. [Optional: arbitration clause / class-action waiver, to be added by counsel.]

## 14. General

- If any provision is held unenforceable, the rest stays in effect.
- Our failure to enforce a provision is not a waiver.
- You may not assign these Terms without our consent; we may assign them in connection with a merger, acquisition, or sale of assets.
- These Terms, together with the License and the [User Agreement](USER-AGREEMENT.md), are the entire agreement on this subject.
- We may update these Terms by posting a new version with a new effective date. Continued use after that date means you accept the changes.

## 15. Contact

Red-XAI LLC · [MAILING ADDRESS] · **support@infected-nation.com**
