import { test, expect, dialog } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#load");
});

test("every configured panel draws a chart", async ({ page }) => {
  for (const title of ["CPU by node", "Memory by node", "CPU by namespace", "Memory by namespace", "Container restarts by namespace"]) {
    const card = page.locator(".card.chart", { has: page.getByRole("heading", { name: title }) });
    await expect(card.locator("svg path").first()).toBeVisible();
  }
});

test("the range buttons refetch and show which range is on", async ({ page }) => {
  const group = page.getByRole("group", { name: "Time range" });
  await expect(group.getByRole("button", { name: "6h" })).toHaveAttribute("aria-pressed", "true");
  const req = page.waitForRequest((r) => r.url().includes("/api/metrics/node_cpu?range=24h"));
  await group.getByRole("button", { name: "24h" }).click();
  await req;
  await expect(group.getByRole("button", { name: "24h" })).toHaveAttribute("aria-pressed", "true");
  await expect(group.getByRole("button", { name: "6h" })).toHaveAttribute("aria-pressed", "false");
});

test("hovering a chart shows a readout", async ({ page }) => {
  const plot = page.locator(".card.chart", { has: page.getByRole("heading", { name: "CPU by node" }) }).locator(".plot");
  await plot.hover({ position: { x: 100, y: 20 } });
  await expect(plot.locator(".tip")).toContainText("server-1");
});

test("Details opens a table per series and links namespaces to their apps", async ({ page }) => {
  const card = page.locator(".card.chart", { has: page.getByRole("heading", { name: "CPU by namespace" }) });
  await card.getByRole("button", { name: "Details" }).click();
  const d = dialog(page, "CPU by namespace");
  await expect(d).toContainText("last 6h · 4 namespaces");
  const shop = d.getByRole("row", { name: /shop/ });
  await shop.getByRole("button", { name: /shop/ }).click();
  await expect(shop.getByRole("button", { name: /shop/ })).toHaveAttribute("aria-pressed", "true");
  await expect(d).toContainText("Showing shop");
  await shop.getByRole("link", { name: "shop →" }).click();
  await expect(page).toHaveURL(/#apps\/production\/shop$/);
});
