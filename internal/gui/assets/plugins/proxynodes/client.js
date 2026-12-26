// The Proxy nodes page: the Clash subscriptions the user added, the nodes
// they list, the kernel that carries them, and which node each account or
// key goes out through.
//
// A page the Proxy nodes plugin adds to the window (kernel.js), its words
// in i18n.js beside this file. Classic script, loaded before app.js: what
// runs as it loads touches neither the page nor app.js. mount draws it,
// and from then on the page keeps itself, watching its own hidden and the
// language.
//
// Nothing here starts the kernel by itself: the user's button does, and
// the plugin starts it at magpie's own start when kernel.json says
// autoStart. A bind is only offered for a node the kernel listens on now,
// so a page can't bind an account to a port nothing answers. A node is
// tested through the kernel's own control interface, which is why a test
// needs the kernel running and why a node with no port can still be
// measured.
magpie.plugin("proxynodes", (ctx) => {
  ctx.slots.add("page", {
    key: "proxynodes",
    title: "Clash proxy nodes",
    html: `
    <div class="row-head"><span class="label" data-t>Clash proxy nodes</span><span class="note" id="pnSub"></span><span class="grow"></span>
      <button class="text" type="button" id="pnReload" data-t>Refresh</button>
    </div>
    <section class="pn" id="pn">
      <div class="pn-box" id="pnKernel"></div>
      <div class="pn-box" id="pnSources"></div>
      <div class="pn-box" id="pnNodes"></div>
      <div class="pn-box" id="pnBind"></div>
    </section>
`,
    mount() {
      const ready = document.readyState === "loading" ? new Promise((go) => document.addEventListener("DOMContentLoaded", go, { once: true })) : Promise.resolve();
      return ready.then(() => proxyNodesPage(this));
    },
    async signInProxies() {
      let s;
      try { s = await api("nodes"); } catch { return []; }
      if (featuresOff.has("proxynodes") || !s?.running) return [];
      return (s.nodes || []).filter((n) => pnOwnPort(n)).map((n) => ({
        v: n.address, name: pnNodeLabel(n, s.subscriptions), literalName: true, note: t("through the kernel"),
      }));
    },
    // an account's proxy may have been set in its provider's editor while
    // this page was away: read the binds and accounts again when it opens
    open() {
      pnRead(false);
      pnLoadProviders(true);
    },
  });
});

// the page's state, as /api/nodes answers it
let pnState = null;
let pnBusy = false;
// the nodes ticked for a test, by subscription and name: what "Test
// selected" measures, which is not the same as a node given a port
let pnSel = new Set();
// the accounts and keys ticked, by provider and who: what "Set node" sets
// one node for
let pnAcctSel = new Set();
// the subscription being added or edited: { id, name, url, ua, exclude,
// file, doc }, nil when none is. doc is what a file chosen in the form held,
// which makes the form an import.
let pnEditing = null;
// the read a test's progress asks for
let pnTimer = 0;
// raised when a write's answer is taken: a read that started before it is
// older than what the page shows, and must not draw over it
let pnGen = 0;
// the write under way, when it is one that restarts the kernel: the page
// says so while it waits for the ports to answer again
let pnWriting = "";
// the writes that restart the kernel on a new plan
const PN_RESTARTS = new Set(["nodes/picked", "nodes/off", "nodes/kernel", "nodes/standin", "nodes/subscription"]);
// the providers, read by this page when the window hasn't: the window's
// list is filled by the Providers page (its prefetch keeps its own aside),
// so a page opened first would otherwise find no account at all
let pnProv = null;
// what the two lists show: every subscription's nodes, every provider's
// accounts, until one is picked. "*" is every one — not "": the first
// subscription's id is "" (magpie's before the list), and it would mean
// that one alone.
let pnSubFilter = "*";
let pnProvFilter = "*";
// the providers whose accounts the reader has folded or unfolded by hand, by
// provider id: one with five or more accounts starts folded, so a vendor's
// twenty rows don't bury the next provider. An id missing here is the
// default, which is what a page read again keeps to.
let pnProvOpen = new Map();
// from how many accounts a provider's own list starts folded away
const PN_FOLD = 5;
// which nodes the list shows: all, the carried ones (on), the ones with a
// port the kernel listens on now (listening), the ones without one
// (unlistening) or the ones whose last test failed (failed)
let pnNodeFilter = "all";
// which node's accounts the account list below shows: "*" every one, "own"
// the ones on the provider's own proxy, or a node by pnKey — the accounts
// that go out through one node, ticked to take another together
let pnAcctNodeFilter = "*";
// where the node list was scrolled to, and which row's box had the focus:
// ticking one redraws the page, and a list that starts at the top again
// loses the row the reader was at
let pnListTop = 0;
let pnFocusKey = null;

async function proxyNodesPage(part) {
  const reload = $("#pnReload");
  if (reload) reload.onclick = () => { pnRead(true); pnLoadProviders(true); };
  await pnRead(false);
  // read the accounts every time the page opens: a sign-in made while the
  // page was closed (or an import) must show without the reader finding
  // Reload first
  pnLoadProviders(true);
}

// pnRead is the page drawn from /api/nodes; loud says a failed read out.
async function pnRead(loud) {
  const gen = pnGen;
  try {
    const s = await api("nodes");
    // a write's answer that landed meanwhile is newer than this read
    if (gen === pnGen) pnState = s;
  } catch (e) {
    if (loud) status(e.message || String(e), "err");
    if (gen === pnGen) pnState = { error: e.message || String(e) };
  }
  pnDraw();
}

// pnWrite is a call that changes something, then the page drawn again. It
// answers whether it went through, which an edit keeps its form open for.
async function pnWrite(path, body) {
  if (pnBusy) return false;
  pnBusy = true;
  pnWriting = PN_RESTARTS.has(path) ? path : "";
  let done = false;
  // a pick, a node turned off and the kernel's buttons restart the kernel,
  // which waits for every port to answer again: the page reads itself while
  // it waits, so the node shows as picked at once instead of after the
  // restart, and says the kernel is coming up
  const every = pnWriting ? setInterval(() => pnRead(false), 1000) : 0;
  pnDraw();
  try {
    const s = await api(path, body);
    pnGen++;
    pnState = s;
    status(t("Saved"), "ok");
    done = true;
  } catch (e) {
    status(e.message || String(e), "err");
  } finally {
    clearInterval(every);
    pnBusy = false;
    pnWriting = "";
  }
  pnDraw();
  return done;
}

