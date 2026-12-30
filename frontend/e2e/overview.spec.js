import { test, expect, need, esc } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#overview");
});

test("KPIs count ready nodes, pods by phase and namespaces", async ({ page, world }) => {
  const { nodes, podPhases, namespaces } = world.overview;
  const ready = nodes.filter((n) => n.ready).length;
  await expect(page.getByRole("link", { name: `${ready}/${nodes.length} nodes ready` })).toHaveAttribute("href", "#infra");
  for (const phase of ["Running", "Pending", "Failed"]) {
    await expect(page.getByRole("link", { name: `${podPhases[phase] || 0} pods ${phase.toLowerCase()}` })).toBeVisible();
  }
  await expect(page.locator(".kpi", { hasText: "namespaces" })).toContainText(String(namespaces));
});

test("a pod KPI opens exactly the pods it counted", async ({ page, world }) => {
  const { podPhases } = world.overview;
  const phase = need(["Running", "Pending", "Failed"], (p) => podPhases[p] > 0, "a pod in some phase");
  await page.getByRole("link", { name: `pods ${phase.toLowerCase()}` }).click();
  await expect(page.getByRole("heading", { level: 2, name: `Containers (${podPhases[phase]})` })).toBeVisible();
  for (const p of world.containers.filter((c) => c.phase === phase && c.platform === "Kubernetes")) {
    await expect(page.getByRole("row", { name: `${p.namespace}/${p.name}` })).toBeVisible();
  }
});

test("recent warning events are listed", async ({ page, world }) => {
  need(world.overview.warnings, () => true, "a warning event");
  for (const e of world.overview.warnings) {
    const row = page.getByRole("row", { name: new RegExp(`${e.namespace}/${e.object}`) });
    await expect(row).toContainText(e.reason);
    await expect(row).toContainText(e.message);
  }
});

const warningRow = (page, w) => page.getByRole("row", { name: new RegExp(`${esc(`${w.namespace}/${w.object}`)}.*${esc(w.reason)}`) });

test("what is dismissed stays away, until it is shown again", async ({ page, world }) => {
  const w = need(world.overview.warnings, () => true, "a warning event");
  await page.route("**/api/overview", (route) => route.fulfill({ json: { ...world.overview, warnings: [w] } }));
  await page.reload();
  await warningRow(page, w).getByRole("button", { name: "Dismiss" }).click();
  await expect(warningRow(page, w)).toHaveCount(0);
  await expect(page.getByText("1 dismissed until it happens again")).toBeVisible();
  await page.reload();
  await expect(page.getByText("Nothing new.")).toBeVisible();
  await page.getByRole("button", { name: "Show it" }).click();
  await expect(warningRow(page, w)).toBeVisible();
});

test("what was dismissed comes back when it happens again", async ({ page, world }) => {
  const w = need(world.overview.warnings, () => true, "a warning event");
  let time = w.time;
  await page.route("**/api/overview", (route) => route.fulfill({ json: { ...world.overview, warnings: [{ ...w, time }] } }));
  await page.reload();
  await warningRow(page, w).getByRole("button", { name: "Dismiss" }).click();
  await page.reload();
  await expect(page.getByText("Nothing new.")).toBeVisible();
  time = new Date(Date.parse(w.time) + 1000).toISOString();
  await page.reload();
  await expect(warningRow(page, w)).toBeVisible();
});

test("the Overview leaves errors in the logs to alerts and to the page of each app", async ({ page, world }) => {
  need([world.config], (c) => c.appLogs, "a backend that keeps logs");
  await expect(page.getByRole("heading", { name: "Recent warnings" })).toBeVisible();
  await expect(page.getByRole("heading", { level: 2 })).toHaveText(["Cluster", "Recent warnings"]);
});
