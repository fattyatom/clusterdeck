import { test, expect, answer, dialog } from "./fixtures.js";

const sidebar = (page) => page.getByRole("complementary", { name: "Applications" });

test.describe("environment overview", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/#apps");
  });

  test("opens on the first environment with its app tiles", async ({ page }) => {
    const envs = sidebar(page).getByRole("navigation", { name: "Environment" });
    await expect(envs.getByRole("link", { name: /^Testing/ })).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("heading", { level: 2, name: "Testing 1 app" })).toBeVisible();
    await expect(page.getByRole("link", { name: /^shop healthy shop-testing/ })).toBeVisible();
  });

  test("switching environment shows its apps and flags unhealthy ones", async ({ page }) => {
    await sidebar(page).getByRole("link", { name: /^Platform/ }).click();
    await expect(page).toHaveURL(/#apps\/platform$/);
    await expect(page.getByRole("heading", { level: 2, name: "Platform 2 apps" })).toBeVisible();
    await expect(page.getByRole("link", { name: /^photos unhealthy/ })).toContainText("backups failed");
    await expect(page.getByRole("link", { name: /^blog healthy/ })).toContainText("no backups");
  });

  test("the sidebar filter narrows the list and says when nothing matches", async ({ page }) => {
    await page.goto("/#apps/platform");
    const side = sidebar(page);
    await side.getByRole("searchbox", { name: "Filter apps" }).fill("pho");
    await expect(side.getByRole("link", { name: /^photos/ })).toBeVisible();
    await expect(side.getByRole("link", { name: /^blog/ })).toBeHidden();
    await side.getByRole("searchbox", { name: "Filter apps" }).fill("no-such-app");
    await expect(side.getByText("No apps match “no-such-app”.")).toBeVisible();
  });

  test("the chosen environment is remembered", async ({ page }) => {
    await sidebar(page).getByRole("link", { name: /^Production/ }).click();
    await expect(page.getByRole("heading", { level: 2, name: /^Production/ })).toBeVisible();
    await page.goto("/#overview");
    await page.goto("/#apps");
    await expect(page.getByRole("heading", { level: 2, name: /^Production/ })).toBeVisible();
  });

  test("an unknown app says so and links back", async ({ page }) => {
    await page.goto("/#apps/testing/ghost");
    await expect(page.getByText("No app “ghost” in testing.")).toBeVisible();
    await page.getByRole("link", { name: "Show all" }).click();
    await expect(page).toHaveURL(/#apps\/testing$/);
  });
});

