// Numeric figures added by this fork to the official allowance table.
// Column selection, sorting, account folds and check-in remain in quotatable.js.
const countOf = (w) => (!quotaNoShare(w) && w.limit > 0 ? quotaCount(w) : "");
const restOf = (w) => {
  if (!w.display) return "";
  if (quotaNoShare(w)) return w.display;
  return w.used == null || w.limit > 0 || w.amount > 0 ? "" : w.display;
};
const restValue = (w) => {
  const s = restOf(w);
  const m = s && /[0-9][0-9,.]*/.exec(s);
  if (!m) return null;
  const n = parseFloat(m[0].replace(/,/g, ""));
  if (!Number.isFinite(n)) return null;
  return { n, before: s.slice(0, m.index), after: s.slice(m.index + m[0].length) };
};

export const windowFigure = (w, fallback) => countOf(w) || restOf(w) || fallback;

function totalFigure(ws) {
  if (!ws.length) return "";
  if (ws.every((w) => countOf(w))) {
    const unit = ws[0].unit || "";
    if (ws.some((w) => (w.unit || "") !== unit)) return "";
    const own = (w) => Math.max(0, w.amount || 0);
    const n = ws.reduce((a, w) => a + (quotaLeft ? Math.max(0, w.limit - own(w)) : own(w)), 0);
    const of = ws.reduce((a, w) => a + w.limit, 0);
    return countFormat.format(n) + " / " + countFormat.format(of) + (unit ? " " + t(unit) : "");
  }
  const rests = ws.map(restValue);
  if (rests.every(Boolean) && rests.every((x) => x.before === rests[0].before && x.after === rests[0].after)) {
    return rests[0].before + countFormat.format(rests.reduce((a, x) => a + x.n, 0)) + rests[0].after;
  }
  return "";
}

export function providerFigure(ws, share) {
  const fig = totalFigure(ws);
  const shares = ws.map(share).filter((x) => x >= 0);
  const v = shares.length ? Math.round(shares.reduce((a, b) => a + b, 0) / shares.length) : -1;
  if (!fig && v < 0) return null;
  const box = el("div", "qt-win");
  box.append(el("div", "qt-fig", el("span", "qt-n", fig || v + "%")));
  if (v >= 0) {
    const track = el("div", "quota-track"), fill = el("i");
    fill.style.width = v + "%";
    track.append(fill);
    box.append(track);
  }
  return box;
}