// pnProviders is the accounts and keys the page lists: this page's own
// read, which a bind reads again, and the window's when that read failed.
function pnProviders() {
  return pnProv || providers?.providers || providersEarly?.got?.providers || [];
}

// pnLoadProviders reads the accounts and keys, and draws them: every time
// the page opens, and again after a bind — a row's node is read from the
// provider's own map, which the page's copy still has as it was.
async function pnLoadProviders(again) {
  if (pnProv && !again) return;
  try {
    pnProv = (await api("providers")).providers || [];
  } catch {
    pnProv = pnProv || [];
  }
  pnDraw();
}

function pnDraw() {
  if (!pnState) return;
  const s = pnState;
  const sub = $("#pnSub");
  if (sub) sub.textContent = s.running ? t("the kernel is running") : t("the kernel is stopped");
  // a node the list no longer has is not ticked for anything
  const live = new Set((s.nodes || []).map(pnKey));
  for (const k of [...pnSel]) if (!live.has(k)) pnSel.delete(k);
  pnKernel(s);
  pnSources(s);
  pnNodes(s);
  pnBind(s);
  pnPoll();
}

// pnPoll reads the page again while a test runs: each node's answer lands
// as it comes, and the last one ends the run.
function pnPoll() {
  clearTimeout(pnTimer);
  if (pnState && (pnState.testing || pnState.starting)) pnTimer = setTimeout(() => pnRead(false), 800);
}

// pnKernel draws the kernel: whether it is on disk and running, how many
// nodes it listens for, and the buttons that start, stop and restart it.
function pnKernel(s) {
  const box = $("#pnKernel");
  if (!box) return;
  box.replaceChildren();
  const head = el("div", "row-head");
  head.append(el("span", "label", t("Proxy kernel")));
  head.append(el("span", "grow"));
  box.append(head);
  if (!s.supported) {
    box.append(el("div", "hint", t("No kernel is known for this computer: it is built for Windows and Linux on amd64 and arm64.")));
    return;
  }
  const line = el("div", "row");
  line.append(el("div", "who", t("mihomo {version}", { version: s.version })));
  const on = s.running;
  const listening = (s.nodes || []).filter((n) => n.picked).length;
  // a start under way: the ports answer again when it ends, which is as
  // long as the slowest node needs
  const starting = !!s.starting || !!pnWriting;
  if (!s.downloaded) line.append(el("span", "sub", t("Fetched the first time it starts")));
  if (on) line.append(el("span", "sub", t("{n} nodes are listening", { n: listening })));
  const btn = el("button", "text" + (on ? " danger" : " primary"), on ? t("Stop") : t("Start the kernel"));
  btn.type = "button";
  btn.disabled = starting;
  // the kernel starts with nothing picked too: it is magpie's own process,
  // and a node is what it carries, not whether it runs
  btn.onclick = () => pnWrite("nodes/kernel", { action: on ? "stop" : "start" });
  line.append(btn);
  if (on) {
    // the plan is made again: a subscription's words, a node turned off or
    // a vendor's rewritten list are what a running kernel must be told
    const again = el("button", "text", t("Restart the kernel"));
    again.type = "button";
    again.disabled = starting;
    again.onclick = () => pnWrite("nodes/kernel", { action: "restart" });
    line.append(again);
  }
  box.append(line);
  if (starting) box.append(el("div", "hint", t("Restarting the kernel…")));
  if (on && !listening) box.append(el("div", "hint", t("The kernel runs, carrying no node: give one a port below, and an account can go out through it.")));
  if (!on && listening) box.append(el("div", "hint", t("A node has a port, but the kernel is stopped: nothing is listening on it until it starts.")));
  const auto = el("label", "row");
  const tick = document.createElement("input");
  tick.type = "checkbox";
  tick.checked = !!s.autoStart;
  tick.onchange = () => pnWrite("nodes/autostart", { on: tick.checked });
  auto.append(tick, el("span", "", t("Start with magpie")));
  box.append(auto);
  // what keeps an account going when its node stops: the ports are watched
  // while magpie runs
  box.append(el("div", "hint", on
    ? t("A port whose node stops answering is moved onto a node that answers, the fastest of them, so the accounts bound to it keep going out; Move back puts it home.")
    : t("A port whose node stops answering is moved onto a node that answers, the fastest of them, while the kernel runs.")));
  if (s.error) box.append(el("div", "hint warn", s.error));
  // the API answers why the list is empty as a reason, so that the page
  // says it in the reader's language
  const reason = {
    "no-subscription": t("No subscription yet: add one with the Clash address its vendor gave you."),
    "nothing-fetched": t("No nodes yet: put a subscription's address in above and press Update now."),
  }[s.note];
  if (reason) box.append(el("div", "hint", reason));
}

// pnSources draws the subscriptions: what each is called, where its nodes
// come from, how many it lists and how many a word keeps out, when it was
// last read, whether it is turned on, and the buttons that update, edit and
// delete it.
function pnSources(s) {
  const box = $("#pnSources");
  if (!box) return;
  box.replaceChildren();
  const subs = s.subscriptions || [];
  const head = el("div", "row-head");
  head.append(el("span", "label", t("Subscriptions")));
  if (subs.length) head.append(el("span", "note", t("{n} turned on", { n: subs.filter((x) => x.enabled).length })));
  head.append(el("span", "grow"));
  if (subs.some((x) => x.enabled)) {
    const all = el("button", "text", t("Update all"));
    all.type = "button";
    all.onclick = () => pnWrite("nodes/subscription", { op: "refresh" });
    head.append(all);
  }
  const add = el("button", "text primary", t("Add"));
  add.type = "button";
  add.onclick = () => {
    pnEditing = { id: null, name: "", url: "", ua: "", exclude: [], file: "", doc: "" };
    pnDraw();
  };
  head.append(add);
  box.append(head);
  if (!subs.length && !pnEditing) box.append(el("div", "hint", t("No subscription yet: add one with the Clash address its vendor gave you.")));
  for (const src of subs) box.append(pnSourceRow(src));
  if (pnEditing) box.append(pnSourceForm());
  if (subs.length) {
    box.append(el("div", "hint", t("A turned-on subscription is fetched again when magpie starts and once a day while magpie runs, if it was last read more than 24 hours ago; a node carries its port across those reads as long as its name stays the same.")));
  }
}

