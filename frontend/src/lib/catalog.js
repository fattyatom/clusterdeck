import { appsHref, matchesApp } from "./format.js";

export const PLATFORM = "platform";

export function envLabel(id) {
  return id ? id[0].toUpperCase() + id.slice(1) : "";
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
    .map((e) => ({ label: envLabel(e.id), href: appsHref(e.id, key) }));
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

export function argoNamespace(group, s) {
  return group.apps.find((a) => (a.argo ?? []).some((x) => x.application === s.application))?.namespace ?? group.namespaces[0];
}

export function appPageHref(app) {
  return appsHref(app.env, app.group);
}
