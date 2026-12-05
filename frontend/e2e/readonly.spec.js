// Runs against a second demo server with actions off (playwright.config.js
// project "readonly"). Nothing that changes the cluster may be offered.
import { test, expect } from "./fixtures.js";

test("the header says read-only", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator("header .who")).toHaveText("demo@example.com · read-only");
});

test("app pages offer logs but no deploy or restart, even in action namespaces", async ({ page }) => {
  for (const hash of ["#apps/testing/shop", "#apps/platform/photos"]) {
    await page.goto(`/${hash}`);
    await expect(page.getByText("Actions are off for this clusterdeck install or user, so this page is read-only.")).toBeVisible();
    await expect(page.getByRole("button", { name: "Logs" }).first()).toBeVisible();
    for (const name of ["Deploy (sync)", "Restart all", "Rolling restart", "Restart", "Run now", "Restore…"]) {
      await expect(page.getByRole("button", { name, exact: true })).toHaveCount(0);
    }
  }
});

test("rollout history offers no rollback", async ({ page }) => {
  for (const hash of ["#rollouts/blog/blog", "#rollouts/photos/photos"]) {
    await page.goto(`/${hash}`);
    await expect(page.getByText("Actions are off, so rollback is read-only here.").first()).toBeVisible();
    await expect(page.getByRole("button", { name: /Roll back|rollback PR/i })).toHaveCount(0);
  }
});

test("Backups offers neither Run now nor Restore", async ({ page }) => {
  await page.goto("/#backups");
  await expect(page.getByRole("row", { name: /shop\/db-backup/ })).toBeVisible();
  await expect(page.getByRole("button", { name: "Run now" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Restore…" })).toHaveCount(0);
});

test("the API refuses every action even if a client tries", async ({ request }) => {
  for (const path of [
    "/api/cronjobs/shop-testing/db-backup/run",
    "/api/argo/argocd/shop-testing/sync",
    "/api/workloads/shop-testing/deployment/web/restart",
    "/api/pods/shop-testing/web-8a1c-qwert/restart",
    "/api/deployments/blog/api/rollback",
  ]) {
    const res = await request.post(path, { headers: { "X-Requested-With": "clusterdeck" }, data: {} });
    expect(res.status(), path).toBe(403);
  }
});
