// Run with Node's test runner and Playwright on the module path; see README.md.
// The accounts on one node are found by the node filter beside the provider's,
// ticked together and taken to another node in one write (2026-11-18): the
// accounts that share a node are what a vendor's node move is done to, and
// picking them one by one was the page's only way. A node no account is on
// any more takes the filter back to every one, so the list never sits empty
// after the write that emptied it; the two filters still cross to nothing,
// and say so. English and Chinese, both engines, a narrow window; the API is
// faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

const NODE6 = "node6.touf.shop (154.23.242.78)";
const JP = "2x专线-日本-1";
const JP_SUB = "羽毛世界";
const ADDR6 = "http://127.0.0.1:20403";
const ADDRJP = "http://127.0.0.1:20512";
// two providers' accounts: two of LobsterAI's on node6, one on the Japanese
// node, one on its own proxy, and one of Fixture's on node6
const A = "a@example.com";
const B = "b@example.com";
const C = "c@example.com";
const D = "d@example.com";
const E = "e@example.com";

const subscriptions = [
  { id: "", name: "muchen", url: "https://sub.example.com/clash", enabled: true, nodes: 38, picked: 1 },
  { id: "a7879c87", name: JP_SUB, url: "https://sub-1.example.com/clash", enabled: true, nodes: 12, picked: 1 },
];
const nodes = [
  { sub: "", name: NODE6, type: "hysteria2", picked: true, port: 20403, address: ADDR6 },
  { sub: "a7879c87", name: JP, type: "trojan", picked: true, port: 20512, address: ADDRJP },
];

