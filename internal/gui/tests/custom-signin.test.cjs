// Local sign-in policy through the official page hook, without a real backend.
const assert = require("node:assert/strict");
const fs = require("node:fs/promises");
const path = require("node:path");
const { test } = require("node:test");
const { chromium, webkit } = require("playwright");

const assets = path.resolve(__dirname, "../assets");
const address = "http://127.0.0.1:19000";
const plugin = { id: "fakeco", pid: "fakeco", name: "FakeCo", icon: "generic", spec: "fake-auth", models: 1,
  methods: [{ type: "oauth", label: "Browser" }, { type: "api", label: "API key" }] };

function serve(lang, seen) {
  const flows = {};
  return async (route) => {
    const req = route.request(), url = new URL(req.url());
    const json = (data) => route.fulfill({ json: data });
    if (url.pathname === "/boot.js") return route.fulfill({ contentType: "text/javascript", body: `window.bootPrefs={lang:${JSON.stringify(lang)},theme:"light",web:false};` });
    if (url.pathname === "/wails/runtime.js") return route.fulfill({ contentType: "text/javascript", body: "export const Window = {};" });
    if (url.pathname === "/api/state") return json({ agents: [], profiles: [], settings: { lang, theme: "light" } });
    if (url.pathname === "/api/providers") return json({ providers: [{ id: "openai", name: "OpenAI", icon: "openai", preset: "openai", models: [], agents: [], key: { set: true, masked: "sk-…ab12" }, account: { agent: "fakeco", agentName: "FakeCo", user: "existing", logins: [{ user: "existing", active: true, on: true }] } }], presets: [], excluded: [], gateway: { running: true, window: true }, plugins: [plugin] });
    if (url.pathname === "/api/groups") return json({ groups: [], pools: [] });
    if (url.pathname === "/api/gateway/trace") return json({ routes: [] });
    if (url.pathname === "/api/usage/quotas") return json([]);
    if (url.pathname === "/api/nodes") {
      seen.nodes++;
      if (seen.nodesDown) return route.fulfill({ status: 503, json: { error: "fixture unavailable" } });
      return json({ running: seen.running, subscriptions: [{ id: "a", name: "Fixture" }], nodes: [
        { sub: "a", name: "Tokyo", picked: true, address },
        { sub: "a", name: "Duplicate", picked: true, address },
        { sub: "a", name: "No port", picked: true },
        { sub: "a", name: "Not picked", address: "http://127.0.0.1:19001" },
      ] });
    }
    if (url.pathname === "/api/plugin-signin/prompt") {
      const b = req.postDataJSON(), inputs = { ...b.inputs };
      if (b.key) inputs[b.key] = b.value;
      return json(inputs.team ? { inputs } : { inputs, prompt: { type: "text", key: "team", message: "Team" } });
    }
    if (url.pathname === "/api/plugin-signin") {
      const b = req.postDataJSON();
      seen.starts.push(b);
      const id = "p" + seen.starts.length;
      flows[id] = { id, agent: "fakeco", state: "waiting", url: "https://example.test/oauth/" + id, linkOnly: !!b.linkOnly };
      return json(flows[id]);
    }
    const flow = url.pathname.match(/^\/api\/signin\/(p\d+)(\/cancel)?$/);
    if (flow) {
      if (flow[2]) flows[flow[1]].state = "canceled";
      return json(flows[flow[1]]);
    }
    if (url.pathname === "/api/open") {
      seen.opens++;
      return seen.browserDown ? route.fulfill({ status: 400, json: { error: "fixture browser unavailable" } }) : json({});
    }
    if (url.pathname.startsWith("/api/")) return json({});
    const file = path.join(assets, url.pathname === "/" ? "index.html" : url.pathname);
    const contentType = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".png": "image/png" }[path.extname(file)];
    try { await route.fulfill({ body: await fs.readFile(file), contentType }); }
    catch { await route.fulfill({ status: 404, body: "" }); }
  };
}

