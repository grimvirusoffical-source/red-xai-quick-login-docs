# Lumi AI feature round (0.3.0)

Everything lives in the VTuber window (`/vtuber`, opened from the app; `?obs` = transparent overlay for OBS).

- **Reviewer streamer** (sidebar Reviewer, `POST /api/vtuber/review`): opens the page in the streaming box (Electron `<webview>`; iframe/snapshot in browsers/OBS), writes a JSON review script + score with the chat model, performs it line by line (box scrolls, captions, score card).
- **YouTube video** (`POST /api/vtuber/review/{id}/video?autocut=`): ffmpeg composes page screenshot (headless Chrome, scrolled per line) + avatar still (captured from the 3D stage) + caption + score badge + her TTS. Auto-cut trims silence and drops silent segments.
- **Live**: OBS browser source / window capture (recommended) or built-in ffmpeg RTMP push (screen capture; avfoundation on macOS). The stream key is never echoed.
- **Co-host**: hands-free mic with an energy VAD -> faster-whisper -> she replies to you as her creator (`source=cohost`); pauses while she speaks.
- **Mood** (`vtuber/mood.py`): valence/arousal state machine (curious, giddy, mischievous, eerie, sulky, irritated, sleepy), driven by chat sentiment + events, decays to curious, persisted in `mood.json`; shifts pitch/speed, expression bias, idle motion and wording.
- **Evil Lumi** (sidebar toggle, `POST /api/vtuber/mode`): own persona/style/voice/expressions and optional LumiChat adapter (`evil.adapter` = version id) from `tentari.json`; same safety floor.
- **Learning** (`vtuber/learning.py`): on/off toggle (turning it off auto-trains if enough new items). Sources: chat, review explorations, uploads (text/md/json/csv/html/pdf/docx; images via the dataset pipeline; audio/video via ffmpeg + STT), Data & Cloud connections (record tables + text objects). Dedup: sha256 of normalized text + embedding cosine >= 0.93, plus file hashes. SQLite vector store under `<home>/vtuber/learning/`; training = LumiChat QLoRA continuing from the latest adapter.
- **tentari.json** (`<home>/vtuber/tentari.json`): creatorName, creatorUsername, alias, speakingStyle, persona, evil block, custom filter (replaces defaults). Not long-term memory. The safety floor is documented in the file and enforced in `vtuber/safety.py`; it cannot be edited or allow-listed.
- **Idle life** (`vtuber.js`): breathing, noise head micro-motion, saccades, blink variance, speech-triggered gestures (nod/tilt/shake/wave/shrug/lean). v2 has side-tail hair and 8 skirt spring chains with colliders.
- **VTube Studio** (`vtuber/vts.py`): plugin auth on ws://127.0.0.1:8001 (token in `vts.json`), MouthOpen/MouthSmile injection from visemes, expression hotkeys by name (or `expression_hotkeys` in `vts.json`). Stdlib WebSocket client.
- **Collab**: upload a second .vrm; it loads beside Lumi AI (`?collab=<url>` for OBS).
- **v2 face** (`scripts/character/build_tentari_v2.py`): cheek scars smoothed out of the geometry and repainted, normal map flattened there, clean stitched-shut mouth, porcelain white skin, less glossy ORM, 2K textures. `TENTARI_TOON=1` builds `Tentari_v2_toon.vrm` (MToon).

## Safety floor (not removable)
Illegal content, any sexual content involving minors, sexual content in general (platform ToS), doxxing/personal data, threats, self-harm encouragement, hate/slurs targeting protected traits. Checked on chat input, model output, review scripts and everything the learner stores (personal data is redacted).

## LumiAI Reviews (0.3.0 round 2)
- **Site reviewer** (`vtuber/site_review.py`, page `/vtuber/reviews`): private Playwright Chromium inside the app.
  Optional sign-in via the site's *manual* log-in form (skips sign-up / quick sign-in, clicks "Log in manually"-style
  toggles, handles email-then-password). Password used once, never stored. No 2FA. Crawls every same-site page and
  subpage (tree, up to 400), you pick pages or all, then **Review**: scrolls each page, clicks safe controls
  (tabs, accordions, disclosure buttons), never submit/pay/buy/delete/sign out (text filter + in-page submit block +
  network guard), narrates each page, then a whole-site verdict. Output: 1280x720 MP4 with her face bubble +
  1080x1920 Shorts (≤58 s) from the highlights.
- **Stream box** pinned right with live view and status in its corner ("Signing in / Looking / Recording in this box").
- **YouTube** (`vtuber/youtube.py`): Connect (Desktop OAuth loopback + PKCE, refresh token in keyring), auto-upload,
  full metadata (title, description, chapters, highlights, creator credits with socials, business email, tags,
  Sci & Tech category, synthetic-media flag), Shorts, channel info. Setup: `docs/YOUTUBE_SETUP.md`.
- **Face bubble + looks** (`web/vtuber/avatar3d.js`, page `/vtuber/looks`): circular face/upper-body bubble (or full
  body), idle blink + breath, expressions and mouth from her lines. Library with permanent delete, full-page 3D viewer
  (right/left drag rotate, wheel/trackpad zoom), feet pinned to the floor each frame, camera on chest/face.
- **Tripo** (`vtuber/library.py`): text / image / text+image (JPEG/PNG/WebP < 8 MB), new outfit on an existing body
  (texture_model), `v3.1-20260211` with detailed geometry + texture + PBR, always anime Lumi, fully clothed, auto-rig.
- **Voice** (`vtuber/voice.py`): 30–120 s takes, more takes under one name, xAI custom-voice creation if the key
  allows, else paste an 8-char xAI voice id; used by the new `xai` TTS engine.
- **Brand**: `scripts/brand/make_brand.py` → `web/brand/lumiai_reviews_cover.png` (1200²) and `_x_banner.png` (1500x500).
