// Used by launcher/js_sdk_test.go: runs against a real Host session from the environment.
import { Client, ErrBadToken, ErrRefused, ErrNotAvailable, ErrNotDeclared, LauncherError } from "../rasdk.mjs";
const fail = (m) => { console.error("FAIL " + m); process.exit(1); };
try { await Client.dial(process.env.RA_LAUNCHER_SOCK, "wrong"); fail("bad token accepted"); }
catch (e) { if (!(e instanceof LauncherError) || e.code !== ErrBadToken) fail("bad token: " + e); }
const c = await Client.connect();
if (c.hello.app !== "com.acme.hosted") fail("hello " + JSON.stringify(c.hello));
if (await c.setting("difficulty") !== "easy") fail("setting");
await c.setSetting("difficulty", "hard");
if ((await c.settings()).difficulty !== "hard") fail("settings list");
if (await c.requestNotifications() !== false) fail("notifications on by default");
try { await c.notify("n1", "Hi", "x"); fail("notify while off"); } catch (e) { if (e.code !== ErrRefused) fail("notify: " + e); }
try { await c.player(); fail("undeclared player"); } catch (e) { if (e.code !== ErrNotDeclared) fail("player: " + e); }
try { await c.purchase("coins.100"); fail("purchase without store"); } catch (e) { if (e.code !== ErrNotAvailable) fail("purchase: " + e); }
c.close();
console.log("JS SDK OK");