for (const engine of (process.env.BROWSER ? [process.env.BROWSER] : ["chromium", "webkit"])) {
  for (const lang of ["en", "zh", "zh-TW", "ja", "de", "ko"]) {
    test(`${engine} ${lang}: node page hooks and sign-in flow options stay independent`, async (t) => {
      const browser = await (engine === "webkit" ? webkit.launch() : chromium.launch({ channel: "chromium" }));
      t.after(() => browser.close());
      const page = await (await browser.newContext({ viewport: { width: 900, height: 800 }, reducedMotion: "reduce" })).newPage();
      page.setDefaultTimeout(5000);
      page.setDefaultNavigationTimeout(60000);
      const errors = [], seen = { nodes: 0, running: true, starts: [], opens: 0, browserDown: true };
      page.on("pageerror", (e) => errors.push(e.message));
      await page.route("**/*", serve(lang, seen));
      await page.goto("http://magpie.test/?view=providers");
      await page.locator("#addProvider").click();
      const sheet = page.locator("#addSheet"), box = sheet.locator(".signing");
      await sheet.locator('.tile[data-pick="FakeCo"]').click();
      await box.locator(".acts .via").waitFor();
      assert.equal(await page.locator("#view-proxynodes").isVisible(), false);
      const before = seen.nodes;
      await box.locator(".acts .via").click();
      const menu = page.locator(".proto-menu");
      const node = menu.locator(".pm-item", { hasText: "Fixture · Tokyo" });
      await node.waitFor();
      assert(seen.nodes > before, "the menu reads current nodes through the page hook");
      assert.equal(await menu.locator(".pm-item", { hasText: "Fixture · Duplicate" }).count(), 0, "addresses are unique");
      assert.equal(await menu.locator(".pm-item", { hasText: "Not picked" }).count(), 0);
      await node.click();
      assert.deepEqual(seen.starts, [], "choosing a node starts no sign-in");
      await box.locator('button[data-method="0"]').click();
      await box.getByRole("textbox", { name: "Team" }).fill("blue");
      await box.getByRole("textbox", { name: "Team" }).press("Enter");
      await box.locator(".signlink").waitFor();
      assert.deepEqual(seen.starts, [{ provider: "fakeco", method: 0, inputs: { team: "blue" }, proxy: address, linkOnly: true }]);
      assert.equal(seen.opens, 0);
      await box.locator(".signlink button.link").click();
      await box.locator(".s", { hasText: "fixture browser unavailable" }).waitFor();
      const held = await page.evaluate(() => t("Pick the proxy below first, then open the sign-in page when you are ready."));
      assert(!(await box.textContent()).includes(held), "an opening failure is shown ahead of the waiting instruction");
      assert.equal(seen.opens, 1);
      seen.browserDown = false;
      await box.locator(".signlink button.link").click();
      await box.locator(".s", { hasText: "fixture browser unavailable" }).waitFor({ state: "detached" });
      assert.equal(seen.opens, 2);
      assert.equal(await page.evaluate(() => signing.manuallyOpened), true);

      // An explicit remote choice survives the method picker and a question,
      // including an existing account that has no proxy-first hold.
      await page.evaluate(async () => {
        stopSignIn();
        await startPluginSignIn(subOf("fakeco"), null, {}, { user: "existing", proxy: "direct", linkOnly: true });
      });
      await box.locator('button[data-method="0"]').click();
      await box.getByRole("textbox", { name: "Team" }).fill("green");
      await box.getByRole("textbox", { name: "Team" }).press("Enter");
      await box.locator(".signlink").waitFor();
      assert.deepEqual(seen.starts.at(-1), { provider: "fakeco", method: 0, inputs: { team: "green" }, user: "existing", proxy: "direct", linkOnly: true });
      const remote = await page.evaluate(() => t("Copy the link below into a browser on the other computer."));
      assert((await box.textContent()).includes(remote));

      // A new reauthentication does not inherit the previous flow's hold.
      await page.evaluate(async () => {
        stopSignIn();
        await startPluginSignIn(subOf("fakeco"), 0, { team: "renew" }, { user: "existing" });
      });
      await box.locator(".signlink").waitFor();
      assert.equal(seen.starts.at(-1).linkOnly, undefined);
      assert.equal(await page.evaluate(() => signing.hold), false);

      const choices = await page.evaluate(async (addr) => {
        const { signInProxies } = await import("./custom/signin.js");
        const base = [{ v: addr, name: "Existing" }, { v: "\x01", name: "Custom…" }];
        return signInProxies(base);
      }, address);
      assert.deepEqual(choices.map((x) => x.v), [address, "\x01"]);
      seen.running = false;
      assert.deepEqual(await page.evaluate(async () => (await import("./custom/signin.js")).signInProxies([])), []);
      await page.evaluate(() => featuresOff.add("proxynodes"));
      const disabled = seen.nodes;
      assert.deepEqual(await page.evaluate(async () => (await import("./custom/signin.js")).signInProxies([])), []);
      assert.equal(seen.nodes, disabled, "a disabled plugin isn't queried");
      await page.evaluate(() => featuresOff.delete("proxynodes"));
      seen.nodesDown = true;
      assert.deepEqual(await page.evaluate(async () => (await import("./custom/signin.js")).signInProxies([])), []);
      assert.equal(await page.locator("#view-proxynodes .slot-error").count(), 0, "an unavailable optional menu leaves the node page intact");
      assert.deepEqual(errors, []);
    });
  }
}
