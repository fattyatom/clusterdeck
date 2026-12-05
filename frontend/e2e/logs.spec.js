import { test, expect, dialog } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#apps/production/shop");
  const pod = page.getByRole("row", { name: /^web-7d9f-abcde/ });
  await pod.getByRole("button", { name: "Logs" }).click();
  await expect(dialog(page, "Logs")).toBeVisible();
  await expect(dialog(page, "Logs").locator(".log-line").first()).toBeVisible();
});

test("the viewer names the pod and container and shows lines", async ({ page }) => {
  const d = dialog(page, "Logs");
  await expect(d).toContainText("shop/web-7d9f-abcde · web");
  await expect(d.locator(".log-line").first()).toBeVisible();
});

test("a severity chip filters lines server-side and can be cleared", async ({ page }) => {
  const d = dialog(page, "Logs");
  const req = page.waitForRequest((r) => r.url().includes("/logs?") && r.url().includes("level=error"));
  await d.getByRole("group", { name: "Severity" }).getByRole("button", { name: /^Error/ }).click();
  await req;
  await expect(d.getByRole("group", { name: "Severity" }).getByRole("button", { name: /^Error/ })).toHaveAttribute("aria-pressed", "true");
  await expect(d.locator(".log-line:not(.lvl-error)")).toHaveCount(0);
  await d.getByRole("button", { name: "All severities" }).click();
  await expect(d.locator(".log-line.lvl-info").first()).toBeVisible();
});

test("search highlights matches and says when nothing matches", async ({ page }) => {
  const d = dialog(page, "Logs");
  await d.getByRole("searchbox").fill("upstream timeout");
  await expect(d.locator("mark", { hasText: "upstream timeout" }).first()).toBeVisible();
  await d.getByRole("searchbox").fill("zzz-never-logged");
  await expect(d.getByText("No lines match these filters.")).toBeVisible();
});

test("Close dismisses the viewer", async ({ page }) => {
  const d = dialog(page, "Logs");
  await d.locator("footer").getByRole("button", { name: "Close" }).click();
  await expect(d).toBeHidden();
});
