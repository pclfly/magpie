// Run with Node's test runner and Playwright on the module path; see README.md.
// A bind made on the Proxy nodes page shows the node it just chose (2026-11-18):
// the account's row reads its node from the binds the page holds, and the
// write's own answer is that state — the page used to keep the binds it first
// read, so a row said the node the account had just left until Refresh, while
// the write itself had gone through. English and Chinese, both engines, a
// narrow window; the API is faked here.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");

// the subscription's own name read on the row's node: the page names a node
// by its subscription and its name, since two subscriptions name theirs alike
const MUCHEN = "muchen";
const NODE6 = "node6.touf.shop (154.23.242.78)";
const JP = "2x专线-日本-1";
const JP_SUB = "羽毛世界";
const USER = "167****3183";
// the addresses the plan gives the two nodes: the kernel's ports in the range
// an account is bound to
const ADDR6 = "http://127.0.0.1:20403";
const ADDRJP = "http://127.0.0.1:20512";

const subscriptions = [
  { id: "", name: MUCHEN, url: "https://sub.example.com/clash", enabled: true, nodes: 38, picked: 1 },
  { id: "a7879c87", name: JP_SUB, url: "https://sub-1.example.com/clash", enabled: true, nodes: 12, picked: 1 },
];
const nodes = [
  { sub: "", name: NODE6, type: "hysteria2", picked: true, port: 20403, address: ADDR6 },
  { sub: "a7879c87", name: JP, type: "trojan", picked: true, port: 20512, address: ADDRJP },
];

function serve(lang, posts, binds) {
  // the account as the providers page lists it: one account, whose proxy is
  // the port of the node it is bound to — what the kernel writes beside the
  // bind it keeps
  const owner = { id: "hub-lobsterai", name: "LobsterAI", icon: "generic", chat: "", models: [], agents: [], fallback: [], headers: {}, keyList: [], proxy: "" };
  owner.account = { agent: "hub-lobsterai", agentName: "LobsterAI", user: USER, logins: [{ user: USER, on: true, active: true }] };
  owner.accountProxies = { [USER.toLowerCase()]: ADDR6 };
  const providers = { providers: [owner], presets: [], excluded: [], gateway: { running: true, window: true } };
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
      // the kernel keeps one bind an account (or a key), so the write replaces
      // the one it had; a node "" is the provider's proxy again, and takes the
      // account's own address away as it does
      for (let i = binds.length - 1; i >= 0; i -= 1) {
        if ((body.targets || []).some((t) => t.provider === binds[i].provider && (t.user ? t.user === binds[i].user : t.key === binds[i].key))) binds.splice(i, 1);
      }
      for (const t of body.targets || []) {
        binds.push({ provider: t.provider, user: t.user || undefined, key: t.key || undefined, sub: body.sub || undefined, node: body.node });
        const key = String(t.user || t.key || "").toLowerCase();
        const at = nodes.find((n) => n.name === body.node && (n.sub || "") === (body.sub || ""));
        if (at) owner.accountProxies[key] = at.address;
        else delete owner.accountProxies[key];
      }
      return json(drawing());
    }
    if (url.pathname === "/api/providers") return json(providers);
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    await route.fulfill({ body: await fs.readFile(file), contentType });
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  test(`${engine}: a bind on the Proxy nodes page shows the node it just chose`, async (t) => {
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
        const binds = [{ provider: "hub-lobsterai", user: USER, sub: "", node: NODE6 }];
        await page.route("**/*", serve(lang, posts, binds));
        await page.goto("http://magpie.test/?view=proxynodes");

        const row = page.locator("#pnBind .pn-bind", { hasText: USER });
        const pick = row.locator(".pn-node-pick");
        await pick.waitFor();
        // the node it goes out through today, named by its subscription
        assert.equal((await pick.textContent()).trim(), `${MUCHEN} · ${NODE6}`, where);

        // the same node another subscription lists, chosen for this account
        await pick.click();
        const menu = page.locator(".proto-menu");
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: JP }).click();
        // drawn from the write's answer: the row says the node chosen, never
        // the one it left, and no Refresh is pressed
        await page.waitForFunction(
          ([jp]) => [...document.querySelectorAll("#pnBind .pn-bind .pn-node-pick")].some((b) => b.textContent.includes(jp)),
          [JP],
        );
        assert.deepEqual(posts[0], {
          targets: [{ provider: "hub-lobsterai", user: USER, key: "" }],
          sub: "a7879c87",
          node: JP,
        }, where);
        assert.equal((await pick.textContent()).trim(), `${JP_SUB} · ${JP}`, where);
        // and it stays that way when the page is drawn again
        await page.evaluate(() => pnDraw());
        assert.equal((await pick.textContent()).trim(), `${JP_SUB} · ${JP}`, where);

        // back to the provider's own proxy, from the same row
        const own = await page.evaluate(() => t("Provider's proxy"));
        await pick.click();
        await menu.waitFor();
        await menu.locator(".pm-item", { hasText: own }).click();
        await page.waitForFunction(
          ([label]) => [...document.querySelectorAll("#pnBind .pn-bind .pn-node-pick")].some((b) => b.textContent.trim() === label),
          [own],
        );
        assert.equal(posts.length, 2, `${where}: one write each`);
        assert.deepEqual(posts[1], { targets: [{ provider: "hub-lobsterai", user: USER, key: "" }], sub: "", node: "" }, where);
        assert.deepEqual(errors, [], where);
        await context.close();
      }
    }
  });
}