// pnSourceRow is one subscription's line.
function pnSourceRow(src) {
  // a subscription imported from a file has no address: the file is what it
  // is, and importing it again is how it is updated
  const local = !src.url;
  const box = el("div", "pn-src" + (src.enabled ? "" : " off"));
  const row = el("div", "row");
  row.append(el("div", "who", pnSourceName(src)));
  const link = el("span", "sub pn-src-url", local ? t("Local file") : pnHost(src.url));
  link.title = local ? src.file || "" : src.url;
  row.append(link);
  row.append(el("span", "pn-count", t("{n} listed", { n: src.nodes })));
  if (src.excluded) row.append(el("span", "sub pn-excluded", t("{n} excluded", { n: src.excluded })));
  row.append(el("span", "sub", src.fetchedAt ? t(local ? "Imported {when}" : "Last read {when}", { when: pnWhen(src.fetchedAt) }) : t("no read yet")));
  row.append(el("span", "grow"));
  const on = document.createElement("input");
  on.type = "checkbox";
  on.checked = !!src.enabled;
  on.title = src.enabled ? t("Turn off") : t("Turn on");
  on.onchange = () => pnWrite("nodes/subscription", { op: "enable", id: src.id, on: on.checked });
  const label = el("label", "row pn-on");
  label.append(on, el("span", "", src.enabled ? t("On") : t("Off")));
  row.append(label);
  const update = el("button", "text", t("Update now"));
  update.type = "button";
  update.disabled = !src.enabled;
  update.onclick = () => pnWrite("nodes/subscription", { op: "refresh", id: src.id });
  // a file has nothing to fetch: its update is the form's import
  if (!local) row.append(update);
  const edit = el("button", "text", t("Edit"));
  edit.type = "button";
  edit.onclick = () => {
    pnEditing = { id: src.id, name: src.name || "", url: src.url || "", ua: src.header?.["User-Agent"] || "", exclude: src.exclude || [], file: src.file || "", doc: "" };
    pnDraw();
  };
  row.append(edit);
  const del = el("button", "text danger", t("Delete"));
  del.type = "button";
  del.onclick = () => pnWrite("nodes/subscription", { op: "delete", id: src.id });
  row.append(del);
  box.append(row);
  if (src.exclude?.length) {
    const words = el("div", "hint pn-words", t("Kept out: {words}", { words: src.exclude.join(", ") }));
    box.append(words);
  }
  if (src.error) box.append(el("div", "hint warn", src.error));
  return box;
}

// pnSourceForm is the form a subscription is added or edited in: its name,
// its address or a file of the user's own, the user agent a vendor gates its
// list on, and the words that keep nodes out.
function pnSourceForm() {
  const box = el("div", "pn-form");
  const editing = pnEditing;
  // a local subscription is a file: it has no address, and importing
  // another file is how it is replaced
  const local = editing.id !== null && !editing.url;
  const importing = !!editing.doc;
  const fromFile = local || importing;
  const name = input(editing.name, t("a name to tell it from the others"));
  name.oninput = () => (editing.name = name.value);
  const url = input(editing.url, "https://example.com/clash/sub");
  url.oninput = () => (editing.url = url.value);
  const ua = input(editing.ua, t("user agent, if the vendor asks for one"));
  ua.oninput = () => (editing.ua = ua.value);
  const ex = input((editing.exclude || []).join(" "), t("e.g. ad, expired"));
  ex.oninput = () => (editing.exclude = pnWords(ex.value));
  box.append(...field(t("Name"), name));
  // the file is offered where a subscription is added and where a local one
  // is edited: one read from an address is not made local this way
  if (editing.id === null || local) {
    box.append(...field(t("Local file"), pnFilePick(editing, name), t("A Clash YAML, or a list of node links: the file is the subscription, and importing it again is how it is updated.")));
    if (editing.id === null && importing) {
      const back = el("button", "text", t("Use an address instead"));
      back.type = "button";
      back.onclick = () => {
        editing.doc = editing.file = "";
        pnDraw();
      };
      box.append(back);
    }
  }
  if (!fromFile) {
    box.append(...field(t("Address"), url));
    box.append(...field(t("User agent"), ua, t("A Clash client's is sent by default; one here replaces it.")));
  }
  box.append(...field(t("Excluded node names"), ex, t("A node whose name contains any of these is carried by neither the kernel nor the list to pick from; empty keeps every node. It takes effect on Update now or a kernel restart.")));
  const save = el("button", "text primary", t(editing.doc ? "Import" : local ? "Save" : "Save and fetch"));
  save.type = "button";
  save.onclick = async () => {
    let done;
    if (editing.doc) {
      // the file's document is the subscription: its address and agent are
      // not the page's to send
      done = await pnWrite("nodes/subscription", {
        op: "import", id: editing.id || "", name: name.value.trim(), file: editing.file || "", content: editing.doc,
        exclude: pnWords(ex.value),
      });
    } else {
      const header = {};
      const agent = ua.value.trim();
      if (agent) header["User-Agent"] = agent;
      done = await pnWrite("nodes/subscription", {
        op: editing.id === null ? "add" : "save", id: editing.id || "", name: name.value.trim(), url: url.value.trim(), header,
        exclude: pnWords(ex.value), fetch: true,
      });
    }
    // a save the manager refused (an address that isn't http, a word that
    // names a node with a port) keeps the form, with what was typed
    if (done) pnEditing = null;
    pnDraw();
  };
  const cancel = el("button", "text", t("Cancel"));
  cancel.type = "button";
  cancel.onclick = () => {
    pnEditing = null;
    pnDraw();
  };
  const buttons = el("div", "row pn-form-buttons");
  buttons.append(save, cancel);
  box.append(buttons);
  return box;
}

// pnFilePick is the row a subscription's file is chosen in: the file is read
// here, in the page, and sent with the form — a Clash YAML or a list of node
// links, its name standing in for the subscription's until one is given.
function pnFilePick(editing, name) {
  const box = el("div", "row pn-file");
  const pick = document.createElement("input");
  pick.type = "file";
  pick.accept = ".yaml,.yml,.conf,.txt,.json";
  pick.hidden = true;
  pick.onchange = async () => {
    const f = pick.files?.[0];
    if (!f) return;
    if (f.size > 8 << 20) {
      status(t("The file is more than {n} MB", { n: 8 }), "err");
      return;
    }
    editing.doc = await f.text();
    editing.file = f.name;
    if (!String(name.value || "").trim()) editing.name = f.name.replace(/\.[^.]+$/, "");
    pnDraw();
  };
  const choose = el("button", "text", t(editing.file ? "Use another file" : "Choose the file"));
  choose.type = "button";
  choose.onclick = () => pick.click();
  // the input stays in the page: a picker opened from one that is not
  // attached is refused by some browsers
  box.append(choose, el("span", "sub", editing.file || t("No file chosen yet")), pick);
  return box;
}

