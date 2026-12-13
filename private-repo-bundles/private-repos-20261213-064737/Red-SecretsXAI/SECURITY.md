# Security Policy

## Supported versions

| Version | Supported |
|---|---|
| 0.3.x (packages; core ABI v2, RSX3 format v2) | ✅ |
| 0.2.x | ✅ |
| < 0.2 (RSX1/RSX2 write path, image v1) | ⚠️ Read-compatibility only. Please migrate. |

## Status

Red-SecretsXAI is **pre-audit**. It is built on standard algorithms (Argon2id, ChaCha20-Poly1305, HKDF) with a from-scratch C++ core, and it passes shared test vectors in all SDKs. It has not yet been externally audited. Community review, fuzzing and testing are welcome.

## Reporting a vulnerability

Email **support@infected-nation.com** with the subject `SECURITY: Red-SecretsXAI`. **Please do not open a public issue.**

Include the affected component and version, an impact summary, and reproduction steps or a proof of concept. We aim to acknowledge reports within **[N] business days**, keep you updated, credit you if you wish, and coordinate disclosure (we suggest up to 90 days).

Good-faith research that follows this policy is welcome, and we will not pursue legal action over it. Do not access other people's data or disrupt services.

Full threat model: [docs/security.md](docs/security.md).
