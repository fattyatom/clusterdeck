import { test } from "node:test";
import assert from "node:assert/strict";
import { buildCatalog, envFor, envId, envLabel, backupHealth, pickEnv, filterGroups, canAct, groupTone, podState, PLATFORM, splitEnvs, twinLinks, envSwitchHref, restartTargets, restartReport, podTone, operationStatus, argoNamespace, plural, appPageHref } from "./catalog.js";

const app = (namespace, name, extra = {}) => ({
  namespace,
  name,
  healthy: true,
  restarts: 0,
  argo: [],
  workloads: [{ kind: "Deployment", name, ready: 1, desired: 1, images: [], pods: [{ name: `${name}-1`, containers: ["c"] }] }],
  ...extra,
});

test("envId folds suffix spellings into one environment", () => {
  assert.equal(envId("test"), "testing");
  assert.equal(envId("prod"), "production");
  assert.equal(envId("stage"), "staging");
  assert.equal(envId("dev"), "dev");
  assert.equal(envLabel("testing"), "Testing");
  assert.equal(envLabel(""), "");
});

test("envFor: suffix wins, unsuffixed twin is production, the rest is platform", () => {
  const twins = new Set(["sure"]);
  assert.equal(envFor({ namespace: "sure-testing" }, twins), "testing");
  assert.equal(envFor({ namespace: "sure" }, twins), "production");
  assert.equal(envFor({ namespace: "argocd" }, twins), PLATFORM);
  assert.equal(envFor({ namespace: "shop-prod" }, twins), "production");
});

test("buildCatalog orders environments testing, production, platform and groups by app name", () => {
  const apps = [
    app("argocd", "argocd-server"),
    app("sure", "sure"),
    app("sure", "worker", { healthy: false, restarts: 3 }),
    app("sure-testing", "sure"),
    app("immich-testing", "immich"),
    app("nextexplorer", "nextexplorer"),
    app("nextexplorer-testing", "nextexplorer"),
  ];
  const jobs = [
    { namespace: "sure", name: "db-backup", health: "ok" },
    { namespace: "sure", name: "restore-check", health: "stale" },
    { namespace: "sure-testing", name: "db-backup", health: "ok" },
  ];
  const templates = [{ namespace: "sure-testing", name: "sure-restore-db" }];
  const envs = buildCatalog(apps, jobs, templates);
  assert.deepEqual(envs.map((e) => e.id), ["testing", "production", "platform"]);
  const [testing, production, platform] = envs;
  assert.deepEqual(testing.groups.map((g) => g.key), ["immich", "nextexplorer", "sure"]);
  assert.deepEqual(production.groups.map((g) => g.key), ["nextexplorer", "sure"]);
  assert.deepEqual(platform.groups.map((g) => g.key), ["argocd"]);

  const sure = production.groups[1];
  assert.deepEqual(sure.namespaces, ["sure"]);
  assert.deepEqual(sure.apps.map((a) => a.name), ["sure", "worker"]);
  assert.equal(sure.unhealthy, 1);
  assert.equal(sure.restarts, 3);
  assert.equal(sure.pods, 2);
  assert.equal(sure.jobs.length, 2);
  assert.equal(sure.backup, "stale");
  assert.equal(production.unhealthy, 1);
  assert.equal(production.backupProblems, 1);

  const sureTesting = testing.groups[2];
  assert.equal(sureTesting.backup, "ok");
  assert.equal(sureTesting.templates.length, 1);
  assert.equal(testing.groups[0].backup, "");
  assert.equal(testing.backupProblems, 0);
});

test("buildCatalog keeps one Argo CD app per group even when several cards share it", () => {
  const argo = [{ application: "sure-testing", namespace: "argocd", sync: "Synced", health: "Healthy" }];
  const [env] = buildCatalog([app("sure-testing", "web", { argo }), app("sure-testing", "worker", { argo })]);
  assert.equal(env.groups[0].argo.length, 1);
});

test("backupHealth picks the worst state", () => {
  assert.equal(backupHealth([]), "");
  assert.equal(backupHealth([{ health: "ok" }, { health: "running" }]), "running");
  assert.equal(backupHealth([{ health: "ok" }, { health: "failed" }, { health: "stale" }]), "failed");
  assert.equal(backupHealth([{ health: "never" }]), "never");
});

test("pickEnv falls back to the first environment", () => {
  const envs = [{ id: "testing" }, { id: "production" }];
  assert.equal(pickEnv(envs, "production").id, "production");
  assert.equal(pickEnv(envs, "gone").id, "testing");
  assert.equal(pickEnv([], "x"), null);
});

test("filterGroups keeps a group when any of its apps matches", () => {
  const [env] = buildCatalog([app("sure-testing", "web"), app("sure-testing", "worker"), app("immich-testing", "immich")]);
  assert.deepEqual(filterGroups(env.groups, "worker").map((g) => g.key), ["sure"]);
  assert.equal(filterGroups(env.groups, "  ").length, 2);
});

test("canAct follows actionsEnabled and the namespace list", () => {
  assert.equal(canAct({ actionsEnabled: false, actionNamespaces: [] }, "a"), false);
  assert.equal(canAct({ actionsEnabled: true, actionNamespaces: [] }, "a"), true);
  assert.equal(canAct({ actionsEnabled: true }, "a"), true);
  assert.equal(canAct({ actionsEnabled: true, actionNamespaces: ["a-testing"] }, "a"), false);
  assert.equal(canAct({ actionsEnabled: true, actionNamespaces: ["a-testing"] }, "a-testing"), true);
  assert.equal(canAct(null, "a"), false);
});

