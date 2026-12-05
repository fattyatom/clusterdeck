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
