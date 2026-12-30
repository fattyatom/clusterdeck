// Runs twice (playwright.config.js): project "readonly" is a server with actions
// off, "viewonly" a server with actions on whose user may only look. Nothing
// that changes the cluster may be offered or accepted, anywhere: every page and
// endpoint is derived from the server.
import { test, expect, logsOf, need } from "./fixtures.js";
import { appsHref, containerHref } from "../src/lib/format.js";

// "Restarts" is the column that sorts, not an action.
const ACTION_BUTTONS = /^(Deploy|Restart(?!s$)|Rolling restart|Run now|Restore…|Roll back|Restore data|Open rollback PR|Rollback PR)/;

test("actions are off for this user", async ({ world }) => {
  expect(world.config.actionsEnabled).toBe(false);
});

test("the header says read-only", async ({ page, world }) => {
  await page.goto("/");
  await expect(page.locator("header .who")).toHaveText(`${world.config.user} · read-only`);
});

test("no app page offers an action, and logs stay available", async ({ page, world }) => {
  need(world.groups, () => true, "an app");
  need(world.stacks, () => true, "a Docker app");
  for (const { env, group } of world.groups) {
    await page.goto(`/${appsHref(env.id, group.key)}`);
    await expect(page.getByText("Actions are off for this clusterdeck install or user, so this page is read-only.")).toBeVisible();
    await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
    await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
  }
});

test("no rollout history offers a rollback", async ({ page, world }) => {
  const all = await world.allRollouts();
  need(all, () => true, "a Deployment");
  for (const { app } of all) {
    await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
    await expect(page.getByText("Actions are off, so rollback is read-only here.").first()).toBeVisible();
    await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
  }
});

test("no release offers a rollback, although the server knows of one", async ({ page, world }) => {
  const { offered } = await world.offers();
  for (const { r } of offered) {
    await page.goto(`/#releases/${r.application}`);
    await expect(page.getByRole("listitem", { name: r.id, exact: true })).toBeVisible();
    await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
  }
});

test("Tasks offers neither Run now nor Restore", async ({ page, world }) => {
  const j = need(world.jobs, () => true, "a backup job");
  await page.goto("/#tasks");
  await expect(page.getByRole("row", { name: new RegExp(`^${j.namespace}/${j.name}\\b`) })).toBeVisible();
  await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
});

test("Containers and the page of each offer logs and no restart", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.owner && c.containers.length, "a pod of an app");
  await page.goto("/#containers");
  await expect(page.getByRole("link", { name: `${c.namespace}/${c.name}`, exact: true })).toBeVisible();
  await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
  await page.goto(`/${containerHref(c.namespace, c.name)}`);
  await expect(logsOf(page).locator(".log-line").first()).toBeVisible();
  await expect(page.locator("main").getByRole("button", { name: ACTION_BUTTONS })).toHaveCount(0);
});

test("Activity offers no action", async ({ page, world }) => {
  const { lines } = await world.activity();
  await page.goto("/#activity");
  await expect(page.getByRole("row", { name: lines[0].key, exact: true })).toBeVisible();
  await expect(page.locator("main button:not(th button)"), "only the columns that sort are buttons").toHaveCount(0);
});

test("the API refuses every kind of action", async ({ request, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  const w = app.workloads.find((w) => w.pods.length);
  const argo = need(world.apps.flatMap((a) => a.argo), () => true, "an Argo CD application");
  const job = need(world.jobs, () => true, "a backup job");
  const tmpl = need(world.templates, () => true, "a restore template");
  const r = need((await world.activity()).releases, (r) => r.env === "testing" && r.state === "applied", "an applied release");
  const { namespace: stack } = need(world.stacks, () => true, "a Docker app");
  const posts = [
    [`/api/docker/${stack}/rollback`, { from: "3f2a9c1", to: "8d0e4b2", confirm: stack }],
    [`/api/releases/${r.id}/rollback`, { to: r.id, confirm: `${r.env}/${r.app}` }],
    [`/api/cronjobs/${job.namespace}/${job.name}/run`, {}],
    [`/api/restores/${tmpl.namespace}/${tmpl.name}/run`, { confirm: `${tmpl.namespace}/${tmpl.name}` }],
    [`/api/argo/${argo.namespace}/${argo.application}/sync`, {}],
    [`/api/argo/${argo.namespace}/${argo.application}/rollback-pr`, { revision: argo.revision }],
    [`/api/workloads/${app.namespace}/${w.kind.toLowerCase()}/${w.name}/restart`, {}],
    [`/api/pods/${app.namespace}/${w.pods[0].name}/restart`, {}],
  ];
  for (const [path, data] of posts) {
    const res = await request.post(path, { headers: { "X-Requested-With": "clusterdeck" }, data });
    expect(res.status(), path).toBe(403);
  }
});
