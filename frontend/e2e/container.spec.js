// The page of one container: what it is, its warnings and its logs.
import { test, expect, logsOf, need, esc } from "./fixtures.js";
import { containerHref } from "../src/lib/format.js";
import { appPageHref } from "../src/lib/catalog.js";

const lines = (page) => logsOf(page).locator(".log-line");
const warnings = (page) => page.locator("section.panel").filter({ has: page.getByRole("heading", { name: "Warnings", exact: true }) });

test("a click on the row of a container on the page of its app opens it", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  const pod = app.workloads.find((w) => w.pods.length).pods[0];
  await page.goto(`/${appPageHref(app)}`);
  const row = page.getByRole("row", { name: new RegExp(`^${esc(pod.name)} `) });
  await row.getByRole("cell").nth(1).click();
  await expect(page).toHaveURL(new RegExp(`${esc(containerHref(app.namespace, pod.name))}$`));
  await expect(page.getByRole("heading", { level: 2, name: pod.name, exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Containers", exact: true }).first()).toHaveAttribute("aria-current", "page");
});

test("a pod shows its own warnings and only its own lines", async ({ page, world }) => {
  const w = need(world.overview.warnings, (w) => w.object.startsWith("pod/"), "a warning about a pod");
  const name = w.object.slice(4);
  await page.goto(`/${containerHref(w.namespace, name)}`);
  await expect(warnings(page).getByRole("row", { name: new RegExp(esc(w.object)) })).toContainText(w.message);
  await expect(warnings(page).locator("tbody tr")).toHaveCount(world.overview.warnings.filter((o) => o.namespace === w.namespace && o.object === w.object).length);
  const { lines: found } = await world.get(`/api/containers/${w.namespace}/${name}/logs`);
  expect([...new Set(found.map((l) => l.source))]).toEqual([name]);
  await lines(page).first().getByRole("button").click();
  await expect(page.locator(".log-detail")).toContainText(name);
  await page.getByRole("link", { name: "Lines around it →" }).click();
  await expect(page).toHaveURL(new RegExp(`${esc(containerHref(w.namespace, name))}\\?.*line=`));
});

test("a Docker container has no warnings, and says whose lines it shows", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.platform === "Docker" && c.owner, "a Docker container of an app");
  await page.goto(`/${containerHref(c.namespace, c.name)}`);
  await expect(lines(page).first()).toBeVisible();
  await expect(logsOf(page)).toContainText(`all containers of ${c.owner.group}`);
  await expect(warnings(page)).toHaveCount(0);
  await expect(page.getByRole("group", { name: "Which logs" })).toHaveCount(0);
});

test("a container that is gone says so and still shows what it wrote", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.platform === "Kubernetes", "a pod");
  await page.goto(`/${containerHref(c.namespace, "gone-e2e")}`);
  await expect(page.getByText("This container is gone.")).toBeVisible();
  await expect(lines(page).first()).toBeVisible();
  await expect(page.getByRole("group", { name: "Which logs" })).toHaveCount(0);
});

test("without a backend that keeps logs, a pod shows what Kubernetes has", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.containers.length, "a pod");
  await page.route("**/api/config", (route) => route.fulfill({ json: { ...world.config, appLogs: false } }));
  await page.goto(`/${containerHref(c.namespace, c.name)}`);
  await expect(logsOf(page).getByLabel("Previous container")).toBeVisible();
  await expect(lines(page).first()).toBeVisible();
  await expect(page.getByRole("group", { name: "Which logs" })).toHaveCount(0);
});
