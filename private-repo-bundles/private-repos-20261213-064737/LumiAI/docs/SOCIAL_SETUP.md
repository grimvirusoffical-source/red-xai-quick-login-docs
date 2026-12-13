# Connecting Lumi AI to YouTube, Twitch, X, Instagram, Threads, TikTok and Kik

Open **LumiAI > Reviews > Connections** (`/vtuber/connections`). Each platform has two options:

* **Connect (API):** the official API, using a developer app that you create once. The client ID, secret and tokens are kept in the macOS Keychain (service "LumiAI", account `social.<platform>:*`), never in a file.
* **Manual login:** the platform's real login page opens in Lumi AI's private browser window, which has its own profile per platform in `~/LumiAI/data/vtuber/browser_profiles/<platform>`. Only you are allowed to open that folder. You type your password there yourself. Lumi AI never sees or stores it, and Chromium encrypts the session cookies with your Keychain. Lumi AI uses that session only where there's no API, such as Kik, or as a posting fallback that opens the composer with the text filled in so you press **Post** yourself. The safety guard blocks purchases, deletes and logouts.

**OAuth redirect URI for every developer app: `http://127.0.0.1:17863/callback`**

## YouTube (Brand Account)
1. In Google Cloud project `lumi-ai-reviews-c046c0`, go to APIs & Services > OAuth consent screen > Audience > **Test users**. Add the Google account that **manages** the brand channel (your redxverify address), not only grimvirusoffical@gmail.com. While the app is in Testing, any account that isn't on this list gets `access_denied`.
2. In YouTube Studio > Settings > Permissions on the brand channel, that account must be **Owner** or **Manager**.
3. In Reviews, press **Connect YouTube**. Pick the redxverify account, then pick the **brand channel** in Google's "Choose an account or brand account" list, and tick every YouTube permission. Lumi AI asks for `youtube.upload`, `youtube` and `youtube.force-ssl`.
4. If you get an error, the Reviews page shows the reason (`access_denied`, `insufficientPermissions`, `youtubeSignupRequired`, `forbidden` or `quotaExceeded`) along with the fix. Details are logged to `~/LumiAI/data/vtuber/logs/youtube.log`.

## Twitch (official Helix API + IRC chat)
1. Go to https://dev.twitch.tv/console/apps, choose **Register Your Application**, set Category: Application Integration and Client type: **Confidential**, and set the OAuth Redirect URL to the URI above.
2. Paste the Client ID and Client Secret into the Twitch card and press **Connect (API)**.
3. Scopes requested: `chat:read chat:edit user:read:chat user:write:chat channel:manage:broadcast channel:read:stream_key clips:edit user:read:email`.
4. **Let Lumi AI read my chat** joins your channel's chat. **Set title** and **Clip that** call Helix.
5. To go live, paste your stream key (Creator Dashboard > Settings > Stream, it starts with `live_`). The server is `rtmp://live.twitch.tv/app/`. The key is stored in the Keychain.

## X / Twitter (OAuth 2.0 with PKCE)
1. In https://developer.x.com, create a Project and App. Under User authentication settings, choose **Read and write**, type **Native App** (public, which uses PKCE) or Web App (confidential), and set the callback to the URI above.
2. Posting requires API access that allows posting. The Free tier can create posts, and uploading video uses the v2 media upload.
3. Paste the OAuth 2.0 Client ID (and the secret, if your app is confidential), then press Connect.

## Instagram (Instagram API with Instagram Login, Meta Graph)
1. You need an Instagram **Business or Creator** account.
2. At https://developers.facebook.com, create an App (type Business) and add the **Instagram** product, choosing "API setup with Instagram login".
3. Meta only accepts **https** redirect URIs. The simplest route is **Generate token** for your account in the app dashboard, then pasting it in the Instagram card under "…or paste a long-lived token". It lasts 60 days. If you have an https redirect, you can use Connect instead.
4. To post Reels, Meta downloads the video from a public link. Lumi AI uploads the clip to your private bucket `lumi-ai-reviews-c046c0-lumi` and gives Meta a 2-hour signed link.
5. While the app is in Development mode, only accounts that hold a role on the app can use it. That's fine for your own account.

## Threads (Threads API, Meta)
This is the same Meta app with the **Threads** use case added. Generate a token in the dashboard (Threads API > Generate access token) and paste it. Scopes: `threads_basic, threads_content_publish, threads_read_replies`. Video posts use the same signed-link flow as Instagram.

## TikTok (Content Posting API)
1. At https://developers.tiktok.com, create an app and add **Login Kit** and **Content Posting API** (turn on Direct Post). Register the redirect URI above (Desktop platform).
2. Paste the **Client key** and secret, then press Connect.
3. Until TikTok audits the app, direct posts can only be **private (SELF_ONLY)**. Lumi AI posts them as private, and you make them public in the TikTok app. You can request an audit to post publicly.

## Kik
Kik has **no public API and no web chat**. The bot platform was shut down. Manual login only opens kik.com in Lumi AI's private browser, and nothing is automated there. Real Kik posting would need the phone app.
