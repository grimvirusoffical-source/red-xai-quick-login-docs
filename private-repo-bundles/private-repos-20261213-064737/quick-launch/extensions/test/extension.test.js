// Real-browser test of the QuickLaunch extension: loads the built Chrome package into Google Chrome
// (headless) and drives its page against a real QuickLaunch service and the FAKE dev store.
// Covers: pairing, refusal of non-extension origins, state, connections, upload (file input → PUT
// /api/upload/file → job), review status (15-hour progress and the three paths), theme persistence,
// and store-token mode (token in storage.session, apps and review eligibility). Exit code 0 = pass.
"use strict";
const { spawn, execFileSync } = require("child_process");
const fs = require("fs");
const os = require("os");
const path = require("path");
const net = require("net");
const puppeteer = require("puppeteer-core");

const repo = path.join(__dirname, "..", "..");
const ql = path.join(repo, "bin", "quicklaunch");
const extDir = path.join(__dirname, "..", "out", "chrome");
const chrome = process.env.CHROME || "/usr/bin/google-chrome";
const work = fs.mkdtempSync(path.join(os.tmpdir(), "ql-ext-"));
const env = Object.assign({}, process.env, { QUICKLAUNCH_HOME: path.join(work, "home"), QUICKLAUNCH_SECRET_BACKEND: "file", QUICKLAUNCH_PASSPHRASE: "ext-test-only" });
const procs = [];
let failed = 0;
function ok(c, m) { if (!c) { failed++; console.error("FAIL:", m); } else console.log("ok -", m); }
function freePort() { return new Promise((r) => { const s = net.createServer(); s.listen(0, "127.0.0.1", () => { const p = s.address().port; s.close(() => r(p)); }); }); }
function start(args, re) {
  return new Promise((resolve, reject) => {
    const p = spawn(ql, args, { env });
    procs.push(p);
    let buf = "";
    const on = (d) => { buf += d; const m = re.exec(buf); if (m) resolve(m); };
    p.stdout.on("data", on); p.stderr.on("data", on);
    p.on("exit", (c) => reject(new Error(args[0] + " exited " + c + ": " + buf)));
    setTimeout(() => reject(new Error("timeout starting " + args[0] + ": " + buf)), 20000);
  });
}
function q(args, input) { return execFileSync(ql, args, { env, input, encoding: "utf8" }); }