// pnWords is what a field of words holds: split on spaces and commas, no
// blanks, no repeats.
function pnWords(text) {
  const out = [];
  for (const w of String(text || "").split(/[\s,，、]+/)) {
    const v = w.trim();
    if (v && !out.some((x) => x.toLowerCase() === v.toLowerCase())) out.push(v);
  }
  return out;
}

// pnNodes draws the nodes of every turned-on subscription: ticked for a
// test, measured, given a port or not, and turned on or off.
function pnNodes(s) {
  const box = $("#pnNodes");
  if (!box) return;
  // where the list was, and which box had the focus, before it is thrown
  // away: ticking one redraws the page, and a list drawn again at its top
  // takes the reader away from the row they were at
  const was = box.querySelector(".pn-list");
  if (was) pnListTop = was.scrollTop;
  const guess = document.activeElement;
  if (guess?.matches?.(".pn-list input[data-key]")) pnFocusKey = guess.dataset.key;
  box.replaceChildren();
  const subs = (s.subscriptions || []).filter((x) => x.enabled);
  const all = (s.nodes || []);
  const inSub = pnSubFilter === "*" ? all : all.filter((n) => n.sub === pnSubFilter);
  const nodes = inSub.filter((n) => pnNodeMatch(n, pnNodeFilter, s.running));
  const head = el("div", "row-head");
  head.append(el("span", "label", t("Subscription nodes")));
  head.append(el("span", "note", t("{n} listed", { n: nodes.length })));
  head.append(el("span", "grow"));
  if (subs.length > 1) {
    // which subscription's nodes are drawn: two vendors' lists together are
    // a hundred rows, and a word of one keeps its own out
    const only = subs.find((x) => x.id === pnSubFilter) || null;
    const pick = el("button", "text pn-subpick", only ? pnSourceName(only) : t("All subscriptions"));
    pick.type = "button";
    pick.onclick = () => {
      const opts = [{ v: "*", name: t("All subscriptions"), literalName: true, note: "" }];
      for (const x of subs) opts.push({ v: x.id, name: pnSourceName(x), literalName: true, note: t("{n} listed", { n: x.nodes }) });
      openProtoMenu(pick, opts, pnSubFilter, (v) => {
        pnSubFilter = v;
        pnDraw();
      }, "Which subscription's nodes");
    };
    head.append(pick);
  }
  if (nodes.length) {
    const sel = el("label", "row pn-all");
    const tick = document.createElement("input");
    tick.type = "checkbox";
    tick.checked = nodes.every((n) => pnSel.has(pnKey(n)));
    tick.onchange = () => {
      for (const n of nodes) {
        if (tick.checked) pnSel.add(pnKey(n));
        else pnSel.delete(pnKey(n));
      }
      pnDraw();
    };
    sel.append(tick, el("span", "", t("Select all")));
    head.append(sel);
    const some = nodes.filter((n) => pnSel.has(pnKey(n)));
    const testSome = el("button", "text", t("Test selected ({n})", { n: some.length }));
    testSome.type = "button";
    testSome.disabled = !some.length || !s.running || !!s.testing;
    testSome.onclick = () => pnTest(some);
    head.append(testSome);
    const testAll = el("button", "text", t("Test all"));
    testAll.type = "button";
    testAll.disabled = !s.running || !!s.testing;
    testAll.onclick = () => pnTest(nodes);
    head.append(testAll);
    // the ticked ones turned off in one go: a node with a port is left out,
    // since the kernel refuses a batch that holds one (SetOff)
    const offable = some.filter((n) => !n.picked && !n.off && !n.filtered);
    const disable = el("button", "text", t("Disable selected ({n})", { n: offable.length }));
    disable.type = "button";
    disable.disabled = !offable.length;
    disable.title = some.length && !offable.length
      ? t("A node with a port gives the port back before it can be turned off")
      : t("Turn the ticked nodes off: the kernel won't carry them, and no test asks them");
    disable.onclick = () => pnWrite("nodes/off", { picks: offable.map(pnPickBody), off: true });
    head.append(disable);
  }
  box.append(head);
  // the list is a hundred rows on a real subscription: what is failing, what
  // is carried and what is off are each a click away
  const tabs = segs([
    ["all", t("All")], ["on", t("Enabled")], ["listening", t("Listening nodes")], ["unlistening", t("Not listening")], ["failed", t("Failed")],
  ], pnNodeFilter === "ok" || pnNodeFilter === "off" ? "all" : pnNodeFilter, (v) => {
    pnNodeFilter = v;
    pnListTop = 0;
    pnDraw();
  });
  tabs.classList.add("pn-tabs");
  box.append(tabs);
  if (s.testing) {
    box.append(el("div", "hint", t("Testing {left} of {total}…", { left: s.testing.left, total: s.testing.total })));
  } else if (nodes.length && !s.running) {
    box.append(el("div", "hint", t("Start the kernel to test a node: a test goes through it.")));
  }
  if (!nodes.length) {
    box.append(el("div", "hint", inSub.length
      ? t("No node matches this tab.")
      : t("No nodes yet: put a subscription's address in above and press Update now.")));
    return;
  }
  const list = el("div", "pn-list");
  // a table: its columns have a heading, and every row fills the same ones,
  // empty where a cell has nothing — so they line up down the list
  const cols = el("div", "pn-row pn-grid pn-head");
  cols.append(el("span", ""), el("span", "", t("Name")), el("span", "", t("Type")), el("span", "", t("Address")));
  cols.append(el("span", "pn-hbtn", t("Port")), el("span", "pn-num", t("In use")), el("span", "", t("Enabled")));
  cols.append(el("span", "pn-num", t("Delay")), el("span", "pn-hbtn", t("Test")));
  list.append(cols);
  // how many accounts and keys go out through each node: the ones bound to
  // it, and the ones with no node of their own under a provider whose own
  // row goes out through it
  const use = pnUseCounts(s);
  for (const n of nodes) list.append(pnNodeRow(s, n, subs, use));
  box.append(list);
  pnChainWheel(list);
  // the place the reader was at, and the box they had, back where they were
  list.scrollTop = pnListTop;
  if (pnFocusKey) {
    const again = [...list.querySelectorAll("input[data-key]")].find((x) => x.dataset.key === pnFocusKey);
    if (again) again.focus({ preventScroll: true });
    pnFocusKey = null;
  }
}

