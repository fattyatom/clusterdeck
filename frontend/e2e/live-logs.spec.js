// The viewer waits before it asks and Live repeats on a timer, so these drive the page's clock.
import { test, expect, logsOf, need } from "./fixtures.js";
import { containerHref } from "../src/lib/format.js";

const hrefOf = (app) => containerHref(app.namespace, app.workloads.find((w) => w.pods.length).pods[0].name, { logs: "pod" });

test("Live asks again every five seconds, and stops when the page is left", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  let asked = 0;
  page.on("request", (r) => r.url().includes("/api/pods/") && asked++);
  await page.clock.install();
  await page.goto(`/${hrefOf(app)}`);
  const d = logsOf(page);
  await page.clock.runFor(300);
  await expect(d.locator(".log-line").first()).toBeVisible();
  const before = asked;
  await page.clock.runFor(5_000);
  expect(asked, "Live is off by default").toBe(before);
  await d.getByLabel("Live").check();
  await page.clock.runFor(5_000);
  await expect.poll(() => asked).toBe(before + 1);
  await expect(d).toContainText("· live");
  await d.getByLabel("Live").uncheck();
  await page.clock.runFor(5_000);
  await d.getByLabel("Live").check();
  await page.clock.runFor(5_000);
  await expect.poll(() => asked, "nothing was asked while Live was off").toBe(before + 2);
  await page.getByRole("link", { name: "Containers", exact: true }).first().click();
  await expect(d).toHaveCount(0);
  const closed = asked;
  await page.clock.runFor(15_000);
  expect(asked).toBe(closed);
});

test("a custom range that ends before it starts is refused and sends nothing", async ({ page, world }) => {
  const app = need(world.apps, (a) => !a.stack && a.workloads.some((w) => w.pods.length), "an app with a pod");
  await page.clock.install();
  await page.goto(`/${hrefOf(app)}`);
  const d = logsOf(page);
  const bounded = [];
  page.on("request", (r) => {
    const q = new URL(r.url()).searchParams;
    if (r.url().includes("/logs?") && q.has("until")) bounded.push((Date.parse(q.get("until")) - Date.parse(q.get("since"))) / 3600e3);
  });
  await d.getByLabel("Time").selectOption("custom");
  await expect(d.getByLabel("Live")).toBeDisabled();
  await d.getByLabel("From").fill("2030-01-02T10:00");
  await d.getByLabel("To", { exact: true }).fill("2030-01-02T09:00");
  await expect(d.getByText("The end must be after the start.")).toBeVisible();
  await expect(d.getByRole("button", { name: "Refresh" })).toBeDisabled();
  await page.clock.runFor(300);
  await d.getByLabel("To", { exact: true }).fill("2030-01-02T11:00");
  await expect(d.getByText("The end must be after the start.")).toHaveCount(0);
  await page.clock.runFor(300);
  await expect.poll(() => bounded, "hours in each range asked for").toEqual([1]);
});

test("a pod with two containers offers the logs of each", async ({ page, world }) => {
  const c = need(world.containers, (c) => c.containers.length, "a pod");
  const containers = world.containers.map((x) => (x === c ? { ...c, containers: ["main-e2e", "sidecar-e2e"] } : x));
  await page.route("**/api/containers", (route) => route.fulfill({ json: { containers, notices: [] } }));
  const asks = (name) => page.waitForRequest((r) => r.url().includes(`container=${name}`));
  let req = asks("main-e2e");
  await page.goto(`/${containerHref(c.namespace, c.name, { logs: "pod" })}`);
  await req;
  const pick = logsOf(page).getByRole("combobox", { name: /^Container/ });
  await expect(pick).toHaveValue("main-e2e");
  req = asks("sidecar-e2e");
  await pick.selectOption("sidecar-e2e");
  await req;
});
