// Run with Node's test runner and Playwright on the module path; see README.md.
// The subscription nodes list's tabs: All, Enabled (carried, not turned off
// or filtered out), Listening (a port the kernel listens on now, including
// one served by another node while its own is down), Not listening (no
// listening port, or the kernel stopped) and Failed (its last test failed).
// A node never tested is not failed; a picked node with a port is listening
// only while the kernel runs. Both engines, English and Chinese, wide and
// narrow; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const subscriptions = [{ id: "", name: "muchen", url: "https://sub.example.com/clash", enabled: true, nodes: 7, picked: 2 }];
const nodes = [
  { sub: "", name: "listening-node", type: "vless", picked: true, port: 20403, address: "http://127.0.0.1:20403", servedBy: "standin-node", test: { ms: 320, at: "2026-12-10T00:00:00Z" } },
  { sub: "", name: "standin-node", type: "vless", serves: "listening-node", test: { ms: 180, at: "2026-12-10T00:00:00Z" } },
  { sub: "", name: "picked-no-port", type: "trojan", picked: true, test: { ms: 210, at: "2026-12-10T00:00:00Z" } },
  { sub: "", name: "plain-node", type: "ss", test: { ms: 150, at: "2026-12-10T00:00:00Z" } },
  { sub: "", name: "failed-node", type: "vless", test: { error: "dial tcp: timeout", at: "2026-12-10T00:00:00Z" } },
  { sub: "", name: "off-node", type: "vless", off: true },
  { sub: "", name: "filtered-node", type: "vless", filtered: true },
];

function serve(lang, running) {
  const drawing = () => ({
    version: "v1.19.34",
    supported: true,
    downloaded: true,
    subscriptions,
    nodes,
    running,
    autoStart: true,
    binds: [],
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/nodes" && route.request().method() === "GET") return json(drawing());
    if (url.pathname === "/api/providers") return json({ providers: [], presets: [], excluded: [], gateway: { running: true, window: true } });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

const WORD = {
  en: { all: "All", on: "Enabled", listening: "Listening nodes", unlistening: "Not listening", failed: "Failed" },
  zh: { all: "全部", on: "启用", listening: "监听中", unlistening: "未监听", failed: "失败" },
};

const nodeNames = (page) => page.locator("#pnNodes .pn-list .pn-node").evaluateAll(
  (list) => list.map((row) => (row.querySelector("input[data-key]")?.dataset.key || "").split("\n").at(-1)),
);

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the subscription nodes tabs are All, Enabled, Listening, Not listening and Failed`, async (t) => {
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
        await page.route("**/*", serve(lang, true));
        await page.goto("http://magpie.test/?view=proxynodes");
        await page.waitForSelector(".pn-tabs");
        const w = WORD[lang];
        const tabs = await page.locator(".pn-tabs .opt").allInnerTexts();
        assert.deepEqual(tabs.map((x) => x.trim()), [w.all, w.on, w.listening, w.unlistening, w.failed], `${where}: ${JSON.stringify(tabs)}`);
        const shown = async (tab) => {
          await page.locator(`.pn-tabs .opt[data-seg="${tab}"]`).click();
          return nodeNames(page);
        };
        let said = await shown("on");
        for (const n of ["listening-node", "standin-node", "picked-no-port", "plain-node", "failed-node"]) assert.ok(said.includes(n), `${where} Enabled keeps ${n}: ${said}`);
        for (const n of ["off-node", "filtered-node"]) assert.ok(!said.includes(n), `${where} Enabled drops ${n}: ${said}`);
        said = await shown("listening");
        for (const n of ["listening-node", "standin-node"]) assert.ok(said.includes(n), `${where} Listening keeps ${n}: ${said}`);
        for (const n of ["picked-no-port", "plain-node", "failed-node", "off-node", "filtered-node"]) assert.ok(!said.includes(n), `${where} Listening drops ${n}: ${said}`);
        said = await shown("unlistening");
        for (const n of ["picked-no-port", "plain-node", "failed-node", "off-node", "filtered-node"]) assert.ok(said.includes(n), `${where} Not listening keeps ${n}: ${said}`);
        for (const n of ["listening-node", "standin-node"]) assert.ok(!said.includes(n), `${where} Not listening drops ${n}: ${said}`);
        said = await shown("failed");
        assert.ok(said.includes("failed-node"), `${where} Failed keeps its node: ${said}`);
        for (const n of ["listening-node", "standin-node", "plain-node", "off-node"]) assert.ok(!said.includes(n), `${where} Failed drops ${n}: ${said}`);
        said = await shown("all");
        for (const n of ["listening-node", "standin-node", "picked-no-port", "plain-node", "failed-node", "off-node", "filtered-node"]) assert.ok(said.includes(n), `${where} All keeps ${n}: ${said}`);
        assert.deepEqual(errors, [], where);
        await context.close();
      }
    }
  });
  test(`${engine}: with the kernel stopped nothing is listening`, async (t) => {
    const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
    t.after(() => browser.close());
    const page = await (await browser.newContext({ viewport: { width: 1100, height: 900 }, reducedMotion: "reduce" })).newPage();
    page.setDefaultTimeout(5000);
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    await page.route("**/*", serve("en", false));
    await page.goto("http://magpie.test/?view=proxynodes");
    await page.waitForSelector(".pn-tabs");
    await page.locator('.pn-tabs .opt[data-seg="listening"]').click();
    const said = await nodeNames(page);
    for (const n of ["listening-node", "standin-node"]) assert.ok(!said.includes(n), `nothing is listening on ${n} while the kernel is stopped: ${said}`);
    await page.locator('.pn-tabs .opt[data-seg="unlistening"]').click();
    const kept = await nodeNames(page);
    for (const n of ["listening-node", "standin-node"]) assert.ok(kept.includes(n), `${n} is in Not listening instead: ${kept}`);
    assert.deepEqual(errors, []);
  });
}
