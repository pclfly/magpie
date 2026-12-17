// Local sign-in policy. The shell calls these helpers explicitly and keeps
// ownership of the sign-in state machine and the official authentication API.
window.localSignIn = Object.freeze({
  options(o) {
    return { ...o, hold: o.hold ?? !o.user };
  },
  keep(flow) {
    return { hold: flow.hold, manuallyOpened: flow.manuallyOpened };
  },
  resume(flow) {
    return { user: flow.forUser, proxy: flow.picked, linkOnly: flow.linkAsked, hold: flow.hold };
  },
  unopened(flow) {
    return !!(flow.linkOnly || flow.hold) && !flow.opened && !flow.manuallyOpened;
  },
  held(flow) {
    return !!flow.hold && this.unopened(flow);
  },
  notice(flow) {
    if (flow.openError === openBlocked) return t("Your browser blocked the sign-in page from opening. Open it with Open again below, or copy the link into a browser.");
    if (flow.openError) return t("magpie couldn't open your browser: {error}. Open the sign-in link below in a browser yourself.", { error: flow.openError });
    if (!this.unopened(flow)) return "";
    if (flow.linkAsked) return t("Copy the link below into a browser on the other computer.");
    if (this.held(flow)) return t("Pick the proxy below first, then open the sign-in page when you are ready.");
    return t("magpie didn't open the sign-in page, as set in Settings. Copy the link below into the browser you sign in with.");
  },
  settingsLink(flow) {
    return flow.state !== "starting" && !flow.openError && this.unopened(flow) && !this.held(flow) && !flow.linkAsked;
  },
  open(flow) {
    return openSignInPage(flow.url);
  },
  link(flow, changed) {
    const link = el("span", "signlink");
    const url = el("code", "", flow.url);
    url.title = t("Open it in another browser or profile: copy it there");
    const copy = copyBtn(flow.url, t("Sign-in link"));
    copy.title = t("Copy link");
    const open = el("button", "link", t(this.unopened(flow) && !flow.openError ? "Open in browser" : "Open again"));
    open.onclick = () => this.open(flow).then(
      () => changed({ openError: "", manuallyOpened: true }),
      (e) => changed({ openError: e.message }),
    );
    link.append(url, copy, open);
    return link;
  },
});

// Ask the node plugin through its official page hook only when the menu opens.
// A failed or disabled plugin leaves the standard proxy choices available.
export async function signInProxies(choices) {
  if (featuresOff.has("proxynodes")) return choices;
  const extra = await magpie.call("proxynodes", "signInProxies");
  const seen = new Set(choices.map((x) => x.v));
  const out = choices.slice();
  for (const choice of extra || []) {
    if (!choice?.v || seen.has(choice.v)) continue;
    seen.add(choice.v);
    out.splice(out.length - 1, 0, choice);
  }
  return out;
}