// pnNodeMatch is whether a node is in the tab picked: all, the carried
// ones (enabled), the ones listening (with their own port, or answering on
// another node's port), the ones not listening and the ones whose last test
// failed. A node never tested is not failed; a node turned off or filtered
// out is neither enabled nor listening, and is in Not listening with the
// ones that simply have no port.
function pnNodeMatch(n, tab, running) {
  switch (tab) {
    case "on": return !n.off && !n.filtered;
    case "listening": return !!running && pnListening(n);
    case "unlistening": return !running || !pnListening(n);
    case "failed": return !!n.test && !!n.test.error;
    default: return true;
  }
}

// pnOwnPort is whether a node has a port of its own the kernel listens on
// now: a picked node with its address, while the kernel runs, as the
// sign-in sheet reads it (the signInProxies page hook).
const pnOwnPort = (n) => !!n.picked && !!n.address;

// pnListening is whether the kernel listens on a port for a node: its own
// picked port, or a port it answers on for another node whose own stopped
// answering.
const pnListening = (n) => pnOwnPort(n) || !!n.serves;

// pnNodeLabel is a node as the page names it: its subscription's name, then
// its own. Two vendors' lists have nodes called alike, and a name alone
// doesn't say which one goes out through a port.
function pnNodeLabel(n, subs) {
  const src = (subs || []).find((x) => x.id === n.sub);
  const name = src ? pnSourceName(src) : "";
  return name ? name + " · " + n.name : n.name;
}

// pnChainWheel goes on scrolling the page when the list reaches its end:
// the app marks a list that scrolls inside a page .holds, whose
// overscroll-behavior stops the wheel there (app.css).
function pnChainWheel(list) {
  list.addEventListener("wheel", (e) => {
    if (!e.isTrusted || e.defaultPrevented || !e.deltaY) return;
    const d = e.deltaY;
    const atTop = list.scrollTop <= 0;
    const atEnd = list.scrollTop + list.clientHeight >= list.scrollHeight - 1;
    if ((d < 0 && !atTop) || (d > 0 && !atEnd)) return; // the list takes it
    const view = list.closest(".view");
    if (!view) return;
    e.preventDefault();
    view.scrollTop += d;
  }, { passive: false });
}

// pnNodeRow is one node's line: ticked for a test, its delay, the port it
// has or can be given, how many accounts go through it, and whether it is
// carried at all. Every column is there, empty when a row has nothing in
// it, so the list reads as a table.
function pnNodeRow(s, n, subs, use) {
  const row = el("div", "pn-row pn-grid pn-node" + (n.filtered || n.off ? " gone" : ""));
  const sel = document.createElement("input");
  sel.type = "checkbox";
  sel.dataset.key = pnKey(n);
  sel.checked = pnSel.has(pnKey(n));
  sel.onchange = () => {
    if (sel.checked) pnSel.add(pnKey(n));
    else pnSel.delete(pnKey(n));
    pnDraw();
  };
  row.append(sel);
  const name = el("span", "who");
  name.append(el("span", "pn-nodename", pnNodeLabel(n, subs)));
  name.title = pnNodeLabel(n, subs);
  if (n.filtered) {
    name.append(el("span", "pn-flag", t("filtered out")));
    name.title = t("A word of this subscription keeps it out");
  }
  if (n.serves) {
    const serves = el("span", "pn-flag", t("serving {node}", { node: n.serves }));
    serves.title = t("This node answers on {node}'s port, whose own node stopped answering", { node: n.serves });
    name.append(serves);
  }
  row.append(name);
  row.append(el("span", "sub pn-type", n.type || ""));
  // the address, and one click to copy it: an account's proxy is typed into
  // another tool as it is
  const addr = el("span", "pn-addr-cell");
  addr.append(el("code", "pn-addr", n.address || ""));
  if (n.address) addr.append(copyBtn(n.address, t("Address")));
  row.append(addr);
  if (!n.filtered && !n.off) {
    const cell = el("span", "pn-port-cell");
    const port = el("button", "text pn-port" + (n.picked ? " on" : ""), n.port ? t("Port: {port}", { port: n.port }) : t("Port"));
    port.type = "button";
    port.title = n.picked
      ? t("Give the port back: no account goes out through this node")
      : n.serves
        ? t("This node answers on another's port: give that port back first")
        : t("Give this node a port, so an account or key can go out through it");
    port.disabled = pnBusy || (!!n.serves && !n.picked);
    port.onclick = () => pnPickNode(s, n);
    cell.append(port);
    // its own node went quiet and the port is served by another: moving it
    // back is the user's, and only when the test says the node answers
    if (n.picked && n.servedBy) {
      const back = el("button", "text pn-back", t("Move back"));
      back.type = "button";
      back.disabled = !n.test || !!n.test.error;
      back.title = back.disabled
        ? t("This node doesn't answer yet: the port stays where it is")
        : t("Move the port back onto this node");
      back.onclick = () => pnWrite("nodes/standin", { pick: pnPickBody(n), by: null });
      cell.append(back);
      const why = el("span", "sub pn-served", t("served by {node}", { node: n.servedBy }));
      why.title = t("This node stopped answering, so its port goes out through {node}: the accounts bound to it keep working.", { node: n.servedBy });
      cell.append(why);
    }
    row.append(cell);
  } else {
    row.append(el("span", ""));
  }
  const used = use[(n.sub || "") + "\n" + n.name] || 0;
  const inUse = el("span", "sub pn-num pn-use", used ? String(used) : "");
  if (used) inUse.title = t("{n} accounts and keys go out through this node", { n: used });
  row.append(inUse);
  if (!n.filtered) {
    // carried or not: a node turned off is out of the kernel and out of
    // every test, and one with a port is refused — the same switch the
    // subscription's row has, so both read as a state
    const sw = el("label", "row pn-off");
    const on = document.createElement("input");
    on.type = "checkbox";
    on.checked = !n.off;
    on.disabled = n.picked;
    on.title = n.picked
      ? t("Give the port back before turning this node off")
      : n.off ? t("Turn this node back on") : t("Turn this node off: the kernel won't carry it");
    on.onchange = () => pnWrite("nodes/off", { picks: [pnPickBody(n)], off: !on.checked });
    sw.append(on, el("span", "", n.off ? t("Off") : t("On")));
    row.append(sw);
  } else {
    row.append(el("span", ""));
  }
  row.append(pnDelay(n.test));
  if (!n.filtered && !n.off) {
    const test = el("button", "text", t("Test"));
    test.type = "button";
    test.disabled = !s.running || !!s.testing;
    test.onclick = () => pnTest([n]);
    row.append(test);
  } else {
    row.append(el("span", ""));
  }
  return row;
}

