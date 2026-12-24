const UNITS = ["B", "KiB", "MiB", "GiB", "TiB"];

export function fmtBytes(n) {
  if (n == null || !Number.isFinite(n)) return "–";
  let i = 0;
  let v = Math.abs(n);
  while (v >= 1024 && i < UNITS.length - 1) {
    v /= 1024;
    i++;
  }
  const s = v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1);
  return `${n < 0 ? "-" : ""}${s} ${UNITS[i]}`;
}

export function fmtCores(milli) {
  if (milli == null || !Number.isFinite(milli)) return "–";
  if (milli < 1000) return `${Math.round(milli)}m`;
  return `${(milli / 1000).toFixed(milli < 10000 ? 2 : 1)} cores`;
}

export function fmtValue(v, unit) {
  if (unit === "bytes") return fmtBytes(v);
  if (unit === "cores") return fmtCores(v == null ? v : v * 1000);
  if (v == null || !Number.isFinite(v)) return "–";
  return Number.isInteger(v) ? String(v) : v.toFixed(2);
}

export function fmtAgo(iso, now = Date.now()) {
  if (!iso) return "never";
  const t = typeof iso === "number" ? iso : Date.parse(iso);
  if (!Number.isFinite(t)) return "–";
  const s = Math.round((now - t) / 1000);
  const a = Math.abs(s);
  let out;
  if (a < 60) out = `${a}s`;
  else if (a < 3600) out = `${Math.floor(a / 60)}m`;
  else if (a < 86400) out = `${Math.floor(a / 3600)}h`;
  else out = `${Math.floor(a / 86400)}d`;
  return s < 0 ? `in ${out}` : `${out} ago`;
}

export function pct(used, total) {
  if (used == null || !total) return null;
  return Math.max(0, Math.min(100, (used / total) * 100));
}

export function shortRev(rev) {
  return rev ? rev.slice(0, 7) : "–";
}

// bounds fit the values of some series, with room around them, so that small
// changes show. A flat line stands on zero.
export function bounds(series) {
  const points = series.flatMap((s) => s.points);
  if (!points.length) return null;
  let [tMin, tMax, low, high] = [Infinity, -Infinity, Infinity, -Infinity];
  for (const p of points) {
    tMin = Math.min(tMin, p.t);
    tMax = Math.max(tMax, p.t);
    low = Math.min(low, p.v);
    high = Math.max(high, p.v);
  }
  if (tMax === tMin) tMax = tMin + 1;
  const room = (high - low || high) / 10;
  return { tMin, tMax, low, high, vMin: high > low ? Math.max(0, low - room) : 0, vMax: high + room || 1 };
}

