import { envLabel } from "./catalog.js";
import { fmtDuration, shortRev } from "./format.js";

export function revisionLabel(revision) {
  return /^[0-9a-f]{12,}$/.test(revision ?? "") ? shortRev(revision) : revision || "–";
}

export function changeText(merged) {
  if (!merged) return "";
  return merged.from && merged.to ? `${merged.from} → ${merged.to}` : merged.title || "";
}

const SIGNALS = { ok: "✓", bad: "✕", waiting: "●", unknown: "?" };

export const signalIcon = (signal) => SIGNALS[signal.state] ?? "?";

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