function serve(lang, posts, binds) {
  const owner = { id: "hub-lobsterai", name: "LobsterAI", icon: "generic", chat: "", models: [], agents: [], fallback: [], headers: {}, keyList: [], proxy: "" };
  owner.account = { agent: "hub-lobsterai", agentName: "LobsterAI", user: A, logins: [A, B, C, D].map((u, i) => ({ user: u, on: true, active: i === 0 })) };
  owner.accountProxies = {};
  const other = { id: "fixture", name: "Fixture", icon: "generic", chat: "", models: [], agents: [], fallback: [], headers: {}, keyList: [], proxy: ADDR6 };
  other.account = { agent: "fixture", agentName: "Fixture", user: E, logins: [{ user: E, on: true, active: true }] };
  other.accountProxies = {};
  const provider = { providers: [owner, other], presets: [], excluded: [], gateway: { running: true, window: true } };
  const at = (b) => [owner, other].find((p) => p.account.agent === b.provider || p.id === b.provider);
  const drawing = () => ({
    version: "v1.19.34",
    supported: true,
    downloaded: true,
    subscriptions,
    nodes,
    running: true,
    autoStart: true,
    binds: binds.map((b) => ({ ...b })),
  });
  return async (route) => {
    const url = new URL(route.request().url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs = {lang:"${lang}",theme:"light",web:true};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/nodes" && route.request().method() === "GET") return json(drawing());
    if (url.pathname === "/api/nodes/bind" && route.request().method() === "POST") {
      const body = route.request().postDataJSON() || {};
      posts.push(body);
      for (let i = binds.length - 1; i >= 0; i -= 1) {
        if ((body.targets || []).some((t) => t.provider === binds[i].provider && String(t.user).toLowerCase() === binds[i].user)) {
          at(binds[i]).accountProxies[binds[i].user] = "";
          binds.splice(i, 1);
        }
      }
      const node = nodes.find((n) => n.name === body.node && (n.sub || "") === (body.sub || ""));
      for (const t of body.targets || []) {
        const user = String(t.user).toLowerCase();
        // the kernel keeps a bind only for a node: the provider's own proxy is
        // the absence of one, and its address goes with it
        if (body.node) {
          binds.push({ provider: t.provider, user, sub: body.sub || undefined, node: body.node });
          at(t).accountProxies[user] = node ? node.address : "";
        } else {
          delete at(t).accountProxies[user];
        }
      }
      return json(drawing());
    }
    if (url.pathname === "/api/providers") return json(provider);
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

// the accounts and keys alone: a provider's own row is a .pn-bind too,
// and it is the provider's proxy, not one of its accounts (2026-11-28)
const rowsOf = (page) => page.locator("#pnBind .pn-bind:not(.pn-own) .who");
const pickOf = (page, user) => page.locator("#pnBind .pn-bind", { hasText: user }).locator(".pn-node-pick");

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: the accounts on one node are filtered, ticked together and moved`, async (t) => {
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
        const posts = [];
        const binds = [
          { provider: "hub-lobsterai", user: A, sub: "", node: NODE6 },
          { provider: "hub-lobsterai", user: B, sub: "", node: NODE6 },
          { provider: "hub-lobsterai", user: C, sub: "a7879c87", node: JP },
          // E has no bind of its own: Fixture's own proxy is node6's port,
          // and the account list must find E under node6 all the same
          // a key removed at its provider leaves a bind no account row can
          // show: it must not be counted among the node's accounts
          { provider: "fixture", key: "a-removed-key", sub: "", node: NODE6 },
        ];
        await page.route("**/*", serve(lang, posts, binds));
        await page.goto("http://magpie.test/?view=proxynodes");
        await rowsOf(page).first().waitFor();

        const useCount = (name) => page.locator("#pnNodes .pn-node", { hasText: name }).locator(".pn-use").textContent();
        assert.equal((await useCount(NODE6)).trim(), "3", where);

        const nodePick = page.locator("#pnBind .pn-nodepick");
        const menu = page.locator(".proto-menu");
        const say = (k, v) => page.evaluate(([k, v]) => t(k, v), [k, v]);
        const allNodes = await say("All nodes");
        const ownProxy = await say("Provider's proxy");
        const showRows = async (n) => page.waitForFunction(
          ([n]) => document.querySelectorAll("#pnBind .pn-bind:not(.pn-own) .who").length === Number(n),
          [n],
        );
        // every account to begin with, under the filter the page opens on
        assert.equal((await nodePick.textContent()).trim(), allNodes, where);
        assert.equal(await rowsOf(page).count(), 5, where);

        // node6's accounts, both providers' together; each option says how
        // many accounts and keys go out through its node
        await nodePick.click();
        await menu.waitFor();
        const menuNote = async (name) => (await menu.locator(".pm-item", { hasText: name }).locator(".pm-note").textContent()).trim();
        assert.equal(await menuNote(NODE6), await say("{n} accounts and keys", { n: 3 }), where);
        assert.equal(await menuNote(JP), await say("{n} accounts and keys", { n: 1 }), where);
        assert.equal(await menuNote(ownProxy), await say("{n} accounts and keys", { n: 1 }), where);
        await menu.locator(".pm-item", { hasText: NODE6 }).click();
        await showRows(3);
        assert.deepEqual((await rowsOf(page).allTextContents()).sort(), [A, B, E], where);

        // all three ticked at once and taken to the Japanese node
        await page.locator("#pnBind .pn-all input").check();
        const batch = page.locator("#pnBind .row-head button", { hasText: await say("Set node ({n})", { n: 3 }) });
        await batch.click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: JP }).click();
        await page.waitForFunction(
          ([a, b, e]) => [a, b, e].every((u) => {
            const row = [...document.querySelectorAll("#pnBind .pn-bind")].find((r) => r.querySelector(".who")?.textContent.trim() === u);
            return row?.querySelector(".pn-node-pick")?.textContent.includes("2x专线-日本-1");
          }),
          [A, B, E],
        );
        assert.equal(posts.length, 1, `${where}: one write for all three`);
        assert.deepEqual(posts[0].targets.map((x) => x.user).sort(), [A, B, E], where);
        assert.equal(posts[0].sub, "a7879c87", where);
        assert.equal(posts[0].node, JP, where);
        // node6 has no account now: the filter is back to every one rather than
        // an empty list the reader would take for a failed write
        assert.equal((await nodePick.textContent()).trim(), allNodes, where);
        assert.equal(await rowsOf(page).count(), 5, where);

        // the node they went to holds four of them
        await nodePick.click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: `${JP_SUB} · ${JP}` }).click();
        await showRows(4);
        assert.deepEqual((await rowsOf(page).allTextContents()).sort(), [A, B, C, E], where);

        // the provider's filter narrows it to Fixture's one
        const provPick = page.locator("#pnBind .pn-provpick");
        await provPick.click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: "Fixture" }).click();
        await showRows(1);
        assert.deepEqual(await rowsOf(page).allTextContents(), [E], where);

        // and the two filters cross to nothing: Fixture has no account on its
        // own proxy, so the list says so instead of looking broken
        await nodePick.click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: ownProxy }).click();
        await page.waitForFunction(
          ([hint]) => [...document.querySelectorAll("#pnBind .hint")].some((h) => h.textContent.trim() === hint),
          [await say("No account or key matches these filters.")],
        );
        assert.equal(await rowsOf(page).count(), 0, where);

        // the two filters and the two buttons still fit a narrow window
        assert.ok(await page.evaluate(() => {
          const h = document.querySelector("#pnBind .row-head");
          return h.scrollWidth <= h.clientWidth + 1;
        }), `${where}: the head fits`);
        assert.deepEqual(errors, [], where);
        await context.close();
      }
    }
  });
}