export function linePath(points, b, width, height) {
  return points
    .map((p, i) => {
      const x = ((p.t - b.tMin) / (b.tMax - b.tMin)) * width;
      const y = height - ((p.v - b.vMin) / (b.vMax - b.vMin)) * height;
      return `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

// zoomed is the part of the time that the address names, in milliseconds, or null.
export function zoomed({ from, to }) {
  return Number(from) < Number(to) ? { from: Number(from), to: Number(to) } : null;
}

export const RANGES = ["1h", "6h", "24h", "7d"];
export const DEFAULT_RANGE = "6h";

// timeOf is the time that the address names: as the server is asked for it, and as text.
export function timeOf(query) {
  const zoom = zoomed(query);
  if (zoom) return { zoom, params: `from=${zoom.from}&to=${zoom.to}`, text: `${fmtTime(zoom.from, 86400000)} to ${fmtTime(zoom.to, 86400000)}` };
  const range = RANGES.includes(query.range) ? query.range : DEFAULT_RANGE;
  return { range, params: `range=${range}`, text: `last ${range}` };
}

export function parseRoute(hash) {
  let parts;
  try {
    parts = (hash || "").split("?")[0].replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
  } catch {
    return { view: "overview" };
  }
  const view = parts[0] || "overview";
  if (view === "rollouts" && parts.length === 3) return { view: "app", namespace: parts[1], app: parts[2] };
  if (view === "releases" && parts.length === 2) return { view, application: parts[1] };
  if (view === "backups") return { view: "tasks" };
  if (view === "docker") return { view: "activity" };
  if (view === "load") return { view: "infra" };
  if (view === "logs" && parts.length === 3) return { view, env: parts[1], group: parts[2] };
  if (view === "apps") return { view, env: parts[1] ?? "", group: parts[2] ?? "" };
  if (["overview", "containers", "activity", "tasks", "infra"].includes(view)) return { view };
  return { view: "overview" };
}

// parseQuery reads the filters an address carries after its "?".
export function parseQuery(hash) {
  return Object.fromEntries(new URLSearchParams((hash || "").split("?").slice(1).join("?")));
}

// withQuery is an address with some filters changed; an empty one is left out.
export function withQuery(hash, changes) {
  const query = new URLSearchParams(Object.entries({ ...parseQuery(hash), ...changes }).filter(([, v]) => v)).toString();
  const path = (hash || "").split("?")[0] || "#overview";
  return query ? `${path}?${query}` : path;
}

export function releasesHref(application) {
  return `#releases/${encodeURIComponent(application)}`;
}

export function rolloutsHref(namespace, app) {
  return `#rollouts/${encodeURIComponent(namespace)}/${encodeURIComponent(app)}`;
}

// containersHref opens the containers that match some filters.
export function containersHref(filters) {
  return withQuery("#containers", filters);
}

export function appsHref(env, group) {
  if (!env) return "#apps";
  return group ? `#apps/${encodeURIComponent(env)}/${encodeURIComponent(group)}` : `#apps/${encodeURIComponent(env)}`;
}

// logsHref opens the logs of an application in one environment.
export function logsHref(env, group, filters = {}) {
  return withQuery(`#logs/${encodeURIComponent(env)}/${encodeURIComponent(group)}`, filters);
}

export function fmtAge(iso, now = Date.now()) {
  return iso ? fmtAgo(iso, now).replace(/ ago$/, "") : "–";
}

export function linkify(text) {
  const parts = [];
  const re = /https:\/\/[^\s<>"']+/g;
  let last = 0;
  for (const m of String(text ?? "").matchAll(re)) {
    if (m.index > last) parts.push({ text: text.slice(last, m.index) });
    parts.push({ text: m[0], href: m[0] });
    last = m.index + m[0].length;
  }
  if (last < String(text ?? "").length) parts.push({ text: String(text).slice(last) });
  return parts;
}

export function autoRollbackText(rollout, enabledInstall, autoApps = []) {
  if (!enabledInstall) return "Auto-rollback is off for this clusterdeck install.";
  if (autoApps.includes(rollout.manager?.application)) return "A release that fails is rolled back in git without asking. The release's timeline says what was done.";
  if (!rollout.rollback.auto) return 'Auto-rollback is off. Annotate the Deployment with clusterdeck.io/auto-rollback: "true" to turn it on.';
  if (!rollout.rollback.allowed) return "Auto-rollback is on, but cannot act, for the reason above.";
  if (rollout.rollback.mode === "pull-request") return `Auto-rollback is on: a failing revision opens a rollback pull request after ${rollout.rollback.grace}, or as soon as its progress deadline passes. Merging it is up to you.`;
  return `Auto-rollback is on: a failing revision is rolled back after ${rollout.rollback.grace}, or as soon as its progress deadline passes.`;
}

// matchesApp says whether an app card matches a filter: every word must appear in its
// name, namespace, group, Argo CD applications or workload names (case-insensitive).
export function matchesApp(app, query) {
  const words = String(query ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = [app.name, app.namespace, app.group, ...(app.argo ?? []).map((s) => s.application), ...(app.workloads ?? []).map((w) => w.name)]
    .join(" ")
    .toLowerCase();
  return words.every((w) => hay.includes(w));
}

// pointAt returns the point of a time-sorted series nearest to time t, or null when there is none.
export function pointAt(points, t) {
  if (!points?.length) return null;
  let lo = 0;
  let hi = points.length - 1;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (points[mid].t < t) lo = mid + 1;
    else hi = mid;
  }
  if (lo > 0 && t - points[lo - 1].t <= points[lo].t - t) lo--;
  return points[lo];
}

// seriesStats sums up a series: its latest value, mean and peak (all null for no points).
export function seriesStats(points) {
  if (!points?.length) return { latest: null, avg: null, peak: null };
  let sum = 0;
  let peak = -Infinity;
  for (const p of points) {
    sum += p.v;
    if (p.v > peak) peak = p.v;
  }
  return { latest: points[points.length - 1].v, avg: sum / points.length, peak };
}

// fmtTime formats a timestamp (ms) for a chart whose range spans spanMs: just the time
// of day for a range under a day, the date as well for longer ones.
export function fmtTime(t, spanMs) {
  const d = new Date(t);
  const time = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (spanMs < 86400000) return time;
  return `${d.toLocaleDateString([], { month: "short", day: "numeric" })} ${time}`;
}

const DIGEST = /sha256:([0-9a-f]{7})[0-9a-f]{5,}/gi;

export function shortTag(text) {
  return text ? String(text).replace(DIGEST, "$1") : text;
}
