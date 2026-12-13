"""Read-only live-chat listeners. Nothing here can post to chat.

Twitch: anonymous IRC login (NICK justinfanNNNN, no token) to irc.chat.twitch.tv, JOIN #channel, parse PRIVMSG.
YouTube: YouTube Data API v3 with the user's API key (videos.list -> activeLiveChatId, then liveChatMessages.list
polling at the interval the API asks for)."""
from __future__ import annotations

import random
import re
import socket
import ssl
import threading
import time
from typing import Callable

import requests

PRIV = re.compile(r"^(?:@(?P<tags>\S+) )?:(?P<nick>[^!\s]+)!\S+ PRIVMSG #(?P<chan>\S+) :(?P<msg>.*)$")


def parse_twitch_line(line: str) -> dict | None:
    m = PRIV.match(line.rstrip("\r\n"))
    if not m:
        return None
    tags = dict(t.split("=", 1) for t in (m.group("tags") or "").split(";") if "=" in t)
    return {"platform": "twitch", "user": tags.get("display-name") or m.group("nick"), "text": m.group("msg"),
            "channel": m.group("chan"), "user_id": tags.get("user-id", ""), "msg_id": tags.get("id", ""),
            "login": m.group("nick")}


class Listener:
    platform = "base"

    def __init__(self, on_message: Callable[[dict], None]):
        self.on_message = on_message
        self._stop = threading.Event()
        self.thread: threading.Thread | None = None
        self.error = ""

    def start(self):
        self.thread = threading.Thread(target=self._safe_run, daemon=True, name=f"chat-{self.platform}")
        self.thread.start()
        return self

    def _safe_run(self):
        try:
            self.run()
        except Exception as e:
            self.error = str(e)

    def stop(self):
        self._stop.set()

    @property
    def running(self) -> bool:
        return bool(self.thread and self.thread.is_alive())


class TwitchListener(Listener):
    platform = "twitch"

    def __init__(self, channel: str, on_message, host="irc.chat.twitch.tv", port=443, tls=True):
        super().__init__(on_message)
        self.channel = channel.lower().lstrip("#")
        self.host, self.port, self.tls = host, port, tls      # TLS on 443 gets through most firewalls

    def run(self):
        while not self._stop.is_set():
            s = socket.create_connection((self.host, self.port), timeout=10)
            if self.tls:
                s = ssl.create_default_context().wrap_socket(s, server_hostname=self.host)
            s.settimeout(1.0)
            s.sendall(f"CAP REQ :twitch.tv/tags\r\nPASS SCHMOOPIIE\r\nNICK justinfan{random.randint(10000, 99999)}\r\n"
                      f"JOIN #{self.channel}\r\n".encode())
            buf = ""
            try:
                while not self._stop.is_set():
                    try:
                        data = s.recv(4096)
                    except (socket.timeout, ssl.SSLWantReadError):
                        continue
                    if not data:
                        break
                    buf += data.decode("utf-8", "replace")
                    *lines, buf = buf.split("\r\n")
                    for line in lines:
                        if line.startswith("PING"):
                            s.sendall(b"PONG :tmi.twitch.tv\r\n")
                        elif (msg := parse_twitch_line(line)):
                            self.on_message(msg)
            finally:
                s.close()
            self._stop.wait(3)


class YouTubeListener(Listener):
    platform = "youtube"
    API = "https://www.googleapis.com/youtube/v3"

    def __init__(self, video_id: str, api_key: str, on_message, session=None):
        super().__init__(on_message)
        self.video_id, self.key = video_id, api_key
        self.http = session or requests.Session()

    def live_chat_id(self) -> str:
        r = self.http.get(f"{self.API}/videos", params={"part": "liveStreamingDetails", "id": self.video_id,
                                                        "key": self.key}, timeout=15)
        r.raise_for_status()
        items = r.json().get("items") or []
        cid = items and items[0].get("liveStreamingDetails", {}).get("activeLiveChatId")
        if not cid:
            raise RuntimeError("that video has no active live chat")
        return cid

    def run(self):
        cid, token = self.live_chat_id(), None
        while not self._stop.is_set():
            params = {"liveChatId": cid, "part": "snippet,authorDetails", "key": self.key}
            if token:
                params["pageToken"] = token
            r = self.http.get(f"{self.API}/liveChat/messages", params=params, timeout=15)
            r.raise_for_status()
            d = r.json()
            for it in d.get("items", []) if token else []:   # skip backlog on the first page
                text = it.get("snippet", {}).get("displayMessage")
                if text:
                    self.on_message({"platform": "youtube", "user": it.get("authorDetails", {}).get("displayName", ""),
                                     "text": text})
            token = d.get("nextPageToken")
            self._stop.wait(max(2.0, d.get("pollingIntervalMillis", 5000) / 1000))


class ChatQueue:
    """Neuro-style picker: buffer incoming chat, pick one interesting message every reply_every_s seconds."""

    def __init__(self, max_queue: int = 200, blocklist: list[str] | None = None):
        self.items: list[dict] = []
        self.max = max_queue
        self.block = [b.lower() for b in (blocklist or []) if b]
        self._lock = threading.Lock()

    def push(self, msg: dict) -> bool:
        t = (msg.get("text") or "").strip()
        if not t or t.startswith("!") or len(t) > 300 or any(b in t.lower() for b in self.block):
            return False
        with self._lock:
            self.items.append(dict(msg, text=t, t=time.time()))
            self.items = self.items[-self.max:]
        return True

    def pick(self) -> dict | None:
        with self._lock:
            if not self.items:
                return None
            now = time.time()
            # prefer recent, questions and mentions of the avatar; slight randomness so it is not predictable
            def score(m):
                s = 1.0 / (1 + (now - m["t"]) / 20)
                s += 0.6 if "?" in m["text"] else 0
                s += 0.8 if re.search(r"\blumi|\btentari", m["text"].lower()) else 0
                return s + random.random() * 0.3
            best = max(self.items, key=score)
            self.items.remove(best)
            return best
