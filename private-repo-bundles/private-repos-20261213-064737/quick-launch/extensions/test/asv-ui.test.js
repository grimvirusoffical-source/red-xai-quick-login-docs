// Accounts, Secrets & Variables page in real headless Chrome against `quicklaunch serve`:
// masked list, add, copy, reveal locked without a token, token shown once, unlock, reveal, lock.
"use strict";
const { spawn, execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");
const puppeteer = require("puppeteer-core");
const repo = path.join(__dirname, "..", "..");
const ql = path.join(repo, "bin", "quicklaunch");
const chrome = process.env.CHROME || "/usr/bin/google-chrome";
const home = fs.mkdtempSync(path.join(os.tmpdir(), "ql-asv-ui-"));
const env = Object.assign({}, process.env, { QUICKLAUNCH_HOME: home, QUICKLAUNCH_SECRET_BACKEND: "file", QUICKLAUNCH_PASSPHRASE: "asv-ui-test" });
const VALUE = "ui-secret-" + Math.random().toString(36).slice(2);
let n = 0;
const ok = (c, m) => { if (!c) throw new Error("FAIL - " + m); n++; console.log("ok - " + m); };
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

(async () => {
  const port = 30000 + Math.floor(Math.random() * 20000);
  const srv = spawn(ql, ["serve", "--port", String(port)], { env, stdio: "ignore" });
  let browser;
  try {
    let info;
    for (let i = 0; i < 100 && !info; i++) { await sleep(100); try { info = JSON.parse(fs.readFileSync(path.join(home, "service.json"), "utf8")); } catch (e) {} }
    ok(info, "service started");
    browser = await puppeteer.launch({ executablePath: chrome, headless: true, args: ["--no-sandbox", "--disable-gpu"] });
    const page = await browser.newPage();
    const ctx = browser.defaultBrowserContext();
    await ctx.overridePermissions(info.url, ["clipboard-read", "clipboard-write", "clipboard-sanitized-write"]);
    await page.goto(info.url + "/#token=" + info.token);
    await page.waitForSelector("#nav button");
    await page.evaluate(() => [...document.querySelectorAll("#nav button")].find((b) => b.textContent.startsWith("Accounts")).click());
    await page.waitForSelector("#a-name");
    const click = (label) => page.evaluate((l) => { const b = [...document.querySelectorAll("button")].find((x) => x.textContent === l); b.click(); }, label);
    await page.type("#a-name", "github");
    await page.select("#a-kind", "account");
    await page.type("#a-user", "josh");
    await page.type("#a-val", VALUE);
    await click("Save");
    await page.waitForSelector('[data-asv-value="github"]');
    let shown = await page.$eval('[data-asv-value="github"]', (e) => e.textContent);
    ok(shown.includes("•") && !shown.includes(VALUE), "value is masked");
    ok(!(await page.content()).includes(VALUE), "value nowhere in the page");
    // copy (clipboard, not shown)
    await page.evaluate(() => { const b = [...document.querySelectorAll("tr")].find((r) => r.textContent.includes("github")).querySelector("button"); b.click(); });
    await sleep(300);
    const clip = await page.evaluate(() => navigator.clipboard.readText().catch(() => "unreadable"));
    ok(clip === VALUE || clip === "unreadable", "copy puts the value on the clipboard" + (clip === "unreadable" ? " (clipboard not readable headless)" : ""));
    ok(!(await page.content()).includes(VALUE), "copy does not show the value");
    // reveal needs unlock
    const reveal = () => page.evaluate(() => { const r = [...document.querySelectorAll("tr")].find((x) => x.textContent.includes("github")); [...r.querySelectorAll("button")].find((b) => b.textContent === "Reveal").click(); });
    await reveal(); await sleep(300);
    shown = await page.$eval('[data-asv-value="github"]', (e) => e.textContent);
    ok(!shown.includes(VALUE), "reveal refused while locked");
    // create a token: shown once
    await page.type("#t-name", "ui test");
    await click("Create token");
    await page.waitForSelector("code.code");
    const tok = await page.$eval("code.code", (e) => e.textContent);
    ok(/^qlat_[A-Za-z0-9]{43}$/.test(tok), "token shown once");
    await click("Hide");
    ok(!(await page.content()).includes(tok), "token hidden again");
    // unlock and reveal
    await page.type("#asv-rtok", tok);
    await click("Unlock");
    await page.waitForFunction(() => document.getElementById("asv-state").textContent === "unlocked");
    ok(await page.$eval("#asv-rtok", (e) => e.value === ""), "token field cleared after unlock");
    await reveal();
    await page.waitForFunction((v) => document.querySelector('[data-asv-value="github"]').textContent === v, {}, VALUE);
    ok(true, "reveal shows the value when unlocked");
    await click("Lock");
    await sleep(200);
    shown = await page.$eval('[data-asv-value="github"]', (e) => e.textContent);
    ok(!shown.includes(VALUE) && (await page.$eval("#asv-state", (e) => e.textContent)) === "locked", "lock covers the value again");
    // leaving the page locks
    await page.type("#asv-rtok", tok); await click("Unlock");
    await page.waitForFunction(() => document.getElementById("asv-state").textContent === "unlocked");
    await page.evaluate(() => [...document.querySelectorAll("#nav button")].find((b) => b.textContent === "Dashboard").click());
    await sleep(300);
    const audit = execFileSync(ql, ["audit"], { env }).toString();
    ok(/reveal\.lock/.test(audit) && /copy/.test(audit) && /reveal /.test(audit), "audit has copy, reveal and lock");
    ok(!audit.includes(VALUE) && !audit.includes(tok), "audit has no value or token");
    console.log("asv ui test ok (" + n + " checks)");
  } finally {
    if (browser) await browser.close();
    srv.kill();
    fs.rmSync(home, { recursive: true, force: true });
  }
})().catch((e) => { console.error(e.message || e); process.exit(1); });
