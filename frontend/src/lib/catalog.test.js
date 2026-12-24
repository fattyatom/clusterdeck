import { test } from "node:test";
import assert from "node:assert/strict";
import { envLabel, pickEnv, filterGroups, canAct, PLATFORM, splitEnvs, twinLinks, envSwitchHref, restartTargets, restartReport, argoNamespace, plural, appPageHref } from "./catalog.js";

// The server places each app; these stand for its answer.
const PLACES = {
  "shop-testing": ["testing", "shop"], shop: ["production", "shop"], "blog-testing": ["testing", "blog"], argocd: ["platform", "argocd"],
  "photos-testing": ["testing", "photos"], photos: ["production", "photos"],
};
const app = (namespace, name, extra = {}) => ({
  namespace,
  name,
  env: PLACES[namespace]?.[0],
  group: PLACES[namespace]?.[1],
  healthy: true,
  restarts: 0,
  argo: [],
  workloads: [{ kind: "Deployment", name, ready: 1, desired: 1, images: [], pods: [{ name: `${name}-1`, containers: ["c"] }] }],
  ...extra,
});

// catalog stands for the environments the server answers with, in its order.
const catalog = (...groups) =>
  ["testing", "production", "platform"]
    .map((id) => ({ id, groups: groups.filter((g) => g[0].env === id).map((apps) => ({ key: apps[0].group, namespaces: [apps[0].namespace], apps })) }))
    .filter((e) => e.groups.length);

test("envLabel capitalises an environment", () => {
  assert.equal(envLabel("testing"), "Testing");
  assert.equal(envLabel(""), "");
});

test("pickEnv falls back to the first environment", () => {
  const envs = [{ id: "testing" }, { id: "production" }];
  assert.equal(pickEnv(envs, "production").id, "production");
  assert.equal(pickEnv(envs, "gone").id, "testing");
  assert.equal(pickEnv([], "x"), null);
});

test("filterGroups keeps a group when any of its apps matches", () => {
  const [env] = catalog([app("shop-testing", "web"), app("shop-testing", "worker")], [app("blog-testing", "blog")]);
  assert.deepEqual(filterGroups(env.groups, "worker").map((g) => g.key), ["shop"]);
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

const envs = () => catalog([app("argocd", "argocd-server")], [app("shop", "shop")], [app("shop-testing", "shop")], [app("blog-testing", "blog")]);

test("splitEnvs puts platform below the environments, unless it is all there is", () => {
  const { primary, secondary } = splitEnvs(envs());
  assert.deepEqual(primary.map((e) => e.id), ["testing", "production"]);
  assert.deepEqual(secondary.map((e) => e.id), ["platform"]);
  const only = splitEnvs(catalog([app("argocd", "argocd-server")]));
  assert.deepEqual(only.primary.map((e) => e.id), ["platform"]);
  assert.deepEqual(only.secondary, []);
});

test("twinLinks lists the same app in every other environment", () => {
  assert.deepEqual(twinLinks(envs(), "testing", "shop"), [{ label: "Production", href: "#apps/production/shop" }]);
  assert.deepEqual(twinLinks(envs(), "testing", "blog"), []);
  assert.deepEqual(twinLinks(envs(), "testing", ""), []);
});

test("envSwitchHref keeps the selected app when the other environment has it", () => {
  const [testing, production] = envs();
  assert.equal(envSwitchHref(production, "shop"), "#apps/production/shop");
  assert.equal(envSwitchHref(production, "blog"), "#apps/production");
  assert.equal(envSwitchHref(testing, ""), "#apps/testing");
});

test("restartTargets lists workloads only where actions are allowed", () => {
  const group = { apps: [app("shop-testing", "web"), app("shop", "web")] };
  const cfg = { actionsEnabled: true, actionNamespaces: ["shop-testing"] };
  assert.deepEqual(restartTargets(cfg, group).map((t) => `${t.namespace}/${t.kind}/${t.name}`), ["shop-testing/deployment/web"]);
  assert.equal(restartTargets(cfg, group)[0].path, "/api/workloads/shop-testing/deployment/web/restart");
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

test("argoNamespace names the namespace an Argo CD app deploys to within a group", () => {
  const argo = { application: "shop-testing", namespace: "argocd" };
  const [env] = catalog([app("shop-testing", "web", { argo: [argo] })]);
  assert.equal(argoNamespace(env.groups[0], argo), "shop-testing");
  assert.equal(argoNamespace(env.groups[0], { application: "other" }), "shop-testing");
});

test("plural", () => {
  assert.equal(plural(1, "app"), "1 app");
  assert.equal(plural(0, "pod"), "0 pods");
  assert.equal(plural(2, "pod"), "2 pods");
});

test("appPageHref links an app card to its application page in its environment", () => {
  assert.equal(appPageHref(app("shop", "web")), "#apps/production/shop");
  assert.equal(appPageHref(app("wiki", "web", { env: "platform", group: "store" })), "#apps/platform/store");
});
