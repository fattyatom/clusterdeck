// A new or partly configured install: every view says what is missing and,
// where a setting would fix it, which one.
import { test, expect, need, esc } from "./fixtures.js";
import { appPageHref } from "../src/lib/catalog.js";

const reply = (page, path, json) => page.route(`**${path}`, (route) => route.fulfill({ json }));

test("a cluster without workloads says so", async ({ page }) => {
  await reply(page, "/api/apps", { environments: [] });
  await page.goto("/#apps");
  await expect(page.getByText("No workloads found.")).toBeVisible();
});

test("no containers at all says so", async ({ page }) => {
  await reply(page, "/api/containers", { containers: [], notices: [] });
  await page.goto("/#containers");
  await expect(page.getByText("No containers found.")).toBeVisible();
});

test("Tasks without jobs or templates says how to add them", async ({ page }) => {
  await reply(page, "/api/tasks", { tasks: [], notices: [] });
  await reply(page, "/api/restores", []);
  await page.goto("/#tasks");
  await expect(page.getByText("No CronJobs carry the backup or restore-check label.")).toBeVisible();
  await expect(page.getByText("No restore templates found.")).toBeVisible();
});

test("an app without backups names the label that adds one", async ({ page, world }) => {
  const app = need(world.apps, () => true, "an app");
  await reply(page, "/api/apps", world.appsWith((g) => ({ ...g, backup: null, jobs: [], templates: [] })));
  await page.goto(`/${appPageHref(app)}`);
  await expect(page.getByText(`No backup or restore-check CronJob in ${app.namespace}`)).toContainText("clusterdeck.io/role=backup");
});

test("a workload scaled to nothing says it has no pods", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  await reply(page, "/api/apps", world.appsWith((g) => ({ ...g, apps: g.apps.map((a) => ({ ...a, workloads: a.workloads.map((w) => ({ ...w, ready: 0, desired: 0, pods: [] })) })) })));
  await page.goto(`/${appPageHref(app)}`);
  await expect(page.getByText("No pods.").first()).toBeVisible();
  await expect(page.getByRole("button", { name: /^Logs/ })).toHaveCount(0);
});

test("without metrics-server Infra says live usage is missing and keeps its nodes", async ({ page, world }) => {
  const nodes = world.overview.nodes.map((n) => ({ ...n, cpuUsageMilli: null, memUsageBytes: null }));
  await reply(page, "/api/overview", { ...world.overview, liveUsage: false, nodes });
  await page.goto("/#infra");
  await expect(page.getByText("metrics-server is not answering")).toBeVisible();
  await expect(page.locator(".card").getByRole("meter")).toHaveCount(nodes.length * 2);
  for (const m of await page.locator(".card").getByRole("meter").all()) await expect(m).not.toHaveAttribute("aria-valuenow");
});

test("without metrics of machines Infra leaves them out", async ({ page }) => {
  await reply(page, "/api/machines", []);
  await page.goto("/#infra");
  await expect(page.locator(".card.chart").first()).toBeVisible();
  await expect(page.getByRole("heading", { name: "Machines" })).toHaveCount(0);
});

test("an overview without warnings says so", async ({ page, world }) => {
  await reply(page, "/api/overview", { ...world.overview, warnings: [] });
  await page.goto("/#overview");
  await expect(page.getByText("No warning events.")).toBeVisible();
});

test("without a metrics backend Infra keeps its nodes and names the setting and asks for nothing", async ({ page, world }) => {
  await reply(page, "/api/config", { ...world.config, metricsProvider: "none" });
  await page.goto("/#infra");
  await expect(page.getByText("Set METRICS_PROVIDER to signoz or prometheus")).toBeVisible();
  await expect(page.locator(".card.chart")).toHaveCount(0);
  await expect(page.locator(".card").getByRole("meter")).toHaveCount(world.overview.nodes.length * 2);
});

test("a panel without data says so and offers no details", async ({ page, world }) => {
  const p = need(world.config.panels, () => true, "a metrics panel");
  await page.route(`**/api/metrics/${p.id}?**`, (route) => route.fulfill({ json: [] }));
  await page.goto("/#infra");
  const card = page.locator(".card.chart", { has: page.getByRole("heading", { name: p.title }) });
  await expect(card).toContainText("No data in this range.");
  await expect(card.getByRole("button", { name: "Details" })).toHaveCount(0);
});

for (const hash of ["#activity", "releases"]) {
  test(`${hash.replace("#", "")} without recorded releases names the setting`, async ({ page, world }) => {
    const { group } = need(world.groups, ({ group }) => group.argo.length, "an app with Argo CD");
    await reply(page, "/api/config", { ...world.config, releases: false });
    await page.goto(hash === "releases" ? `/#releases/${group.argo[0].application}` : `/${hash}`);
    await expect(page.getByText("set RELEASES_ENV to turn them on")).toBeVisible();
  });
}

test("an application without releases says none are recorded", async ({ page, world }) => {
  const { group } = need(world.groups, ({ group }) => group.argo.length, "an app with Argo CD");
  const name = group.argo[0].application;
  await page.route("**/api/releases?**", (route) => route.fulfill({ json: { releases: [], offers: {}, notices: ["records-notice-e2e"] } }));
  await page.goto(`/#releases/${name}`);
  await expect(page.getByRole("region", { name: "Releases" })).toContainText(new RegExp(`No releases recorded for .*${esc(name)}.* yet`));
  await expect(page.getByText("records-notice-e2e")).toBeVisible();
});
