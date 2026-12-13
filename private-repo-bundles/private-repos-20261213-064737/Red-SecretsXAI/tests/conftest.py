"""No silent passes: any skipped test FAILS, unless its reason starts with
"NOT RUN:" (genuinely unavailable platform/toolchain). Those are listed loudly
at the end of the run. Set RSX_STRICT_NOT_RUN=1 to fail those too."""
import os, pytest

_not_run = []

@pytest.hookimpl(hookwrapper=True)
def pytest_runtest_makereport(item, call):
    out = yield
    rep = out.get_result()
    if rep.skipped and not hasattr(rep, "wasxfail"):
        reason = str(rep.longrepr[2]) if isinstance(rep.longrepr, tuple) else str(rep.longrepr)
        reason = reason.replace("Skipped: ", "")
        if reason.startswith("NOT RUN:") and os.environ.get("RSX_STRICT_NOT_RUN") != "1":
            _not_run.append((item.nodeid, reason))
        else:
            rep.outcome = "failed"
            rep.longrepr = "skip is not allowed (no silent passes): " + reason

def pytest_terminal_summary(terminalreporter):
    if _not_run:
        terminalreporter.section("NOT RUN (not passed)", sep="!", red=True, bold=True)
        for nid, why in _not_run:
            terminalreporter.write_line(f"NOT RUN  {nid}  -- {why}", red=True)
