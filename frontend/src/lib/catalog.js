import { appGroup, appsHref, envOf, matchesApp } from "./format.js";

export const PLATFORM = "platform";

const ALIASES = { test: "testing", testing: "testing", stage: "staging", staging: "staging", prod: "production", production: "production" };
const ORDER = ["testing", "staging", "dev", "qa", "uat", "preview", "canary", "sandbox", "production"];

export function envId(suffix) {
  return ALIASES[suffix] ?? suffix;
}

export function envLabel(id) {
  return id ? id[0].toUpperCase() + id.slice(1) : "";
}

function envRank(id) {
  if (id === PLATFORM) return ORDER.length + 1;
  const i = ORDER.indexOf(id);
  return i === -1 ? ORDER.length : i;
}

// envFor places an app in an environment. A namespace suffix names it directly
// ("sure-testing" is testing). An unsuffixed namespace is production when the
// same application also runs in a suffixed one, and platform otherwise
// (argocd, cert-manager, ...), since those have no environments at all.
export function envFor(app, groupsWithEnvs) {
  const suffix = envOf(app.namespace);
  if (suffix) return envId(suffix);
  return groupsWithEnvs.has(appGroup(app)) ? "production" : PLATFORM;
}

const BACKUP_RANK = { failed: 6, never: 6, stale: 5, unknown: 4, suspended: 3, pending: 2, running: 1, ok: 0 };

// backupHealth rolls a set of backup and restore-check jobs up into their worst
// health, or "" when there are none.
export function backupHealth(jobs) {
  let worst = "";
  for (const j of jobs) {
    if (!worst || (BACKUP_RANK[j.health] ?? 4) > (BACKUP_RANK[worst] ?? 4)) worst = j.health;
  }
  return worst;
}

function summarize(key, apps, jobs, templates) {
  const namespaces = [...new Set(apps.map((a) => a.namespace))].sort();
  const inNs = (x) => namespaces.includes(x.namespace);
  const workloads = apps.flatMap((a) => a.workloads ?? []);
  const groupJobs = jobs.filter(inNs);
  return {
    key,
    apps,
    namespaces,
    unhealthy: apps.filter((a) => !a.healthy).length,
    restarts: apps.reduce((n, a) => n + (a.restarts || 0), 0),
    ready: workloads.reduce((n, w) => n + w.ready, 0),
    desired: workloads.reduce((n, w) => n + w.desired, 0),
    pods: workloads.reduce((n, w) => n + w.pods.length, 0),
    argo: dedupeArgo(apps),
    jobs: groupJobs,
    templates: templates.filter(inNs),
    backup: backupHealth(groupJobs),
  };
}

function dedupeArgo(apps) {
  const seen = new Map();
  for (const a of apps) for (const s of a.argo ?? []) seen.set(`${s.namespace}/${s.application}`, s);
  return [...seen.values()].sort((x, y) => x.application.localeCompare(y.application));
}

// buildCatalog arranges app cards into environments, then applications by name.
// Environments come in a fixed order (testing first, platform last), and every
// application in one is summarised with its pods, Argo CD apps and backups.
export function buildCatalog(apps, jobs = [], templates = []) {
  const groupsWithEnvs = new Set(apps.filter((a) => envOf(a.namespace)).map(appGroup));
  const envs = new Map();
  for (const a of apps) {
    const env = envFor(a, groupsWithEnvs);
    if (!envs.has(env)) envs.set(env, new Map());
    const groups = envs.get(env);
    const key = appGroup(a);
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(a);
  }
  return [...envs.entries()]
    .sort(([a], [b]) => envRank(a) - envRank(b) || a.localeCompare(b))
    .map(([id, groups]) => {
      const list = [...groups.entries()]
        .sort(([a], [b]) => a.localeCompare(b))
        .map(([key, list]) => summarize(key, list.slice().sort((x, y) => x.namespace.localeCompare(y.namespace) || x.name.localeCompare(y.name)), jobs, templates));
      return {
        id,
        label: envLabel(id),
        groups: list,
        unhealthy: list.filter((g) => g.unhealthy).length,
        backupProblems: list.filter((g) => g.backup && g.backup !== "ok" && g.backup !== "running").length,
      };
    });
}

export function pickEnv(envs, wanted) {
  return envs.find((e) => e.id === wanted) ?? envs[0] ?? null;
}

export function filterGroups(groups, query) {
  if (!String(query ?? "").trim()) return groups;
  return groups.filter((g) => g.apps.some((a) => matchesApp(a, query)));
}

// canAct says whether actions may run in a namespace: they must be on for the
// user, and the namespace must be in the install's list (an empty list is all).
export function canAct(config, namespace) {
  if (!config?.actionsEnabled) return false;
  const scope = config.actionNamespaces ?? [];
  return !scope.length || scope.includes(namespace);
}

export function groupTone(g) {
  if (g.unhealthy) return "bad";
  if (g.restarts) return "warn";
  return "good";
}

export function podState(p) {
  if (p.reason) return p.reason;
  if (p.phase === "Running" && !p.ready) return "NotReady";
  return p.phase || "Unknown";
}

export function plural(n, word) {
  return `${n} ${word}${n === 1 ? "" : "s"}`;
}

// splitEnvs puts the real environments in the sidebar's tabs and platform
// below them, unless platform is all the cluster has.
export function splitEnvs(envs) {
  const primary = envs.some((e) => e.id !== PLATFORM) ? envs.filter((e) => e.id !== PLATFORM) : envs;
  return { primary, secondary: envs.filter((e) => !primary.includes(e)) };
}

export function twinLinks(envs, currentId, key) {
  if (!key) return [];
  return envs
    .filter((e) => e.id !== currentId && e.groups.some((g) => g.key === key))
    .map((e) => ({ label: e.label, href: appsHref(e.id, key) }));
}

export function envSwitchHref(env, selectedKey) {
  return appsHref(env.id, selectedKey && env.groups.some((g) => g.key === selectedKey) ? selectedKey : "");
}

export function restartTargets(config, group) {
  return group.apps.flatMap((a) =>
    canAct(config, a.namespace)
      ? a.workloads.map((w) => {
          const kind = w.kind.toLowerCase();
          return { namespace: a.namespace, kind, name: w.name, label: `${kind}/${w.name}`, path: `/api/workloads/${a.namespace}/${kind}/${w.name}/restart` };
        })
      : [],
  );
}

export function restartReport(results) {
  const failed = results.some((r) => r.error);
  return {
    title: failed ? "Restart app: some workloads failed" : "Restart app",
    text: results.map((r) => (r.error ? `${r.namespace}: ${r.label} failed: ${r.error}` : `${r.namespace}: ${r.result}`)).join("\n"),
    tone: failed ? "bad" : "good",
  };
}

export function podTone(p) {
  if (p.reason && p.reason !== "Terminating") return "bad";
  return p.ready ? "good" : "warn";
}

const OPERATION = { Succeeded: "ok", Running: "running", Terminating: "running", Failed: "failed", Error: "failed" };

export function operationStatus(phase) {
  if (!phase) return "";
  return OPERATION[phase] ?? "unknown";
}

export function argoNamespace(group, s) {
  return group.apps.find((a) => (a.argo ?? []).some((x) => x.application === s.application))?.namespace ?? group.namespaces[0];
}

export function appPageHref(apps, app) {
  const groupsWithEnvs = new Set(apps.filter((a) => envOf(a.namespace)).map(appGroup));
  return appsHref(envFor(app, groupsWithEnvs), appGroup(app));
}
