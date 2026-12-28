import { test, expect, answer, dialog, need, esc } from "./fixtures.js";
import { appsHref, matchesApp } from "../src/lib/format.js";
import { plural } from "../src/lib/catalog.js";

const sidebar = (page) => page.getByRole("complementary", { name: "Applications" });
const tile = (page, g) => page.getByRole("link", { name: new RegExp(`^${esc(g.key)} (healthy|unhealthy|stopped)`) });
const workloads = (g) => g.apps.flatMap((a) => a.workloads.map((w) => ({ ns: a.namespace, w, label: `${w.kind.toLowerCase()}/${w.name}` })));
const wl = (page, label) => page.locator(".wl", { has: page.getByText(label, { exact: true }) });
const unhealthy = (g) => g.apps.some((a) => !a.healthy);
// The group whose actions the specs below exercise: every namespace allowed,
// managed by Argo CD, several workloads with pods, and a backup job.
const actionable = (world) =>
  need(
    world.groups,
    ({ group: g }) => g.namespaces.every(world.allowed) && g.argo.length && workloads(g).length > 1 && workloads(g).some((x) => x.w.pods.length) && g.jobs.length,
    "an app in the action namespaces with Argo CD, two workloads with pods and a backup",
  );

test.describe("environment overview", () => {
  test("opens on the default environment with a tile per app", async ({ page, world }) => {
    const env = world.defaultEnv;
    await page.goto("/#apps");
    await expect(sidebar(page).getByRole("navigation", { name: "Environment" }).getByRole("link", { name: new RegExp(`^${env.label}`) })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("heading", { level: 2, name: `${env.label} ${plural(env.groups.length, "app")}` })).toBeVisible();
    for (const g of env.groups) await expect(tile(page, g)).toContainText(g.namespaces.join(", "));
  });

  test("an app without pods to run is stopped, and one whose new version does not start is unhealthy", async ({ page, world }) => {
    const stopped = need(world.groups, ({ group: g }) => g.desired === 0 && g.pods === 0, "an app that is stopped");
    const stuck = need(world.groups, ({ group: g }) => g.ready === g.desired && g.apps.some((a) => a.workloads.some((w) => w.status.text.includes("does not start"))), "an app with all pods ready whose new version does not start");
    for (const [{ env, group }, status] of [[stopped, "stopped"], [stuck, "unhealthy"]]) {
      await page.goto(`/${appsHref(env.id)}`);
      await expect(tile(page, group)).toHaveAccessibleName(new RegExp(`^${esc(group.key)} ${status}`));
    }
    await tile(page, stuck.group).click();
    await expect(page.getByText("the new version does not start")).toBeVisible();
  });

  test("switching environment shows its apps, their health and backups", async ({ page, world }) => {
    const env = need(world.catalog, (e) => e.id !== world.defaultEnv.id && e.groups.some(unhealthy), "a second environment with an unhealthy app");
    await page.goto("/#apps");
    await sidebar(page).getByRole("link", { name: new RegExp(`^${env.label}`) }).click();
    await expect(page).toHaveURL(new RegExp(`${esc(appsHref(env.id))}$`));
    for (const g of env.groups) {
      await expect(tile(page, g)).toHaveAccessibleName(new RegExp(`^${esc(g.key)} ${g.status.text}`));
      const jobs = world.jobs.filter((j) => g.namespaces.includes(j.namespace));
      if (g.apps.every((a) => a.stack)) await expect(tile(page, g)).not.toContainText("backups");
      else await expect(tile(page, g)).toContainText(jobs.length ? "backups" : "no backups");
    }
  });

  test("the sidebar filter narrows the list and says when nothing matches", async ({ page, world }) => {
    // An environment where one app's name matches no other app in it.
    const env = need(world.catalog, (e) => e.groups.length > 1 && e.groups.some((g) => e.groups.filter((o) => o.apps.some((a) => matchesApp(a, g.key))).length === 1), "an environment with two distinguishable apps");
    const hit = env.groups.find((g) => env.groups.filter((o) => o.apps.some((a) => matchesApp(a, g.key))).length === 1);
    await page.goto(`/${appsHref(env.id)}`);
    const side = sidebar(page);
    await side.getByRole("searchbox", { name: "Filter apps" }).fill(hit.key);
    for (const g of env.groups) {
      await expect(side.getByRole("link", { name: new RegExp(`^${esc(g.key)} `) })).toHaveCount(g === hit ? 1 : 0);
    }
    await side.getByRole("searchbox", { name: "Filter apps" }).fill("zz-no-such-app");
    await expect(side.getByText("No apps match “zz-no-such-app”.")).toBeVisible();
  });

  test("the chosen environment is remembered", async ({ page, world }) => {
    const env = need(world.catalog, (e) => e.id !== world.defaultEnv.id, "a second environment");
    await page.goto("/#apps");
    await sidebar(page).getByRole("link", { name: new RegExp(`^${env.label}`) }).click();
    await expect(page.getByRole("heading", { level: 2, name: new RegExp(`^${env.label}`) })).toBeVisible();
    await page.goto("/#overview");
    await page.goto("/#apps");
    await expect(page.getByRole("heading", { level: 2, name: new RegExp(`^${env.label}`) })).toBeVisible();
  });

  test("an unknown app says so and links back", async ({ page, world }) => {
    const env = world.defaultEnv;
    await page.goto(`/${appsHref(env.id, "zz-ghost")}`);
    await expect(page.getByText(`No app “zz-ghost” in ${env.label.toLowerCase()}.`)).toBeVisible();
    await page.getByRole("link", { name: "Show all" }).click();
    await expect(page).toHaveURL(new RegExp(`${esc(appsHref(env.id))}$`));
  });
});

