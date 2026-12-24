import { envLabel } from "./catalog.js";
import { fmtDuration, shortRev } from "./format.js";

const STATES = {
  "backing-up": { icon: "●", text: "backing up", tone: "info" },
  "rolling-out": { icon: "●", text: "rolling out", tone: "info" },
  retrying: { icon: "!", text: "retrying", tone: "warn" },
  blocked: { icon: "✕", text: "blocked", tone: "bad" },
  failed: { icon: "✕", text: "failed", tone: "bad" },
  applied: { icon: "✓", text: "applied", tone: "good" },
  superseded: { icon: "–", text: "superseded", tone: "muted" },
  reverted: { icon: "↺", text: "reverted", tone: "warn" },
  merged: { icon: "·", text: "merged", tone: "info" },
  queued: { icon: "·", text: "queued", tone: "muted" },
};

const CHECKS = {
  "rolling-out": { icon: "●", text: "checking", tone: "info" },
  verifying: { icon: "●", text: "checking", tone: "info" },
  good: { icon: "✓", text: "checks passed", tone: "good" },
  failed: { icon: "✕", text: "checks failed", tone: "bad" },
  unverifiable: { icon: "?", text: "can't be verified", tone: "warn" },
};
const CHECKING = new Set(["rolling-out", "verifying"]);

// checkOf is the health check that says how a release runs: only one that is
// applied, and was not replaced before a verdict.
const checkOf = (release) => (release.state === "applied" ? CHECKS[release.check?.state] : undefined);

export function stateOf(release) {
  const check = checkOf(release);
  if (check) return { ...check, text: `applied · ${check.text}` };
  const s = STATES[release.state] ?? { icon: "?", text: release.state || "unknown", tone: "muted" };
  if (release.state !== "retrying" || !release.retry) return s;
  const { count, limit } = release.retry;
  return { ...s, text: `${s.text} ${limit ? `${count}/${limit}` : count}` };
}

export function revisionLabel(revision) {
  return /^[0-9a-f]{12,}$/.test(revision ?? "") ? shortRev(revision) : revision || "–";
}

// currentId names the release an environment runs: the newest whose manifests
// were applied. A newer one still under way, or blocked, does not run yet.
export function currentId(releases) {
  return releases.find((r) => r.state === "applied" || r.state === "failed")?.id ?? "";
}

// replacedIds are the releases, newest first, that a newer one of the same application took over from.
function replacedIds(releases) {
  const running = new Set();
  const gone = new Set();
  for (const r of releases) {
    if (running.has(r.application)) gone.add(r.id);
    else if (r.state === "applied" || r.state === "failed") running.add(r.application);
  }
  return gone;
}

export function changeText(merged) {
  if (!merged) return "";
  return merged.from && merged.to ? `${merged.from} → ${merged.to}` : merged.title || "";
}

// checkText says what a check still waits for, or why it did not pass.
export function checkText(check, now = Date.now()) {
  if (!check) return "";
  if (!CHECKING.has(check.state)) return (check.reasons ?? []).join("; ");
  const left = (Date.parse(check.soakEndsAt ?? "") - now) / 1000;
  if (left > 0) return `watching for another ${fmtDuration(left)}`;
  const open = (check.signals ?? []).filter((s) => s.state !== "ok").map((s) => s.detail);
  return open.length ? `waiting: ${open.join("; ")}` : "finishing the checks";
}

const SIGNALS = { ok: "✓", bad: "✕", waiting: "●", unknown: "?" };

export const signalIcon = (signal) => SIGNALS[signal.state] ?? "?";

const EVENTS = {
  merged: "merged",
  "synced-again": "synced again",
  "backed-up": "data saved",
  "data-restored": "data restored",
  "rollback-asked": "rollback asked for",
  "rollback-held": "not rolled back automatically",
  "check-good": CHECKS.good.text,
  "check-failed": CHECKS.failed.text,
  "check-unverifiable": CHECKS.unverifiable.text,
};

export function eventText(event) {
  return EVENTS[event.state] ?? stateOf(event).text;
}

