# Used by launcher/python_sdk_test.go against a real Host session from the environment.
import os, sys
sys.path.insert(0, os.path.dirname(__file__))
import rottenapple_sdk as ra

def fail(m):
    print("FAIL " + m, file=sys.stderr); sys.exit(1)

def expect(code, what, f):
    try:
        f(); fail(what + ": no error")
    except ra.LauncherError as e:
        if e.code != code: fail("%s: %s" % (what, e))

expect(ra.BAD_TOKEN, "bad token", lambda: ra.Launcher(os.environ["RA_LAUNCHER_SOCK"], "wrong"))
l = ra.Launcher.connect()
if l.hello.get("app") != "com.acme.hosted": fail("hello %r" % l.hello)
if l.setting("difficulty") != "easy": fail("setting")
l.set_setting("difficulty", "hard")
if l.settings().get("difficulty") != "hard": fail("settings list")
if l.request_notifications(): fail("notifications on by default")
expect(ra.REFUSED, "notify while off", lambda: l.notify("n1", "Hi", "x"))
expect(ra.NOT_DECLARED, "undeclared player", l.player)
expect(ra.NOT_AVAILABLE, "purchase without store", lambda: l.purchase("coins.100"))
l.close()
print("PYTHON SDK OK")