test.describe("app page", () => {
  test("a tile opens the app with its deployment, containers and backups", async ({ page, world }) => {
    const { env, group: g } = need(world.groups, ({ group: g }) => g.argo.length && workloads(g).length, "an app with Argo CD and workloads");
    await page.goto(`/${appsHref(env.id)}`);
    await tile(page, g).click();
    await expect(page).toHaveURL(new RegExp(`${esc(appsHref(env.id, g.key))}$`));
    await expect(page.getByRole("heading", { level: 2, name: g.key, exact: true })).toBeVisible();
    for (const s of g.argo) await expect(page.getByRole("row", { name: new RegExp(`^${esc(s.application)} `) })).toBeVisible();
    for (const { label } of workloads(g)) await expect(wl(page, label)).toBeVisible();
    await expect(page.getByRole("heading", { level: 3, name: "Tasks" })).toBeVisible();
  });

  test("a crashing pod, its workload and its Argo CD application say what is wrong", async ({ page, world }) => {
    const crashing = (x) => x.w.pods.some((p) => p.status.text === "CrashLoopBackOff");
    const { env, group: g } = need(world.groups, ({ group: g }) => workloads(g).some(crashing) && g.argo.some((s) => s.health.text === "Degraded"), "a degraded app with a crashing pod");
    const { w, label } = workloads(g).find(crashing);
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await expect(wl(page, label)).toContainText(`${w.ready}/${w.desired} ready`);
    await expect(wl(page, label).getByRole("cell", { name: "CrashLoopBackOff", exact: true })).toBeVisible();
    await expect(page.getByRole("cell", { name: "Degraded", exact: true })).toBeVisible();
  });

  test("the twin link jumps to the same app in another environment", async ({ page, world }) => {
    const { env, group: g } = need(world.groups, ({ env, group }) => world.catalog.some((e) => e !== env && e.groups.some((o) => o.key === group.key)), "an app in two environments");
    const other = world.catalog.find((e) => e !== env && e.groups.some((o) => o.key === g.key));
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await page.getByRole("link", { name: `${other.label} →` }).click();
    await expect(page).toHaveURL(new RegExp(`${esc(appsHref(other.id, g.key))}$`));
    await expect(page.getByRole("heading", { level: 2, name: g.key, exact: true })).toBeVisible();
  });

  test("Releases link opens the releases and the rollout history", async ({ page, world }) => {
    const { env, group: g } = need(world.groups, ({ group: g }) => g.argo.length === 1 && workloads(g).some((x) => x.w.kind === "Deployment"), "an app with one Argo CD application and a Deployment");
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await page.getByRole("link", { name: "Releases →" }).click();
    await expect(page).toHaveURL(new RegExp(`#releases/${esc(g.argo[0].application)}$`));
    await expect(page.getByRole("region", { name: "Releases" })).toBeVisible();
    for (const x of workloads(g).filter((x) => x.w.kind === "Deployment")) await expect(page.getByText(x.label, { exact: true })).toBeVisible();
  });

  test("an app without Argo CD links to its rollout history", async ({ page, world }) => {
    const { env, group: g } = need(world.groups, ({ group: g }) => !g.argo.length && workloads(g).some((x) => x.w.kind === "Deployment"), "an app with a Deployment and no Argo CD application");
    const a = g.apps.find((a) => a.workloads.some((w) => w.kind === "Deployment"));
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await page.getByRole("link", { name: `Rollouts: ${a.name} →` }).click();
    await expect(page).toHaveURL(new RegExp(`#rollouts/${esc(a.namespace)}/${esc(a.name)}$`));
    await expect(page.getByText(`deployment/${a.workloads.find((w) => w.kind === "Deployment").name}`)).toBeVisible();
    await expect(page.getByRole("region", { name: "Releases" })).toHaveCount(0);
  });

  test("an app outside the action namespaces is read-only", async ({ page, world }) => {
    if (!world.config.actionsEnabled) throw new Error("the actions project must run with actions on");
    const { env, group: g } = need(world.groups, ({ group }) => !group.apps.some((a) => a.stack || world.allowed(a.namespace)) && workloads(group).some((x) => x.w.pods.length), "an app outside the action namespaces with a pod");
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await expect(page.getByText(`Actions are not enabled in ${g.namespaces.join(", ")}, so this page is read-only here.`)).toBeVisible();
    await expect(page.getByRole("button", { name: /^Logs/ }).first()).toBeVisible();
    for (const name of ["Restart all", "Rolling restart", "Restart", "Run now", "Restore…"]) {
      await expect(page.getByRole("button", { name, exact: true })).toHaveCount(0);
    }
    await expect(page.getByRole("button", { name: /^Deploy/ })).toHaveCount(0);
  });
});

