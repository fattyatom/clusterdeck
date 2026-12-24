import { test, expect, need } from "./fixtures.js";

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