test.describe("app page", () => {
  test("a tile opens the app with its deployment, containers and backups", async ({ page }) => {
    await page.goto("/#apps/testing");
    await page.getByRole("link", { name: /^shop healthy/ }).click();
    await expect(page).toHaveURL(/#apps\/testing\/shop$/);
    await expect(page.getByRole("heading", { level: 2, name: "shop" })).toBeVisible();
    await expect(page.getByRole("row", { name: /^shop-testing (OutOfSync|Synced) / })).toBeVisible();
    await expect(page.getByText("deployment/web")).toBeVisible();
    await expect(page.getByRole("heading", { level: 3, name: "Backups" })).toBeVisible();
  });

  test("the twin link jumps to the same app in the other environment", async ({ page }) => {
    await page.goto("/#apps/testing/shop");
    await page.getByRole("link", { name: "Production →" }).click();
    await expect(page).toHaveURL(/#apps\/production\/shop$/);
    await expect(page.getByRole("row", { name: /^shop Synced Healthy/ })).toBeVisible();
  });

  test("Rollouts link opens the rollout history", async ({ page }) => {
    await page.goto("/#apps/testing/shop");
    await page.getByRole("link", { name: "Rollouts: shop →" }).click();
    await expect(page).toHaveURL(/#rollouts\/shop-testing\/shop$/);
    await expect(page.getByText("deployment/web")).toBeVisible();
  });

  test("an app outside the action namespaces is read-only", async ({ page }) => {
    await page.goto("/#apps/production/shop");
    await expect(page.getByText("Actions are not enabled in shop, so this page is read-only here.")).toBeVisible();
    await expect(page.getByRole("button", { name: "Logs" }).first()).toBeVisible();
    for (const name of ["Deploy (sync)", "Restart all", "Rolling restart", "Restart", "Run now", "Restore…"]) {
      await expect(page.getByRole("button", { name, exact: true })).toHaveCount(0);
    }
  });
});

test.describe("app actions", () => {
  test.beforeEach(async ({ page }) => {
    await page.goto("/#apps/testing/shop");
    await expect(page.getByRole("heading", { level: 2, name: "shop" })).toBeVisible();
  });

  test("Deploy asks, then requests an Argo CD sync", async ({ page }) => {
    await page.getByRole("button", { name: "Deploy (sync)" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/argo/argocd/shop-testing/sync"));
    await answer(page, { title: "Deploy", text: "Sync Argo CD application shop-testing", button: "Sync now" });
    await req;
    await expect(dialog(page, "Deploy")).toContainText("sync of shop-testing to main requested");
  });

  test("a cancelled rolling restart sends nothing", async ({ page }) => {
    let posted = false;
    page.on("request", (r) => r.method() === "POST" && (posted = true));
    const wl = page.locator(".wl", { hasText: "deployment/worker" });
    await wl.getByRole("button", { name: "Rolling restart" }).click();
    await answer(page, { title: "Rolling restart", text: "Restart deployment/worker in shop-testing?", button: "Cancel" });
    expect(posted).toBe(false);
  });

  test("a confirmed rolling restart reports the result", async ({ page }) => {
    const wl = page.locator(".wl", { hasText: "deployment/worker" });
    await wl.getByRole("button", { name: "Rolling restart" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/workloads/shop-testing/deployment/worker/restart"));
    await answer(page, { title: "Rolling restart", button: "Restart" });
    await req;
    await expect(dialog(page, "Rolling restart")).toBeVisible();
  });

  test("Restart all restarts every workload and reports each", async ({ page }) => {
    await page.getByRole("button", { name: "Restart all" }).click();
    const web = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/workloads/shop-testing/deployment/web/restart"));
    const worker = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/workloads/shop-testing/deployment/worker/restart"));
    await answer(page, { title: "Restart app", text: "deployment/web, deployment/worker", button: "Restart all" });
    await Promise.all([web, worker]);
    await expect(page.locator("dialog[open]")).toContainText("deployment/worker");
  });

  test("restarting a pod deletes it and its replacement appears", async ({ page }) => {
    const row = page.locator(".wl", { hasText: "deployment/web" }).getByRole("row").nth(1);
    const pod = (await row.getByRole("cell").first().textContent()).trim();
    await row.getByRole("button", { name: "Restart", exact: true }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith(`/api/pods/shop-testing/${pod}/restart`));
    await answer(page, { title: "Restart pod", text: `Delete pod shop-testing/${pod}?`, button: "Restart pod" });
    await req;
    await dialog(page, "Restart pod").locator("footer").getByRole("button", { name: "Close" }).click();
    const web = page.locator(".wl", { hasText: "deployment/web" });
    await expect(web.getByRole("cell", { name: pod, exact: true })).toHaveCount(0);
    await expect(web.getByRole("row")).toHaveCount(2); // header + the replacement
  });

  test("Run now on a backup asks, then starts the job", async ({ page }) => {
    await page.getByRole("row", { name: /^db-backup/ }).getByRole("button", { name: "Run now" }).click();
    const req = page.waitForRequest((r) => r.method() === "POST" && r.url().endsWith("/api/cronjobs/shop-testing/db-backup/run"));
    await answer(page, { title: "Run backup now", text: "Run shop-testing/db-backup now?", button: "Run now" });
    await req;
    await expect(dialog(page, "Run now")).toContainText("db-backup");
  });
});
