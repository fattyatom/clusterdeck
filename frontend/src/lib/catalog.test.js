import { test } from "node:test";
import assert from "node:assert/strict";
import { buildCatalog, envFor, envId, envLabel, backupHealth, pickEnv, filterGroups, canAct, groupTone, podState, PLATFORM } from "./catalog.js";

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