// autoText says which of a page's applications are rolled back without a person, or "".
export function autoText(columns, autoApps) {
  const apps = columns.flatMap((c) => c.applications).filter((a) => autoApps?.includes(a));
  if (!apps.length) return "";
  return `A release of ${apps.join(", ")} that fails is rolled back without asking, once, if the version before it passed its checks. Otherwise the timeline says why not.`;
}

export const offerText = (offer) => (offer.kind === "restore" ? "Restore data…" : `Roll back to ${revisionLabel(offer.to)}…`);

// planText says what a rollback will do, before it is confirmed.
export function planText(plan, withData, now = Date.now()) {
  const to = revisionLabel(plan.to.revision);
  const restore = plan.kind === "restore";
  const data = withData && !!plan.snapshot;
  const ago = data ? fmtDuration((now - Date.parse(plan.snapshot.takenAt)) / 1000) : "";
  return {
    change: restore ? `${plan.app} stays on ${to}. Only its data goes back.` : `${plan.app} goes back to ${to}, as git had it then.`,
    loss: data ? `Everything written to ${plan.app} since the snapshot, ${ago} ago, is lost.` : "",
    data: data ? "The data it replaces is kept for 7 days. The app is down while the data is restored." : `The data stays as it is now${plan.noData ? `: ${plan.noData}` : ""}.`,
    caution: restore || plan.checked === "good" ? "" : `The health checks never confirmed that ${to} ran well.`,
  };
}

// rollbackRequest repeats what was shown, so the server can refuse if that changed.
export function rollbackRequest(plan, withData, confirm) {
  const data = withData && !!plan.snapshot;
  return { to: plan.to.id, data, snapshot: data ? plan.snapshot.file : "", confirm };
}

const GATES = {
  success: { mark: "✓", tone: "good" },
  failure: { mark: "✗", tone: "bad" },
  pending: { mark: "pending", tone: "info" },
  unknown: { mark: "?", tone: "muted" },
};
const checksOf = (row) => [["health", row.health, row.health_detail], ["CI", row.ci, row.ci_detail]].filter(([, state]) => GATES[state]);

// gates are the checks an open pull request must pass, as badges.
export function gates(row) {
  return checksOf(row).map(([label, state, detail]) => ({
    text: `${label} ${GATES[state].mark}`,
    tone: GATES[state].tone,
    title: [`${label}: ${state}`, detail].filter(Boolean).join(" · "),
  }));
}

export function waitText(row) {
  switch (row.waiting_on) {
    case "soak":
      return `soak · ${fmtDuration(row.soak_remaining_s)} left`;
    case "watch":
      return `watch · ${fmtDuration(row.watch_remaining_s)} left`;
    case "merge":
      return "merge";
    default:
      return row.waiting_on || "–";
  }
}

// queuedText says what an open pull request waits on and why, then any other
// check that failed.
function queuedText(row) {
  const why = (detail) => (detail ? ` (${detail})` : "");
  const checks = checksOf(row);
  const waited = checks.find(([label, state]) => label === row.waiting_on && state !== "success");
  const failed = checks.filter(([label, state]) => label !== row.waiting_on && state === "failure");
  return [`waiting on ${waitText(row)}${why(waited?.[2])}`, ...failed.map(([label, , detail]) => `${label} failed${why(detail)}`)].join("; ");
}

function queuedState(row) {
  return checksOf(row).some(([, state]) => state === "failure") ? { ...STATES.queued, icon: "✕", tone: "bad" } : STATES.queued;
}

function unsettledState({ waiting_on, argo }) {
  if (waiting_on === "health") return { icon: "✕", text: "not healthy", tone: argo.health === "Degraded" ? "bad" : "warn" };
  if (argo.sync === "Synced") return { icon: "●", text: "syncing", tone: "info" };
  return { icon: "!", text: "out of sync", tone: "warn" };
}

const byTime = (a, b) => Date.parse(b.at || 0) - Date.parse(a.at || 0);
const SETTLED = new Set(["applied", "reverted", "superseded"]);
const isSettled = (r) => SETTLED.has(r.state) && !["info", "bad"].includes(checkOf(r)?.tone);