test.describe("app actions", () => {
  test.beforeEach(async ({ page, world }) => {
    const { env, group: g } = actionable(world);
    await page.goto(`/${appsHref(env.id, g.key)}`);
    await expect(page.getByRole("heading", { level: 2, name: g.key, exact: true })).toBeVisible();
  });

  test("Deploy asks, then requests an Argo CD sync", async ({ page, world }) => {
    const { group: g } = actionable(world);
    const s = g.argo[0];
    await page.getByRole("button", { name: g.argo.length > 1 ? `Deploy ${s.application}` : "Deploy (sync)" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/argo/${s.namespace}/${s.application}/sync`));
    await answer(page, { title: "Deploy", text: `Sync Argo CD application ${s.application}`, button: "Sync now" });
    const res = await (await req).response();
    expect(res.status()).toBe(200);
    await expect(dialog(page, "Deploy")).toContainText((await res.json()).result);
  });

  test("a cancelled rolling restart sends nothing", async ({ page, world }) => {
    const { ns, label } = workloads(actionable(world).group)[0];
    let posted = false;
    page.on("request", (r) => r.method() === "POST" && (posted = true));
    await wl(page, label).getByRole("button", { name: "Rolling restart" }).click();
    await answer(page, { title: "Rolling restart", text: `Restart ${label} in ${ns}?`, button: "Cancel" });
    expect(posted).toBe(false);
  });

  test("a confirmed rolling restart reports the result", async ({ page, world }) => {
    const { ns, w, label } = workloads(actionable(world).group)[0];
    await wl(page, label).getByRole("button", { name: "Rolling restart" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/workloads/${ns}/${w.kind.toLowerCase()}/${w.name}/restart`));
    await answer(page, { title: "Rolling restart", button: "Restart" });
    expect((await (await req).response()).status()).toBe(200);
    await expect(dialog(page, "Rolling restart")).toBeVisible();
  });

  test("Restart all restarts every workload and reports each", async ({ page, world }) => {
    const all = workloads(actionable(world).group);
    await page.getByRole("button", { name: "Restart all" }).click();
    const reqs = all.map(({ ns, w }) => page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/workloads/${ns}/${w.kind.toLowerCase()}/${w.name}/restart`)));
    await answer(page, { title: "Restart app", text: all.map((x) => x.label).join(", "), button: "Restart all" });
    await Promise.all(reqs);
    for (const { label } of all) await expect(page.locator("dialog[open]")).toContainText(label);
  });

  test("restarting a pod deletes it and its replacement appears", async ({ page, world }) => {
    const { ns, w, label } = workloads(actionable(world).group).find((x) => x.w.pods.length);
    const pod = w.pods[0].name;
    const box = wl(page, label);
    await box.getByRole("row", { name: new RegExp(`^${esc(pod)}\\b`) }).getByRole("button", { name: "Restart", exact: true }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/pods/${ns}/${pod}/restart`));
    await answer(page, { title: "Restart pod", text: `Delete pod ${ns}/${pod}?`, button: "Restart pod" });
    expect((await (await req).response()).status()).toBe(200);
    await dialog(page, "Restart pod").locator("footer").getByRole("button", { name: "Close" }).click();
    await expect(box.getByRole("cell", { name: pod, exact: true })).toHaveCount(0);
    await expect(box.getByRole("row")).toHaveCount(w.pods.length + 1); // header + the same number of pods
  });

  test("Run now on a backup asks, then starts the job", async ({ page, world }) => {
    const j = actionable(world).group.jobs[0];
    await page.getByRole("row", { name: new RegExp(`^${esc(j.namespace)}/${esc(j.name)}\\b`) }).getByRole("button", { name: "Run now" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/cronjobs/${j.namespace}/${j.name}/run`));
    await answer(page, { title: "Run now", text: `Run ${j.namespace}/${j.name} now?`, button: "Run now" });
    const res = await (await req).response();
    expect(res.status()).toBe(200);
    await expect(dialog(page, "Run now")).toContainText((await res.json()).result);
  });

  test("Restart all carries on past a workload that fails and names it", async ({ page, world, allowApiErrors }) => {
    allowApiErrors();
    const [bad, ...rest] = workloads(actionable(world).group);
    await page.route(`**/api/workloads/${bad.ns}/${bad.w.kind.toLowerCase()}/${bad.w.name}/restart`, (route) => route.fulfill({ status: 500, json: { error: "restart-refused-e2e" } }));
    await page.getByRole("button", { name: "Restart all" }).click();
    await answer(page, { title: "Restart app", button: "Restart all" });
    const d = dialog(page, "Restart app: some workloads failed");
    await expect(d).toContainText(`${bad.label} failed: restart-refused-e2e`);
    for (const { label } of rest) await expect(d).toContainText(`restarted ${label}`);
  });

  test("a deploy that is still running cannot be asked for again", async ({ page, world }) => {
    const { group: g } = actionable(world);
    const [s] = g.argo;
    const running = world.appsWith((o) => ({ ...o, argo: o.argo.map((x) => (x.application === s.application ? { ...x, syncing: true } : x)) }));
    await page.route("**/api/apps", (route) => route.fulfill({ json: running }));
    await page.getByRole("button", { name: "Refresh" }).click();
    await expect(page.getByRole("button", { name: "Deploying…" }).first()).toBeDisabled();
  });

  test("a restore template with an error shows it and cannot be run", async ({ page, world }) => {
    const { group: g } = actionable(world);
    const t = need(world.templates, (t) => g.namespaces.includes(t.namespace), "a restore template of that app");
    const broken = world.appsWith((o) => ({ ...o, templates: o.templates.filter((x) => x.namespace === t.namespace && x.name === t.name).map((x) => ({ ...x, error: "template-broken-e2e", canAct: false })) }));
    await page.route("**/api/apps", (route) => route.fulfill({ json: broken }));
    await page.getByRole("button", { name: "Refresh" }).click();
    await expect(page.getByText("template-broken-e2e")).toBeVisible();
    await expect(page.getByRole("button", { name: "Restore…" })).toHaveCount(0);
  });
});
