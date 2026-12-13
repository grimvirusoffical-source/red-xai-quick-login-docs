"""The nine sites an agent can have a profile on. Only the site's own public sign-up / log-in pages are used."""
from __future__ import annotations

AI_BIO_TAG = "AI agent by GRIM-VIRUS"

# ai_label: where the site's own "automated / AI" label lives. scope=account means a profile setting the
# driver turns on right after sign-up; scope=post means a per-upload disclosure set on every post.
SITES: dict[str, dict] = {
    "x": {"name": "X", "signup": "https://x.com/i/flow/signup", "login": "https://x.com/i/flow/login",
          "home": "https://x.com/home", "profile": "https://x.com/{handle}",
          "ai_label": {"scope": "account", "where": "Settings > Your account > Account information > Automation",
                       "label": "Automated"}},
    "instagram": {"name": "Instagram", "signup": "https://www.instagram.com/accounts/emailsignup/",
                  "login": "https://www.instagram.com/accounts/login/", "home": "https://www.instagram.com/",
                  "profile": "https://www.instagram.com/{handle}/",
                  "ai_label": {"scope": "post", "where": "Post settings > Add AI label", "label": "AI info"}},
    "tiktok": {"name": "TikTok", "signup": "https://www.tiktok.com/signup", "login": "https://www.tiktok.com/login",
               "home": "https://www.tiktok.com/", "profile": "https://www.tiktok.com/@{handle}",
               "ai_label": {"scope": "post", "where": "Upload > More options > AI-generated content",
                            "label": "AI-generated"}},
    "youtube": {"name": "YouTube", "signup": "https://accounts.google.com/signup",
                "login": "https://accounts.google.com/ServiceLogin?service=youtube", "home": "https://www.youtube.com/",
                "profile": "https://www.youtube.com/@{handle}",
                "ai_label": {"scope": "post", "where": "Upload > Altered content", "label": "Altered or synthetic"}},
    "twitch": {"name": "Twitch", "signup": "https://www.twitch.tv/signup", "login": "https://www.twitch.tv/login",
               "home": "https://www.twitch.tv/", "profile": "https://www.twitch.tv/{handle}", "ai_label": None},
    "threads": {"name": "Threads", "signup": "https://www.threads.net/login", "login": "https://www.threads.net/login",
                "home": "https://www.threads.net/", "profile": "https://www.threads.net/@{handle}",
                "ai_label": {"scope": "post", "where": "Post > AI label", "label": "AI info"}},
    "bluesky": {"name": "Bluesky", "signup": "https://bsky.app/", "login": "https://bsky.app/",
                "home": "https://bsky.app/", "profile": "https://bsky.app/profile/{handle}",
                "ai_label": {"scope": "account", "where": "Settings > Moderation > self-label", "label": "bot"}},
    "reddit": {"name": "Reddit", "signup": "https://www.reddit.com/register/", "login": "https://www.reddit.com/login/",
               "home": "https://www.reddit.com/", "profile": "https://www.reddit.com/user/{handle}", "ai_label": None},
    "discord": {"name": "Discord", "signup": "https://discord.com/register", "login": "https://discord.com/login",
                "home": "https://discord.com/app", "profile": "", "ai_label": None},
}
ORDER = tuple(SITES)


def site(p: str) -> dict:
    if p not in SITES:
        raise ValueError(f"unknown site {p!r}")
    return SITES[p]
