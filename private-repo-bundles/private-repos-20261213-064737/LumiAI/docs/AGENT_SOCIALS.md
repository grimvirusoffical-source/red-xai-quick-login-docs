# Agent socials and subscriber outreach (0.5.0)

## Agent profiles (Agents > pick an agent > Socials)
- Pick the agent's sites (X, Instagram, TikTok, YouTube, Twitch, Threads, Bluesky, Reddit, Discord), display name,
  handle, bio and avatar (an image in the agent's workspace). The bio always ends with "AI agent by GRIM-VIRUS".
- **Sign up in private window** opens the site's own sign-up page through `private_browser.open_login`: an incognito /
  InPrivate / private window of the default browser, or a non-persistent Electron window. Your own profile and
  accounts are never used. **Let the agent sign up** fills the same page in an ephemeral Playwright context
  (`browser.new_context()`, never a persistent profile).
- Logins use the stored sign-up identity (Keychain `LumiAI` / `site-login:default`), plus-addressed per agent and
  site, and are saved to the Keychain as `agent-social:<agent>:<site>`. They are never written to JSON, logs or the API.
- A phone, 2FA or captcha step pauses that account and adds a **Needs you** item to Approvals. Lumi never tries
  to defeat a captcha.
- The site's AI / automated label is turned on where one exists (X "Automated", Bluesky self-label: account level;
  Instagram/Threads "AI info", TikTok "AI-generated", YouTube "Altered or synthetic": on every post).

## What waits for you (Agents > Approvals)
| Action | Rule |
| --- | --- |
| browse, follow, like | runs right away, logged |
| post, reply | waits, unless the agent's **Auto-approve posts** is on (off by default) |
| first post on any account | always waits |
| DM, go live, outreach invite | always waits; auto-approve never covers them |

Every action, decision and result goes to the agent's activity log.

## Outreach (Agents > Outreach)
Finds public profiles that sell subscriptions (Patreon, OnlyFans links, Twitch subs, X paid subs, YouTube
memberships, Ko-fi, Buy Me a Coffee). Musicians (Spotify, SoundCloud, Bandcamp, Apple Music links or a music bio)
can be switched on or off. The review list shows the profile link, platform, why it matched and the public
subscriber count if the page shows one.

Rules enforced in `backend/toxicai/socials/outreach.py` (`check_send` runs again right before each send):
1. You approve the person, then the exact message. Editing after approval voids it.
2. One invite per person, ever, deduped across platforms by every public profile they link.
3. No follow-ups by default; at most one if you switch it on, between day 5 and day 14.
4. Permanent do-not-contact: declined, blocked, said stop, or no answer within 14 days. There is no "remove".
5. Daily cap per sending account: 10 by default, 25 max, with 6-20 minutes of random spacing.
6. Every message says it's from an AI agent and has an opt-out; the invite link is the setting, not hardcoded.
7. A site that rate-limits pauses that account for 24 hours. Discovery reads public pages only (robots.txt respected).
