# YouTube setup for "LumiAI Reviews" (one time, ~5 minutes)

LumiAI uses Google's **installed-app (Desktop) OAuth flow with a loopback redirect + PKCE**. That works the same
in the packaged Mac/Windows app and in a dev run: Google redirects to `http://127.0.0.1:<random port>/oauth2callback`,
which LumiAI's backend listens on for the few seconds of sign-in. No public redirect URI or domain is needed.

1. Open Google Cloud Console → project **lumi-ai-reviews-c046c0**.
2. **APIs & Services → Library** → enable **YouTube Data API v3**.
3. **OAuth consent screen** (Google Auth Platform → Branding/Audience):
   - App name `LumiAI Reviews`, support email `grimvirusoffical@gmail.com`.
   - User type **External**. While the app is in *Testing*, add the Google account that owns the channel under
     **Test users** (refresh tokens of apps in Testing expire after 7 days. Publish the app to *In production* to get
     a permanent token. Google may ask for verification because of the `youtube.upload` scope).
   - Scopes: `https://www.googleapis.com/auth/youtube.upload`, `https://www.googleapis.com/auth/youtube`.
4. **Credentials → Create credentials → OAuth client ID → Application type: Desktop app**, name `LumiAI desktop`.
   Download the JSON.
5. In LumiAI → **Reviews** → *YouTube · LumiAI Reviews* → *Set up the Google OAuth client* → paste the JSON →
   **Save client**. The client id/secret go to the macOS Keychain / Windows Credential Manager (keyring), not to disk.
6. Press **Connect YouTube**. A small Google window opens (the system browser inside the desktop app, because
   Google blocks OAuth in embedded webviews). Pick the LumiAI Reviews channel, allow, and the window closes itself.
   The refresh token is stored in the keychain, so the connection survives restarts ("perma sync") until you press
   **Disconnect** (which also revokes it).
7. Press **Fill channel info**: sets the channel description (with *Business inquiries: grimvirusoffical@gmail.com*)
   and keywords.

Not possible through the API (do once in YouTube Studio → Customization): the channel **name/handle** ("LumiAI
Reviews"), the profile picture/banner (use `backend/toxicai/web/brand/`), and the separate *Contact info → Email*
field. Put grimvirusoffical@gmail.com there too.

Upload quota: the default YouTube Data API quota is 10,000 units/day; one upload costs ~1,600 units, so about 6
uploads/day (video + Shorts count separately) until you request more quota.
