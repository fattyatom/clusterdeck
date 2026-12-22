import { test, expect, need } from "./fixtures.js";
import { serviceText } from "../src/lib/docker.js";

const row = (page, name) => page.getByRole("row", { name, exact: true });

test("every Docker app shows its health, commit and services", async ({ page, world }) => {
  const { apps } = await world.docker();
  for (const h of ["healthy", "progressing", "degraded"]) need(apps, (a) => a.health === h, `a ${h} Docker app`);
  await page.goto("/#docker");
  for (const a of apps) {
    const r = row(page, a.stack);
    await expect(r).toContainText(a.app);
    await expect(r).toContainText(a.env);
    await expect(r).toContainText(a.revision.slice(0, 7));
    await expect(r.getByText(a.health, { exact: true }).first()).toBeVisible();
    for (const s of a.services) await expect(r).toContainText(`${s.name} ${serviceText(s)}`);
  }
});

test("an app that runs fine but failed to deploy says so", async ({ page, world }) => {
  const { apps } = await world.docker();
  const a = need(apps, (a) => a.failedRun && a.health === "healthy", "a healthy Docker app whose last deployment failed");
  const fine = need(apps, (a) => !a.failedRun, "a Docker app whose last deployment worked");
  await page.goto("/#docker");
  await expect(row(page, a.stack)).toContainText("Last deployment failed");
  await expect(row(page, a.stack)).toContainText(a.failedRun.reason);
  await expect(row(page, fine.stack)).not.toContainText("Last deployment failed");
});

test("scheduled jobs show their result and what stops them", async ({ page, world }) => {
  const { jobs } = await world.docker();
  const failed = need(jobs, (j) => j.result === "failed" && j.exitCode, "a failed Docker job");
  const off = need(jobs, (j) => !j.enabled, "a Docker job that is off");
  const bad = need(jobs, (j) => j.scheduleError, "a Docker job with a rejected schedule");
  await page.goto("/#docker");
  await expect(row(page, `${failed.stack}/${failed.name}`)).toContainText(`failed (exit ${failed.exitCode})`);
  await expect(row(page, `${off.stack}/${off.name}`)).toContainText("(off)");
  await expect(row(page, `${bad.stack}/${bad.name}`)).toContainText(bad.scheduleError);
});

test("runs show the newest pass and why one failed", async ({ page, world }) => {
  const { runs } = await world.docker();
  const failed = need(runs, (r) => r.failedStacks.length, "a failed doco-cd run");
  await page.goto("/#docker");
  await expect(row(page, runs[0].id)).toContainText(runs[0].status);
  await expect(row(page, failed.id)).toContainText(failed.failedStacks[0]);
  await expect(row(page, failed.id)).toContainText(failed.reason);
});

test("a run that stopped because doco-cd was updating itself is not a failure", async ({ page, world }) => {
  const { runs } = await world.docker();
  const update = need(runs, (r) => r.reason === "doco-cd was updating itself", "a doco-cd run stopped by its self-update");
  await page.goto("/#docker");
  await expect(row(page, update.id)).toContainText("doco-cd was updating itself");
  await expect(row(page, update.id)).toContainText("skipped");
  await expect(row(page, update.id)).not.toContainText("failed");
});

test("a section doco-cd refuses is a notice, not an empty list", async ({ page, world }) => {
  const full = await world.docker();
  const notice = "Apps: the doco-cd API key lacks a permission";
  await page.route("**/api/docker", (route) => route.fulfill({ json: { ...full, apps: null, notices: [notice] } }));
  await page.goto("/#docker");
  await expect(page.locator(".callout.warn")).toHaveText(notice);
  await expect(row(page, full.runs[0].id)).toBeVisible();
  await expect(page.getByText("doco-cd manages no apps")).toHaveCount(0);
});

test("a doco-cd without apps says so", async ({ page }) => {
  await page.route("**/api/docker", (route) => route.fulfill({ json: { apps: [], runs: [], jobs: [], notices: [] } }));
  await page.goto("/#docker");
  await expect(page.getByText("doco-cd manages no apps")).toBeVisible();
});

test("without doco-cd there is no Docker tab, and its address explains why", async ({ page, world }) => {
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, docker: false } }));
  let asked = false;
  await page.route("**/api/docker", (route) => {
    asked = true;
    return route.abort();
  });
  await page.goto("/#docker");
  await expect(page.getByText("DOCO_CD_URL and DOCO_CD_API_KEY")).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Backups" })).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Sections" }).getByRole("link", { name: "Docker" })).toHaveCount(0);
  expect(asked).toBe(false);
});
