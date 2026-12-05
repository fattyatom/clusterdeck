import { test, expect, answer, dialog } from "./fixtures.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#apps");
  await expect(page.getByRole("heading", { level: 2, name: "Apps (3)" })).toBeVisible();
});

test("every app gets a card with its health and workloads", async ({ page }) => {
  for (const name of ["blog", "photos", "shop"]) {
    await expect(page.getByRole("link", { name: new RegExp(`^${name} ${name}$`) })).toBeVisible();
  }
  await expect(page.getByText("deployment/server")).toBeVisible();
  await expect(page.getByText("14 container restarts")).toBeVisible();
});

test("the filter narrows the list and says when nothing matches", async ({ page }) => {
  const filter = page.getByRole("searchbox", { name: "Filter apps" });
  await filter.fill("photo");
  await expect(page.getByRole("heading", { level: 2, name: "Apps (1 of 3)" })).toBeVisible();
  await expect(page.getByText("deployment/web")).toBeHidden();
  await filter.fill("no-such-app");
  await expect(page.getByText("No apps match “no-such-app”.")).toBeVisible();
});

test("Rollouts → opens the app detail", async ({ page }) => {
  const card = page.locator(".card", { has: page.getByRole("link", { name: /^shop shop$/ }) });
  await card.getByRole("link", { name: "Rollouts →" }).click();
  await expect(page).toHaveURL(/#apps\/shop\/shop$/);
  await expect(page.getByText("deployment/web")).toBeVisible();
});

test("a cancelled rolling restart sends nothing", async ({ page }) => {
  let posted = false;
  page.on("request", (r) => r.method() === "POST" && (posted = true));
  const workload = page.locator(".workload", { hasText: "deployment/worker" });
  await workload.getByRole("button", { name: "Rolling restart" }).click();
  await answer(page, { title: "Rolling restart", text: "Restart Deployment shop/worker?", button: "Cancel" });
  expect(posted).toBe(false);
});

test("a confirmed rolling restart reports the result", async ({ page }) => {
  const workload = page.locator(".workload", { hasText: "deployment/worker" });
  await workload.getByRole("button", { name: "Rolling restart" }).click();
  const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/workloads/shop/deployment/worker/restart"));
  await answer(page, { title: "Rolling restart", button: "Restart" });
  await req;
  await expect(dialog(page, "Restart")).toBeVisible();
  await dialog(page, "Restart").getByRole("button", { name: "Close", exact: true }).last().click();
  await expect(dialog(page, "Restart")).toBeHidden();
});
