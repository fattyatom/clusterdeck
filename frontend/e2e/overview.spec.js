import { test, expect, need, esc } from "./fixtures.js";
import { logsHref } from "../src/lib/format.js";

test.beforeEach(async ({ page }) => {
  await page.goto("/#overview");
});

test("KPIs count ready nodes, pods by phase and namespaces", async ({ page, world }) => {
  const { nodes, podPhases, namespaces } = world.overview;
  const ready = nodes.filter((n) => n.ready).length;
  await expect(page.getByRole("link", { name: `${ready}/${nodes.length} nodes ready` })).toHaveAttribute("href", "#infra");
  for (const phase of ["Running", "Pending", "Failed"]) {
    await expect(page.getByRole("link", { name: `${podPhases[phase] || 0} pods ${phase.toLowerCase()}` })).toBeVisible();
  }
  await expect(page.locator(".kpi", { hasText: "namespaces" })).toContainText(String(namespaces));
});

test("a pod KPI opens exactly the pods it counted", async ({ page, world }) => {
  const { podPhases } = world.overview;
  const phase = need(["Running", "Pending", "Failed"], (p) => podPhases[p] > 0, "a pod in some phase");
  await page.getByRole("link", { name: `pods ${phase.toLowerCase()}` }).click();
  await expect(page.getByRole("heading", { level: 2, name: `Containers (${podPhases[phase]})` })).toBeVisible();
  for (const p of world.containers.filter((c) => c.phase === phase && c.platform === "Kubernetes")) {
    await expect(page.getByRole("row", { name: `${p.namespace}/${p.name}` })).toBeVisible();
  }
});

test("recent warning events are listed", async ({ page, world }) => {
  need(world.overview.warnings, () => true, "a warning event");
  for (const e of world.overview.warnings) {
    const row = page.getByRole("row", { name: new RegExp(`${e.namespace}/${e.object}`) });
    await expect(row).toContainText(e.reason);
    await expect(row).toContainText(e.message);
  }
});

const errorRow = (page, e) => page.getByRole("row", { name: new RegExp(`^${esc(e.name)}.* ${e.env} `) });
const counted = async (world) => {
  const { errors } = await world.get("/api/errors");
  need(errors, (e) => e.hour > 0, "an app with an error in the past hour");
  need(errors, (e) => !e.hour, "an app whose errors are older");
  return errors;
};

test("errors of the past hour, day and week are counted by app, and open in its logs", async ({ page, world }) => {
  const errors = await counted(world);
  for (const e of errors) {
    const cells = errorRow(page, e).getByRole("cell");
    for (const [i, n] of [e.hour, e.day, e.week].entries()) await expect(cells.nth(i + 2)).toHaveText(String(n));
  }
  const e = errors.find((e) => e.hour > 0 && e.owner);
  await errorRow(page, e).getByRole("link", { name: String(e.day), exact: true }).click();
  await expect(page).toHaveURL(new RegExp(`${esc(logsHref(e.owner.env, e.owner.group, { level: "error", range: "24h" }))}$`));
  await expect(page.locator(".log-line.lvl-error").first()).toBeVisible();
});

test("what is dismissed stays away, until it is shown again", async ({ page, world }) => {
  const [e] = await counted(world);
  await page.route("**/api/errors", (route) => route.fulfill({ json: { errors: [e], notices: [] } }));
  await page.reload();
  const w = need(world.overview.warnings, () => true, "a warning event");
  const warning = page.getByRole("row", { name: new RegExp(`${esc(`${w.namespace}/${w.object}`)}.*${esc(w.reason)}`) });
  for (const row of [errorRow(page, e), warning]) {
    await row.getByRole("button", { name: "Dismiss" }).click();
    await expect(row).toHaveCount(0);
  }
  await expect(page.getByText("1 dismissed until it happens again")).toHaveCount(2);
  await page.reload();
  await expect(page.getByText("Nothing new.")).toBeVisible();
  await expect(errorRow(page, e)).toHaveCount(0);
  await page.getByRole("button", { name: "Show it" }).first().click();
  await expect(errorRow(page, e)).toBeVisible();
  await expect(warning).toHaveCount(0);
});

test("what was dismissed comes back when it happens again", async ({ page, world }) => {
  const [e] = await counted(world);
  let last = e.last;
  await page.route("**/api/errors", (route) => route.fulfill({ json: { errors: [{ ...e, last }], notices: [] } }));
  await page.reload();
  await errorRow(page, e).getByRole("button", { name: "Dismiss" }).click();
  await page.reload();
  await expect(page.getByText("Nothing new.")).toBeVisible();
  last = new Date(Date.parse(e.last) + 1000).toISOString();
  await page.reload();
  await expect(errorRow(page, e)).toBeVisible();
});

test("errors that cannot be counted say why, and the rest of the page stands", async ({ page, world, allowApiErrors }) => {
  allowApiErrors();
  await page.route("**/api/errors", (route) => route.fulfill({ status: 502, json: { error: "count-away-e2e" } }));
  await page.reload();
  await expect(page.getByText("count-away-e2e")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Recent warnings" })).toBeVisible();
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, appLogs: false } }));
  await page.reload();
  await expect(page.getByRole("heading", { name: "Recent warnings" })).toBeVisible();
  await expect(page.getByRole("heading", { name: "Errors in the logs" })).toHaveCount(0);
});

test("no error in a week says so", async ({ page }) => {
  await page.route("**/api/errors", (route) => route.fulfill({ json: { errors: [], notices: [] } }));
  await page.reload();
  await expect(page.getByText("No errors were found in the past week.")).toBeVisible();
});

test("errors of what is no app are counted too, without a link", async ({ page, world }) => {
  const e = need(await counted(world), (e) => !e.owner, "errors that belong to no app");
  await expect(errorRow(page, e)).toContainText("not an app here");
  await expect(errorRow(page, e).getByRole("cell").nth(4)).toHaveText(String(e.week));
  await expect(errorRow(page, e).getByRole("link")).toHaveCount(0);
});

test("errors that may be missing are said above the list", async ({ page }) => {
  await page.route("**/api/errors", (route) => route.fulfill({ json: { errors: [], notices: ["Docker: no answer"] } }));
  await page.reload();
  await expect(page.getByText("Docker: no answer")).toBeVisible();
});
