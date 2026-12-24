import { test, expect, need } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#overview");
});

test("KPIs count ready nodes, pods by phase and namespaces", async ({ page, world }) => {
  const { nodes, podPhases, namespaces } = world.overview;
  const ready = nodes.filter((n) => n.ready).length;
  await expect(page.getByRole("button", { name: `${ready}/${nodes.length} nodes ready` })).toBeVisible();
  for (const phase of ["Running", "Pending", "Failed"]) {
    await expect(page.getByRole("button", { name: `${podPhases[phase] || 0} pods ${phase.toLowerCase()}` })).toBeVisible();
  }
  await expect(page.locator(".kpi", { hasText: "namespaces" })).toContainText(String(namespaces));
});

test("clicking a pod KPI lists exactly those pods, and Clear hides them", async ({ page, world }) => {
  const phase = need(["Running", "Pending", "Failed"], (p) => world.overview.podPhases[p] > 0, "a pod in some phase");
  const pods = world.overview.pods.filter((p) => p.phase === phase);
  await page.getByRole("button", { name: `pods ${phase.toLowerCase()}` }).click();
  const heading = page.getByRole("heading", { name: `${phase} pods (${pods.length})` });
  await expect(heading).toBeVisible();
  for (const p of pods) await expect(page.getByRole("cell", { name: `${p.namespace}/${p.name}`, exact: true })).toBeVisible();
  await heading.getByRole("button", { name: "Clear" }).click();
  await expect(heading).toBeHidden();
});

test("a KPI with no pods says so", async ({ page, world }) => {
  const phase = need(["Pending", "Failed", "Running"], (p) => !world.overview.podPhases[p], "a pod phase with no pods");
  await page.getByRole("button", { name: `pods ${phase.toLowerCase()}` }).click();
  await expect(page.getByText(`No ${phase.toLowerCase()} pods.`)).toBeVisible();
});

test("every node has a card with its roles, version and readiness", async ({ page, world }) => {
  need(world.overview.nodes, (n) => !n.ready, "an unready node");
  for (const n of world.overview.nodes) {
    const card = page.locator(".card", { has: page.getByRole("heading", { level: 3, name: new RegExp(`^${n.name}\\b`) }) });
    await expect(card).toContainText(`${n.roles.join(", ") || "worker"} · ${n.version} · ${n.podCount} pods`);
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

test("a node's cordon, pressure and usage are shown", async ({ page, world }) => {
  const [n] = world.overview.nodes;
  const node = (name, x) => ({ ...n, name, ready: true, status: { text: "Ready", tone: "good" }, pressure: [], cpuAllocatableMilli: 1000, memAllocatableBytes: 1000, cpuUsageMilli: 100, memUsageBytes: 100, ...x });
  const nodes = [node("node-calm", {}), node("node-cordoned", { status: { text: "cordoned", tone: "warn" }, pressure: ["DiskPressure"] }), node("node-full", { cpuUsageMilli: 950, memUsageBytes: 800 })];
  await page.route("**/api/overview", (route) => route.fulfill({ json: { ...world.overview, nodes } }));
  await page.reload();
  const card = (name) => page.locator(".card", { has: page.getByRole("heading", { level: 3, name: new RegExp(`^${name}`) }) });
  await expect(card("node-calm").locator("h3")).toContainText("Ready");
  await expect(card("node-cordoned").locator("h3")).toContainText("cordoned");
  await expect(card("node-cordoned")).toContainText("DiskPressure");
  await expect(card("node-full").getByRole("meter").first()).toHaveAttribute("aria-valuenow", "95");
  await expect(card("node-full").locator(".crit")).toHaveCount(1);
  await expect(card("node-full").locator(".hot")).toHaveCount(1);
  await expect(card("node-calm").locator(".crit, .hot")).toHaveCount(0);
});
