# Cloudflare Tunnel

Lumi's backend listens on `127.0.0.1:7860` only. Electron keeps talking to that address. Nothing is bound on the LAN. The way in from anywhere else is a **named** Cloudflare Tunnel with Cloudflare Access in front of it.

Quick tunnels and `trycloudflare.com` hostnames are not used for this.

## What you do once

1. Use a Cloudflare account that owns the domain you want, with the domain's nameservers on Cloudflare.
2. Open [Zero Trust](https://one.dash.cloudflare.com/) and note the team name. The host Lumi needs is `<team>.cloudflareaccess.com`.
3. Install the connector on the Mac:

```bash
brew install cloudflared
```

4. In Zero Trust, create an **Access application**:
   - Type: self-hosted.
   - Domain: the hostname you will type into Lumi, for example `lumi.example.com`. Session uses HTTPS only.
   - Copy the **Application Audience (AUD)** tag.
   - Add one policy: Action **Allow**, Include **Emails**, and put your email only. Leave the default as **Block**.
5. In Lumi, open **Settings → Remote access**. Enter that hostname, the team host, the AUD, and the same email. Press **Connect Cloudflare**.
6. Lumi runs `cloudflared tunnel login` and opens the sign-in URL in a **private** window of the Mac's default browser (see [PRIVATE_SIGN_IN.md](PRIVATE_SIGN_IN.md)). Sign in as the Cloudflare account that owns the domain. Lumi then creates a tunnel named `lumi`, adds the DNS route, and starts it. cloudflared's own `open` is hidden so it cannot use the normal profile.

The public URL is `https://<hostname>`. Cloudflare Access asks for your identity before a request is allowed through. The tunnel itself uses QUIC (TLS) to Cloudflare. The last hop is `http://127.0.0.1:7860` on the Mac and does not leave the machine. Do not turn on `noTLSVerify`, and do not put Lumi's origin on a public port.

## What stays on the Mac

The origin certificate and the tunnel credentials (account tag, tunnel id, tunnel secret) are stored in the macOS Keychain under the service `LumiAI`:

- `cloudflare-origin-cert`
- `cloudflare-tunnel-credentials`

They are not written into the git repo, the app bundle, settings, or the remote-access state file. While `cloudflared` is running, Lumi writes a `0600` credentials file under `~/LumiAI/runtime/cloudflared/` and deletes it when the tunnel stops. The Keychain copy is the one that is kept.

Lumi starts the tunnel with the backend and stops it when the backend exits. Every few seconds it checks cloudflared's local `/ready` endpoint and restarts the process if that drops.

A request that is not from Lumi on this Mac — including one that arrives through the tunnel, which dials `127.0.0.1` — must carry `Cf-Access-Jwt-Assertion`. Lumi checks the signature against `https://<team>.cloudflareaccess.com/cdn-cgi/access/certs`, and checks the issuer, the expiry, the application AUD, and the email. Anything else is rejected. The local access token is not a substitute.

Live start, live stop, and emergency stop are refused on that path. They only run from Lumi on this Mac.

## On the Mac, after Connect

- Keychain Access shows `LumiAI` / `cloudflare-tunnel-credentials`. `~/LumiAI/runtime/remote-access.json` has the hostname and the AUD, not the tunnel secret.
- `https://<hostname>` asks for Access as you, then Lumi loads. A private window that is not you does not.
- From that browser, starting or stopping a live show is refused.
- Quit Lumi and open her again. The tunnel comes back without another login.
- `lsof -nP -iTCP:7860 -sTCP:LISTEN` shows `127.0.0.1` only.
