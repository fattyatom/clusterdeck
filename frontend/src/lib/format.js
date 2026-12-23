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

const TONES = {
  ok: "good",
  healthy: "good",
  succeeded: "good",
  Healthy: "good",
  Synced: "good",
  Ready: "good",
  complete: "good",
  done: "good",
  running: "info",
  accepted: "info",
  progressing: "info",
  Progressing: "info",
  active: "info",
  pending: "muted",
  paused: "muted",
  suspended: "muted",
  unknown: "muted",
  stale: "warn",
  OutOfSync: "warn",
  cordoned: "warn",
  failed: "bad",
  never: "bad",
  Degraded: "bad",
  degraded: "bad",
  Missing: "bad",
  NotReady: "bad",
};

export function tone(status) {
  return TONES[status] ?? "muted";
}

export function shortRev(rev) {
  return rev ? rev.slice(0, 7) : "–";
}

export function bounds(series) {
  let tMin = Infinity;
  let tMax = -Infinity;
  let vMax = 0;
  for (const s of series) {
    for (const p of s.points) {
      if (p.t < tMin) tMin = p.t;
      if (p.t > tMax) tMax = p.t;
      if (p.v > vMax) vMax = p.v;
    }
  }
  if (!Number.isFinite(tMin)) return null;
  if (tMax === tMin) tMax = tMin + 1;
  return { tMin, tMax, vMax: vMax > 0 ? vMax * 1.1 : 1 };
}

export function linePath(points, b, width, height) {
  if (!points.length) return "";
  return points
    .map((p, i) => {
      const x = ((p.t - b.tMin) / (b.tMax - b.tMin)) * width;
      const y = height - (p.v / b.vMax) * height;
      return `${i ? "L" : "M"}${x.toFixed(1)},${y.toFixed(1)}`;
    })
    .join(" ");
}

export function parseRoute(hash) {
  let parts;
  try {
    parts = (hash || "").replace(/^#\/?/, "").split("/").filter(Boolean).map(decodeURIComponent);
  } catch {
    return { view: "overview" };
  }
  const view = parts[0] || "overview";
  if (view === "rollouts" && parts.length === 3) return { view: "app", namespace: parts[1], app: parts[2] };
  if (view === "releases" && parts.length === 2) return { view, application: parts[1] };
  if (view === "apps") return { view, env: parts[1] ?? "", group: parts[2] ?? "" };
  if (["overview", "activity", "docker", "backups", "load"].includes(view)) return { view };
  return { view: "overview" };
}

export function releasesHref(application) {
  return `#releases/${encodeURIComponent(application)}`;
}

export function rolloutsHref(namespace, app) {
  return `#rollouts/${encodeURIComponent(namespace)}/${encodeURIComponent(app)}`;
}

export function appsHref(env, group) {
  if (!env) return "#apps";
  return group ? `#apps/${encodeURIComponent(env)}/${encodeURIComponent(group)}` : `#apps/${encodeURIComponent(env)}`;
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

const ENV_SUFFIX = /-(testing|test|staging|stage|dev|qa|uat|preview|canary|sandbox|prod|production)$/;

// envOf names the environment a namespace belongs to, read from its suffix ("shop-testing" → "testing").
export function envOf(namespace) {
  return String(namespace ?? "").match(ENV_SUFFIX)?.[1] ?? "";
}

// appGroup is the application an app card belongs to across environments: its
// app.kubernetes.io/part-of label, or else its namespace without the environment suffix.
export function appGroup(app) {
  return app.partOf || String(app.namespace ?? "").replace(ENV_SUFFIX, "");
}

// matchesApp says whether an app card matches a filter: every word must appear in its
// name, namespace, group, Argo CD applications or workload names (case-insensitive).
export function matchesApp(app, query) {
  const words = String(query ?? "").toLowerCase().split(/\s+/).filter(Boolean);
  if (!words.length) return true;
  const hay = [app.name, app.namespace, appGroup(app), ...(app.argo ?? []).map((s) => s.application), ...(app.workloads ?? []).map((w) => w.name)]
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

// panelTarget says what a load panel's series labels name: "node" or "namespace".
export function panelTarget(panelId) {
  return String(panelId ?? "").split("_")[0];
}

export function fmtDuration(seconds) {
  if (seconds == null || !Number.isFinite(seconds)) return "–";
  const s = Math.max(0, Math.round(seconds));
  if (s === 0) return "done";
  if (s < 60) return `${s}s`;
  if (s < 3600) return `${Math.floor(s / 60)}m`;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  return m ? `${h}h ${m}m` : `${h}h`;
}

const DIGEST = /sha256:([0-9a-f]{7})[0-9a-f]{5,}/gi;

export function shortTag(text) {
  return text ? String(text).replace(DIGEST, "$1") : text;
}
