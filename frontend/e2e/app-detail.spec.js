import { test, expect, answer, dialog } from "./fixtures.js";

test("an Argo CD app shows its pipeline, revisions and syncs", async ({ page }) => {
  await page.goto("/#rollouts/shop/shop");
  const web = page.locator("section.rollout", { hasText: "deployment/web" });
  await expect(web.getByRole("list", { name: "Rollout stages" }).getByRole("listitem")).toHaveText([/Synced/, /Rolled out/, /Available/, /Healthy/]);
  await expect(web).toContainText("Argo CD shop · auto-sync");
  await expect(web.getByRole("row", { name: /ghcr\.io\/example\/web:1\.4\.2/ })).toContainText("current");
  await expect(web.getByRole("heading", { name: "Argo CD syncs" })).toBeVisible();
});

test("a non-Argo app rolls back to a chosen revision after confirming", async ({ page }) => {
  await page.goto("/#rollouts/blog/blog");
  const api = page.locator("section.rollout", { hasText: "deployment/api" });
  await expect(api).toContainText("Not managed by Argo CD");
  await expect(api).toContainText(/Auto-rolled back/);
  await api.getByRole("row", { name: /api:1\.0\.0-rc1/ }).getByRole("button", { name: "Roll back here" }).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/deployments/blog/api/rollback"));
  await answer(page, { title: "Roll back", text: "Roll back blog/api from revision 8 to revision 7?", button: "Roll back" });
  expect((await req).postDataJSON()).toEqual({ revision: 7 });
  await expect(dialog(page, "Rollback")).toBeVisible();
});

test("a self-healing Argo app opens a rollback pull request instead", async ({ page }) => {
  await page.goto("/#rollouts/photos/photos");
  const server = page.locator("section.rollout", { hasText: "deployment/server" });
  await expect(server).toContainText("self-heal");
  await expect(server.getByRole("button", { name: "Roll back here" })).toHaveCount(0);
  await server.getByRole("button", { name: "Open rollback PR to 8d0e4b2" }).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/argo/argocd/photos/rollback-pr"));
  await answer(page, { title: "Open rollback PR", text: "apps/photos/production", button: "Open PR" });
  expect((await req).postDataJSON()).toEqual({ revision: "8d0e4b2aa1c3" });
  const done = dialog(page, "Rollback pull request");
  await expect(done.getByRole("link", { name: /github\.com\/example\/infra\/pull\/\d+/ })).toHaveAttribute("target", "_blank");
});

test("an app without Deployments says there is no history", async ({ page }) => {
  await page.goto("/#rollouts/nowhere/ghost");
  await expect(page.getByText("This app has no Deployments")).toBeVisible();
});

test("a deployment outside the action namespaces cannot be rolled back", async ({ page }) => {
  await page.goto("/#rollouts/shop/shop");
  const web = page.locator("section.rollout", { hasText: "deployment/web" });
  await expect(web).toContainText("Actions are not enabled in namespace shop, so rollback is read-only here.");
  await expect(web.getByRole("button", { name: "Roll back to previous" })).toBeDisabled();
  for (const b of await web.getByRole("button", { name: "Roll back here" }).all()) await expect(b).toBeDisabled();
});
