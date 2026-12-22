import { test, expect, dialog, need, esc } from "./fixtures.js";
import { panelTarget } from "../src/lib/format.js";
import { appPageHref } from "../src/lib/catalog.js";

const DEFAULT_RANGE = "6h"; // the UI's default, not server data
const card = (page, title) => page.locator(".card.chart", { has: page.getByRole("heading", { name: title }) });

test.beforeEach(async ({ page }) => {
  await page.goto("/#load");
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

test("Details lists every series and links a namespace to its app", async ({ page, world }) => {
  let pick;
  for (const p of world.config.panels.filter((p) => panelTarget(p.id) === "namespace")) {
    const series = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
    const s = series.find((s) => world.apps.some((a) => a.namespace === s.label));
    if (s) { pick = { p, series, s }; break; }
  }
  if (!pick) throw new Error("e2e needs a namespace metrics series for a namespace with an app. Change the demo's metrics.");
  const { p, series, s } = pick;
  const app = world.apps.find((a) => a.namespace === s.label);
  await card(page, p.title).getByRole("button", { name: "Details" }).click();
  const d = dialog(page, p.title);
  await expect(d).toContainText(`last ${DEFAULT_RANGE} · ${series.length} namespaces`);
  const row = d.getByRole("row", { name: new RegExp(`^${s.label}\\b`) });
  await row.getByRole("button", { name: s.label }).click();
  await expect(row.getByRole("button", { name: s.label })).toHaveAttribute("aria-pressed", "true");
  await expect(d).toContainText(`Showing ${s.label}`);
  await row.getByRole("link", { name: `${app.name} →` }).click();
  await expect(page).toHaveURL(new RegExp(`${esc(appPageHref(world.apps, app))}$`));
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
  const p = need(world.config.panels, (p) => panelTarget(p.id) === "node", "a node panel");
  const [s] = await world.get(`/api/metrics/${p.id}?range=${DEFAULT_RANGE}`);
  await card(page, p.title).locator(".legend").getByRole("button", { name: new RegExp(`^${esc(s.label)}`) }).click();
  const d = dialog(page, p.title);
  await expect(d).toContainText(`Showing ${s.label}`);
  await d.getByRole("row", { name: new RegExp(`^${esc(s.label)}\\b`) }).getByRole("button", { name: s.label }).click();
  await expect(d.getByText(`Showing ${s.label}`)).toHaveCount(0);
  await d.getByRole("link", { name: "Node on Overview →" }).first().click();
  await expect(page.getByRole("heading", { level: 2, name: "Cluster" })).toBeVisible();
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