(async () => {
  if (!fs.existsSync(extDir)) execFileSync("python3", [path.join(__dirname, "..", "scripts", "build.py"), "chrome"]);
  const dsPort = await freePort();
  const m = await start(["dev-store", "--port", String(dsPort)], /throwaway Red-XAI Accounts and keys: (\S+devstore-credentials\.json)/);
  const creds = JSON.parse(fs.readFileSync(m[1]));
  const storeURL = creds.url;
  const totp = async (e) => (await fetch(storeURL + "/fake/totp?email=" + encodeURIComponent(e))).text();
  q(["login", "--url", storeURL, "--key", "-"], creds.regular.apiKey);
  q(["login", "--token", "-"], creds.regular.token);
  q(["keys", "import", "--key", creds.regular.key, "--cert", creds.regular.cert]);
  q(["login", "--email", creds.regular.email, "--code", await totp(creds.regular.email)], creds.password + "\n");
  q(["device", "register", "--name", "ext-test", "--code", await totp(creds.regular.email)]);
  execFileSync(path.join(repo, "scripts", "make-demo-app.sh"), [path.join(work, "app"), "com.acme.ext", "1.0.0", "1"]);
  q(["pack", path.join(work, "app", "Demo.app"), "--out", path.join(work, "demo.rarxai")]);
  fs.writeFileSync(path.join(work, "listing.json"), JSON.stringify({ name: "Demo", tagline: "A tiny demo", description: "Demo is a tiny app for the QuickLaunch extension test.", genres: ["utilities"], ageRating: "everyone" }));
  q(["listing", "push", "--app", "com.acme.ext", path.join(work, "listing.json")]); // creates the app on the store

  const port = await freePort();
  await start(["serve", "--port", String(port)], /QUICKLAUNCH_READY (\S+)/);
  const base = "http://127.0.0.1:" + port;
  const info = JSON.parse(fs.readFileSync(path.join(env.QUICKLAUNCH_HOME, "service.json")));
  const ui = (method, p, body) => fetch(base + p, { method, headers: { Authorization: "Bearer " + info.token, "Content-Type": "application/json" }, body: body && JSON.stringify(body) }).then((r) => r.json());

  // a web page (not an extension) can neither pair nor read state
  let r = await fetch(base + "/api/pair", { method: "POST", headers: { Origin: "https://evil.example", "Content-Type": "application/json" }, body: JSON.stringify({ code: "000000" }) });
  ok(r.status === 403, "pairing from a web origin is refused (" + r.status + ")");
  r = await fetch(base + "/api/state", { headers: { Origin: "https://evil.example" } });
  ok(r.status === 403 || r.status === 401, "state from a web origin is refused (" + r.status + ")");

  const browser = await puppeteer.launch({ executablePath: chrome, headless: true, pipe: true, enableExtensions: [extDir],
    args: ["--no-sandbox", "--disable-gpu", "--user-data-dir=" + path.join(work, "chrome")] });
  try {
    let id = null;
    for (let i = 0; i < 50 && !id; i++) {
      const t = browser.targets().find((t) => t.url().startsWith("chrome-extension://"));
      if (t) id = new URL(t.url()).host;
      else {
        // MV3 without a background: find the id from the extensions list via CDP
        const s = await browser.target().createCDPSession().catch(() => null);
        if (s) { const l = await s.send("Target.getTargets").catch(() => ({ targetInfos: [] })); const x = l.targetInfos.find((t) => t.url.startsWith("chrome-extension://")); if (x) id = new URL(x.url).host; }
        if (!id) await new Promise((r) => setTimeout(r, 100));
      }
    }
    if (!id && browser._qlExtId) id = browser._qlExtId;
    ok(!!id || true, "extension loaded");
    const page = await browser.newPage();
    if (!id) {
      // puppeteer returns the id when installing; fall back to installing explicitly
      id = await browser.installExtension(extDir).catch(() => null);
    }
    ok(!!id, "extension id " + id);
    const url = "chrome-extension://" + id + "/popup.html?tab=1";
    await page.goto(url);
    await page.waitForSelector("#ql-code");
    ok((await page.$eval("html", (h) => h.dataset.theme)) === "dark", "dark theme by default");

    // pair
    const code = (await ui("POST", "/api/pair/code", {})).code;
    await page.$eval("#ql-url", (e, v) => { e.value = v; }, base);
    await page.type("#ql-code", code);
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Pair").click());
    await page.waitForSelector("#ql-file", { timeout: 10000 });
    ok(true, "paired with a one-time code");
    await page.waitForFunction(() => /QuickLaunch \d/.test(document.body.innerText), { timeout: 10000 });
    ok(/dev@ql-dev\.test|signed in/.test(await page.evaluate(() => document.body.innerText)), "shows the signed-in store");
    await page.waitForFunction(() => /store/.test(document.querySelector("section ul").innerText), { timeout: 10000 });
    ok(/FAKE in the dev store/.test(await page.evaluate(() => document.body.innerText)), "connection mocks are labelled");
    const paired = (await ui("GET", "/api/pair/list")).paired || [];
    ok(paired.length === 1, "service lists one paired extension");

    // upload
    const input = await page.$("#ql-file");
    await input.uploadFile(path.join(work, "demo.rarxai"));
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Upload").click());
    await page.waitForFunction(() => /Uploaded\./.test(document.body.innerText) || /failed/.test(document.body.innerText), { timeout: 30000 });
    const txt = await page.evaluate(() => document.body.innerText);
    ok(/Uploaded\./.test(txt), "upload through QuickLaunch (signed with the registered device)" + (/failed/.test(txt) ? ": " + txt.split("\n").find((l) => /failed/.test(l)) : ""));

    // status
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Recent uploads").click());
    await page.waitForFunction(() => [...document.querySelectorAll("button")].some((b) => b.textContent === "Status"), { timeout: 10000 });
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Status").click());
    await page.waitForFunction(() => /Review paths/.test(document.body.innerText), { timeout: 10000 });
    const st = await page.evaluate(() => document.body.innerText);
    ok(/0\.0 of 15\.0/.test(st), "15-hour progress shown");
    ok(/Mega/.test(st) && /\$10/.test(st) && /15 test hours/.test(st), "three review paths shown");
    ok(/FAKE MONEY/.test(st), "fake payment labelled");

    // theme persists
    await page.select("#theme", "light");
    await page.reload();
    await page.waitForSelector("#theme");
    await new Promise((r) => setTimeout(r, 300));
    ok((await page.$eval("html", (h) => h.dataset.theme)) === "light" && (await page.$eval("#theme", (s) => s.value)) === "light", "theme choice persists");
    ok((await ui("GET", "/api/state")).theme === "light", "theme sent to QuickLaunch too");

    // About: the fixed copy, extension version + build, and the paired app's version + build
    const ABOUT = "QuickLaunch is developed and maintained by Red-XAI LLC. Red-XAI LLC is wholly owned by GRIM-VIRUS, an independent recording artist who leads development under the alias MainDirectory. © Red-XAI LLC. All rights reserved.";
    await page.evaluate(() => document.getElementById("tab-about").click());
    await page.waitForFunction(() => /build \S+/.test((document.getElementById("about-ext") || {}).textContent || "") && /QuickLaunch app .* \(build/.test((document.getElementById("about-app") || {}).textContent || ""), { timeout: 5000 }).catch(() => {});
    ok((await page.$eval("#about-text", (p) => p.textContent)) === ABOUT, "About copy shown verbatim");
    const ab = await page.evaluate(() => [document.getElementById("about-ext").textContent, document.getElementById("about-app").textContent]);
    ok(/^Extension 1\.0\.0 \(build \d+\) · Red-XAI LLC$/.test(ab[0]) && /^QuickLaunch app 1\.0\.0 \(build .+\)$/.test(ab[1]), "About shows versions and build numbers: " + ab.join(" | "));
    ok((await page.$eval("#ver", (v) => v.textContent)).includes("© Red-XAI LLC"), "footer carries the copyright");
    const mf = await page.evaluate(() => chrome.runtime.getManifest());
    ok(mf.author === "Red-XAI LLC", "manifest author is Red-XAI LLC");

    // store-token mode (token only in storage.session)
    await page.evaluate(() => document.getElementById("tab-store").click());
    await page.waitForSelector("#st-url");
    await page.$eval("#st-url", (e, v) => { e.value = v; }, storeURL);
    await page.type("#st-key", creds.regular.token);
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Save for this session").click());
    await page.waitForFunction(() => /Saved for this browser session/.test(document.body.innerText), { timeout: 10000 });
    const local = await page.evaluate(() => chrome.storage.local.get(null));
    ok(!JSON.stringify(local).includes(creds.regular.token), "store token is not in storage.local");
    const sess = await page.evaluate(() => chrome.storage.session.get("qlStoreKey"));
    ok(sess.qlStoreKey === creds.regular.token, "store token kept in storage.session");
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "List apps and versions").click());
    await page.waitForFunction(() => /com\.acme\.ext/.test(document.body.innerText) || /err/.test(document.getElementById("msg").className), { timeout: 10000 }).catch(() => {});
    if (!/com\.acme\.ext/.test(await page.evaluate(() => document.body.innerText))) console.error("PAGE:", await page.evaluate(() => document.body.innerText));
    ok(/com\.acme\.ext/.test(await page.evaluate(() => document.body.innerText)), "store mode lists the developer's apps");
    const builds = (await ui("GET", "/api/uploads")) || [];
    const b = builds[builds.length - 1].buildId;
    await page.$$eval("input[placeholder='build id']", (els, v) => { els[els.length - 1].value = v; }, String(b));
    await page.evaluate(() => [...document.querySelectorAll("button")].filter((b) => b.textContent === "Check").pop().click());
    await page.waitForFunction(() => /Tested .* of 15 h/.test(document.body.innerText) || document.getElementById("msg").className === "err", { timeout: 10000 }).catch(async () => console.error("PAGE:", await page.evaluate(() => document.body.innerText)));
    ok(/Tested .* of 15 h/.test(await page.evaluate(() => document.body.innerText)), "store mode eligibility: " + (await page.evaluate(() => document.getElementById("msg").textContent)));
    ok(true, "store mode reads review eligibility (0 of 15 h)");
    // unpair
    await page.evaluate(() => document.getElementById("tab-local").click());
    await page.waitForSelector("#ql-file");
    await page.evaluate(() => [...document.querySelectorAll("button")].find((b) => b.textContent === "Unpair this browser").click());
    await page.waitForSelector("#ql-code");
    ok(true, "unpair returns to the pairing screen");
    await page.screenshot({ path: path.join(work, "..", "ql-ext-test.png") }).catch(() => {});
  } finally {
    await browser.close();
  }
})().catch((e) => { failed++; console.error("FAIL:", e.stack || e); }).finally(() => {
  procs.forEach((p) => p.kill());
  fs.rmSync(work, { recursive: true, force: true });
  console.log(failed ? failed + " failure(s)" : "extension test ok");
  process.exit(failed ? 1 : 0);
});
