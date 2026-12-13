// Used by launcher/cpp_sdk_test.go against a real Host session from the environment.
#include "rottenapple_sdk.hpp"
#include <cstdio>
using namespace rottenapple;
static int fail(const std::string& m) { fprintf(stderr, "FAIL %s\n", m.c_str()); return 1; }
template <class F> static bool expect(int code, F f) {
    try { f(); return false; } catch (const LauncherError& e) { return e.code == code; }
}
int main() {
    if (!expect(BadToken, [] { Launcher l(std::getenv("RA_LAUNCHER_SOCK"), "wrong"); })) return fail("bad token");
    Launcher l = Launcher::connect();
    if (json_top(l.hello)["app"] != "\"com.acme.hosted\"") return fail("hello " + l.hello);
    if (json_top(l.call("settings.get", "{\"id\":\"difficulty\"}"))["value"] != "\"easy\"") return fail("setting");
    l.call("settings.set", "{\"id\":\"difficulty\",\"value\":\"hard\"}");
    if (json_top(l.call("settings.list"))["difficulty"] != "\"hard\"") return fail("settings list");
    if (json_top(l.call("notifications.request"))["granted"] != "false") return fail("notifications on by default");
    if (!expect(Refused, [&] { l.call("notifications.schedule", "{\"id\":\"n1\",\"title\":\"Hi\",\"body\":\"x\",\"atMs\":0}"); })) return fail("notify while off");
    if (!expect(NotDeclared, [&] { l.call("coreplayers.profile"); })) return fail("undeclared player");
    if (!expect(NotAvailable, [&] { l.call("pay.purchase", "{\"product\":\"coins.100\"}"); })) return fail("purchase without store");
    printf("CPP SDK OK\n");
    return 0;
}