test("groupTone and podState", () => {
  assert.equal(groupTone({ unhealthy: 1, restarts: 0 }), "bad");
  assert.equal(groupTone({ unhealthy: 0, restarts: 2 }), "warn");
  assert.equal(groupTone({ unhealthy: 0, restarts: 0 }), "good");
  assert.equal(podState({ phase: "Running", ready: true }), "Running");
  assert.equal(podState({ phase: "Running", ready: false }), "NotReady");
  assert.equal(podState({ phase: "Running", ready: false, reason: "CrashLoopBackOff" }), "CrashLoopBackOff");
  assert.equal(podState({}), "Unknown");
});

const envs = () =>
  buildCatalog([app("argocd", "argocd-server"), app("sure", "sure"), app("sure-testing", "sure"), app("immich-testing", "immich")]);

test("splitEnvs puts platform below the environments, unless it is all there is", () => {
  const { primary, secondary } = splitEnvs(envs());
  assert.deepEqual(primary.map((e) => e.id), ["testing", "production"]);
  assert.deepEqual(secondary.map((e) => e.id), ["platform"]);
  const only = splitEnvs(buildCatalog([app("argocd", "argocd-server")]));
  assert.deepEqual(only.primary.map((e) => e.id), ["platform"]);
  assert.deepEqual(only.secondary, []);
});

test("twinLinks lists the same app in every other environment", () => {
  assert.deepEqual(twinLinks(envs(), "testing", "sure"), [{ label: "Production", href: "#apps/production/sure" }]);
  assert.deepEqual(twinLinks(envs(), "testing", "immich"), []);
  assert.deepEqual(twinLinks(envs(), "testing", ""), []);
});

test("envSwitchHref keeps the selected app when the other environment has it", () => {
  const [testing, production] = envs();
  assert.equal(envSwitchHref(production, "sure"), "#apps/production/sure");
  assert.equal(envSwitchHref(production, "immich"), "#apps/production");
  assert.equal(envSwitchHref(testing, ""), "#apps/testing");
});

test("restartTargets lists workloads only where actions are allowed", () => {
  const group = buildCatalog([app("sure-testing", "web"), app("sure", "web")])
    .flatMap((e) => e.groups)
    .reduce((g, x) => ({ ...x, apps: [...(g.apps ?? []), ...x.apps] }), {});
  const cfg = { actionsEnabled: true, actionNamespaces: ["sure-testing"] };
  assert.deepEqual(restartTargets(cfg, group).map((t) => `${t.namespace}/${t.kind}/${t.name}`), ["sure-testing/deployment/web"]);
  assert.equal(restartTargets(cfg, group)[0].path, "/api/workloads/sure-testing/deployment/web/restart");
  assert.deepEqual(restartTargets({ actionsEnabled: false }, group), []);
});

test("restartReport rolls results into one notice", () => {
  const ok = restartReport([{ namespace: "a", label: "deployment/web", result: "restarted deployment/web" }]);
  assert.deepEqual(ok, { title: "Restart app", text: "a: restarted deployment/web", tone: "good" });
  const bad = restartReport([
    { namespace: "a", label: "deployment/web", result: "restarted deployment/web" },
    { namespace: "a", label: "deployment/db", error: "forbidden" },
  ]);
  assert.equal(bad.tone, "bad");
  assert.equal(bad.title, "Restart app: some workloads failed");
  assert.equal(bad.text, "a: restarted deployment/web\na: deployment/db failed: forbidden");
});

test("podTone: errors are bad, not-ready is warn, terminating is not an error", () => {
  assert.equal(podTone({ ready: true }), "good");
  assert.equal(podTone({ ready: false }), "warn");
  assert.equal(podTone({ ready: false, reason: "CrashLoopBackOff" }), "bad");
  assert.equal(podTone({ ready: false, reason: "Terminating" }), "warn");
});

test("operationStatus maps an Argo CD operation phase onto a badge status", () => {
  assert.equal(operationStatus("Succeeded"), "ok");
  assert.equal(operationStatus("Running"), "running");
  assert.equal(operationStatus("Terminating"), "running");
  assert.equal(operationStatus("Failed"), "failed");
  assert.equal(operationStatus("Error"), "failed");
  assert.equal(operationStatus(""), "");
  assert.equal(operationStatus("Odd"), "unknown");
});

test("argoNamespace names the namespace an Argo CD app deploys to within a group", () => {
  const argo = { application: "sure-testing", namespace: "argocd" };
  const [env] = buildCatalog([app("sure-testing", "web", { argo: [argo] })]);
  assert.equal(argoNamespace(env.groups[0], argo), "sure-testing");
  assert.equal(argoNamespace(env.groups[0], { application: "other" }), "sure-testing");
});

test("plural", () => {
  assert.equal(plural(1, "app"), "1 app");
  assert.equal(plural(0, "pod"), "0 pods");
  assert.equal(plural(2, "pod"), "2 pods");
});

test("appPageHref links an app card to its application page in its environment", () => {
  const apps = [app("sure", "web"), app("sure-testing", "web"), app("argocd", "argocd-server"), app("shop", "web", { partOf: "store" })];
  assert.equal(appPageHref(apps, apps[0]), "#apps/production/sure");
  assert.equal(appPageHref(apps, apps[1]), "#apps/testing/sure");
  assert.equal(appPageHref(apps, apps[2]), "#apps/platform/argocd");
  assert.equal(appPageHref(apps, apps[3]), "#apps/platform/store");
});
