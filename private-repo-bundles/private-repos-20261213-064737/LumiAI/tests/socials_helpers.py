"""Shared fakes for the 0.5.0 socials / outreach tests. Nothing here touches the network."""
import random
import time

from toxicai.agents.store import Store
from toxicai.cloudsync.secrets import MemoryKeyring, SecretStore
from toxicai.socials.api import Service
from toxicai.socials.driver import StubDriver

SIGNUP_PW = "stub-signup-password-not-real"


class Clock:
    def __init__(self, t=1_800_000_000.0):
        self.t = t

    def __call__(self):
        return self.t

    def advance(self, seconds):
        self.t += seconds


def make_service(tmp_path, driver=None, opener=None, search_fn=None, read_fn=None):
    store = Store(tmp_path / "agents")
    kr = MemoryKeyring()
    secrets = SecretStore(kr)
    secrets.set("site-login:default", "password", SIGNUP_PW)
    drv = driver or StubDriver()
    opened = []

    def fake_open(url):
        opened.append(url)
        return {"opened": True, "mode": "ephemeral", "browser": "", "via": "electron"}

    clock = Clock()
    svc = Service(store, secrets=secrets, opener=opener or fake_open, driver_factory=lambda aid: drv,
                  clock=clock, rng=random.Random(7), search_fn=search_fn, read_fn=read_fn)
    svc.test = {"driver": drv, "opened": opened, "clock": clock, "keyring": kr, "secrets": secrets}
    return svc


def add_agent(svc, aid="scout-abc123", name="Scout"):
    svc.store.put({"id": aid, "name": name, "goal": "", "tools": [], "status": "idle", "created": time.time()})
    return aid


def activate(svc, aid, *sites):
    svc.profiles.update(aid, {"sites": {p: {"enabled": True} for p in sites}})
    for p in sites:
        svc.profiles.mark_active(aid, p)
