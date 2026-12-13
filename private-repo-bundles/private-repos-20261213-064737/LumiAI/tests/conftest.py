import io
import json
import sys
from pathlib import Path

import pytest

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "backend"))


class FakeResp:
    def __init__(self, status=200, body=b"", ctype="application/json", headers=None):
        self.status_code = status
        self.content = body if isinstance(body, bytes) else json.dumps(body).encode() if not isinstance(body, str) else body.encode()
        self.headers = {"Content-Type": ctype, **(headers or {})}

    @property
    def text(self):
        return self.content.decode("utf-8", "replace")

    def json(self):
        return json.loads(self.content)

    def iter_content(self, n):
        for i in range(0, len(self.content), n):
            yield self.content[i:i + n]

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


class FakeSession:
    """Routes by URL prefix; records every request (to assert politeness)."""

    def __init__(self, routes):
        self.routes = routes
        self.calls = []

    def _find(self, url):
        best = None
        for prefix, resp in self.routes.items():
            if url.startswith(prefix) and (best is None or len(prefix) > len(best)):
                best = prefix
        if best is None:
            return FakeResp(404, b"", "text/plain")
        r = self.routes[best]
        return r(url) if callable(r) else r

    def get(self, url, **kw):
        self.calls.append(("GET", url, kw))
        return self._find(url)

    def post(self, url, **kw):
        self.calls.append(("POST", url, kw))
        return self._find("POST " + url)


def png_bytes(w=512, h=512, color=(200, 30, 60)):
    from PIL import Image
    b = io.BytesIO()
    Image.new("RGB", (w, h), color).save(b, "PNG")
    return b.getvalue()


@pytest.fixture
def ctx(tmp_path):
    from toxicai.context import AppContext
    return AppContext(tmp_path / "data")


class FakeProgress:
    def __init__(self):
        self.stages, self.updates, self.logs = [], [], []

    def stage(self, name, total=0, start=0):
        self.stages.append((name, total))
        if start:
            self.updates.append(start)

    def __call__(self, done, total=None):
        self.updates.append(done)

    def check(self):
        pass

    def log(self, m):
        self.logs.append(m)
