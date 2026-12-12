// Run with Node's test runner and Playwright on the module path; see README.md.
// The Usage page's allowances table says a window's own count where the
// vendor gives one, in the unit it is counted in ("6,769 / 13,800 credits",
// used or left as the page shows it), and no percentage for it; a window
// that tells only its share keeps its percentage. A provider's row adds
// its accounts' counts up when they are counted in one unit. Both engines,
// every language; no backend, the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const H = 3600e3;
const at = (h) => new Date(Date.now() + h * H).toISOString();
// a points plan's two accounts, each with its credits and a daily pool as
// the plugin sends them (amount of limit in credits), a daily window that
// tells only what is left (a text row with a reset), and a plan that tells
// only its share
const quotas = [
  { provider: "raccoon", name: "Raccoon", kind: "subscription", icon: "generic", plan: "Free", user: "1324", windows: [
    { name: "Credits", used: 51, amount: 7031, limit: 13800, unit: "credits", resetsAt: at(5) },
    { name: "Daily pool", used: 0, amount: 0, limit: 1800, unit: "credits", resetsAt: at(9) }] },
  { provider: "raccoon", name: "Raccoon", kind: "subscription", icon: "generic", plan: "Free", user: "9447", windows: [
    { name: "Credits", used: 0, amount: 0, limit: 12300, unit: "credits", resetsAt: at(5) },
    { name: "Daily pool", used: 0, amount: 0, limit: 1800, unit: "credits", resetsAt: at(9) }] },
  { provider: "codex", name: "Codex", kind: "subscription", icon: "codex-color", plan: "Plus", user: "a@example.com", windows: [
    { name: "5 hours", used: 20, resetsAt: at(2) }, { name: "7 days", used: 40, resetsAt: at(90) }] },
  // a daily window told only as what is left, with its reset, as Loomy's
  // plugin sends it: a share (used 0%), no total, its display "剩余 5000";
  // named for its length alone so it shares the daily column with the
  // points plan's daily pool rather than taking a place of its own
  { provider: "loomy", name: "Loomy", kind: "subscription", icon: "generic", plan: "Loomy", user: "b@example.com", windows: [
    { name: "永久积分", used: 0, limit: 7023, unit: "积分", display: "剩余 7023" },
    { name: "1 day", used: 0, display: "剩余 5000", resetsAt: at(9), period: 86400 }] },
  { provider: "loomy", name: "Loomy", kind: "subscription", icon: "generic", plan: "Loomy", user: "c@example.com", windows: [
    { name: "永久积分", used: 0, limit: 15000, unit: "积分", display: "剩余 15000" },
    { name: "1 day", used: 0, display: "剩余 5000", resetsAt: at(9), period: 86400 }] },
];

function serve(lang, left) {
  const settings = { theme: "light", lang, tray: "panel", quotaLeft: left, currency: "usd" };
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings });
    if (url.pathname === "/api/settings") return json(settings);
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/usage/quotas") return json(quotas);
    if (url.pathname === "/api/groups") return json({ groups: [], models: [] });
    if (url.pathname === "/api/plugins") return json({ plugins: [] });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); } catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

const TABLE = { en: "Table", zh: "表格", "zh-TW": "表格", ja: "表", de: "Tabelle" };
const UNIT = { en: "credits", zh: "积分", "zh-TW": "積分", ja: "クレジット", de: "Credits" };
const said = (s) => new RegExp(s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"));

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de"]) {
    for (const left of [false, true]) {
      test(`${engine} ${lang} ${left ? "left" : "used"}: the table says a window's count, not its share`, async (t) => {
        const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
        t.after(() => browser.close());
        const page = await (await browser.newContext({ viewport: { width: 1100, height: 800 }, reducedMotion: "reduce" })).newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang, left));
        await page.goto("http://magpie.test/?view=usage");
        await page.waitForSelector("#subscriptionUsage .subscription-card");

        await page.locator("#quotaView .opt", { hasText: TABLE[lang] }).click();
        await page.waitForSelector("#subscriptionUsage .qt tbody tr");
        // the provider's accounts are folded under its row
        while (await page.locator('.qt-fold[aria-expanded="false"]').count()) await page.locator('.qt-fold[aria-expanded="false"]').first().click();
        assert.equal(await page.locator(".qt tbody tr").count(), 7);
        const nth = (n) => page.$eval(`.qt tbody tr:nth-child(${n})`, (tr) => tr.innerText.replace(/\s+/g, " "));
        const count = (n, of) => said(`${n} / ${of} ${UNIT[lang]}`);

        // the points plan: each account's own count, the provider's added up
        const group = await nth(1), first = await nth(2), second = await nth(3);
        assert.match(group, /Raccoon/);
        assert.match(first, /1324/);
        assert.match(second, /9447/);
        if (left) {
          assert.match(first, count("6,769", "13,800"));
          assert.match(first, count("1,800", "1,800"));
          assert.match(second, count("12,300", "12,300"));
          assert.match(second, count("1,800", "1,800"));
          assert.match(group, count("19,069", "26,100"));
        } else {
          assert.match(first, count("7,031", "13,800"));
          assert.match(first, count("0", "1,800"));
          assert.match(second, count("0", "12,300"));
          assert.match(second, count("0", "1,800"));
          assert.match(group, count("7,031", "26,100"));
        }
        // the daily pool is in Other, and the provider's row sums it there
        // too, as its accounts tell it
        assert.match(first, /Daily pool/);
        assert.match(second, /Daily pool/);
        assert.match(group, left ? count("3,600", "3,600") : count("0", "3,600"));
        for (const row of [group, first, second]) assert.doesNotMatch(row, /%/, `a counted window shows no share: ${row}`);

        // a plan that tells only its share keeps its percentage
        const codex = await nth(4);
        assert.match(codex, /a@example\.com/);
        assert.match(codex, left ? /80%/ : /20%/);
        assert.match(codex, left ? /60%/ : /40%/);

        // a daily window told only as what is left keeps its figure, not a
        // share, and the provider's row adds its accounts' figures up
        const loomyGroup = await nth(5), loomyB = await nth(6), loomyC = await nth(7);
        assert.match(loomyGroup, /Loomy/);
        assert.match(loomyGroup, /剩余 10,000/, `the provider's row adds its accounts' rests: ${loomyGroup}`);
        assert.doesNotMatch(loomyGroup, /%/, `no share where the accounts tell points: ${loomyGroup}`);
        assert.match(loomyGroup, left ? said("22,023 / 22,023") : said("0 / 22,023"));
        for (const row of [loomyB, loomyC]) {
          assert.match(row, /剩余 5000/, `the daily window says what is left: ${row}`);
          assert.doesNotMatch(row, /%/, `the daily window shows no share: ${row}`);
        }

        assert.deepEqual(errors, []);
      });
    }
  }
}
