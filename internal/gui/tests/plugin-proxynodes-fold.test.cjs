// Run with Node's test runner and Playwright on the module path; see README.md.
// A provider with five or more accounts starts folded on the Proxy nodes page,
// and its head — the whole row — shows or puts away its accounts (2026-11-28):
// a vendor's twenty accounts used to bury every other provider under them. The
// provider's own row stays either way, a fold keeps the accounts ticked for a
// batch, and the head answers the keyboard as a button. English and Chinese,
// both engines, a narrow window; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const NODE6 = "node6.touf.shop (154.23.242.78)";
const ADDR6 = "http://127.0.0.1:20403";
const MANY = ["many1@example.com", "many2@example.com", "many3@example.com", "many4@example.com", "many5@example.com"];
const FEW = ["few1@example.com", "few2@example.com", "few3@example.com", "few4@example.com"];

const subscriptions = [
  { id: "", name: "muchen", url: "https://sub.example.com/clash", enabled: true, nodes: 38, picked: 1 },
];
const nodes = [{ sub: "", name: NODE6, type: "hysteria2", picked: true, port: 20403, address: ADDR6 }];

function serve(lang) {
  // two providers: one with five accounts, which folds on its own, and one
  // with four, which doesn't
  const many = { id: "many", name: "Many", icon: "generic", chat: "", models: [], agents: [], fallback: [], headers: {}, keyList: [], proxy: "" };
  many.account = { agent: "many", agentName: "Many", user: MANY[0], logins: MANY.map((u, i) => ({ user: u, on: true, active: i === 0 })) };
  many.accountProxies = {};
  const few = { id: "few", name: "Few", icon: "generic", chat: "", models: [], agents: [], fallback: [], headers: {}, keyList: [], proxy: "" };
  few.account = { agent: "few", agentName: "Few", user: FEW[0], logins: FEW.map((u, i) => ({ user: u, on: true, active: i === 0 })) };
  few.accountProxies = {};
  const providers = { providers: [many, few], presets: [], excluded: [], gateway: { running: true, window: true } };
  const drawing = () => ({
    version: "v1.19.34",
    supported: true,
    downloaded: true,
    subscriptions,
    nodes,
    running: true,
    autoStart: true,
    binds: [],
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/nodes" && route.request().method() === "GET") return json(drawing());
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const rowsOf = (page) => page.locator("#pnBind .pn-bind:not(.pn-own) .who");
const headOf = (page, prov) => page.locator(`#pnBind .pn-prov-head[data-prov="${prov}"]`);
const groupOf = (page, prov) => page.locator("#pnBind .pn-group").filter({ has: page.locator(`.pn-prov-head[data-prov="${prov}"]`) });
// the accounts the page draws now: a redraw is a turn of the page's own, so
// wait for the count rather than for a row that may already be gone
const showRows = (page, n) => page.waitForFunction(
  ([n]) => document.querySelectorAll("#pnBind .pn-bind:not(.pn-own) .who").length === Number(n),
  [n],
);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a provider with five or more accounts starts folded, and its head shows them`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    for (const lang of ["en", "zh"]) {
      for (const width of [1100, 420]) {
        const where = `${engine} ${lang} ${width}`;
        const context = await browser.newContext({ viewport: { width, height: 900 }, reducedMotion: "reduce" });
        const page = await context.newPage();
        page.setDefaultTimeout(5000);
        page.setDefaultNavigationTimeout(60000);
        const errors = [];
        page.on("pageerror", (e) => errors.push(e.message));
        await page.route("**/*", serve(lang));
        await page.goto("http://magpie.test/?view=proxynodes");

        const many = headOf(page, "many");
        const few = headOf(page, "few");
        await many.waitFor();
        assert.equal(await page.locator("#pnBind .pn-prov-head").count(), 2, where);

        // five accounts fold on their own, four don't, and the head is a
        // button that says which way it is
        assert.equal(await many.evaluate((b) => b.tagName), "BUTTON", where);
        assert.equal(await many.getAttribute("aria-expanded"), "false", where);
        assert.equal(await few.getAttribute("aria-expanded"), "true", where);
        const said = await page.evaluate(([n]) => t("{n} accounts and keys", { n }), [5]);
        assert.ok((await many.textContent()).includes(said), `${where}: the head counts its accounts`);

        // the folded provider's accounts are away; its own row, the provider's
        // proxy, is not, and the other provider's four are out
        assert.equal(await groupOf(page, "many").locator(".pn-bind:not(.pn-own)").count(), 0, where);
        assert.equal(await groupOf(page, "many").locator(".pn-own").count(), 1, where);
        assert.equal(await rowsOf(page).count(), FEW.length, where);
        assert.deepEqual((await rowsOf(page).allTextContents()).sort(), [...FEW].sort(), where);

        // a click on the head shows them, under the provider's own row
        await many.click();
        await showRows(page, FEW.length + MANY.length);
        assert.equal(await many.getAttribute("aria-expanded"), "true", where);
        const order = await groupOf(page, "many").locator(".pn-bind .who").allTextContents();
        assert.equal(order[0], await page.evaluate(() => t("Provider's proxy")), `${where}: the own row stays above the accounts`);
        assert.deepEqual(order.slice(1).sort(), [...MANY].sort(), where);

        // ticking one redraws the page, and the fold stays as the reader left
        // it: the tick is for a batch, not for what is shown
        await page.locator("#pnBind .pn-bind:not(.pn-own)", { hasText: MANY[0] }).locator('input[type="checkbox"]').check();
        assert.equal(await many.getAttribute("aria-expanded"), "true", where);
        assert.equal(await rowsOf(page).count(), FEW.length + MANY.length, where);

        // a click again puts them away, and the tick is still there when they
        // come back
        await many.click();
        await showRows(page, FEW.length);
        assert.equal(await many.getAttribute("aria-expanded"), "false", where);
        await many.click();
        await showRows(page, FEW.length + MANY.length);
        assert.ok(await page.locator("#pnBind .pn-bind:not(.pn-own)", { hasText: MANY[0] }).locator('input[type="checkbox"]').isChecked(), `${where}: the fold kept the tick`);

        // the head is a button: Enter folds it too, and the focus stays on it
        await many.click();
        await showRows(page, FEW.length);
        await many.focus();
        await page.keyboard.press("Enter");
        await showRows(page, FEW.length + MANY.length);
        assert.equal(await many.getAttribute("aria-expanded"), "true", where);
        assert.ok(await many.evaluate((b) => b === document.activeElement), `${where}: the head keeps the focus`);

        // the four-account provider never folded: its head was a way in and
        // out all along
        await few.click();
        await showRows(page, MANY.length);
        assert.equal(await few.getAttribute("aria-expanded"), "false", where);
        assert.deepEqual((await rowsOf(page).allTextContents()).sort(), [...MANY].sort(), where);

        assert.deepEqual(errors, [], where);
        await context.close();
      }
    }
  });
}
