# Red-XAI Quick Login — Public Developer Documentation

Use one verified **Red-XAI website account** across GenDragoon Cloud SSD, Red-XAI Vortex, and third-party apps.

**Deployment status:** The standalone Quick Login service implementation and its tests are complete, but the public authorization endpoint requires integration with the existing production Red-XAI website. Until the service is deployed and verified, these API requests are documentation, not a working production login endpoint.

The server's application code is maintained privately by Red-XAI. This public repository contains only documentation and starter clients.

## Quick links

- [API reference](docs/api.md)
- [Security and consent](docs/security.md)
- [Hosting integration prerequisites](docs/deployment.md)
- [Node.js starter](examples/node/quick-login.cjs)
- [Python starter](examples/python/quick_login.py)

After deployment, developers will create apps and receive API keys at:
https://red-xai.com/redxai-connect/developer

Public desktop/mobile clients use a client ID + PKCE and **must not embed a confidential API key**. Confidential backend keys are only issued after signing in to the existing Red-XAI website with MFA. API keys can be rotated or revoked. Connected apps share one Red-XAI user ID but are separately scoped.

Copyright (c) 2026 Red-XAI LLC. Documentation may be linked for approved Red-XAI Quick Login integrations; Red-XAI branding and implementation remain proprietary.