// pnDelay is one node's last test: how long it took, or that it failed,
// with when it was measured. A number older than ten minutes is dimmed
// rather than dropped: it still says something about the node.
function pnDelay(test) {
  if (!test) {
    const none = el("span", "sub pn-ms", "—");
    none.title = t("not tested yet");
    return none;
  }
  if (test.error) {
    const bad = el("span", "sub pn-ms bad", t("failed"));
    bad.title = test.error;
    return bad;
  }
  const at = Date.parse(test.at);
  const stale = !isNaN(at) && Date.now() - at > 10 * 60 * 1000;
  const ms = el("span", "pn-ms" + (stale ? " old" : ""), t("in {ms} ms", { ms: test.ms }));
  ms.title = t("tested {when}", { when: pnWhen(test.at) }) + (stale ? " · " + t("more than ten minutes ago") : "");
  return ms;
}

// pnTest measures the nodes given, through the kernel: the page reads its
// own state again while they land.
function pnTest(nodes) {
  if (!nodes.length) return;
  pnWrite("nodes/test", { picks: nodes.map(pnPickBody) });
}

// pnPickNode gives one node its port, or takes the port back: a node with a
// port is one an account or key can be bound to, and the kernel restarts on
// the new list of them.
function pnPickNode(s, n) {
  const picks = (s.nodes || []).filter((x) => x.picked).map(pnPickBody);
  const mine = pnPickBody(n);
  const kept = picks.filter((p) => !(p.sub === mine.sub && p.node === mine.node));
  if (!n.picked) kept.push(mine);
  pnWrite("nodes/picked", { picks: kept });
}

// pnBind draws the accounts and keys, grouped under the provider each
// belongs to, each with the node it goes out through: the choice the
// gateway already holds for it. Ticked ones take one node together.
function pnBind(s) {
  const box = $("#pnBind");
  if (!box) return;
  box.replaceChildren();
  const head = el("div", "row-head pn-acct-head");
  head.append(el("span", "label", t("Accounts")));
  if (!s.running) {
    head.append(el("span", "grow"));
    box.append(head);
    box.append(el("div", "hint", t("Start the kernel to bind an account to a node.")));
    return;
  }
  const rows = pnAccountRows(s);
  if (!rows.length) {
    head.append(el("span", "grow"));
    box.append(head);
    // not read yet is not the same as none: a page opened before the
    // Providers page must not say there are no accounts
    box.append(el("div", "hint", pnProv || providers?.providers || providersEarly?.got ? t("No account or key yet.") : t("Reading the accounts…")));
    return;
  }
  const picked = (s.nodes || []).filter((n) => n.picked && n.address);
  const providersOf = [...new Set(rows.map((r) => r.p.id))].map((id) => rows.find((r) => r.p.id === id).p);
  head.append(el("span", "note", t("{n} accounts and keys", { n: rows.length })));
  head.append(el("span", "grow"));
  if (providersOf.length > 1) {
    const only = providersOf.find((p) => p.id === pnProvFilter) || null;
    const pick = el("button", "text pn-provpick", only ? only.name || only.id : t("All providers"));
    pick.type = "button";
    pick.onclick = () => {
      const opts = [{ v: "*", name: t("All providers"), literalName: true, note: "" }];
      for (const p of providersOf) opts.push({ v: p.id, name: p.name || p.id, literalName: true, note: t("{n} accounts and keys", { n: rows.filter((r) => r.p.id === p.id).length }) });
      openProtoMenu(pick, opts, pnProvFilter, (v) => {
        pnProvFilter = v;
        pnDraw();
      }, "Which provider's accounts");
    };
    head.append(pick);
  }
  // the nodes these accounts go out through now, by name — a stale bind keeps
  // the name of the node it left — an account's own proxy when it is a node's
  // port, or its provider's own row's node: the list filters by one, so the
  // accounts that share a node (even through a provider's own proxy) are
  // ticked together and taken to another in one write
  const nodeOpts = [];
  const nodeUses = new Map();
  for (const r of rows) {
    const at = pnAccountNode(r, picked, s.subscriptions);
    nodeUses.set(at.v, (nodeUses.get(at.v) || 0) + 1);
    if (nodeOpts.some((o) => o.v === at.v)) continue;
    nodeOpts.push({ v: at.v, name: at.name, literalName: true, note: "" });
  }
  for (const o of nodeOpts) o.note = t("{n} accounts and keys", { n: nodeUses.get(o.v) || 0 });
  const nodeOf = (r) => pnAccountNode(r, picked, s.subscriptions).v;
  // a filter whose node no account is on any more goes back to every one, so
  // the list is never empty with nothing to say
  if (pnAcctNodeFilter !== "*" && !nodeOpts.some((o) => o.v === pnAcctNodeFilter)) pnAcctNodeFilter = "*";
  if (nodeOpts.length > 1) {
    const only = nodeOpts.find((o) => o.v === pnAcctNodeFilter) || null;
    const pick = el("button", "text pn-nodepick", only ? only.name : t("All nodes"));
    pick.type = "button";
    pick.onclick = () => {
      const opts = [{ v: "*", name: t("All nodes"), literalName: true, note: "" }, ...nodeOpts];
      openProtoMenu(pick, opts, pnAcctNodeFilter, (v) => {
        pnAcctNodeFilter = v;
        pnDraw();
      }, "Which node's accounts");
    };
    head.append(pick);
  }
  const shown = rows.filter((r) => (pnProvFilter === "*" || r.p.id === pnProvFilter) && (pnAcctNodeFilter === "*" || nodeOf(r) === pnAcctNodeFilter));
  const sel = el("label", "row pn-all");
  const tick = document.createElement("input");
  tick.type = "checkbox";
  tick.checked = shown.length > 0 && shown.every((r) => pnAcctSel.has(r.key2));
  tick.onchange = () => {
    for (const r of shown) {
      if (tick.checked) pnAcctSel.add(r.key2);
      else pnAcctSel.delete(r.key2);
    }
    pnDraw();
  };
  sel.append(tick, el("span", "", t("Select all")));
  head.append(sel);
  // what is set is what is shown: a filter that hides a ticked row leaves
  // it out of the batch, so the count and the write are the same rows
  const some = shown.filter((r) => pnAcctSel.has(r.key2));
  const batch = el("button", "text", t("Set node ({n})", { n: some.length }));
  batch.type = "button";
  batch.disabled = !some.length || !picked.length;
  batch.onclick = () => {
    const opts = [{ v: "", name: t("Provider's proxy"), literalName: true, note: t("Back to what the provider uses") }];
    for (const n of picked) opts.push({ v: pnKey(n), name: n.name + " — " + n.address, literalName: true, note: "" });
    openProtoMenu(batch, opts, "", (v) => {
      const node = picked.find((n) => pnKey(n) === v) || null;
      pnBindTo(some, node);
    }, "The node they go out through");
  };
  head.append(batch);
  box.append(head);
  box.append(el("div", "hint", t("Each account and key below goes out through the node it is given, or its provider's own row when it has none. A provider's row is set here too; its Proxy line in its editor shows it. Tick them to set one node for all of them.")));
  if (!shown.length) box.append(el("div", "hint", t("No account or key matches these filters.")));
  // the rows under the provider they belong to: two providers' accounts are
  // two kinds of account, and a name alone doesn't say which. The provider's
  // own row goes first: its accounts and keys with no node of their own go
  // out through it
  for (const p of providersOf) {
    const mine = shown.filter((r) => r.p.id === p.id);
    if (!mine.length) continue;
    // a provider with five or more accounts starts folded, and a click on its
    // head shows them or puts them away. Its own row stays above them either
    // way: a provider's proxy is the provider's, not an account's.
    const open = pnProvOpen.has(p.id) ? pnProvOpen.get(p.id) : mine.length < PN_FOLD;
    const group = el("div", "pn-group" + (open ? "" : " shut"));
    const name = el("button", "pn-provider pn-prov-head");
    name.type = "button";
    name.dataset.prov = p.id;
    name.setAttribute("aria-expanded", String(open));
    name.title = open ? t("Click to hide its accounts") : t("Click to show its accounts");
    name.append(svg(CHEV_R, 11, 1.6));
    name.append(el("span", "who", p.name || p.id));
    name.append(el("span", "sub", t("{n} accounts and keys", { n: mine.length })));
    name.onclick = () => {
      pnProvOpen.set(p.id, !open);
      pnDraw();
      // the head is drawn again: the focus stays where the reader clicked
      const again = [...document.querySelectorAll("#pnBind .pn-prov-head")].find((b) => b.dataset.prov === p.id);
      if (again) again.focus({ preventScroll: true });
    };
    group.append(name);
    group.append(pnOwnRow(p, picked));
    if (open) for (const r of mine) group.append(pnBindRow(s, r));
    box.append(group);
  }
}

