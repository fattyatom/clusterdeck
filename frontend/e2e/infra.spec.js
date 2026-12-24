import { test, expect, dialog, need, esc } from "./fixtures.js";

const DEFAULT_RANGE = "6h"; // the UI's default, not server data
const card = (page, title) => page.locator(".card.chart", { has: page.getByRole("heading", { name: title }) });

test.beforeEach(async ({ page }) => {
  await page.goto("/#infra");
});

test("every configured panel draws a chart", async ({ page, world }) => {
  need(world.config.panels, () => true, "a metrics panel");
  for (const p of world.config.panels) await expect(card(page, p.title).locator("svg path").first()).toBeVisible();
});

test("the range buttons refetch and show which range is on", async ({ page, world }) => {
  const group = page.getByRole("group", { name: "Time range" });
  await expect(group.getByRole("button", { name: DEFAULT_RANGE })).toHaveAttribute("aria-pressed", "true");
  const req = page.waitForRequest((r) => r.url().includes(`/api/metrics/${world.config.panels[0].id}?range=24h`));
  await group.getByRole("button", { name: "24h" }).click();
  await req;
  await expect(group.getByRole("button", { name: "24h" })).toHaveAttribute("aria-pressed", "true");
  await expect(group.getByRole("button", { name: DEFAULT_RANGE })).toHaveAttribute("aria-pressed", "false");
});

test("hovering a chart shows a readout of its series", async ({ page, world }) => {
  const p = world.config.panels[0];
  const series = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  const plot = card(page, p.title).locator(".plot");
  await plot.hover({ position: { x: 100, y: 20 } });
  await expect(plot.locator(".tip")).toContainText(series[0].label);
});

test("Details lists every series, and picking one draws it alone", async ({ page, world }) => {
  const p = need(world.config.panels, (p) => p.by === "namespace", "a graph by namespace");
  const series = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  const [s] = series;
  await card(page, p.title).getByRole("button", { name: "Details" }).click();
  const d = dialog(page, p.title);
  await expect(d).toContainText(`last ${DEFAULT_RANGE} · ${series.length} namespaces`);
  const button = d.getByRole("row", { name: new RegExp(`^${esc(s.label)}\\b`) }).getByRole("button", { name: s.label });
  await button.click();
  await expect(button).toHaveAttribute("aria-pressed", "true");
  await expect(d).toContainText(`Showing ${s.label}`);
  await expect(d.locator("svg path"), "alone, on a scale of its own").toHaveCount(1);
});

test("the keyboard steps through a chart and opens the series it is on", async ({ page, world }) => {
  const p = world.config.panels[0];
  const series = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  const plot = card(page, p.title).locator(".plot");
  await plot.focus();
  await page.keyboard.press("ArrowLeft");
  const tip = plot.locator(".tip");
  await expect(tip).toBeVisible();
  for (const s of series.slice(0, 6)) await expect(tip).toContainText(s.label);
  const at = await plot.locator(".cursor").getAttribute("style");
  await page.keyboard.press("ArrowLeft");
  await expect(plot.locator(".cursor")).not.toHaveAttribute("style", at);
  await page.keyboard.press("ArrowRight");
  await expect(plot.locator(".cursor")).toHaveAttribute("style", at);
  await page.keyboard.press("Enter");
  await expect(dialog(page, p.title)).toContainText("Showing ");
});

test("a legend entry opens its series, and picking it again clears it", async ({ page, world }) => {
  const p = need(world.config.panels, (p) => p.by === "node", "a node panel");
  const [s] = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  await card(page, p.title).locator(".legend").getByRole("button", { name: new RegExp(`^${esc(s.label)}`) }).click();
  const d = dialog(page, p.title);
  await expect(d).toContainText(`Showing ${s.label}`);
  await d.getByRole("row", { name: new RegExp(`^${esc(s.label)}\\b`) }).getByRole("button", { name: s.label }).click();
  await expect(d.getByText(`Showing ${s.label}`)).toHaveCount(0);
});

