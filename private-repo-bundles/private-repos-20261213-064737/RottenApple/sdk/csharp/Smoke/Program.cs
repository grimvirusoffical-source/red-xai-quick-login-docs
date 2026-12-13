// Used by launcher/csharp_sdk_test.go against a real Host session from the environment.
using System;
using System.Threading.Tasks;
using RottenApple.Sdk;

static void Fail(string m) { Console.Error.WriteLine("FAIL " + m); Environment.Exit(1); }
static async Task Expect(Task t, int code, string what)
{
    try { await t; Fail(what + ": no error"); }
    catch (LauncherException e) { if (e.Code != code) Fail(what + ": " + e.Message); }
}

await Expect(Launcher.DialAsync(Environment.GetEnvironmentVariable("RA_LAUNCHER_SOCK")!, "wrong"), ErrorCodes.BadToken, "bad token");
using var l = await Launcher.ConnectAsync();
if (l.App != "com.acme.hosted") Fail("hello " + l.Hello);
if (await l.GetSettingAsync("difficulty") != "easy") Fail("setting");
await l.SetSettingAsync("difficulty", "hard");
if ((await l.SettingsAsync()).GetProperty("difficulty").GetString() != "hard") Fail("settings list");
if (await l.RequestNotificationsAsync()) Fail("notifications on by default");
await Expect(l.NotifyAsync("n1", "Hi", "x"), ErrorCodes.Refused, "notify while off");
await Expect(l.PlayerAsync(), ErrorCodes.NotDeclared, "undeclared player");
await Expect(l.PurchaseAsync("coins.100"), ErrorCodes.NotAvailable, "purchase without store");
Console.WriteLine("CSHARP SDK OK");
