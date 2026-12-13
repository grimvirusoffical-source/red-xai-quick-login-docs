# Private sign-in

Every sign-in Lumi opens uses a **private window of the Mac's default browser**. It does not use a profile that is already signed in to ChatGPT, YouTube, Twitch, Google, Cloudflare, or anything else.

Lumi asks macOS which app handles `https` links:

1. `LSCopyDefaultApplicationURLForURL`
2. If that fails, `NSWorkspace.urlForApplication(toOpen:)`

Then it launches that app with a new instance:

| Browser | Command |
| --- | --- |
| Chrome, Brave, Arc | `open -na <app> --args --incognito <url>` |
| Edge | `open -na <app> --args --inprivate <url>` |
| Opera | `open -na <app> --args --private <url>` |
| Firefox | `open -na <app> --args -private-window <url>` |
| Safari | no private flag |

Safari (and any browser without one of those flags) does not get `open` at all. Inside the Lumi app the sign-in is an Electron window on a non-persistent partition (`lumi-login-…`, never `persist:` and never the shared default session). Outside the app, the same sign-in uses `ASWebAuthenticationSession` with `prefersEphemeralWebBrowserSession`. The OAuth redirect is still the localhost loopback, or the custom scheme the flow already used.

This covers YouTube and Twitch OAuth, the other social Connect buttons, Data & Cloud OAuth, Cloudflare tunnel login, and `webbrowser.open`. Lumi Connect (Sign in with ChatGPT) calls `webbrowser.open` from its own process; importing Lumi replaces that with this private opener, so it is covered when that code is present. cloudflared's own `open` is hidden on `PATH` during tunnel login so it cannot pop the normal profile.

The window is only for the sign-in page. Lumi still does not read cookies, history, or saved passwords.