test("a card draws six series and counts the rest, and Details lists them all", async ({ page, world }) => {
  const p = world.config.panels[0];
  const [s] = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  const many = Array.from({ length: 9 }, (_, i) => ({ ...s, label: `series-${i}` }));
  await page.route(`**/api/metrics/${p.id}?**`, (route) => route.fulfill({ json: many }));
  await page.reload();
  await expect(card(page, p.title).locator("svg path")).toHaveCount(6);
  await expect(card(page, p.title)).toContainText("+3 more");
  await card(page, p.title).getByRole("button", { name: "Details" }).click();
  await expect(dialog(page, p.title).locator("tbody tr")).toHaveCount(9);
});

test("a slow answer for the old range does not replace the new one", async ({ page, world }) => {
  const p = world.config.panels[0];
  const [s] = await world.get(`/api/metrics/${p.id}?range=1h`);
  let release;
  const held = new Promise((resolve) => (release = resolve));
  await page.route(`**/api/metrics/${p.id}?**`, async (route) => {
    const old = route.request().url().includes("range=24h");
    if (old) await held;
    await route.fulfill({ json: [{ ...s, label: old ? "old-range" : "new-range" }] });
  });
  const group = page.getByRole("group", { name: "Time range" });
  await group.getByRole("button", { name: "24h" }).click();
  await group.getByRole("button", { name: "1h" }).click();
  await expect(card(page, p.title)).toContainText("new-range");
  const late = page.waitForResponse((r) => r.url().includes(`${p.id}?range=24h`));
  release();
  await (await late).finished();
  await expect(card(page, p.title)).toContainText("new-range");
  await expect(card(page, p.title)).not.toContainText("old-range");
});

test("a node opens the pods it runs", async ({ page, world }) => {
  const n = need(world.overview.nodes, (n) => n.podCount > 0 && n.podCount < world.containers.length, "a node with some of the pods");
  await page.locator(".card", { has: page.getByRole("heading", { level: 3, name: new RegExp(`^${n.name}\\b`) }) }).getByRole("link", { name: `${n.podCount} pods` }).click();
  await expect(page.getByRole("searchbox", { name: "Filter containers" })).toHaveValue(n.name);
  await expect(page.locator("main tbody tr")).toHaveCount(world.containers.filter((c) => c.node === n.name).length);
});

