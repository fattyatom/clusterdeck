// world reads what the server under test reports, so specs derive names and
// expected values from it instead of hard-coding the demo's data. A spec says
// what kind of subject it needs ("an app with Argo CD where actions are
// allowed"); need() finds one or fails loudly naming what is missing, so a
// change to hack/demo can never silently turn a test into a no-op.
//
// The lib helpers are used only to *choose* subjects and to name things the
// way the UI does (env ids, short revisions). What the page shows is asserted
// against the raw API data.
import { expect } from "@playwright/test";
import { envLabel, pickEnv } from "../src/lib/catalog.js";

export const esc = (s) => String(s).replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

export async function loadWorld(request) {
  const get = async (path) => {
    const res = await request.get(path);
    if (!res.ok()) throw new Error(`GET ${path} -> ${res.status()}`);
    return res.json();
  };
  const [config, { environments }, { tasks }, templates, overview, { containers }] = await Promise.all(
    ["/api/config", "/api/apps", "/api/tasks", "/api/restores", "/api/overview", "/api/containers"].map(get),
  );
  const catalog = environments.map((env) => ({ ...env, label: envLabel(env.id) }));
  const groups = catalog.flatMap((env) => env.groups.map((group) => ({ env, group })));
  const apps = groups.flatMap(({ group }) => group.apps);
  // Worked out here from the settings, not read from what the server allows.
  const allowed = (ns) => config.actionsEnabled && (!config.actionNamespaces.length || config.actionNamespaces.includes(ns));

  return {
    config,
    apps,
    tasks,
    // Those of the cluster, which can be run by hand.
    jobs: tasks.filter((t) => t.platform === "Kubernetes"),
    templates,
    overview,
    containers,
    catalog,
    groups,
    allowed,
    // The answer of /api/apps with every application changed by change(group).
    appsWith: (change) => ({ notices: [], environments: environments.map((env) => ({ ...env, groups: env.groups.map(change) })) }),
    defaultEnv: pickEnv(catalog, ""),
    get,
    // The server reads pull requests in the background: wait until it has them.
    async activity() {
      let data;
      await expect.poll(async () => (data = await get("/api/activity")).refreshing, { message: "pull requests are read" }).toBe(false);
      return data;
    },
    // The Docker apps, each with the stack it is in.
    stacks: apps.filter((a) => a.stack),
    runs: async () => (await get("/api/docker")).runs,
    releases: (applications) => get(`/api/releases?${new URLSearchParams(applications.map((a) => ["application", a]))}`),
    // Every release of the last day's applications, and those with a rollback on offer.
    async offers() {
      const { releases } = await this.activity();
      const list = await this.releases([...new Set(releases.map((r) => r.application))]);
      const offered = list.releases.filter((r) => list.offers[r.id]).map((r) => ({ r, offer: list.offers[r.id] }));
      need(offered, () => true, "a release that can be rolled back");
      return { releases: list.releases, offered };
    },
    rollouts: (ns, app) => get(`/api/rollouts/${encodeURIComponent(ns)}/${encodeURIComponent(app)}`),
    // Every Deployment's rollout, with the app it belongs to.
    async allRollouts() {
      const out = [];
      for (const a of apps.filter((a) => a.workloads.some((w) => w.kind === "Deployment"))) {
        for (const r of await this.rollouts(a.namespace, a.name)) out.push({ app: a, r });
      }
      return out;
    },
  };
}

// need returns the first item matching pred, or fails the test explaining
// which kind of subject the server (normally hack/demo) must provide.
export function need(items, pred, what) {
  const found = items.find(pred);
  if (!found) throw new Error(`e2e needs ${what}, and the server under test has none. Add one to hack/demo/main.go.`);
  return found;
}
