// What each view shows when the server refuses or cannot answer: the reason,
// never a blank page or an empty list that reads as "nothing there".
import { test, expect, need, esc } from "./fixtures.js";
import { appsHref, logsHref } from "../src/lib/format.js";

const REASON = "backend-down-e2e";
const refuse = (route) => route.fulfill({ status: 500, json: { error: REASON } });

test.beforeEach(({ allowApiErrors }) => allowApiErrors());

for (const [name, hash, api, blank] of [
  ["Overview", "#overview", "/api/overview", "No warning events."],
  ["Infra", "#infra", "/api/overview", "metrics-server is not answering"],
  ["Infra, when machines fail,", "#infra", "/api/machines", "Runs on"],
  ["Apps", "#apps", "/api/apps", "No workloads found."],
  ["Containers", "#containers", "/api/containers", "No containers found."],
  ["Activity", "#activity", "/api/activity", "Nothing has moved in the last day"],
  ["Tasks, when jobs fail,", "#tasks", "/api/tasks", "No CronJobs carry"],
  ["Tasks, when templates fail,", "#tasks", "/api/restores", "No restore templates found."],
]) {
  test(`${name} says why it could not load`, async ({ page }) => {
    await page.route(`**${api}`, refuse);
    await page.goto(`/${hash}`);
    await expect(page.locator("main").getByText(REASON)).toBeVisible();
    await expect(page.getByText("Loading…")).toHaveCount(0);
    await expect(page.getByText(blank)).toHaveCount(0);
  });
}

test("a server that cannot say who is signed in shows the reason and no view", async ({ page }) => {
  await page.route("**/api/config", refuse);
  await page.goto("/");
  await expect(page.locator("main")).toHaveText(REASON);
});

test("an answer without a reason still names its status", async ({ page }) => {
  await page.route("**/api/overview", (route) => route.fulfill({ status: 502, contentType: "text/html", body: "<h1>Bad gateway</h1>" }));
  await page.goto("/#overview");
  await expect(page.locator("main")).toHaveText("HTTP 502");
});

test("an app list that stops refreshing keeps the last one, says so, and recovers", async ({ page, world }) => {
  const group = need(world.defaultEnv.groups, () => true, "an app");
  const side = page.getByRole("complementary", { name: "Applications" }).getByRole("link", { name: new RegExp(`^${esc(group.key)} `) });
  await page.clock.install();
  await page.goto("/#apps");
  await expect(side).toBeVisible();
  await page.route("**/api/apps", refuse);
  await page.clock.runFor(10_000);
  await expect(page.getByText(`Refresh failed: ${REASON}`)).toBeVisible();
  await expect(side).toBeVisible();
  await page.unroute("**/api/apps");
  await page.clock.runFor(10_000);
  await expect(page.getByText("Refresh failed")).toHaveCount(0);
});

test("apps still show when their backups cannot be read", async ({ page, world }) => {
  const group = need(world.defaultEnv.groups, () => true, "an app");
  const unread = { text: "unknown", tone: "warn" };
  const json = { ...world.appsWith((g) => ({ ...g, backup: unread, backupProblem: false, jobs: null, templates: null })), backupError: REASON };
  await page.route("**/api/apps", (route) => route.fulfill({ json }));
  await page.goto("/#apps");
  await expect(page.getByText(`Backups unavailable: ${REASON}`)).toBeVisible();
  const tile = page.getByRole("link", { name: new RegExp(`^${esc(group.key)} (healthy|unhealthy)`) });
  await expect(tile).toContainText("backups unknown");
  await tile.click();
  await expect(page.getByRole("heading", { name: "Tasks", exact: true })).toBeVisible();
  await expect(page.getByText("No backup or restore-check CronJob"), "unread is not none").toHaveCount(0);
});

test("a panel that fails says why while the others draw", async ({ page, world }) => {
  const [bad, ...rest] = world.config.panels;
  need(rest, () => true, "a second metrics panel");
  await page.route(`**/api/metrics/${bad.id}?**`, refuse);
  await page.goto("/#infra");
  const card = (p) => page.locator(".card.chart", { has: page.getByRole("heading", { name: p.title }) });
  await expect(card(bad)).toContainText(REASON);
  await expect(card(bad).getByRole("button", { name: "Details" })).toHaveCount(0);
  for (const p of rest) await expect(card(p).locator("svg path").first()).toBeVisible();
});