test("every node has a card with its roles, version and readiness", async ({ page, world }) => {
  need(world.overview.nodes, (n) => !n.ready, "an unready node");
  for (const n of world.overview.nodes) {
    const card = page.locator(".card", { has: page.getByRole("heading", { level: 3, name: new RegExp(`^${n.name}\\b`) }) });
    await expect(card).toContainText(`${n.roles.join(", ") || "worker"} · ${n.version} · ${n.podCount} pods`);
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

const FIGURE = { cpu: "cpuUsageMilli", memory: "memUsageBytes", restarts: "restarts" };

test("every graph's details open the containers behind a line, the heaviest first", async ({ page, world }) => {
  for (const p of world.config.panels) {
    const behind = (label) => world.containers.filter((c) => c.platform === "Kubernetes" && c[p.by] === label && c[FIGURE[p.column]] != null);
    const series = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
    const { label } = need(series, (s) => new Set(behind(s.label).map((c) => c[FIGURE[p.column]])).size > 1, `a line of ${p.id} with containers that differ`);
    const most = Math.max(...behind(label).map((c) => c[FIGURE[p.column]]));
    await page.goto("/#infra");
    await card(page, p.title).getByRole("button", { name: "Details" }).click();
    await dialog(page, p.title).getByRole("row", { name: new RegExp(`^${esc(label)}\\b`) }).getByRole("link", { name: "Containers →" }).click();
    const rows = page.locator("main tbody tr");
    await expect(rows).toHaveCount(world.containers.filter((c) => c.platform === "Kubernetes" && c[p.by] === label).length);
    const first = await rows.first().locator(".pod-name").getAttribute("title");
    expect(behind(label).filter((c) => c[FIGURE[p.column]] === most).map((c) => `${c.namespace}/${c.name}`), p.id).toContain(first);
  }
});

test("the old address of the graphs still opens them, with its range", async ({ page }) => {
  await page.goto("/#load?range=24h");
  await expect(page.getByRole("link", { name: "Infra", exact: true })).toHaveAttribute("aria-current", "page");
  await expect(page.getByRole("group", { name: "Time range" }).getByRole("button", { name: "24h" })).toHaveAttribute("aria-pressed", "true");
});

const machines = (page) => page.getByRole("table").filter({ has: page.getByRole("button", { name: "Runs on" }) });

test("every machine shows what it is, where it runs, its state and its usage", async ({ page, world }) => {
  const list = await world.get("/api/machines");
  need(list, (m) => m.kind === "VM" && m.started, "a running VM");
  need(list, (m) => m.status.text === "stopped", "a stopped VM");
  await expect(machines(page).locator("tbody tr")).toHaveCount(list.length);
  for (const m of list) {
    const row = machines(page).getByRole("row", { name: new RegExp(`^${esc(m.name)} `) });
    await expect(row).toContainText(m.kind);
    await expect(row).toContainText(m.on ?? "–");
    await expect(row).toContainText(m.status.text);
    await expect(row.getByRole("meter")).toHaveCount([m.cpuTotalMilli, m.memTotalBytes, m.diskTotalBytes].filter((n) => n != null).length);
  }
});

test("machines are sorted by how full their disk is, unknown last", async ({ page, world }) => {
  const list = await world.get("/api/machines");
  const m = need(list, (m) => m.diskTotalBytes, "a machine that reports its disk");
  need(list, (m) => !m.diskTotalBytes, "a machine that does not");
  await machines(page).getByRole("button", { name: "Disk" }).click();
  await expect(machines(page).locator("tbody tr").first()).toContainText(m.name);
  await expect(page).toHaveURL(/sort-machines=disk/);
});

test("the Docker host opens its containers", async ({ page }) => {
  await page.getByRole("link", { name: "Docker host" }).click();
  await expect(page).toHaveURL(/#containers\?platform=Docker$/);
});

test("dragging over a graph zooms every graph to that time, and back", async ({ page, world }) => {
  const p = world.config.panels[0];
  const plot = card(page, p.title).locator(".plot");
  await expect(machines(page)).toBeVisible();
  await plot.scrollIntoViewIfNeeded();
  const asked = [];
  page.on("request", (r) => r.url().includes("/api/metrics/") && asked.push(new URL(r.url())));
  const box = await plot.boundingBox();
  await page.mouse.move(box.x + box.width * 0.25, box.y + 50);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width * 0.75, box.y + 50, { steps: 4 });
  await expect(plot.locator(".selection")).toBeVisible();
  await page.mouse.up();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  await expect(page).toHaveURL(/from=\d+&to=\d+/);
  await expect.poll(() => asked.length).toBe(world.config.panels.length);
  for (const url of asked) {
    const hours = (url.searchParams.get("to") - url.searchParams.get("from")) / 3_600_000;
    expect(hours, "half of six hours").toBeGreaterThan(2.9);
    expect(hours).toBeLessThan(3.1);
  }
  await expect(page.getByRole("group", { name: "Time range" }).locator("[aria-pressed=true]")).toHaveCount(0);
  await page.getByRole("button", { name: "Reset zoom" }).click();
  await expect(page).toHaveURL(/#infra$/);
  await expect(page.getByRole("button", { name: "Reset zoom" })).toHaveCount(0);
});

test("a range button ends the zoom", async ({ page }) => {
  await page.goto("/#infra?from=1000&to=3601000");
  await page.getByRole("button", { name: "24h" }).click();
  await expect(page).toHaveURL(/#infra\?range=24h$/);
});

test("a graph's scale fits the lines it draws", async ({ page, world }) => {
  const p = need(world.config.panels, (p) => p.unit === "count", "a graph of counts");
  const line = (label, ...v) => ({ label, points: v.map((v, i) => ({ t: 1_000_000 + i * 60_000, v })) });
  const small = Array.from({ length: 6 }, (_, i) => line(`small-${i}`, 100, 110));
  await page.route(`**/api/metrics/${p.id}?**`, (route) => route.fulfill({ json: [...small, line("hidden", 9000, 9000)] }));
  await page.reload();
  await expect(card(page, p.title)).toContainText("100 to 110");
});
