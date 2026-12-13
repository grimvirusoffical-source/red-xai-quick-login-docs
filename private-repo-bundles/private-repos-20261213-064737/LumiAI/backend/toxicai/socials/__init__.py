"""Lumi 0.5.0: agent social profiles + approved subscriber outreach.

profiles.py   per-agent Socials tab: sites, display name, handle, bio, avatar; sign-up in a private session
queue.py      the Approvals queue for public actions (posts, DMs, going live, first post) + activity log
driver.py     the site driver interface; tests use StubDriver, the app uses a Playwright ephemeral context
outreach.py   find subscription creators, review list, anti-spam rules enforced in code
api.py        /api/socials/*, /api/outreach/*, /api/social-approvals/* (local Mac app only)
"""