// activityItems lines up what the Activity page shows: releases under way or in
// trouble and apps Argo CD has not settled, then pull requests that have not reached the cluster, then the rest.
export function activityItems(data) {
  const watching = new Map(data.merged.filter((m) => m.watch_remaining_s != null).map((m) => [m.pr, `watch · ${fmtDuration(m.watch_remaining_s)} left`]));
  const released = new Set(data.releases.map((r) => r.merged?.pr).filter(Boolean));
  const gone = replacedIds(data.releases);

  const releases = data.releases.map((r) => ({
    key: r.id,
    ...stateOf(r),
    settled: gone.has(r.id) || isSettled(r),
    app: r.app,
    env: r.env,
    application: r.application,
    revision: revisionLabel(r.revision),
    change: changeText(r.merged),
    pr: r.merged?.pr ?? 0,
    url: r.merged?.url ?? "",
    by: r.merged?.by ?? "",
    detail: r.message || (checkOf(r) && checkText(r.check)) || watching.get(r.merged?.pr) || "",
    at: r.updatedAt,
  }));
  const row = (state, r, detail) => ({
    key: `pr-${r.pr}`,
    ...state,
    text: r.kind === "rollback" ? `${state.text} rollback` : state.text,
    settled: false,
    app: r.app,
    env: r.env,
    application: "",
    revision: "",
    change: changeText(r),
    pr: r.pr,
    url: r.url ?? "",
    by: "",
    detail,
    gates: gates(r),
    notes: r.notes ?? [],
    at: r.since,
  });
  const unsettled = data.unsettled.map((u) => ({
    key: `argo-${u.argo.namespace}/${u.argo.application}`,
    ...unsettledState(u),
    app: u.app,
    env: u.env,
    application: u.argo.application,
    revision: revisionLabel(u.argo.revision),
    change: "",
    pr: 0,
    detail: `Argo CD reports ${[u.argo.sync, u.argo.health].filter(Boolean).join(", ")}`,
    at: u.since,
  }));
  const reached = (m) => data.releases.some((r) => r.application === m.argo?.application && Date.parse(r.startedAt) > Date.parse(m.since));
  const merged = data.merged
    .filter((m) => !released.has(m.pr))
    .map((m) => row(STATES.merged, m, m.argo && !reached(m) ? "waiting for Argo CD" : watching.get(m.pr) ?? ""));
  const queued = data.queued.map((r) => row(queuedState(r), r, queuedText(r)));

  return [
    ...[...releases.filter((r) => !r.settled), ...unsettled].sort(byTime),
    ...merged.sort(byTime),
    ...queued.sort(byTime),
    ...releases.filter((r) => r.settled).sort(byTime),
  ];
}

// findGroup returns the application page a Releases link stands for, by its
// Argo CD application or by one of its namespaced apps.
export function findGroup(catalog, { application, namespace, app }) {
  const wanted = (g) =>
    application ? g.argo.some((s) => s.application === application) : g.apps.some((a) => a.namespace === namespace && a.name === app);
  for (const env of catalog) {
    const group = env.groups.find(wanted);
    if (group) return { env, group };
  }
  return null;
}

// releaseColumns lists the environments an application runs in, with the Argo CD
// applications that apply it there.
export function releaseColumns(catalog, key) {
  return catalog
    .map((env) => ({ id: env.id, label: envLabel(env.id), applications: env.groups.find((g) => g.key === key)?.argo.map((s) => s.application) ?? [] }))
    .filter((c) => c.applications.length);
}

// unlistedColumns stands in for releaseColumns when the Apps tab has no such
// application: one made of CronJobs only has releases but no workloads.
export function unlistedColumns(application) {
  if (!application) return [];
  const base = application.replace(/-testing$/, "");
  return [["testing", `${base}-testing`], ["production", base]].map(([id, name]) => ({ id, label: envLabel(id), applications: [name] }));
}

export function releasesPath(columns) {
  return `/api/releases?${columns.flatMap((c) => c.applications).map((a) => `application=${encodeURIComponent(a)}`).join("&")}`;
}