// pnAccountRows is every account and key the window lists, one row each:
// the provider, the one it is (user, or key id), and the proxy it holds now.
function pnAccountRows(s) {
  const out = [];
  for (const p of pnProviders()) {
    if (p.account) {
      const logins = p.account.logins?.length ? p.account.logins : [{ user: p.account.user }];
      for (const l of logins) {
        if (!l.user) continue;
        const who = String(l.user).trim();
        out.push({ p, user: who, key: "", label: who, key2: p.id + "\n" + who.toLowerCase(), current: p.accountProxies?.[who.toLowerCase()], ...pnBindOf(s, p.id, who, "") });
      }
    }
    for (const k of p.keyList || []) {
      if (!k.id) continue;
      out.push({ p, user: "", key: k.id, label: k.name || k.masked || k.id, key2: p.id + "\n" + k.id, current: p.accountProxies?.[k.id], ...pnBindOf(s, p.id, "", k.id) });
    }
  }
  return out;
}

// pnBindOf is the bind an account or key has, by name: the record the
// kernel keeps, not the address providers.json holds, so a port that moved
// (a subscription re-added) still says which node the account is on. stale
// says its node isn't in the running plan, so its requests fail until it is
// given one again.
function pnBindOf(s, provider, user, key) {
  const binds = s.binds || [];
  const b = user
    ? binds.find((x) => x.provider === provider && !x.key && String(x.user || "").toLowerCase() === user.toLowerCase())
    : binds.find((x) => x.provider === provider && x.key === key);
  if (!b) return {};
  return { bindNode: b.node, bindSub: b.sub || "", bindStale: !!b.stale };
}

// pnBindRow is one account's or key's line: ticked for a batch, its name,
// the provider it belongs to, and the node it goes through, or the
// provider's own proxy when it is bound to none. The choice is the app's
// own menu, never a <select>.
function pnBindRow(s, r) {
  const row = el("div", "row pn-bind");
  const tick = document.createElement("input");
  tick.type = "checkbox";
  tick.checked = pnAcctSel.has(r.key2);
  tick.onchange = () => {
    if (tick.checked) pnAcctSel.add(r.key2);
    else pnAcctSel.delete(r.key2);
    pnDraw();
  };
  row.append(tick);
  row.append(el("div", "who", r.label));
  row.append(el("span", "sub pn-from", r.p.name || r.p.id));
  const picked = (s.nodes || []).filter((n) => n.picked && n.address);
  // the bind by name: a port that moved still names the node, and one the
  // plan can't carry says so instead of looking unbound
  const bound = r.bindNode ? { name: r.bindNode, sub: r.bindSub || "" } : null;
  // an account proxy typed in the provider's editor (or set before the
  // kernel recorded a bind) is the node's address: name that node instead
  // of calling it the provider's proxy
  const byAddress = !bound && r.current
    ? picked.find((n) => String(n.address).toLowerCase() === String(r.current).toLowerCase())
    : null;
  const shown = bound || (byAddress ? { name: byAddress.name, sub: byAddress.sub || "" } : null);
  const btn = el("button", "field pn-node-pick", shown ? pnNodeLabel(shown, s.subscriptions) : t("Provider's proxy"));
  btn.type = "button";
  btn.onclick = () => {
    const opts = [
      { v: "", name: t("Provider's proxy"), literalName: true, note: "" },
      ...picked.map((n) => ({ v: pnKey(n), name: pnNodeLabel(n, s.subscriptions) + " — " + n.address, literalName: true, note: "" })),
    ];
    openProtoMenu(btn, opts, shown ? pnKey(shown) : "", (v) => {
      pnBindTo([r], picked.find((n) => pnKey(n) === v) || null);
    }, "The node it goes out through");
  };
  row.append(btn);
  if (r.bindStale) row.append(el("span", "sub pn-stale", t("its node is no longer in the kernel: rebind it")));
  else if (r.current && !shown) row.append(el("span", "sub", t("its proxy is {proxy}", { proxy: r.current })));
  return row;
}

