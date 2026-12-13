"""Command line helpers: `python -m toxicai.cli download|info|crawl` with a terminal progress bar + ETA."""
from __future__ import annotations

import argparse
import sys
import time
from pathlib import Path

from .context import AppContext


def _bar(job):
    while job.status in ("queued", "running"):
        d = job.to_dict()
        eta = "…" if d["eta_seconds"] is None else time.strftime("%H:%M:%S", time.gmtime(d["eta_seconds"]))
        filled = int(d["percent"] / 2.5)
        sys.stdout.write(f"\r[{'#' * filled}{'.' * (40 - filled)}] {d['percent']:5.1f}%  ETA {eta}  {d['stage'][:50]:<50}")
        sys.stdout.flush()
        time.sleep(0.5)
    print(f"\n{job.status} {job.error or job.result}")
    return 0 if job.status == "done" else 1


def main(argv=None):
    ap = argparse.ArgumentParser(prog="toxicai.cli")
    ap.add_argument("command", choices=["download", "info", "crawl"])
    ap.add_argument("--home", default=None)
    ap.add_argument("--models", nargs="*", default=[], help="model keys (default: all)")
    a = ap.parse_args(argv)
    ctx = AppContext(Path(a.home) if a.home else None)
    from . import services
    if a.command == "info":
        import json
        print(json.dumps(services.system_info(ctx), indent=2))
        return 0
    job = services.start_download(ctx, a.models) if a.command == "download" else services.start_crawl(ctx, {})
    return _bar(job)


if __name__ == "__main__":
    sys.exit(main())