test("an app's releases page says why its rollouts could not load, and recovers", async ({ page, world }) => {
  const { app, r } = need(await world.allRollouts(), () => true, "a Deployment");
  await page.clock.install();
  await page.route("**/api/rollouts/**", refuse);
  await page.goto(`/#rollouts/${app.namespace}/${app.name}`);
  await expect(page.locator("main").getByText(REASON)).toBeVisible();
  await expect(page.getByText("This app has no Deployments")).toHaveCount(0);
  await page.unroute("**/api/rollouts/**");
  await page.clock.runFor(5_000);
  await expect(page.getByText(`deployment/${r.name}`, { exact: true })).toBeVisible();
  await expect(page.getByText(REASON)).toHaveCount(0);
});

test("releases that cannot be read say why, beside the rollouts that can", async ({ page, world }) => {
  const { env, group } = need(world.groups, ({ group: g }) => g.argo.length === 1 && g.apps.some((a) => a.workloads.some((w) => w.kind === "Deployment")), "an Argo CD app with a Deployment");
  await page.route("**/api/releases?**", refuse);
  await page.goto(`/#releases/${group.argo[0].application}`);
  await expect(page.getByRole("region", { name: "Releases" })).toContainText(REASON);
  await expect(page.locator("section.rollout").first()).toBeVisible();
  await expect(page.getByRole("link", { name: group.key, exact: true })).toHaveAttribute("href", appsHref(env.id, group.key));
});

test("a rollback plan that cannot be read says why and cannot be confirmed", async ({ page, world }) => {
  const { offered } = await world.offers();
  const { r } = need(offered, ({ offer }) => world.allowed(offer.namespace), "a rollback on offer in the action namespaces");
  await page.route(`**/api/releases/${r.id}/rollback`, refuse);
  await page.goto(`/#releases/${r.application}`);
  await page.getByRole("listitem", { name: r.id, exact: true }).getByRole("button").first().click();
  const d = page.locator("dialog[open]");
  await expect(d).toContainText(REASON);
  await expect(d.locator("button[type=submit]")).toBeDisabled();
});

test("backups that fail to reload after a run come back with the next one", async ({ page, world }) => {
  const j = need(world.jobs, (j) => world.allowed(j.namespace), "a backup job in the action namespaces");
  const row = page.getByRole("row", { name: new RegExp(`^${esc(`${j.namespace}/${j.name}`)}\\b`) });
  const run = async () => {
    await row.getByRole("button", { name: "Run now" }).click();
    await page.locator("dialog[open]").getByRole("button", { name: "Run now", exact: true }).click();
    await page.locator("dialog[open] footer").getByRole("button", { name: "Close" }).click();
  };
  await page.goto("/#tasks");
  await expect(row).toBeVisible();
  await page.route("**/api/tasks", refuse);
  await run();
  await expect(page.locator("main").getByText(REASON)).toBeVisible();
  await expect(row, "the jobs already on screen stay").toBeVisible();
  await page.unroute("**/api/tasks");
  await run();
  await expect(page.getByText(REASON)).toHaveCount(0);
});

for (const hash of ["#apps/%", "#releases/%zz", "#rollouts/%E0%A4%A/x"]) {
  test(`a broken link (${hash}) falls back to Overview instead of a blank page`, async ({ page }) => {
    await page.goto(`/${hash}`);
    await expect(page.getByRole("heading", { level: 2, name: "Cluster" })).toBeVisible();
  });
}

const drop = (route) => route.abort("connectionreset");

test("an app opened from the error list shows its logs although the first request was lost", async ({ page, world }) => {
  const { errors } = await world.get("/api/errors");
  const e = need(errors, (e) => e.owner && e.week, "an app with an error");
  let lost = 0;
  await page.route("**/logs?**", (route) => (lost++ ? route.fallback() : drop(route)));
  await page.goto("/#overview");
  await page.locator(`a[href="${logsHref(e.owner.env, e.owner.group, { level: "error", range: "7d" })}"]`).click();
  await expect(page.locator(".found-lines .log-line").first()).toBeVisible();
  expect(lost).toBeGreaterThan(1);
  await expect(page.locator("main .err")).toHaveCount(0);
});

test("logs whose connection stays lost say so, and are asked for again within ten seconds", async ({ page, world }) => {
  const { env, group } = need(world.groups, () => true, "an app");
  await page.clock.install();
  await page.route("**/logs?**", drop);
  await page.goto(`/${logsHref(env.id, group.key)}`);
  const said = page.getByText("The connection to clusterdeck was lost.", { exact: true });
  await page.clock.runFor(3_000);
  await expect(said).toBeVisible();
  await page.unroute("**/logs?**");
  await page.clock.runFor(10_000);
  await expect(page.locator(".found-lines .log-line").first()).toBeVisible();
  await expect(said).toHaveCount(0);
});