// pnOwnRow is the provider's own row: the Proxy line its editor shows, set
// here to a node the kernel carries. The accounts and keys under it with no
// node of their own go out through it, so its row sits with theirs.
function pnOwnRow(provider, picked) {
  const row = el("div", "row pn-bind pn-own");
  row.append(el("span", "who", t("Provider's proxy")));
  row.append(pnProviderPick(provider, picked));
  return row;
}

// pnProviderPick is the button that gives a provider's own row a node: the
// node it goes out through, or the row's own choice when that isn't a node
// (the settings' proxy, a saved one, or a proxy typed in its editor).
function pnProviderPick(provider, picked) {
  const node = pnOwnNode(provider, picked);
  const btn = el("button", "field pn-node-pick pn-prov-pick", node ? pnNodeLabel(node, pnState.subscriptions) : pnOwnProxyLabel(provider.proxy));
  btn.type = "button";
  btn.title = node
    ? t("Its own row goes out through this node")
    : t("Its own row, as its Proxy line in its editor has it");
  btn.onclick = () => {
    const opts = [
      { v: "", name: t("Global proxy"), literalName: true, note: "" },
      ...picked.map((n) => ({ v: pnKey(n), name: pnNodeLabel(n, pnState.subscriptions), literalName: true, note: n.address })),
    ];
    openProtoMenu(btn, opts, node ? pnKey(node) : "", (v) => {
      pnProviderTo(provider, picked.find((n) => pnKey(n) === v) || null);
    }, "The node the provider's own row goes out through");
  };
  return btn;
}

// pnOwnNode is the node a provider's own row goes out through: the picked
// node whose address its Proxy line holds, or nil when the row is not a
// node's port.
function pnOwnNode(provider, picked) {
  const raw = String(provider.proxy || "").trim().toLowerCase();
  if (!raw) return null;
  return picked.find((n) => String(n.address || "").toLowerCase() === raw) || null;
}

// pnOwnProxyLabel is a provider's own row as the page says it when it isn't
// a node's port: the words its editor's Proxy line uses.
function pnOwnProxyLabel(proxy) {
  const v = String(proxy || "").trim();
  if (!v) return t("Global proxy");
  if (v === "direct") return t("Direct");
  if (v.startsWith("@")) return t("Saved");
  return t("Custom");
}

// pnAccountNode is the node an account or key goes out through now, as the
// node list and the account filter both see it: its own bind by name (a
// stale bind keeps the node it left), the account's own proxy when it is a
// picked node's address, or its provider's own row when the account has
// neither. A proxy that isn't a node is "own", the provider's proxy group.
function pnAccountNode(r, picked, subs) {
  if (r.bindNode) {
    const n = { sub: r.bindSub || "", name: r.bindNode };
    return { v: pnKey(n), name: pnNodeLabel(n, subs), node: n };
  }
  const byAddress = r.current
    ? picked.find((n) => String(n.address).toLowerCase() === String(r.current).toLowerCase())
    : null;
  const at = byAddress || (!r.current ? pnOwnNode(r.p, picked) : null);
  if (at) return { v: pnKey(at), name: pnNodeLabel(at, subs), node: at };
  return { v: "own", name: t("Provider's proxy"), node: null };
}

// pnUseCounts is how many accounts and keys go out through each node, by its
// pick: the ones bound to it, the ones whose own proxy is its address, and
// the ones with no node of their own under a provider whose own row goes out
// through it. Only rows the account list still holds are counted, and the
// node filter reads the same node for each row.
function pnUseCounts(s) {
  const use = {};
  const add = (n) => {
    const k = pnKey(n);
    use[k] = (use[k] || 0) + 1;
  };
  const picked = (s.nodes || []).filter((n) => n.picked && n.address);
  for (const r of pnAccountRows(s)) {
    const at = pnAccountNode(r, picked, s.subscriptions);
    if (at.node) add(at.node);
  }
  return use;
}

// pnProviderTo sets a provider's own row to a node, or back to the settings'
// proxy: the same write its editor's Proxy line makes. The accounts are this
// page's own copy, so they are read again after the write.
async function pnProviderTo(provider, node) {
  if (pnBusy) return;
  pnBusy = true;
  let done = false;
  try {
    const next = await api("nodes/provider", { provider: provider.id, sub: node ? node.sub : "", node: node ? node.name : "" });
    if (next && typeof next === "object") pnState = next;
    status(t("Saved"), "ok");
    done = true;
  } catch (e) {
    status(e.message || String(e), "err");
  } finally {
    pnBusy = false;
  }
  if (done) await pnLoadProviders(true);
  pnDraw();
}

// pnBindTo binds the rows given (one, or the ones ticked) to a node, or
// back to the provider's; the accounts are this page's own copy, so they are
// read again after the write. The write's answer is the page's state, binds
// and all: a row's node is read from the binds (pnBindOf), so a page that
// kept the ones it had would show the node the account just left until
// Refresh (2026-11-18).
async function pnBindTo(rows, node) {
  if (pnBusy || !rows.length) return;
  pnBusy = true;
  let done = false;
  try {
    const next = await api("nodes/bind", {
      targets: rows.map((r) => ({ provider: r.p.id, user: r.user, key: r.key })),
      sub: node ? node.sub : "",
      node: node ? node.name : "",
    });
    if (next && typeof next === "object") pnState = next;
    status(t("Saved"), "ok");
    done = true;
  } catch (e) {
    status(e.message || String(e), "err");
  } finally {
    pnBusy = false;
  }
  if (done) pnAcctSel.clear();
  await pnLoadProviders(true);
  pnDraw();
}

// pnKey is a node's identity on this page: two subscriptions name their
// nodes alike, and a node is the subscription's and its name together.
function pnKey(n) {
  return (n.sub || "") + "\n" + n.name;
}

// pnPickBody is a node as the API takes it.
function pnPickBody(n) {
  return { sub: n.sub || "", node: n.name };
}

// pnHost is a subscription's host, which stands in for its name until the
// user gives it one.
function pnHost(url) {
  const m = String(url || "").match(/^[a-z]+:\/\/([^/?#]+)/i);
  return m ? m[1] : String(url || "");
}

// pnSourceName is a subscription as the page names it: what the user called
// it, the file it was imported from, or its host until it has a name.
function pnSourceName(src) {
  return src.name || src.file || pnHost(src.url) || t("Local file");
}

// pnWhen is a timestamp as the window says a time.
function pnWhen(iso) {
  const d = new Date(iso);
  return isNaN(d) ? iso : d.toLocaleString();
}
